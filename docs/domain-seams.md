# Domain Seams

1. **Dual HTTP Prefix (`/api/*` and bare)**:
   - Frontend JS in `web/src/js/` calls `/api/<route>`; Caddy `handle_path /api/*` strips `/api` before proxying, while direct backend tests hit bare `/<route>`.
   - `go/internal/httpapi/server.go` routes via `NormalizeAPIPath(path)` so both `/api/<route>` and `/<route>` map identically.
2. **Host, Shell & systemd Invariants**:
   - `/etc/caddy/Caddyfile`: `0640 root:caddy`, no `:80` listener, `handle_errors { header -Server }`.
   - `/opt/web-data/settings.json`: `0600` via `go/internal/store` (`flock` / `LockFileEx`).
   - `/opt/sing-box/{config.json,hy2.key}`: `0640 root:sing-box`.
   - `sing-box.service`: `ConditionPathExists=!/var/lib/ownline/quota-paused`.
   - `scripts/ops/cf_origin_lock.sh`: never blocks ports `22` or `443`.
3. **Modular Web Build Pipeline**:
   - Edit frontend only under `web/src/{styles,views,ts}` and `web/src/data/onboarding.json`.
   - Re-synthesize `web/index.html` with `python3 scripts/build_web.py` and verify with `--check`.
