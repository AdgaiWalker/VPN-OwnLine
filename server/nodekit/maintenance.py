"""Remove only a locally signed installation and its project-owned systemd units."""
import argparse, fcntl, hashlib, importlib.util, json, os, shlex, subprocess, sys
from pathlib import Path

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
    from nodekit import provenance
else:
    from . import provenance

SERVICES = (
    "ownline-upgrade-recovery.timer", "ownline-upgrade-recovery.service", "probe.timer", "usage-refresh.timer",
    "ipcheck.timer", "backup-remote.timer", "admin.service", "probe.service", "usage-refresh.service",
    "ipcheck.service", "backup-remote.service", "sing-box.service", "caddy.service",
)


def _normalized(raw):
    return [line.strip() for line in raw.splitlines() if line.strip() and not line.lstrip().startswith("#")]


def _owned_unit(name, raw):
    lines = _normalized(raw)
    if name == "caddy.service":
        starts = [line.split("=", 1)[1] for line in lines if line.startswith("ExecStart=")]
        cmd = shlex.split(starts[0]) if len(starts) == 1 else []
        return (bool(cmd) and cmd[0] in ("/usr/bin/caddy", "/usr/local/bin/caddy") and "run" in cmd and "--config" in cmd
                and cmd.index("--config") + 1 < len(cmd) and cmd[cmd.index("--config") + 1] == "/etc/caddy/Caddyfile"
                and not any(line.startswith(("ExecStop", "ExecStartPre=", "ExecStartPost=")) for line in lines))
    if name == "ownline-upgrade-recovery.service":
        return [line for line in lines if line.startswith("Exec")] == ["ExecStart=/usr/bin/python3 /opt/ownline-upgrade/release.py --recover"]
    if name == "ownline-upgrade-recovery.timer":
        return "Unit=ownline-upgrade-recovery.service" in lines and not any(line.startswith("Exec") for line in lines)
    runtime = Path(__file__).resolve().parents[1]
    tdir = next(p for p in (runtime / "deploy/systemd", runtime.parent / "deploy/systemd") if p.is_dir())
    return lines == _normalized((tdir / name).read_text())


