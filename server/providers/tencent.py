"""腾讯云轻量应用服务器（Lighthouse）适配器。"""
import json, os, uuid as _uuid
from datetime import datetime, timedelta, timezone
from . import tc3
from .base import Provider as Base

WEB = os.environ.get("LADDER_DATA", "/opt/web-data")
CFG, SERVERS = os.path.join(WEB, "tc.json"), os.path.join(WEB, "servers.json")
REGION_CN = {
    "ap-beijing": "北京", "ap-shanghai": "上海", "ap-guangzhou": "广州", "ap-chengdu": "成都", "ap-nanjing": "南京",
    "ap-hongkong": "香港", "ap-singapore": "新加坡", "na-siliconvalley": "硅谷", "ap-tokyo": "东京", "ap-seoul": "首尔",
    "eu-frankfurt": "法兰克福", "ap-jakarta": "雅加达", "na-ashburn": "阿什本", "ap-bangkok": "曼谷", "sa-saopaulo": "圣保罗", "ap-johorbahru": "柔佛",
}

def _local_date(iso):
    try: return (datetime.strptime(iso[:19], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=timezone.utc) + timedelta(hours=8)).strftime("%Y-%m-%d")
    except Exception: return (iso or "")[:10]

class Provider(Base):
    name = "tencent"

    def available(self):
        try:
            with open(CFG, encoding="utf-8") as f: c = json.load(f)
            return bool(c.get("secret_id") and c.get("secret_key"))
        except Exception: return False

    def _creds(self):
        with open(CFG, encoding="utf-8") as f: c = json.load(f)
        return c["secret_id"], c["secret_key"]

    def _call(self, action, payload, region="ap-singapore"):
        return tc3.call(action, payload, *self._creds(), region)

    def _paged(self, action, params, region, key):
        items, offset = [], 0
        while True:
            body = (self._call(action, {**params, "Limit": 50, "Offset": offset}, region).get("Response") or {})
            got = body.get(key) or []; items += got; offset += len(got)
            total = body.get("TotalCount")
            if not got or len(got) < 50 or (total is not None and offset >= int(total)): return items

    def list_instances(self):
        servers = []
        try: regions = [x.get("Region") for x in self._call("DescribeRegions", {}, "ap-singapore").get("Response", {}).get("RegionSet", [])]
        except Exception: regions = list(REGION_CN)
        for reg in regions:
            label = REGION_CN.get(reg, reg)
            try: insts = self._paged("DescribeInstances", {}, reg, "InstanceSet")
            except Exception: continue
            servers.extend({"name": i.get("InstanceName") or "", "ip": (i.get("PublicAddresses") or [""])[0], "id": i.get("InstanceId") or "",
                            "expire": _local_date(i.get("ExpiredTime") or ""), "state": i.get("InstanceState") or "", "region": label, "regionId": reg, "provider": "tencent"} for i in insts)
        return servers

    def traffic(self):
        out, by_ip = {}, {s["ip"]: s for s in self._servers()}
        for reg in sorted({s["regionId"] for s in by_ip.values() if s.get("regionId")}):
            label, id2ip = REGION_CN.get(reg, reg), {s["id"]: s["ip"] for s in by_ip.values() if s.get("regionId") == reg}
            if not id2ip: continue
            try: pkgs = self._paged("DescribeInstancesTrafficPackages", {}, reg, "InstanceTrafficPackageSet")
            except Exception: continue
            for inst in pkgs:
                ip = id2ip.get(inst.get("InstanceId"))
                if not ip: continue
                for p in inst.get("TrafficPackageSet", []):
                    out[ip] = {"used": round(p.get("TrafficUsed", 0) / 1073741824, 2), "total": round(p.get("TrafficPackageTotal", 0) / 1073741824, 0),
                               "start": (p.get("StartTime") or "")[:10], "end": (p.get("EndTime") or "")[:10], "overflow": p.get("TrafficOverflow", 0), "region": label}
        for s in by_ip.values():
            if s["ip"] in out and s.get("expire"): out[s["ip"]]["expire"] = s["expire"]
        return out

    def _servers(self):
        try:
            with open(SERVERS, encoding="utf-8") as f: s = json.load(f).get("servers", [])
            if any(x.get("provider") == "tencent" or "lhins-" in (x.get("id") or "") for x in s): return s
        except Exception: pass
        return self.list_instances()

    def _find(self, ip):
        return next((s for s in self._servers() if s.get("ip") == ip), None)

    def open_port(self, ip, port, proto="TCP", dry_run=False):
        proto = (proto or "TCP").upper()
        if proto not in ("TCP", "UDP"): return ("fail", "不支持的协议：%s" % proto)
        inst = self._find(ip)
        if not inst: return ("skip", "")
        if dry_run: return ("dry", "会在腾讯云放行 %s %s（未执行）" % (proto, port))
        region, iid = inst.get("regionId") or "ap-singapore", inst.get("id")
        try:
            rules = (self._call("DescribeFirewallRules", {"InstanceId": iid, "Limit": 100, "Offset": 0}, region).get("Response") or {}).get("FirewallRuleSet", [])
            if any(str(x.get("Port")) == str(port) and (x.get("Protocol") or "").upper() == proto for x in rules): return ("already", "%s %s 已经是放行状态" % (proto, port))
            c = self._call("CreateFirewallRules", {"InstanceId": iid, "FirewallRules": [{"Protocol": proto, "Port": str(port), "CidrBlock": "0.0.0.0/0", "Action": "ACCEPT", "FirewallRuleDescription": "hysteria2" if proto == "UDP" else "sing-box"}]}, region)
            err = (c.get("Response") or {}).get("Error")
            return ("fail", (err.get("Message") or "")[:120]) if err else ("opened", "已在腾讯云控制台自动放行 %s %s" % (proto, port))
        except Exception as e: return ("fail", str(e)[:120])

    def reset_password(self, ip, dry_run=False):
        inst = self._find(ip)
        if not inst: return ("skip", "", {})
        if dry_run: return ("dry", "会把 %s 的 root 密码重置并重启（未执行）" % inst.get("name", ip), {})
        region, pw = inst.get("regionId") or "ap-singapore", "Tz" + _uuid.uuid4().hex[:10] + "!9a"
        try:
            err = (self._call("ResetInstancesPassword", {"InstanceIds": [inst["id"]], "Password": pw, "UserName": "root"}, region).get("Response") or {}).get("Error")
            if err:
                code = err.get("Code", "")
                if "NoPermission" in code or "Unauthorized" in code: return ("fail", "没有重置密码的权限：需要给子账号加「轻量应用服务器全读写」", {})
                return ("fail", "重置失败：" + (err.get("Message") or "")[:120], {})
            try: reboot = not (self._call("RebootInstances", {"InstanceIds": [inst["id"]]}, region).get("Response") or {}).get("Error")
            except Exception: reboot = False
            return ("opened", "已在腾讯云重置 root 密码", {"password": pw, "reboot": reboot})
        except Exception as e: return ("fail", str(e)[:120], {})
