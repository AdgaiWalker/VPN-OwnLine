#!/usr/bin/env python3
"""配置漂移与声明式状态收敛检查工具。

用法：
  python3 scripts/drift.py <ssh-host-1> [ssh-host-2 ...]
  python3 scripts/drift.py --nodes /opt/web-data/nodes.json [--name <node>] [--reconcile] [--json]
"""
import argparse, json, os, subprocess, sys

_ROOT = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
for _cand in (os.path.join(_ROOT, "server"), _ROOT):
    if os.path.isdir(os.path.join(_cand, "nodekit")) and _cand not in sys.path:
        sys.path.insert(0, _cand)
from nodekit import reconcile, remote_config, templates  # noqa: E402
from nodekit.node_manager import FileNodeStore, NodeManager  # noqa: E402


def live_config(host):
    out = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", host, "sudo -n cat /opt/sing-box/config.json"], capture_output=True, text=True, timeout=30)
    if out.returncode != 0:
        raise SystemExit("读不到 %s 的配置：%s" % (host, (out.stderr or "")[:120]))
    return json.loads(out.stdout)


def diff(a, b, path="", acc=None):
    res = reconcile.diff_configs(a, b, path=path, redact=True)
    if acc is not None:
        acc.extend(res)
        return acc
    return res


def _landing_dict(ob):
    tls = ob.get("tls") or {}
    rl = tls.get("reality") or {}
    return dict(host=ob["server"], port=ob["server_port"], uuid=ob["uuid"],
                sni=tls.get("server_name") or ob["server"], pbk=rl.get("public_key", ""), sid=rl.get("short_id", ""))


def render_from_live(cfg):
    p = remote_config.extract_live_params(cfg)
    obs = cfg.get("outbounds", [])
    landing = next((o for o in obs if o.get("tag") == "landing"), None)
    if landing:
        fb = next((o for o in obs if o.get("tag") == "landing-fallback"), None)
        return templates.relay_config(port=p["port"], uuid=p["uuid"], sni=p["sni"], private_key=p["private_key"], sid=p["sid"],
                                      landing=_landing_dict(landing), fallback_landing=_landing_dict(fb) if fb else None)
    return templates.exit_config(port=p["port"], uuid=p["uuid"], sni=p["sni"], private_key=p["private_key"], sid=p["sid"],
                                 hy2=p.get("hy2"), isp=p.get("isp"), warp=p.get("warp"))


def _run_nodes_mode(args):
    store = FileNodeStore(args.nodes); nodes = store.load()
    if args.reconcile:
        nm = NodeManager(store=store, remote_cfg_mod=remote_config)
        results = [nm.reconcile_node(it["name"], apply=True) if it.get("status") == "drifted" else it for it in reconcile.inspect_cluster_drift(nodes, target_name=args.name)["results"]]
        summary = {"ok": all(r.get("ok") for r in results) and not any(r.get("status") == "drifted" for r in results), "results": results}
    else: summary = reconcile.inspect_cluster_drift(nodes, target_name=args.name)
    if args.json: print(json.dumps(summary, ensure_ascii=False, indent=2))
    else:
        for r in summary["results"]:
            st, name, host = r.get("status"), r.get("name") or r.get("host"), r.get("host")
            if st in ("in_sync", "converged"): print(f"✓ {name} ({host}): {st}")
            elif st == "unmanaged": print(f"- {name} ({host}): unmanaged [{(r.get('capability') or {}).get('mode', '')}]")
            elif st == "drifted":
                print(f"✗ {name} ({host}): drifted ({r.get('diff_count', 0)} 处)")
                for d in (r.get("diffs") or [])[:12]: print("    " + d)
            else: print(f"✗ {name} ({host}): {st} ({r.get('error') or ''})")
    return 1 if any(r.get("status") in ("drifted", "error", "rolled_back") or not r.get("ok") for r in summary["results"]) else 0


def main():
    p = argparse.ArgumentParser(description="检查或收敛 sing-box 配置漂移")
    p.add_argument("hosts", nargs="*"); p.add_argument("--nodes"); p.add_argument("--name")
    p.add_argument("--reconcile", action="store_true"); p.add_argument("--json", action="store_true")
    args = p.parse_args()
    if args.nodes: return _run_nodes_mode(args)
    hosts = args.hosts or [h for h in os.environ.get("LADDER_DRIFT_HOSTS", "").split() if h]
    if not hosts: p.print_usage(sys.stderr); return 2
    bad = 0
    for host in hosts:
        cfg = live_config(host); d = diff(cfg, render_from_live(cfg))
        if d:
            bad += 1; print(f"✗ {host} 漂移 {len(d)} 处")
            for x in d[:12]: print("    " + x)
        else: print(f"✓ {host} 与模板一致")
    print("\n结论：" + ("全部一致，模板覆盖了现状" if not bad else f"{bad} 台存在漂移"))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