def _prepare(root, runner):
    data = root / "opt/web-data"
    raw_nodes = (data / "nodes.json").read_bytes()
    local = [n for n in json.loads(raw_nodes) if n.get("local") is True]
    ids = {(str(n.get("host", "")).strip().lower().rstrip("."), provenance.node_identity(n)) for n in local}
    if not local or len(ids) != 1 or not next(iter(ids))[0] or any(n.get("source") == "external" for n in local):
        raise ValueError("local target identity is ambiguous")
    node, secret, raw_secret = local[0], provenance.load_master_secret(data), (data / "master_secret").read_bytes()
    if bytes.fromhex(raw_secret.decode("ascii").strip()) != secret:
        raise ValueError("local signing key changed")
    ok, _, snapshot = provenance.verify_target(
        node, lambda n, s, **kw: runner(["bash", "-c", s], capture_output=True, text=True, **kw), secret,
        cfg_path=str(root / "opt/sing-box/config.json"), provenance_path=str(root / "etc/sing-box/.evergreen-provenance.json"))
    if not ok:
        raise ValueError("local service ownership is not verified")

    caddy = root / "etc/caddy/Caddyfile"
    raw_caddy, raw_settings = caddy.read_bytes(), (data / "settings.json").read_bytes()
    spec = importlib.util.spec_from_file_location("ownline_maintenance_caddy", Path(__file__).resolve().parents[1] / "reset_admin_password.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    if mod.inspect_credentials(raw_caddy.decode("utf-8"))[0] != json.loads(raw_settings).get("domain"):
        raise ValueError("Caddy domain does not match this installation")

    verified = {caddy: raw_caddy, data / "nodes.json": raw_nodes, data / "master_secret": raw_secret, data / "settings.json": raw_settings}
    dirs = tuple(root / rel for rel in ("etc/systemd/system", "lib/systemd/system", "usr/lib/systemd/system"))
    units = []
    for name in SERVICES:
        if any((d / (name + ".d")).exists() for d in dirs):
            raise ValueError("custom systemd overrides require manual removal")
        path = next((d / name for d in dirs if (d / name).exists()), None)
        if path is None:
            continue
        if path.is_symlink() or not path.is_file():
            raise ValueError("systemd unit must be an ordinary file")
        raw = path.read_bytes()
        if not _owned_unit(name, raw.decode("utf-8")):
            raise ValueError("systemd unit is not project-owned")
        verified[path] = raw
        units.append((name, path))
    if not {"sing-box.service", "admin.service", "caddy.service"}.issubset({n for n, _ in units}):
        raise ValueError("required local service unit is missing")
    return node, snapshot, units, verified


def uninstall(*, purge=False, dry_run=False, root=Path("/"), runner=subprocess.run):
    root = Path(root).absolute()
    try:
        node, snapshot, units, files = _prepare(root, runner)
    except (OSError, ValueError, TypeError, KeyError, AttributeError, StopIteration):
        raise PermissionError("本机签名、目标或项目配置核验失败；未停止、禁用或清理任何服务") from None
    if dry_run:
        return {"ok": True, "dry_run": True, "services": [n for n, _ in units]}
    locks = []
    try:
        for path in (root / "opt/.web-upgrade.lock", root / "run/ownline-reset-admin.lock"):
            h = os.fdopen(os.open(path, os.O_RDWR | os.O_CREAT | getattr(os, "O_NOFOLLOW", 0), 0o600), "a")
            locks.append(h)
            fcntl.flock(h, fcntl.LOCK_EX | fcntl.LOCK_NB)
        lines = [f'test "$(sha256sum {shlex.quote(str(p))} | cut -d\' \' -f1)" = {hashlib.sha256(r).hexdigest()}' for p, r in files.items()]
        for n, _ in units:
            q = shlex.quote(n)
            lines += [f"systemctl stop {q}", f"state=$(systemctl show {q} -p ActiveState --value)", 'case "$state" in inactive|failed) ;; *) exit 78 ;; esac']
        lines += [f"systemctl disable {shlex.quote(n)}" for n, _ in units]
        lines += [f"rm -f {shlex.quote(str(p))}" for _, p in units if p.parent == root / "etc/systemd/system"] + ["systemctl daemon-reload"]
        if purge:
            lines.append("rm -rf -- " + " ".join(shlex.quote(str(root / p)) for p in ("opt/web", "opt/web-data", "opt/sing-box", "opt/ownline-upgrade")))
            lines.append("rm -f -- " + " ".join(shlex.quote(str(root / p)) for p in ("etc/caddy/Caddyfile", "etc/sing-box/.evergreen-provenance.json", "opt/.web-upgrade-journal.json")))
        script = provenance.guarded_script(node, snapshot, "\n".join(lines) + "\n").replace("/run/ownline-service.lock", str(root / "run/ownline-service.lock"))
        if runner(["bash", "-c", script], capture_output=True, text=True, timeout=120).returncode != 0:
            raise RuntimeError("卸载未完成；归属变化或服务停止未确认，未报告成功")
        return {"ok": True, "purged": bool(purge), "services": [n for n, _ in units]}
    finally:
        for h in reversed(locks):
            h.close()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--uninstall", action="store_true", required=True)
    p.add_argument("--purge", action="store_true")
    p.add_argument("--dry-run", action="store_true")
    args = p.parse_args()
    if os.geteuid() != 0:
        raise SystemExit("请使用 root 权限运行卸载")
    try:
        print(json.dumps(uninstall(purge=args.purge, dry_run=args.dry_run), ensure_ascii=False))
    except (OSError, ValueError, RuntimeError) as exc:
        raise SystemExit(str(exc)) from None


if __name__ == "__main__":
    main()
