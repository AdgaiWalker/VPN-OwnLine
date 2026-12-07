"""受控节点远端 sing-box 配置原子同步与真实出网闭环。"""
import base64
import json
import os
import secrets
import shlex
import subprocess
import tempfile
import time

from . import provenance as prov_mod, templates, verify as verify_mod

CFG_PATH, BIN_PATH = "/opt/sing-box/config.json", "/opt/sing-box/sing-box"
HY2_CERT_PATH, HY2_KEY_PATH = "/opt/sing-box/hy2.crt", "/opt/sing-box/hy2.key"
DEFAULT_RUNNER, _DEFAULT_SLEEP = subprocess.run, time.sleep
_QUOTA_PAUSED = "/var/lib/ownline/quota-paused"


def is_local_node(node):
    if not isinstance(node, dict):
        return False
    if node.get("local") is True or (node.get("host") or "").strip() in ("127.0.0.1", "localhost", "0.0.0.0", "::1"):
        return True
    if os.path.exists(CFG_PATH):
        try:
            ibs = json.load(open(CFG_PATH, "r", encoding="utf-8")).get("inbounds") or []
            if ibs and node.get("uuid") and node.get("port"):
                if (ibs[0].get("users") or [{}])[0].get("uuid") == node["uuid"] and int(ibs[0].get("listen_port") or 0) == int(node["port"]):
                    return True
        except Exception:
            pass
    return False


def check_controllable(node, allow_windows=False):
    if not isinstance(node, dict):
        return False, "节点数据无效"
    src = node.get("source")
    if src == "external":
        return False, "外部节点无 SSH 控制权限，无法改写远端配置"
    if src == "reverse_join":
        return False, "免密反向接入节点未向主控授权 SSH 控制权，仅支持订阅分发与连通探测，请在目标机本地维护配置"
    if node.get("cleanup_pending"):
        return False, "节点处于待人工清理状态，无法修改配置"
    if prov_mod.is_windows(node):
        return False, "Windows 受控分支已冻结（未经真机验证），请登录主机人工维护或迁至 Linux 受控节点"
    if not is_local_node(node) and not (node.get("host") or "").strip():
        return False, "节点缺少主机地址"
    return True, ""


def run_target(node, script, runner=None, timeout=25):
    runner = runner or DEFAULT_RUNNER
    if prov_mod.is_windows(node):
        raise RuntimeError("Windows 受控分支已冻结，拒绝执行远程命令")
    if is_local_node(node):
        return runner(["bash", "-c", script], capture_output=True, text=True, timeout=timeout)
    user = (node.get("ssh_user") or "root").strip() or "root"
    b64 = base64.b64encode(script.encode("utf-8")).decode("ascii")
    sh = "bash" if user == "root" else "sudo -n bash"
    cmd = verify_mod.ssh_cmd(user, node["host"], timeout=min(timeout, 12), port=int(node.get("ssh_port") or 22)) + [f"echo {b64} | base64 -d | {sh}"]
    return runner(cmd, capture_output=True, text=True, timeout=timeout)


