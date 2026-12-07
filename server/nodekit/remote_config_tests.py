#!/usr/bin/env python3
"""remote_config.py 全离网单元测试（在临时目录真跑 Bash 应用与回滚脚本）。"""
import base64
import json
import os
import re
import shlex
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from nodekit import remote_config as RC  # noqa: E402
from nodekit import provenance, templates  # noqa: E402

SECRET = b"offline-owned-node-fixture-secret"
ok = 0


def check(name, cond, extra=""):
    global ok
    assert cond, f"失败: {name} {extra}"
    ok += 1
    print(f"  OK {name}")


def _make_sandbox(tmp_dir, initial_cfg):
    root = Path(tmp_dir)
    bindir = root / "bin"
    sb_dir = root / "sing-box"
    bindir.mkdir()
    sb_dir.mkdir()

    cfg_path = sb_dir / "config.json"
    cfg_path.write_text(json.dumps(initial_cfg, indent=2), encoding="utf-8")

    py_exe = shlex.quote(sys.executable)
    sb_bin = sb_dir / "sing-box"
    sb_bin.write_text(
        "#!/bin/sh\n"
        "if [ \"$1\" = \"check\" ] && [ \"$2\" = \"-c\" ]; then\n"
        "  [ \"${SB_CHECK_FAIL:-0}\" = \"1\" ] && exit 1\n"
        f"  {py_exe} -c 'import json,sys; json.load(open(sys.argv[1]))' \"$3\"\n"
        "  exit $?\n"
        "fi\n"
        "exit 0\n",
        encoding="utf-8",
    )
    sb_bin.chmod(0o755)

    bash_env = root / "bash_env.sh"
    bash_env.write_text(
        f"python3() {{ {py_exe} \"$@\"; }}\n"
        "flock() { shift 4; \"$@\"; }\n"
        "systemctl() (\n"
        f"  echo \"$*\" >> {shlex.quote(str(root / 'systemctl.log'))}\n"
        "  case \"$1\" in\n"
        "    restart) [ \"${RESTART_FAIL:-0}\" = \"1\" ] && exit 1; exit 0;;\n"
        "    is-active) [ \"${ACTIVE_FAIL:-0}\" = \"1\" ] && exit 1; exit 0;;\n"
        "  esac\n"
        "  exit 0\n"
        ")\n",
        encoding="utf-8",
    )

    env = dict(os.environ, PATH=str(bindir) + os.pathsep + os.environ.get("PATH", ""), BASH_ENV=str(bash_env))
    ssh_calls = []
    seeded = False
    prov_path = sb_dir / ".evergreen-provenance.json"

    def runner(cmd, **kwargs):
        nonlocal seeded
        if not seeded:
            host = next((part.split("@", 1)[1] for part in cmd if "@" in part), "127.0.0.1")
            manifest = provenance.sign_provenance(host, provenance.compute_config_sha256(cfg_path.read_bytes()), SECRET)
            prov_path.write_text(json.dumps(manifest))
            seeded = True
        ssh_calls.append(cmd)
        if cmd[0] == "ssh":
            remote_part = cmd[-1]
            if "| sudo -n bash" in remote_part:
                b64 = remote_part.split()[1]
                script = base64.b64decode(b64).decode("utf-8")
            elif "| bash" in remote_part:
                b64 = remote_part.split()[1]
                script = base64.b64decode(b64).decode("utf-8")
            else:
                script = remote_part
            script = script.replace(provenance.PROVENANCE_PATH_LINUX, str(prov_path))
            script = script.replace("/run/ownline-service.lock", str(root / "ownline-service.lock"))
            script = script.replace("/var/lib/ownline", str(root / "ownline"))
            if "base64.b64encode(Path(p).read_bytes())" in script and "flock" not in script:
                try:
                    parts = shlex.split(script)
                    out = json.dumps({k: base64.b64encode(Path(p).read_bytes()).decode("ascii") for k, p in zip(("config", "provenance"), parts[-2:])})
                    return subprocess.CompletedProcess(cmd, 0, out, "")
                except OSError as exc:
                    return subprocess.CompletedProcess(cmd, 1, "", str(exc))
            def _wrap_sb(s):
                return re.sub(r"(?<!/bin/sh )(\S*sing-box'?)(?=\s+check\b)", r"/bin/sh \1", s)
            def _rewrite_b64(m):
                inner = _wrap_sb(base64.b64decode(m.group(1)).decode("utf-8"))
                return "echo " + base64.b64encode(inner.encode("utf-8")).decode("ascii") + " | base64 -d | bash"
            script = re.sub(r"echo ([A-Za-z0-9+/=]+) \| base64 -d \| bash", _rewrite_b64, _wrap_sb(script))
            return subprocess.run(["bash", "-c", script], env=env, capture_output=True, text=True, timeout=15)
        return subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=15)

    return root, str(cfg_path), str(sb_bin), env, runner, ssh_calls


