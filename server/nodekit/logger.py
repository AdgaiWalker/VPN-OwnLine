"""轻量结构化运行日志器（events.log 写入、轮转、读取与系统日志查询）。"""
from contextlib import contextmanager, suppress
import datetime, json, os, re, subprocess, threading

DATA = os.environ.get("LADDER_DATA", "/opt/web-data")
LOG_FILE, MAX_LINES, _LOCK = os.path.join(DATA, "events.log"), 1000, threading.Lock()
ALLOWED_SERVICES = {"sing-box", "caddy", "admin", "probe", "backup-remote", "usage-refresh", "ipcheck"}

_SECRET_KEYS = r"secret[_-]?(?:id|key)?|access[_-]?(?:key|token)|password|passwd|pwd|passphrase|private[_-]?key|sub[_-]?(?:url|token)|token|authorization|credential|密码|私钥"
_SECRET_FIELD = re.compile(rf"(?i)^(?:{_SECRET_KEYS})$")
_REDACT_RULES = (
    (re.compile(r"-----BEGIN [^-\r\n]*PRIVATE KEY-----.*?-----END [^-\r\n]*PRIVATE KEY-----", re.S), "[REDACTED PRIVATE KEY]"),
    (re.compile(r"-----BEGIN [^-\r\n]*PRIVATE KEY-----.*", re.S), "[REDACTED PRIVATE KEY]"),
    (re.compile(r"(?i)\b(?:vless|vmess|ss|ssr|trojan|hysteria2)://[^\s\"']+"), "[REDACTED PROXY LINK]"),
    (re.compile(r"(?i)(/s/)[^/\s?#\"'()]+"), r"\1[REDACTED]"),
    (re.compile(r"(?i)\bBearer\s+[^\s,;\"']+"), "Bearer [REDACTED]"),
    (re.compile(rf"""(?i)(["']?(?:{_SECRET_KEYS})["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;()]+)"""), r"\1[REDACTED]"),
)


def redact_text(value):
    text = str(value)
    for pat, repl in _REDACT_RULES:
        text = pat.sub(repl, text)
    return text


def redact_item(value):
    if isinstance(value, dict):
        return {k: ("[REDACTED]" if _SECRET_FIELD.fullmatch(str(k)) else redact_item(v)) for k, v in value.items()}
    if isinstance(value, list):
        return [redact_item(v) for v in value]
    return redact_text(value) if isinstance(value, str) else value


@contextmanager
def _locked_open(mode):
    import fcntl
    with open(LOG_FILE, mode, encoding="utf-8") as f:
        with suppress(OSError):
            fcntl.flock(f, fcntl.LOCK_EX)
        try:
            yield f
        finally:
            with suppress(OSError):
                fcntl.flock(f, fcntl.LOCK_UN)


def log(level, source, message):
    entry = {"ts": datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S"), "level": (level or "INFO").upper(),
             "src": (source or "SYS").upper(), "msg": redact_text(str(message).strip())}
    with _LOCK, suppress(Exception):
        os.makedirs(DATA, mode=0o700, exist_ok=True)
        with _locked_open("a") as f:
            f.write(json.dumps(entry, ensure_ascii=False) + "\n")


def rotate_if_needed(max_lines=MAX_LINES):
    with _LOCK, suppress(Exception):
        if os.path.exists(LOG_FILE):
            with _locked_open("r+") as f:
                lines = f.readlines()
                if len(lines) > max_lines:
                    f.seek(0)
                    f.writelines(lines[-max_lines:])
                    f.truncate()


def read_logs(limit=100, level_filter=None, src_filter=None):
    with _LOCK:
        try:
            lines = open(LOG_FILE, "r", encoding="utf-8").readlines() if os.path.exists(LOG_FILE) else []
        except Exception:
            return []
        out, lvl, src = [], (level_filter.upper() if level_filter else None), (src_filter.upper() if src_filter else None)
        for raw in reversed(lines):
            if not raw.strip():
                continue
            try:
                item = json.loads(raw)
            except Exception:
                continue
            if lvl and lvl != "ALL" and ((lvl == "BAD" and item.get("level") not in ("WARN", "ERROR")) or (lvl != "BAD" and item.get("level") != lvl)):
                continue
            if src and src != "ALL" and item.get("src") != src:
                continue
            out.append(redact_item(item))
            if len(out) >= limit:
                break
        return out


def get_syslog(service, lines=50):
    service = str(service or "").strip().lower()
    if service not in ALLOWED_SERVICES:
        return {"ok": False, "error": f"不允许查询该服务: {service}"}
    try:
        n = min(max(int(lines), 10), 300)
    except Exception:
        n = 50
    if service == "sing-box" and os.path.exists("/var/log/sing-box.log"):
        with suppress(Exception):
            r = subprocess.run(["tail", "-n", str(n), "/var/log/sing-box.log"], capture_output=True, text=True, timeout=5)
            if r.returncode == 0 and r.stdout.strip():
                return {"ok": True, "service": service, "source": "file", "lines": redact_text(r.stdout).splitlines()}
    try:
        r = subprocess.run(["journalctl", "-u", f"{service}.service", "--no-pager", "-n", str(n)], capture_output=True, text=True, timeout=5)
        if r.returncode != 0:
            return {"ok": False, "error": r.stderr or "journalctl 失败"}
        return {"ok": True, "service": service, "source": "journalctl", "lines": redact_text(r.stdout).splitlines()}
    except Exception as e:
        return {"ok": False, "error": str(e)}