def extract_live_params(live_cfg, fallback_node=None):
    fb = fallback_node or {}
    if not isinstance(live_cfg, dict):
        raise ValueError("远端配置不是合法 JSON 对象")
    ibs = live_cfg.get("inbounds") or []
    vib = next((ib for ib in ibs if ib.get("type") == "vless"), None)
    if not vib:
        raise ValueError("远端配置缺少 vless 入站定义")
    users, tls = vib.get("users") or [], vib.get("tls") or {}
    reality = tls.get("reality") or {}
    sids = reality.get("short_id") or []
    sids = [sids] if isinstance(sids, str) else sids
    port = int(vib.get("listen_port") or fb.get("port") or 443)
    uid = (users[0].get("uuid") if users else None) or fb.get("uuid") or ""
    sni = tls.get("server_name") or fb.get("sni") or "www.apple.com"
    pk = reality.get("private_key") or ""
    sid = (sids[0] if sids else "") or fb.get("sid") or ""
    if not pk:
        raise ValueError("远端配置缺少 reality private_key，拒绝覆盖以免破坏现有连接")
    if not uid or not sid:
        raise ValueError("远端配置缺少 uuid 或 short_id")

    hy2_ib = next((ib for ib in ibs if ib.get("type") == "hysteria2"), None)
    hy2_info = None
    if hy2_ib:
        u0, obfs = (hy2_ib.get("users") or [{}])[0], hy2_ib.get("obfs") or {}
        if u0.get("password") and obfs.get("password"):
            hy2_info = {"port": int(hy2_ib.get("listen_port") or port), "password": u0["password"], "obfs_password": obfs["password"], "sni": (hy2_ib.get("tls") or {}).get("server_name") or "www.apple.com"}

    obs = live_cfg.get("outbounds") or []
    isp_ob = next((ob for ob in obs if ob.get("tag") == "isp-out" or (ob.get("tag") != "warp-out" and ob.get("type") in ("socks", "http"))), None)
    isp_info = None
    if isp_ob and isp_ob.get("server") and isp_ob.get("server_port"):
        isp_info = {"type": isp_ob.get("type", "socks"), "server": str(isp_ob["server"]), "server_port": int(isp_ob["server_port"]), **{k: str(isp_ob[k]) for k in ("username", "password") if isp_ob.get(k)}}
        rules = (live_cfg.get("route") or {}).get("rules") or []
        if isp_info["type"] != "http" and live_cfg.get("dns") and not any(isinstance(r, dict) and r.get("network") == "udp" and r.get("action") == "reject" for r in rules):
            isp_info["udp"] = True

    w_ep = next((ep for ep in (live_cfg.get("endpoints") or []) if ep.get("tag") == "warp-out" or ep.get("type") == "wireguard"), None)
    warp_info = None
    if w_ep and w_ep.get("private_key"):
        p0 = (w_ep.get("peers") or [{}])[0]
        warp_info = {"type": "wireguard", "private_key": w_ep["private_key"], "local_address": w_ep.get("address") or ["172.16.0.2/32"], "server": p0.get("address") or "engage.cloudflareclient.com", "server_port": p0.get("port") or 2408, "peer_public_key": p0.get("public_key") or "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=", "mtu": w_ep.get("mtu") or 1280}
    else:
        w_ob = next((ob for ob in obs if ob.get("tag") == "warp-out" and ob.get("type") == "socks"), None)
        if w_ob:
            warp_info = {"type": "socks", "server": w_ob.get("server") or "127.0.0.1", "server_port": int(w_ob.get("server_port") or 40000)}
    return {"port": port, "uuid": uid, "sni": sni, "private_key": pk, "sid": str(sid), "hy2": hy2_info, "isp": isp_info, "warp": warp_info}


def read_live_config(node, runner=None, cfg_path=None, allow_windows=False):
    ok, reason = check_controllable(node)
    if not ok:
        return False, reason, None
    try:
        res = run_target(node, "cat %s" % shlex.quote(cfg_path or CFG_PATH), runner=runner, timeout=15)
    except Exception as exc:
        return False, "连接节点读取配置失败：%s" % str(exc)[:120], None
    if res is None or res.returncode != 0:
        detail = ((getattr(res, "stderr", "") or getattr(res, "stdout", "") or "").strip())[:140]
        return False, "无法读取节点现网配置%s" % (("：" + detail) if detail else ""), None
    try:
        return True, "", json.loads(res.stdout or "")
    except Exception:
        return False, "节点现网配置不是合法 JSON", None


