#!/usr/bin/env python3
"""每 6 小时：查每个节点 IP 的归属与机房/代理标记，写 iphealth.json。"""
import json, os, time, urllib.request
from nodekit.store import AtomicJsonStore

DATA = os.environ.get("LADDER_DATA", "/opt/web-data")
NODES, OUT = DATA + "/nodes.json", DATA + "/iphealth.json"
FIELDS = "status,country,regionName,city,isp,org,as,asname,hosting,proxy,mobile"


def query(ip):
    try:
        with urllib.request.urlopen("http://ip-api.com/json/%s?fields=%s" % (ip, FIELDS), timeout=12) as r:
            return json.loads(r.read().decode())
    except Exception as e:
        return {"status": "fail", "error": str(e)[:80]}


def main():
    try:
        with open(NODES, encoding="utf-8") as f:
            nodes = json.load(f)
    except Exception:
        nodes = []
    out = {}
    for n in nodes:
        vps_host = str(n.get("host") or "").strip()
        ip = str(n.get("exit_ip") or vps_host).strip()
        if not ip or ip in out:
            continue
        d = query(ip)
        entry = {
            "country": d.get("country", ""), "city": d.get("city", ""), "asn": (d.get("as") or "").split(" ")[0],
            "org": d.get("org") or d.get("isp") or "", "hosting": bool(d.get("hosting")),
            "proxy": bool(d.get("proxy")), "mobile": bool(d.get("mobile")), "status": d.get("status", "fail"),
        }
        if vps_host and ip != vps_host:
            entry["vps_host"] = vps_host
        out[ip] = entry
        time.sleep(1.4)
    out["_ts"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    AtomicJsonStore.dump(OUT, out)
    print(json.dumps({k: (v.get("asn"), v.get("hosting"), v.get("proxy")) for k, v in out.items() if k != "_ts"}, ensure_ascii=False))


if __name__ == "__main__":
    main()
