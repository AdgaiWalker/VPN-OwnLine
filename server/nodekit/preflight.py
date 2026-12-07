"""预检：纯函数判断目标机是否满足安装条件。"""
import re

OS_FAMILY = {
    "ubuntu": "debian", "debian": "debian", "linuxmint": "debian", "kali": "debian", "pop": "debian",
    "centos": "rhel", "rocky": "rhel", "almalinux": "rhel", "rhel": "rhel", "fedora": "rhel",
    "alinux": "rhel", "anolis": "rhel", "openeuler": "rhel", "opencloudos": "rhel",
    "tencentos": "rhel", "kylin": "rhel", "uniontech": "debian", "uos": "debian", "alpine": "alpine",
}
MIN_VERSION, UBUNTU_MIN = {"debian": (11, 0), "rhel": (8, 0)}, (20, 4)
DISTRO_MIN = {"ubuntu": UBUNTU_MIN, "alinux": (3, 0), "openeuler": (20, 0), "kylin": (10, 0)}
ARCH_MAP = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}
PROBE_CMD = (
    "cat /etc/os-release 2>/dev/null; echo '---ARCH---'; uname -m; echo '---SYSTEMD---'; command -v systemctl || echo none; "
    "echo '---DISK---'; df -mP / | tail -1; echo '---TOOLS---'; command -v curl || echo none; command -v tar || echo none; "
    "echo '---INSTALLED---'; test -x /opt/sing-box/sing-box && echo yes || echo no"
)


def parse_version(v):
    p = re.findall(r"\d+", v or "")
    return (int(p[0]) if p else 0, int(p[1]) if len(p) > 1 else 0)


def parse_os_release(text):
    data = {k.strip(): v.strip().strip("\"'") for line in (text or "").splitlines() if "=" in line for k, v in (line.split("=", 1),)}
    distro = (data.get("ID") or "").lower() or next((k for k in OS_FAMILY if k in (data.get("PRETTY_NAME") or "").lower()), "")
    family = OS_FAMILY.get(distro, "unknown")
    if family == "unknown":
        family = next((OS_FAMILY[x] for x in (data.get("ID_LIKE") or "").lower().split() if x in OS_FAMILY), "unknown")
    return distro, data.get("VERSION_ID") or "", family


def supported_os(distro, version, family):
    need = None if family in ("alpine", "unknown") else (DISTRO_MIN.get(distro) or MIN_VERSION.get(family))
    ok = bool(need and parse_version(version) >= need)
    return ok, ("ok" if ok else "unsupported_os")


def map_arch(uname_m):
    return ARCH_MAP.get((uname_m or "").strip())


def parse_probe_output(text):
    parts = re.split(r"---(?:ARCH|SYSTEMD|DISK|TOOLS|INSTALLED)---", text or "")
    out = {"os_raw": "", "arch": "", "systemd": "", "disk_mb": 0, "curl": "", "tar": "", "installed": ""}
    for i, k in enumerate(("os_raw", "arch", "systemd", "disk_mb", "tools")):
        if i < len(parts):
            out[k] = parts[i].strip()
    m = re.search(r"---INSTALLED---\s*(\S+)", text or "")
    if m:
        out["installed"] = m.group(1)
    tools, dp = (out.get("tools") or "").split(), (out.get("disk_mb") or "").split()
    out["curl"], out["tar"] = ("yes" if tools and tools[0] != "none" else "no"), ("yes" if len(tools) > 1 and tools[1] != "none" else "no")
    try:
        out["disk_mb"] = int(dp[3]) if len(dp) >= 4 else 0
    except Exception:
        out["disk_mb"] = 0
    return out


def decide(info, min_disk_mb=200):
    distro, version, family = parse_os_release(info.get("os_raw", ""))
    ok, reason = supported_os(distro, version, family)
    if not ok:
        return False, reason, [f"这台是 {distro or '未知系统'} {version}，不在支持范围（Ubuntu 20+/Debian 11+/Rocky 9+）"]
    if not map_arch(info.get("arch")):
        return False, "unsupported_arch", [f"这台是 {info.get('arch')}，只支持 x86_64 / arm64"]
    if info.get("systemd") in ("", "none"):
        return False, "no_systemd", ["没有 systemd，无法用服务方式常驻"]
    if info.get("disk_mb", 0) < min_disk_mb:
        return False, "disk_low", [f"根分区只剩 {info.get('disk_mb')}MB，至少需要 {min_disk_mb}MB"]
    return True, "ok", []