def _build_apply_script(cfg_json_text, cfg_path=CFG_PATH, bin_path=BIN_PATH, ensure_hy2_cert=None, prov_json_text=None, prov_path=None, expected=None):
    b64_cfg = base64.b64encode(cfg_json_text.encode()).decode("ascii")
    b64_prov = base64.b64encode(prov_json_text.encode()).decode("ascii")
    prov_path = prov_path or prov_mod.PROVENANCE_PATH_LINUX
    q_cfg, q_bak, q_stg = map(shlex.quote, (cfg_path, cfg_path + ".ownline.bak", cfg_path + ".ownline.staged"))
    q_prov, q_pbak, q_pstg = map(shlex.quote, (prov_path, prov_path + ".ownline.bak", prov_path + ".staged"))
    q_bin = shlex.quote(bin_path)
    hy2_prep = ""
    if ensure_hy2_cert:
        q_crt, q_key, port = shlex.quote(ensure_hy2_cert.get("cert_path") or HY2_CERT_PATH), shlex.quote(ensure_hy2_cert.get("key_path") or HY2_KEY_PATH), int(ensure_hy2_cert.get("port") or 443)
        hy2_prep = (
            f"\nif [ ! -s {q_crt} ] || [ ! -s {q_key} ]; then\n  echo {shlex.quote(ensure_hy2_cert['cert_b64'])} | base64 -d > {q_crt}\n"
            f"  echo {shlex.quote(ensure_hy2_cert['key_b64'])} | base64 -d > {q_key}\n  chmod 600 {q_key} && chmod 644 {q_crt}\n"
            f"  if getent group sing-box >/dev/null 2>&1; then chgrp sing-box {q_key} {q_crt} && chmod 640 {q_key}; fi\nfi\n"
            f"if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q \"Status: active\"; then ufw allow {port}/udp >/dev/null 2>&1 || true; fi\n"
            f"if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld 2>/dev/null; then firewall-cmd --add-port={port}/udp --permanent >/dev/null 2>&1 || true; firewall-cmd --reload >/dev/null 2>&1 || true; fi\n"
        )
    return (
        f"test -x {q_bin}\nchanged=0\n"
        f"restore_pair() {{ test \"$(sha256sum {q_bak} | cut -d' ' -f1)\" = {shlex.quote(expected['config_sha256'])} && test \"$(sha256sum {q_pbak} | cut -d' ' -f1)\" = {shlex.quote(expected['manifest_sha256'])} && cp -pf {q_bak} {q_cfg} && cp -pf {q_pbak} {q_prov}; }}\n"
        f"finish() {{ rc=$?; trap - EXIT; if [ \"$rc\" -ne 0 ] && [ \"$changed\" = 1 ]; then if restore_pair && [ ! -f {_QUOTA_PAUSED} ]; then systemctl restart sing-box >/dev/null 2>&1 || true; fi; fi; rm -f {q_stg} {q_pstg}; exit \"$rc\"; }}\n"
        f"trap finish EXIT\ncp -pf {q_cfg} {q_bak}\ncp -pf {q_prov} {q_pbak}\n{hy2_prep}"
        f"echo {shlex.quote(b64_cfg)} | base64 -d > {q_stg}\necho {shlex.quote(b64_prov)} | base64 -d > {q_pstg}\nchmod 600 {q_stg} {q_pstg}\n"
        f"if getent group sing-box >/dev/null 2>&1; then chgrp sing-box {q_stg} && chmod 640 {q_stg}; fi\n"
        f"{q_bin} check -c {q_stg}\nchanged=1\nmv -f {q_stg} {q_cfg}\nmv -f {q_pstg} {q_prov}\n"
        f"if [ ! -f {_QUOTA_PAUSED} ]; then systemctl restart sing-box && systemctl is-active --quiet sing-box; fi\n"
    )


def generate_self_signed_cert_pem(sni="www.apple.com"):
    with tempfile.TemporaryDirectory() as td:
        crt, key = os.path.join(td, "cert.crt"), os.path.join(td, "cert.key")
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-days", "365", "-nodes", "-subj", f"/CN={sni}", "-keyout", key, "-out", crt], check=True, capture_output=True, timeout=10)
        with open(crt) as fc, open(key) as fk:
            return fc.read(), fk.read()


