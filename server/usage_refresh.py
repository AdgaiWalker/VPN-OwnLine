#!/usr/bin/env python3
"""每 10 分钟：问所有已接入的云要实例和流量，写 servers.json / usage.json（失败不覆盖旧文件）。"""
import json, os, sys, time

sys.path.insert(0, "/opt/web")
import providers
from nodekit.store import AtomicJsonStore

DATA = os.environ.get("LADDER_DATA", "/opt/web-data")


def write_json(path, data):
    AtomicJsonStore.dump(path, data)


def _read_json(path, default):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except Exception:
        return default


def main():
    inst, ts, errs, servers, out = providers.load_all(), time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), [], [], {}
    for p in inst:
        try:
            servers += p.list_instances()
        except Exception as e:
            errs.append("%s: %s" % (getattr(p, "name", "?"), str(e)[:80]))
    if servers:
        write_json(os.path.join(DATA, "servers.json"), {"servers": servers, "_ts": ts})
    else:
        errs.append("实例列表为空，保留上一次的 servers.json")
    for p in inst:
        try:
            out.update(p.traffic() or {})
        except Exception as e:
            errs.append("%s traffic: %s" % (getattr(p, "name", "?"), str(e)[:80]))
    nodes_file = os.path.join(DATA, "nodes.json")
    nodes_data = _read_json(nodes_file, None)
    try:
        if isinstance(nodes_data, list):
            from nodekit import host_traffic
            for n in nodes_data:
                host = n.get("host")
                if host and host not in out and n.get("source") != "external":
                    ht = host_traffic.collect_remote_traffic(n)
                    if ht:
                        out[host] = ht
    except Exception as e:
        errs.append("host_traffic fallback: %s" % str(e)[:80])
    if out:
        out["_ts"] = ts
        write_json(os.path.join(DATA, "usage.json"), out)
        try:
            from nodekit import traffic_stats
            hist_file = os.path.join(DATA, "traffic_history.json")
            history = _read_json(hist_file, {})
            if not isinstance(history, dict):
                history = {}
            for host, item in out.items():
                if not host.startswith("_") and isinstance(item, dict):
                    traffic_stats.record_history_snapshot(history, item, host)
            write_json(hist_file, history)
            write_json(os.path.join(DATA, "traffic_stats.json"),
                       traffic_stats.aggregate_all_traffic_stats(out, history, active_nodes=nodes_data))
        except Exception as e:
            errs.append("traffic_stats: %s" % str(e)[:80])
        try:
            from nodekit import quota_guard
            actions = quota_guard.enforce_quota(nodes_data if isinstance(nodes_data, list) else [], out)
            if actions:
                print("Quota actions:", json.dumps(actions, ensure_ascii=False))
        except Exception as e:
            errs.append("quota enforce: %s" % str(e)[:80])
    else:
        errs.append("用量为空，保留上一次的 usage.json")
    print(json.dumps({"servers": [(s.get("provider"), s.get("region"), s.get("name"), s.get("ip")) for s in servers], "errors": errs}, ensure_ascii=False))


if __name__ == "__main__":
    main()