def test_relay_bind_switch_unbind_and_rollback():
    init_cfg = templates.exit_config(
        port=443,
        uuid="11111111-1111-4111-8111-111111111111",
        sni="www.apple.com",
        private_key="ORIG_PRIV_KEY_NEVER_LOSE",
        sid="abcd1234",
    )
    with tempfile.TemporaryDirectory() as tmp:
        root, cfg_path, sb_bin, env, runner, ssh_calls = _make_sandbox(tmp, init_cfg)

        relay_node = {
            "name": "华北入口",
            "host": "198.51.100.10",
            "port": 443,
            "ssh_user": "ubuntu",
            "ssh_port": 2222,
            "role": "standalone",
            "quota_control_managed": True,
        }
        exit_us = {
            "name": "美西出口",
            "host": "203.0.113.10",
            "port": 443,
            "uuid": "22222222-2222-4222-8222-222222222222",
            "pbk": "US_PUB_KEY",
            "sid": "11223344",
            "sni": "www.apple.com",
            "role": "exit",
            "exit_ip": "203.0.113.10",
            "exit_country": "US",
        }
        exit_sg = {
            "name": "亚太出口",
            "host": "203.0.113.20",
            "port": 8443,
            "uuid": "33333333-3333-4333-8333-333333333333",
            "pbk": "SG_PUB_KEY",
            "sid": "55667788",
            "sni": "www.microsoft.com",
            "role": "exit",
            "exit_ip": "203.0.113.20",
            "exit_country": "SG",
        }

        # 1. 成功绑定中转（含双落地 urltest + 自定义 SSH 端口 + 非 root sudo）
        res = RC.bind_relay(
            relay_node,
            exit_us,
            fallback_exit_node=exit_sg,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok", "exit_ip": "203.0.113.10", "exit_country": "US", "detail": "中转正常"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("绑定中转成功返回 ok", res["ok"] is True, res)
        check("SSH 命令携带自定义端口 -p 2222", ssh_calls[0][1:3] == ["-p", "2222"], ssh_calls[0])
        check("非 root 用户自动使用 sudo -n bash", "sudo -n bash" in ssh_calls[0][-1], ssh_calls[0][-1])

        written = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("原样保留入站 private_key", written["inbounds"][0]["tls"]["reality"]["private_key"] == "ORIG_PRIV_KEY_NEVER_LOSE")
        check("生成双落地 urltest 出站", any(o.get("type") == "urltest" for o in written["outbounds"]), written)
        check("首选落地指向美西出口", written["outbounds"][0]["server"] == "203.0.113.10")

        # 2. 切换首选落地但模拟真实代理出网失败 → 必须自动回滚回 203.0.113.10！
        res_fail = RC.switch_relay(
            relay_node,
            exit_sg,
            fallback_exit_node=exit_us,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "landing", "detail": "入口和落地都通，但代理连不出去"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("探测失败拒绝假绿灯", res_fail["ok"] is False and res_fail.get("rolled_back") is True, res_fail)
        rolled = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("探测失败后远端配置已真实回滚至美西落地", rolled["outbounds"][0]["server"] == "203.0.113.10", rolled)

        # 3. 切换首选落地且真实出网成功
        res_sw = RC.switch_relay(
            relay_node,
            exit_sg,
            fallback_exit_node=exit_us,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok", "exit_ip": "203.0.113.20", "exit_country": "SG", "detail": "切流成功"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("真实切流成功", res_sw["ok"] is True and res_sw["exit_country"] == "SG", res_sw)
        sw_cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("远端首选落地已切为亚太出口", sw_cfg["outbounds"][0]["server"] == "203.0.113.20")

        # 4. 解除中转绑定 → 远端恢复单 direct 出站，私钥仍保留
        res_ub = RC.unbind_relay(
            relay_node,
            runner=runner,
            master_secret=SECRET,
            tcp_check=lambda h, p: True,
            tls_check=lambda h, p, s: True,
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("解绑中转成功", res_ub["ok"] is True, res_ub)
        ub_cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("解绑后移除中转出站只剩 direct", ub_cfg["outbounds"] == [{"type": "direct", "tag": "direct"}], ub_cfg)
        check("解绑后原 private_key 依然完好", ub_cfg["inbounds"][0]["tls"]["reality"]["private_key"] == "ORIG_PRIV_KEY_NEVER_LOSE")


def test_hy2_toggle_cert_verify_and_rollback():
    init_cfg = templates.exit_config(
        port=443,
        uuid="aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
        sni="www.apple.com",
        private_key="EXIT_PRIV_KEY",
        sid="deadbeef",
    )
    with tempfile.TemporaryDirectory() as tmp:
        root, cfg_path, sb_bin, env, runner, _ = _make_sandbox(tmp, init_cfg)
        vless_node = {
            "name": "美西节点",
            "host": "203.0.113.50",
            "port": 443,
            "uuid": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
            "pbk": "EXIT_PUB",
            "sid": "deadbeef",
            "sni": "www.apple.com",
            "role": "exit",
            "quota_control_managed": True,
        }
        fw_calls = []

        # 1. 开启 HY2 但模拟 UDP 端口未通（探测返回 proxy）→ 自动回滚，配置中不残留 HY2
        res_udp_blocked = RC.toggle_hy2(
            vless_node,
            enabled=True,
            open_firewall_fn=lambda ip, port, proto="UDP": (fw_calls.append((ip, port, proto)) or ("skip", "需手动放行")),
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "proxy", "detail": "UDP 端口未放行"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("HY2 UDP 不通时拒绝假开启并回滚", res_udp_blocked["ok"] is False and res_udp_blocked.get("rolled_back") is True)
        check("尝试调用了云防火墙放行 UDP", fw_calls == [("203.0.113.50", 443, "UDP")], fw_calls)
        after_rb = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("回滚后远端配置未残留 HY2 入站", len(after_rb["inbounds"]) == 1)

        # 2. 开启 HY2 且真实探测通过 → 生成自签证书 + 写入 HY2 inbound + 继承 quota_control_managed
        res_on = RC.toggle_hy2(
            vless_node,
            enabled=True,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok", "exit_ip": "203.0.113.50", "exit_country": "US", "detail": "HY2 通畅"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("HY2 开启并验真成功", res_on["ok"] is True, res_on)
        hy2_rec = res_on["hy2_node"]
        check("新增 HY2 记录自动继承 quota_control_managed=True", hy2_rec.get("quota_control_managed") is True, hy2_rec)
        check("远端已生成 HY2 自签证书与私钥", (Path(cfg_path).parent / "hy2.crt").exists() and (Path(cfg_path).parent / "hy2.key").exists())
        on_cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("远端配置包含 vless + hysteria2 双入站", [i["type"] for i in on_cfg["inbounds"]] == ["vless", "hysteria2"])

        # 3. 挂载静态住宅 ISP 代理时保留已有 HY2 入站与原私钥
        isp_cfg = {"type": "socks", "server": "198.51.100.88", "server_port": 10808, "username": "u", "password": "p"}
        res_isp = RC.sync_isp(
            vless_node,
            isp_cfg,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok", "exit_ip": "198.51.100.88", "exit_country": "US", "detail": "住宅出口正常"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("远端挂载静态住宅 ISP 成功", res_isp["ok"] is True, res_isp)
        isp_written = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("挂载 ISP 后 HY2 入站仍保留", len(isp_written["inbounds"]) == 2)
        check("挂载 ISP 后路由指向 isp-out 且拒绝非支持 UDP", isp_written["route"]["final"] == "isp-out" and {"outbound": "isp-out"} in isp_written["route"]["rules"] and {"network": "udp", "action": "reject"} in isp_written["route"]["rules"])

        # 4. 关闭 HY2 → 远端移除 hysteria2 inbound，保留 VLESS 与 ISP
        res_off = RC.toggle_hy2(
            vless_node,
            existing_hy2_node=hy2_rec,
            enabled=False,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok", "exit_ip": "198.51.100.88", "exit_country": "US"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("关闭 HY2 成功", res_off["ok"] is True, res_off)
        off_cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        check("关闭 HY2 后远端配置真实移除 hysteria2 入站", [i["type"] for i in off_cfg["inbounds"]] == ["vless"])
        check("关闭 HY2 后原 ISP 出站仍保留", off_cfg["outbounds"][0]["tag"] == "isp-out")


def test_windows_node_frozen_fail_closed():
    for win_node in (
        {"name": "新加坡", "host": "43.163.4.104", "os": "windows", "role": "exit", "source": "builtin"},
        {"name": "新加坡2", "host": "43.163.4.105", "ssh_user": "Administrator", "role": "exit", "source": "builtin"},
    ):
        check("冻结 Windows 默认禁止控制", RC.check_controllable(win_node, allow_windows=False)[0] is False)
        check("即使传 allow_windows=True 仍强制冻结", RC.check_controllable(win_node, allow_windows=True)[0] is False)

        def forbidden_runner(*args, **kwargs):
            raise AssertionError("冻结 Windows 分支严禁触发远端 SSH/PowerShell 执行")

        res = RC.toggle_hy2(win_node, enabled=True, runner=forbidden_runner, master_secret=SECRET)
        check("冻结 Windows 拒绝开启 HY2 且零远端调用", res["ok"] is False and "冻结" in res.get("error", ""))
        check("冻结 Windows 拒绝读取远端配置", RC.read_live_config(win_node, runner=forbidden_runner, allow_windows=True)[0] is False)
        check("冻结 Windows 拒绝应用远端配置", RC.apply_config(win_node, {}, runner=forbidden_runner, allow_windows=True)[0] is False)
        check("冻结 Windows 拒绝回滚远端配置", RC.rollback_config(win_node, runner=forbidden_runner) is False)


def test_warp_toggle_and_rollback():
    init_cfg = templates.exit_config(
        port=443,
        uuid="11111111-1111-4111-8111-111111111111",
        sni="www.apple.com",
        private_key="PRIVKEY_INIT_TEST",
        sid="abcd1234",
        hy2=None,
        isp=None,
    )
    with tempfile.TemporaryDirectory() as tmp:
        root, cfg_path, sb_bin, env, runner, ssh_calls = _make_sandbox(tmp, init_cfg)

        node = {
            "name": "美西出口",
            "host": "203.0.113.10",
            "port": 443,
            "uuid": "11111111-1111-4111-8111-111111111111",
            "sni": "www.apple.com",
            "sid": "abcd1234",
            "role": "exit",
            "ssh_user": "root",
        }

        mock_warp = {
            "ok": True,
            "private_key": "MOCK_WARP_PRIV",
            "local_address": ["172.16.0.2/32"],
            "server": "engage.cloudflareclient.com",
            "server_port": 2408,
            "peer_public_key": "MOCK_WARP_PEER_PUB",
            "mtu": 1280,
        }

        # 1. 成功开启 WARP
        res = RC.toggle_warp(
            node,
            enabled=True,
            warp_creds=mock_warp,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("成功开启 WARP", res["ok"] is True, res)
        with open(cfg_path, "r", encoding="utf-8") as f:
            c = json.load(f)
        check("写入 endpoints wireguard", any(e.get("tag") == "warp-out" for e in c.get("endpoints", [])))
        check("写入 AI 路由规则", any("openai" in r.get("domain_keyword", []) for r in c.get("route", {}).get("rules", [])))

        # 2. 失败自动回滚
        res_fail = RC.toggle_warp(
            node,
            enabled=False,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "proxy", "detail": "验真失败"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("验真失败自动报错", res_fail["ok"] is False)
        check("验真失败标记回滚", res_fail.get("rolled_back") is True)

        # 3. 成功关闭 WARP
        res_off = RC.toggle_warp(
            node,
            enabled=False,
            runner=runner,
            master_secret=SECRET,
            verifier=lambda n: {"health": "ok"},
            cfg_path=cfg_path,
            bin_path=sb_bin,
        )
        check("成功关闭 WARP", res_off["ok"] is True)
        with open(cfg_path, "r", encoding="utf-8") as f:
            c_off = json.load(f)
        check("移除 endpoints", "endpoints" not in c_off or len(c_off["endpoints"]) == 0)


def test_extract_live_params_warp_socks_not_isp_and_roundtrip():
    base = dict(port=443, uuid="11111111-1111-4111-8111-111111111111",
                sni="www.apple.com", private_key="ORIG_PRIV_KEY", sid="abcd1234")
    hy2_cfg = dict(port=443, password="pw", obfs_password="obfs", sni="www.bing.com")
    warp_wg = dict(type="wireguard", private_key="WARP_PRIV", local_address=["172.16.0.2/32"],
                   server="engage.cloudflareclient.com", server_port=2408,
                   peer_public_key="bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=", mtu=1280)
    warp_socks = dict(type="socks", server="127.0.0.1", server_port=40000)

    warp_socks_cfg = templates.exit_config(warp=warp_socks, **base)
    extracted_ws = RC.extract_live_params(warp_socks_cfg)
    check("WARP SOCKS 回退模式不会被误判为 ISP 代理", extracted_ws["isp"] is None, extracted_ws)
    check("WARP SOCKS 回退模式正确提取 warp 参数", extracted_ws["warp"] == warp_socks, extracted_ws)

    cases = [
        ("plain_exit", templates.exit_config(**base)),
        ("hy2_exit", templates.exit_config(hy2=hy2_cfg, **base)),
        ("warp_wg", templates.exit_config(warp=warp_wg, **base)),
        ("warp_socks", warp_socks_cfg),
        ("isp_tcp", templates.exit_config(isp=dict(type="socks", server="198.51.100.1", server_port=1080, username="u", password="p"), **base)),
        ("isp_udp", templates.exit_config(isp=dict(type="socks", server="198.51.100.1", server_port=1080, udp=True), **base)),
        ("isp_http", templates.exit_config(isp=dict(type="http", server="198.51.100.1", server_port=8080, udp=True), **base)),
    ]
    for label, live_cfg in cases:
        params = RC.extract_live_params(live_cfg)
        rebuilt = templates.exit_config(
            port=params["port"],
            uuid=params["uuid"],
            sni=params["sni"],
            private_key=params["private_key"],
            sid=params["sid"],
            hy2=params["hy2"],
            isp=params["isp"],
            warp=params["warp"],
        )
        check(f"{label} extract_live_params 往返模板零差异", rebuilt == live_cfg, (label, params))


def test_boundary_rejections():
    check("拒绝外部节点", RC.check_controllable({"source": "external"})[0] is False)
    check("无条件拒绝免密反向自举节点（无凭据）", RC.check_controllable({"source": "reverse_join", "host": "203.0.113.9"})[0] is False)
    check("无条件拒绝免密反向自举节点（即使附带凭据字段）", RC.check_controllable({"source": "reverse_join", "host": "203.0.113.9", "ssh_password": "pwd"})[0] is False)
    check("拒绝 Windows 节点", RC.check_controllable({"os": "windows", "host": "203.0.113.9"})[0] is False)
    check("拒绝待清理节点", RC.check_controllable({"cleanup_pending": True, "host": "203.0.113.9"})[0] is False)


if __name__ == "__main__":
    RC._DEFAULT_SLEEP = lambda _s: None
    test_relay_bind_switch_unbind_and_rollback()
    test_hy2_toggle_cert_verify_and_rollback()
    test_windows_node_frozen_fail_closed()
    test_warp_toggle_and_rollback()
    test_extract_live_params_warp_socks_not_isp_and_roundtrip()
    test_boundary_rejections()
    print(f"通过 {ok} 项")