def apply_config(node, new_cfg, runner=None, cfg_path=None, bin_path=None, ensure_hy2_cert=None, master_secret=None, allow_windows=False):
    ok, reason = check_controllable(node)
    if not ok:
        return False, reason
    errs = templates.validate(new_cfg)
    if errs:
        return False, "配置模板校验未通过：" + "；".join(errs)
    actual_cfg, actual_bin = cfg_path or CFG_PATH, bin_path or BIN_PATH
    execute = lambda n, script, **kw: run_target(n, script, runner=runner, **kw)
    try:
        secret = prov_mod.secret_for_node(node) if master_secret is None else master_secret
    except (OSError, ValueError):
        return False, "未提供有效的独立主控签名密钥"
    ok, reason, snap = prov_mod.verify_target(node, execute, secret, cfg_path=actual_cfg)
    if not ok:
        return False, "服务归属核验失败：" + reason
    cfg_text = json.dumps(new_cfg, ensure_ascii=False, indent=2) + "\n"
    manifest = prov_mod.sign_provenance(prov_mod.node_identity(node), prov_mod.compute_config_sha256(cfg_text), secret, installed_at=snap["manifest"]["installed_at"])
    cert = dict(ensure_hy2_cert) if ensure_hy2_cert else None
    if cert and not (cert.get("cert_b64") and cert.get("key_b64")):
        try:
            cp, kp = generate_self_signed_cert_pem(cert.get("sni") or "www.apple.com")
            cert.update(cert_b64=base64.b64encode(cp.encode()).decode("ascii"), key_b64=base64.b64encode(kp.encode()).decode("ascii"))
        except Exception:
            return False, "无法生成 RSA 2048 HY2 证书，未改写配置"
    body = _build_apply_script(cfg_text, cfg_path=actual_cfg, bin_path=actual_bin, ensure_hy2_cert=cert, prov_json_text=json.dumps(manifest, ensure_ascii=False), prov_path=snap["provenance_path"], expected=snap)
    try:
        res = execute(node, prov_mod.guarded_script(node, snap, body), timeout=30)
    except Exception:
        return False, "SSH 下发配置超时或连接异常，请核实原任务状态"
    return (True, "") if (res is not None and res.returncode == 0) else (False, "远端应用配置失败，未确认配置变更成功")


def rollback_config(node, runner=None, cfg_path=None, master_secret=None, execute_remote_fn=None, bin_path=None):
    if not check_controllable(node)[0]:
        return False
    actual_cfg = cfg_path or CFG_PATH
    execute = execute_remote_fn or (lambda n, script, **kw: run_target(n, script, runner=runner, **kw))
    ok, _, cur = prov_mod.verify_target(node, execute, master_secret, cfg_path=actual_cfg)
    if not ok:
        return False
    ok, _, bak_snap = prov_mod.verify_target(node, execute, master_secret, cfg_path=actual_cfg + ".ownline.bak", provenance_path=cur["provenance_path"] + ".ownline.bak")
    if not ok:
        return False
    cfg, prov, bak, pbak = map(shlex.quote, (actual_cfg, cur["provenance_path"], actual_cfg + ".ownline.bak", cur["provenance_path"] + ".ownline.bak"))
    body = (f"test \"$(sha256sum {bak} | cut -d' ' -f1)\" = {bak_snap['config_sha256']}\ntest \"$(sha256sum {pbak} | cut -d' ' -f1)\" = {bak_snap['manifest_sha256']}\n"
            f"{shlex.quote(bin_path or BIN_PATH)} check -c {bak}\ncp -pf {bak} {cfg}\ncp -pf {pbak} {prov}\n"
            f"if [ ! -f {_QUOTA_PAUSED} ]; then systemctl restart sing-box && systemctl is-active --quiet sing-box; fi\n")
    try:
        res = execute(node, prov_mod.guarded_script(node, cur, body), timeout=25)
        return bool(res is not None and res.returncode == 0)
    except Exception:
        return False


def _load_live(node, runner, cfg_path, role_err=None):
    ok, reason = check_controllable(node)
    if not ok:
        return None, reason
    if role_err and node.get("role") in ("relay", "standalone"):
        return None, role_err
    ok_r, err_r, live_cfg = read_live_config(node, runner=runner, cfg_path=cfg_path)
    if not ok_r:
        return None, err_r
    try:
        return extract_live_params(live_cfg, fallback_node=node), ""
    except ValueError as exc:
        return None, str(exc)


def _exit_cfg(live, hy2, isp, warp):
    return templates.exit_config(port=live["port"], uuid=live["uuid"], sni=live["sni"], private_key=live["private_key"], sid=live["sid"], hy2=hy2, isp=isp, warp=warp)


def _verify_retry(verifier, target, fallback_detail, sleep_fn=None):
    sleep = sleep_fn or _DEFAULT_SLEEP
    sleep(0.3)
    vr = verifier(target) or {"health": "proxy", "detail": fallback_detail}
    if vr.get("health") != "ok":
        sleep(0.8)
        vr = verifier(target) or {"health": "proxy", "detail": fallback_detail}
    return vr


