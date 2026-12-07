"""Read-only, one-shot Tencent Cloud discovery. Credentials stay in memory."""
import ipaddress, re, time
from concurrent.futures import ThreadPoolExecutor

if __package__: from .providers import tc3
else: from providers import tc3

PRODUCTS = {"lighthouse": ("轻量应用服务器", "PublicAddresses"), "cvm": ("云服务器 CVM", "PublicIpAddresses")}

class Problem(Exception):
    def __init__(self, code, message, status=400):
        super().__init__(message); self.code, self.message, self.status = code, message, status

def _response(action, payload, secret_id, secret_key, region, **options):
    try:
        resp = tc3.call(action, payload, secret_id, secret_key, region, **options)["Response"]
        if not isinstance(resp, dict): raise ValueError("invalid response")
        if "Error" in resp:
            if str(resp["Error"].get("Code", "")).startswith(("AuthFailure", "UnauthorizedOperation")):
                raise Problem("TENCENT_AUTH_FAILED", "腾讯云密钥无效或权限不足，请检查只读权限。", 403)
            raise Problem("TENCENT_API_FAILED", "腾讯云查询未完成，请稍后重试。", 502)
        return resp
    except Problem: raise
    except Exception: raise Problem("TENCENT_UNAVAILABLE", "无法连接腾讯云，请检查网络后重试。", 502) from None

def _credentials(secret_id, secret_key):
    if not isinstance(secret_id, str) or not isinstance(secret_key, str): raise Problem("TENCENT_CREDENTIALS_REQUIRED", "请输入腾讯云 SecretId 和 SecretKey。")
    sid, skey = secret_id.strip(), secret_key.strip()
    if not sid or not skey or len(sid) > 256 or len(skey) > 256: raise Problem("TENCENT_CREDENTIALS_REQUIRED", "请输入有效的腾讯云 SecretId 和 SecretKey。")
    return sid, skey

def _first_public_ipv4(ips):
    if not isinstance(ips, list): raise ValueError("invalid addresses")
    for cand in ips:
        try:
            p = ipaddress.ip_address(cand)
            if p.version == 4 and p.is_global: return str(p)
        except ValueError: continue
    return ""

def discover(secret_id, secret_key, *, product="lighthouse", deadline=None):
    sid, skey = _credentials(secret_id, secret_key)
    _, addr_field = PRODUCTS[product]
    query = lambda a, pl, r, svc: _response(a, pl, sid, skey, r, **({} if svc == "lighthouse" and deadline is None else {"service": svc, "direct": deadline is not None}))
    if product == "cvm":
        try: resp = query("DescribeRegions", {"Product": "cvm"}, None, "region")
        except Problem:
            if deadline is not None and time.monotonic() >= deadline: raise
            resp = query("DescribeRegions", {}, None, "cvm")
    else: resp = query("DescribeRegions", {}, "ap-singapore", product)
    entries = resp.get("RegionSet")
    if not isinstance(entries, list) or len(entries) > 64: raise Problem("TENCENT_RESPONSE_INVALID", "腾讯云地域列表无法识别，请稍后重试。", 502)
    regions = []
    for e in entries:
        if not isinstance(e, dict) or not isinstance(e.get("Region"), str) or not re.fullmatch(r"[a-z0-9-]{1,48}", e["Region"]):
            raise Problem("TENCENT_RESPONSE_INVALID", "腾讯云地域列表无法识别，请稍后重试。", 502)
        regions.append((e["Region"], str(e.get("RegionName") or e["Region"])[:80]))
    def region_instances(item):
        region, label = item; found = []
        try:
            for page in range(20):
                if deadline is not None and time.monotonic() >= deadline: return found, label
                body = query("DescribeInstances", {"Limit": 50, "Offset": page * 50}, region, product)
                insts = body.get("InstanceSet")
                if not isinstance(insts, list): raise ValueError("missing instances")
                for inst in insts:
                    if not isinstance(inst, dict): raise ValueError("invalid instance")
                    addr, cpu, mem = _first_public_ipv4(inst.get(addr_field) or []), inst.get("CPU"), inst.get("Memory")
                    bw = (inst.get("InternetAccessible") or {}).get("InternetMaxBandwidthOut", 0)
                    bundle = (f"{cpu}核{mem}G" + (f"-{bw}Mbps" if bw else "")) if (cpu and mem) else str(inst.get("BundleId") or "")
                    st = str(inst.get("InstanceState") or "未知")[:64]
                    found.append({"id": str(inst.get("InstanceId") or "")[:128], "name": str(inst.get("InstanceName") or "未命名")[:128],
                                  "state": st, "status": st, "os": str(inst.get("OsName") or "系统未知")[:128], "ip": addr, "public_ip": addr,
                                  "region": label, "region_name": label, "region_id": region, "bundle": bundle, "firewall_ready": True})
                total = body.get("TotalCount")
                if not insts or (type(total) is int and page * 50 + len(insts) >= total) or len(insts) < 50: return found, None
            return found, label
        except (Problem, TypeError, ValueError): return (found if deadline is not None else []), label
    with ThreadPoolExecutor(max_workers=6) as pool: results = list(pool.map(region_instances, regions))
    return {"ok": True, "regions_scanned": len(regions), "instances": [s for g, _ in results for s in g], "incomplete_regions": [r for _, r in results if r]}

def discover_for_local_setup(secret_id, secret_key, *, product=None):
    if product is not None and (not isinstance(product, str) or product not in PRODUCTS): raise Problem("TENCENT_PRODUCT_UNSUPPORTED", "请选择支持的腾讯云服务器类型。")
    sid, skey = _credentials(secret_id, secret_key)
    products, deadline, instances, incomplete, errors = (tuple(PRODUCTS) if product is None else (product,)), time.monotonic() + 60, [], [], []
    with ThreadPoolExecutor(max_workers=len(products)) as pool:
        jobs = {k: pool.submit(discover, sid, skey, product=k, deadline=deadline) for k in products}
        for k, job in jobs.items():
            label = PRODUCTS[k][0]
            try: res = job.result()
            except Problem as err: errors.append(err); incomplete.append(label); continue
            incomplete.extend(f"{label} · {r}" for r in res["incomplete_regions"])
            instances.extend({key: it[key] for key in ("id", "name", "ip", "region", "os", "state")} | {"product": label} for it in res["instances"] if it["ip"])
    if len(errors) == len(products):
        if all(e.code == "TENCENT_AUTH_FAILED" for e in errors): raise errors[0]
        raise Problem("TENCENT_UNAVAILABLE", "无法读取腾讯云实例，请检查网络和只读权限后重试。", 502)
    return {"instances": instances, "incomplete_regions": incomplete}
