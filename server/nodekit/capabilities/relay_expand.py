"""Capability plugin: expand relay/exit nodes via reverse-join, SSH-managed addnode, or pair."""
import time
from . import CapabilityError, CapabilitySpec, fetch_nodes_or_defer, panel_args, require_panel_ok, schema


def _pair_relay(client, relay_name: str, landing_host: str, fallback_host: str = ""):
    if relay_name and landing_host:
        body = {"name": relay_name, "target": landing_host, **({"fallback": fallback_host} if fallback_host else {})}
        return client.post_json("/api/relay/bind", body)
    return client.post_json("/api/relay/auto-pair", {})


def _ssh_managed(ctx, client, params, name: str, role: str, port: int, landing_host: str, auto_pair: bool):
    ssh_handle = str(params.get("ssh_handle") or "").strip()
    if not ssh_handle:
        raise CapabilityError("SSH_HANDLE_REQUIRED", "SSH 纳管扩容必须提供 ssh 凭据句柄（ssh_handle）。", 400)
    sec = ctx.borrow(ssh_handle, "ssh")
    check_req = {"host": sec["host"], "username": sec.get("username") or "root", "ssh_port": int(sec.get("ssh_port") or 22)}
    if sec.get("private_key"):
        check_req["private_key"] = sec["private_key"]
        if sec.get("passphrase"):
            check_req["passphrase"] = sec["passphrase"]
    else:
        check_req["password"] = sec.get("password") or ""
    if str(params.get("fingerprint") or "").strip():
        check_req["fingerprint"] = str(params["fingerprint"]).strip()

    chk_code, chk_res = client.post_json("/api/node/check", check_req)
    check_req.clear()
    if chk_code != 200 or not isinstance(chk_res, dict) or chk_res.get("ok") is not True:
        is_d = isinstance(chk_res, dict)
        raise CapabilityError(
            (chk_res.get("code") if is_d else None) or "NODE_CHECK_FAILED",
            ((chk_res.get("message") or chk_res.get("error")) if is_d else None) or "目标节点预检失败。",
            status=chk_code if chk_code >= 400 else 400,
            detail={"fingerprint": chk_res["fingerprint"]} if is_d and chk_res.get("fingerprint") else {},
        )
    ticket = chk_res.get("check_ticket")
    if not ticket:
        raise CapabilityError("CHECK_TICKET_MISSING", "预检通过但未返回有效 check_ticket。", 400)

    node_name = name or f"节点-{sec['host']}"
    add_req = {"check_ticket": ticket, "name": node_name, "role": role, "port": port, "self_bootstrap": False}
    if landing_host:
        add_req["landing"] = {"host": landing_host}
    add_res = require_panel_ok(*client.post_json("/api/addnode", add_req), "ADDNODE_FAILED", "提交节点纳管任务失败。", default_status=500)
    job_id = str(add_res.get("job") or "")
    deadline = time.monotonic() + max(5, int(params.get("job_timeout_seconds") or 120))
    step = min(1.0, max(0.05, float(params.get("poll_interval") or 0.5)))
    job_state = {"state": "queued"}
    while time.monotonic() < deadline and job_id:
        jc, jd = client.get_json(f"/api/node/job?id={job_id}")
        if jc == 200 and isinstance(jd, dict):
            job_state = jd
            if jd.get("state") in ("done", "error", "failed"):
                break
        time.sleep(step)
    if job_state.get("state") != "done":
        raise CapabilityError(job_state.get("error_code") or "ADDNODE_JOB_INCOMPLETE",
                              job_state.get("error") or f"节点纳管任务未完成 (state={job_state.get('state')})。", status=502)
    paired = None
    if role == "relay" and auto_pair:
        pb_code, pb_res = _pair_relay(client, node_name, landing_host)
        paired = pb_res if pb_code == 200 else {"ok": False, "error": pb_res.get("error") if isinstance(pb_res, dict) else "pair failed"}
    return {"ok": True, "method": "ssh_managed", "job_id": job_id, "state": job_state.get("state"),
            "node_name": node_name, "role": role, "port": port, "health": job_state.get("health") or "unknown", "paired": paired}


def _handle(ctx, params):
    panel_handle, dashboard_url, insecure_tls = panel_args(params)
    method = str(params.get("method") or "reverse_join").strip().lower()
    if method not in ("reverse_join", "ssh_managed", "pair_only"):
        raise CapabilityError("RELAY_METHOD_INVALID", f"不支持的扩容方式: {method}", 400)
    role = str(params.get("role") or "relay").strip()
    if role not in ("relay", "exit", "auto"):
        raise CapabilityError("NODE_ROLE_INVALID", f"不支持的节点角色: {role}", 400)
    name = str(params.get("name") or "").strip()
    port = int(params["port"]) if params.get("port") not in (None, "") else (8443 if role == "relay" else 443)
    landing_host = str(params.get("landing_host") or params.get("target") or "").strip()
    fallback_host = str(params.get("fallback_host") or params.get("fallback") or "").strip()
    relay_name = str(params.get("relay_name") or name or "").strip()

    client, _ = ctx.borrow_panel(panel_handle, dashboard_url=dashboard_url, insecure_tls=insecure_tls)
    base_info = {"method": method, "role": role, "name": name, "port": port, "landing_host": landing_host}
    nodes_payload, deferred = fetch_nodes_or_defer(client, ctx, params, base_info)
    if deferred is not None:
        return deferred
    if ctx.dry_run:
        st_relay, relay_status = client.get_json("/api/relay/status")
        return {"ok": True, "dry_run": True, **base_info, "existing_nodes": len(nodes_payload), "relay_status": relay_status if st_relay == 200 else {}}
    if method == "pair_only":
        return {"ok": True, "method": "pair_only", "relay_result": require_panel_ok(*_pair_relay(client, relay_name, landing_host, fallback_host), "RELAY_PAIR_FAILED", "中转配对失败。")}
    if method == "reverse_join":
        body = {"role": "exit" if role == "auto" else role, "port": port, **({"name": name} if name else {}), **({"landing_host": landing_host} if landing_host else {})}
        res = require_panel_ok(*client.post_json("/api/node/join-token", body), "JOIN_TOKEN_FAILED", "生成反向入网命令失败。")
        return {"ok": True, "method": "reverse_join", "name": res.get("name") or name, "role": res.get("role") or role,
                "port": res.get("port") or port, "landing": res.get("landing"), "expires_in": res.get("expires_in"), "join_command": res.get("command") or ""}
    return _ssh_managed(ctx, client, params, name, role, port, landing_host, bool(params.get("auto_pair", True)))


CAPABILITY = CapabilitySpec(
    name="relay-expand", title="国内中继/海外节点扩容与专线配对",
    description="支持反向免密自举（生成一次性入网命令）、SSH 盲签纳管以及国内中转-海外落地自动配对。",
    required_slots=("panel_auth",), handler=_handle, supports_dry_run=True,
    params_schema=schema(
        panel_handle=("vault_handle:panel_auth", True), method=("enum:reverse_join|ssh_managed|pair_only", False, "reverse_join"),
        name=("string", False), role=("enum:relay|exit|auto", False, "relay"), port=("integer", False),
        landing_host=("string", False), fallback_host=("string", False), ssh_handle=("vault_handle:ssh", False),
        fingerprint=("string", False), auto_pair=("boolean", False, True), insecure_tls=("boolean", False, False),
    ),
)