def _rollback_fail(node, vr, msg_fmt, runner, cfg_path, bin_path, master_secret, suffix=""):
    rb = rollback_config(node, runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
    detail = vr.get("detail") or vr.get("health") or "未知错误"
    return {"ok": False, "rolled_back": rb, "verify": vr, "error": (msg_fmt % (detail, "已自动回滚原配置" if rb else "自动回滚未确认成功")) + suffix}


def _landing_from_exit(exit_node):
    if not isinstance(exit_node, dict):
        return None, "目标海外出口节点不存在"
    if exit_node.get("type") == "hysteria2":
        return None, "中转落地必须指向海外节点的 VLESS Reality 主通道，不能指向 HY2 子通道"
    if exit_node.get("role") in ("relay", "standalone"):
        return None, "不能将国内中转或国内独立服务器作为海外落地目标"
    missing = [k for k in ("host", "uuid", "pbk", "sid") if not exit_node.get(k)]
    if missing:
        return None, "目标落地节点缺少必要 Reality 参数（%s）" % ", ".join(missing)
    return {"host": exit_node["host"], "port": int(exit_node.get("port") or 443), "uuid": exit_node["uuid"], "pbk": exit_node["pbk"], "sid": str(exit_node["sid"]), "sni": exit_node.get("sni") or exit_node["host"]}, ""


def bind_relay(relay_node, exit_node, fallback_exit_node=None, runner=None, verifier=None, cfg_path=CFG_PATH, bin_path=BIN_PATH, master_secret=None):
    verifier = verifier or verify_mod.run
    ok, reason = check_controllable(relay_node)
    if not ok:
        return {"ok": False, "error": reason}
    landing, err = _landing_from_exit(exit_node)
    if err:
        return {"ok": False, "error": err}
    rhost = (relay_node.get("host") or "").strip()
    if rhost == landing["host"]:
        return {"ok": False, "error": "中转节点不能绑定自身作为落地目标"}
    fb_landing = None
    if fallback_exit_node and fallback_exit_node.get("host") != landing["host"]:
        fb_cand, fb_err = _landing_from_exit(fallback_exit_node)
        if not fb_err and fb_cand["host"] != rhost:
            fb_landing = fb_cand
    live, err = _load_live(relay_node, runner, cfg_path)
    if err:
        return {"ok": False, "error": err}
    new_cfg = templates.relay_config(port=live["port"], uuid=live["uuid"], sni=live["sni"], private_key=live["private_key"], sid=live["sid"], landing=landing, fallback_landing=fb_landing)
    applied, apply_err = apply_config(relay_node, new_cfg, runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
    if not applied:
        return {"ok": False, "error": apply_err}
    vr = verifier({**relay_node, "port": live["port"], "uuid": live["uuid"], "sni": live["sni"], "sid": live["sid"], "role": "relay", "landing": landing}) or {"health": "proxy", "detail": "中转探测无响应"}
    exit_cc = (vr.get("exit_country") or "").upper()
    if vr.get("health") != "ok" or exit_cc == "CN":
        if exit_cc == "CN":
            vr = {**vr, "detail": "中转出口仍位于中国大陆 (%s)" % (vr.get("exit_ip") or "CN")}
        return _rollback_fail(relay_node, vr, "中转配置已下发但真实出网探测未通过（%s），%s", runner, cfg_path, bin_path, master_secret)
    pol = {"active_target": landing["host"], "primary": {"host": landing["host"], "name": exit_node.get("name") or landing["host"], "port": landing["port"]}}
    if fb_landing and fallback_exit_node:
        pol["fallback"] = {"host": fb_landing["host"], "name": fallback_exit_node.get("name") or fb_landing["host"], "port": fb_landing["port"]}
    return {"ok": True, "landing": landing, "fallback_landing": fb_landing, "landing_policy": pol, "verify": vr, "exit_ip": vr.get("exit_ip") or exit_node.get("exit_ip") or landing["host"], "exit_country": vr.get("exit_country") or exit_node.get("exit_country") or "", "health_detail": vr.get("detail") or ("中转：经落地出网，出口 %s" % (vr.get("exit_ip") or landing["host"]))}


def switch_relay(relay_node, target_exit_node, fallback_exit_node=None, runner=None, verifier=None, cfg_path=CFG_PATH, bin_path=BIN_PATH, master_secret=None):
    return bind_relay(relay_node, target_exit_node, fallback_exit_node=fallback_exit_node, runner=runner, verifier=verifier, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)


def unbind_relay(relay_node, runner=None, tcp_check=None, tls_check=None, cfg_path=CFG_PATH, bin_path=BIN_PATH, master_secret=None):
    tcp_check, tls_check = tcp_check or verify_mod.tcp_ok, tls_check or verify_mod.tls_ok
    live, err = _load_live(relay_node, runner, cfg_path)
    if err:
        return {"ok": False, "error": err}
    applied, apply_err = apply_config(relay_node, _exit_cfg(live, None, None, None), runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
    if not applied:
        return {"ok": False, "error": apply_err}
    host = relay_node.get("host") or "127.0.0.1"
    if not tcp_check(host, live["port"]) or not tls_check(host, live["port"], live["sni"]):
        rb = rollback_config(relay_node, runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
        return {"ok": False, "rolled_back": rb, "error": "解除中转后节点端口或 Reality 握手异常，%s" % ("已自动回滚原配置" if rb else "自动回滚未确认成功，请检查服务器")}
    return {"ok": True, "health": "unknown", "health_detail": "国内独立服务器（未绑定中转，不进订阅）"}


def _build_hy2_record(vless_node, existing, hp):
    rec = {**(existing or {}), "name": (existing or {}).get("name") or (vless_node["name"] + "-HY2"), "type": "hysteria2", "host": vless_node["host"], "port": hp["port"], "password": hp["password"], "obfs_password": hp["obfs_password"], "sni": hp["sni"], "role": vless_node.get("role") or "exit", "source": vless_node.get("source") or "builtin", "ssh_user": vless_node.get("ssh_user") or "root", "ssh_port": int(vless_node.get("ssh_port") or 22), "enabled": True}
    for k in ("control_secret", "provenance_id"):
        if vless_node.get(k):
            rec[k] = vless_node[k]
    for k in ("local", "quota_control_managed"):
        if vless_node.get(k) is True:
            rec[k] = True
    if vless_node.get("expire_at") and not rec.get("expire_at"):
        rec["expire_at"] = vless_node["expire_at"]
    return rec


def toggle_hy2(vless_node, existing_hy2_node=None, enabled=True, open_firewall_fn=None, runner=None, verifier=None, cfg_path=None, bin_path=None, master_secret=None, sleep_fn=None):
    verifier, actual_cfg, actual_bin = verifier or verify_mod.run, cfg_path or CFG_PATH, bin_path or BIN_PATH
    live, err = _load_live(vless_node, runner, actual_cfg, role_err="仅海外出口节点支持开启 Hysteria2 极速通道")
    if err:
        return {"ok": False, "error": err}
    active_isp = live["isp"] if live["isp"] is not None else vless_node.get("isp")
    if not enabled:
        applied, apply_err = apply_config(vless_node, _exit_cfg(live, None, active_isp, live.get("warp")), runner=runner, cfg_path=actual_cfg, bin_path=actual_bin, master_secret=master_secret)
        if not applied:
            return {"ok": False, "error": apply_err}
        vr = _verify_retry(verifier, vless_node, "主节点探测无响应", sleep_fn=sleep_fn)
        return {"ok": True, "enabled": False, "verify": vr} if vr.get("health") == "ok" else _rollback_fail(vless_node, vr, "移除 HY2 后主通道验真失败（%s），%s", runner, actual_cfg, actual_bin, master_secret)

    prev = existing_hy2_node or live["hy2"] or {}
    hp = {"port": int(prev.get("port") or live["port"]), "password": prev.get("password") or secrets.token_hex(12), "obfs_password": prev.get("obfs_password") or secrets.token_hex(8), "sni": prev.get("sni") or "www.apple.com"}
    cdir = os.path.dirname(actual_cfg) or "/opt/sing-box"
    cpath, kpath = os.path.join(cdir, "hy2.crt"), os.path.join(cdir, "hy2.key")
    new_cfg = _exit_cfg(live, hp, active_isp, live.get("warp"))
    for ib in new_cfg.get("inbounds", []):
        if ib.get("type") == "hysteria2":
            ib["tls"].update(certificate_path=cpath, key_path=kpath)
    applied, apply_err = apply_config(vless_node, new_cfg, runner=runner, cfg_path=actual_cfg, bin_path=actual_bin, master_secret=master_secret, ensure_hy2_cert={"sni": hp["sni"], "port": hp["port"], "cert_path": cpath, "key_path": kpath})
    if not applied:
        return {"ok": False, "error": apply_err, "firewall_note": ""}
    fw_note = ""
    if open_firewall_fn and not is_local_node(vless_node):
        try:
            st, msg = open_firewall_fn(vless_node["host"], hp["port"], proto="UDP")
            fw_note = msg or st or ""
        except Exception as exc:
            fw_note = str(exc)[:80]
    hy2_rec = _build_hy2_record(vless_node, existing_hy2_node, hp)
    vr = _verify_retry(verifier, hy2_rec, "HY2 探测无响应", sleep_fn=sleep_fn)
    if vr.get("health") != "ok":
        return _rollback_fail(vless_node, vr, "已写入 HY2 配置但 QUIC/UDP 真实出网验真失败：%s，%s", runner, actual_cfg, actual_bin, master_secret, suffix=(f"（云防火墙提示：{fw_note}）" if fw_note else ""))
    hy2_rec.update(health="ok", exit_ip=vr.get("exit_ip") or vless_node.get("exit_ip") or "", exit_country=vr.get("exit_country") or vless_node.get("exit_country") or "", health_detail=vr.get("detail") or "")
    return {"ok": True, "enabled": True, "hy2_node": hy2_rec, "verify": vr, "firewall_note": fw_note}


def sync_isp(vless_node, isp_cfg, runner=None, verifier=None, cfg_path=CFG_PATH, bin_path=BIN_PATH, master_secret=None):
    verifier = verifier or verify_mod.run
    live, err = _load_live(vless_node, runner, cfg_path, role_err="国内中转或独立节点不支持挂载海外静态住宅出口")
    if err:
        return {"ok": False, "error": err}
    applied, apply_err = apply_config(vless_node, _exit_cfg(live, live["hy2"], isp_cfg, live.get("warp")), runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
    if not applied:
        return {"ok": False, "error": apply_err}
    vr = verifier(vless_node) or {"health": "proxy", "detail": "探测无响应"}
    if vr.get("health") != "ok":
        return _rollback_fail(vless_node, vr, "静态住宅代理挂载后出网探测失败（%s），%s", runner, cfg_path, bin_path, master_secret)
    return {"ok": True, "verify": vr, "exit_ip": vr.get("exit_ip") or "", "exit_country": vr.get("exit_country") or "", "health_detail": vr.get("detail") or ""}


def toggle_warp(vless_node, enabled=True, warp_creds=None, runner=None, verifier=None, cfg_path=CFG_PATH, bin_path=BIN_PATH, master_secret=None):
    verifier = verifier or verify_mod.run
    live, err = _load_live(vless_node, runner, cfg_path, role_err="国内中转或独立节点不支持开启 WARP 清洁出口")
    if err:
        return {"ok": False, "error": err}
    active_isp, target_warp = (live["isp"] if live["isp"] is not None else vless_node.get("isp")), None
    if enabled:
        if warp_creds and isinstance(warp_creds, dict) and warp_creds.get("private_key"):
            target_warp = warp_creds
        else:
            execute = lambda n, script, **kw: run_target(n, script, runner=runner, **kw)
            owned, reason, _ = prov_mod.verify_target(vless_node, execute, master_secret, cfg_path=cfg_path)
            if not owned:
                return {"ok": False, "error": "服务归属核验失败：" + reason}
            try:
                from . import warp_client
            except ImportError:
                import warp_client
            w_res = warp_client.register_warp()
            if not w_res.get("ok"):
                return {"ok": False, "error": "Cloudflare WARP 凭据注册失败: %s" % w_res.get("error")}
            target_warp = w_res
    applied, apply_err = apply_config(vless_node, _exit_cfg(live, live["hy2"], active_isp, target_warp), runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
    if not applied:
        return {"ok": False, "error": apply_err}
    vr = verifier(vless_node) or {"health": "ok"}
    if vr.get("health") != "ok":
        return _rollback_fail(vless_node, vr, "WARP 状态调整后主通道验真失败（%s），%s", runner, cfg_path, bin_path, master_secret)
    return {"ok": True, "enabled": enabled, "warp": target_warp, "verify": vr}
