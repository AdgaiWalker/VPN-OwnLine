"""Capability plugin: end-to-end topology, drift, and client subscription verification."""
from . import CapabilitySpec, fetch_nodes_or_defer, panel_args, schema


def _mask_token(token: str) -> str:
    t = str(token or "").strip()
    return (t[:4] + "****" + t[-4:]) if len(t) >= 12 else ("****" if t else "")


def _verify_nodes(client, nodes, requested_names):
    results = []
    for n in nodes:
        if (not isinstance(n, dict) or n.get("type") == "hysteria2" or n.get("source") == "external"
                or (requested_names is not None and n.get("name") not in requested_names)
                or (isinstance(n.get("capability"), dict) and n["capability"].get("can_verify") is False)):
            continue
        vc, vr = client.post_json("/api/verify", {"name": n.get("name")})
        if vc == 200 and isinstance(vr, dict) and isinstance(vr.get("result"), dict):
            res = vr["result"]
            results.append({"name": n.get("name"), "http_status": vc, "health": res.get("health") or "unknown",
                            "exit_ip": res.get("exit_ip") or "", "detail": res.get("detail") or ""})
        else:
            results.append({"name": n.get("name"), "http_status": vc, "health": "error",
                            "detail": (vr.get("error") if isinstance(vr, dict) else "") or "verify failed"})
    return results


def _handle(ctx, params):
    panel_handle, dashboard_url, insecure_tls = panel_args(params)
    quick, check_sub = bool(params.get("quick", False) or ctx.dry_run), bool(params.get("check_subscription", True))
    include_sub_url = bool(params.get("include_sub_url", False))
    requested_names = params.get("node_names") if isinstance(params.get("node_names"), list) else None

    client, info = ctx.borrow_panel(panel_handle, dashboard_url=dashboard_url, insecure_tls=insecure_tls)
    nodes, deferred = fetch_nodes_or_defer(client, ctx, params, {"check_subscription": check_sub})
    if deferred is not None:
        return deferred

    st_set, settings = client.get_json("/api/settings")
    sub_token = str((settings if st_set == 200 and isinstance(settings, dict) else {}).get("sub_token") or "").strip()
    if sub_token and not include_sub_url:
        ctx.register_secret(sub_token)

    st_rec, rec = client.get_json("/api/reconcile/status")
    drifted_count = rec.get("drifted_count", 0) if st_rec == 200 and isinstance(rec, dict) else None
    st_rel, rel = client.get_json("/api/relay/status")
    relay_summary = (
        {"configured": bool(rel.get("configured")), "node": rel.get("node"),
         "active_target": rel.get("active_target"), "auto_failover": bool(rel.get("auto_failover"))}
        if st_rel == 200 and isinstance(rel, dict) else {}
    )
    verify_results = [] if quick else _verify_nodes(client, nodes, requested_names)
    sub_report = {"checked": False, "ok": True}
    if check_sub and sub_token:
        uri_st, _, uri_txt = client.get_text(f"/s/{sub_token}", use_auth=False)
        clash_st, _, clash_txt = client.get_text(f"/s/{sub_token}/clash", use_auth=False)
        uri_lines = [line.strip() for line in uri_txt.splitlines() if line.strip()]
        clash_ok = clash_st == 200 and all(k in clash_txt for k in ("proxies:", "proxy-groups:", "rules:"))
        sub_report = {
            "checked": True, "uri_status": uri_st, "uri_count": len(uri_lines), "clash_status": clash_st, "clash_ok": clash_ok,
            "ok": uri_st == 200 and any(line.startswith(("vless://", "hysteria2://")) for line in uri_lines) and clash_ok,
            "sub_url_masked": f"{info['dashboard_url']}/s/{_mask_token(sub_token)}",
            **({"sub_url": f"{info['dashboard_url']}/s/{sub_token}"} if include_sub_url else {}),
        }
    return {
        "ok": (all(r.get("health") == "ok" for r in verify_results) if verify_results else True)
              and (drifted_count == 0 if drifted_count is not None else True) and sub_report.get("ok", True),
        "dry_run": ctx.dry_run, "node_count": len(nodes),
        "healthy_nodes": sum(1 for n in nodes if isinstance(n, dict) and n.get("health") == "ok"),
        "drifted_count": drifted_count, "relay": relay_summary, "verify_results": verify_results, "subscription": sub_report,
    }


CAPABILITY = CapabilitySpec(
    name="topology-verify", title="全链路拓扑漂移、节点出网与订阅验真",
    description="核对声明式配置零漂移、中转拓扑状态，触发节点实际出网探测并验收 /s/<token> 与 Clash 订阅渲染。",
    required_slots=("panel_auth",), handler=_handle, supports_dry_run=True,
    params_schema=schema(
        panel_handle=("vault_handle:panel_auth", True), node_names=("array:string", False),
        quick=("boolean", False, False), check_subscription=("boolean", False, True),
        include_sub_url=("boolean", False, False), insecure_tls=("boolean", False, False),
    ),
)
