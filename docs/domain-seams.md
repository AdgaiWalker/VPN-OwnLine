# Domain Seams

1. **Dual HTTP Prefix (`/api/*` and bare)**:
   - Frontend TypeScript in `ui/apps/web/src/` and `ui/packages/core-sdk/src/` calls `/api/<route>`; Caddy `handle_path /api/*` strips `/api` before proxying, while direct backend tests hit bare `/<route>`.
   - `go/internal/httpapi/server.go` routes via `NormalizeAPIPath(path)` so both `/api/<route>` and `/<route>` map identically.
2. **Host, Shell & systemd Invariants**:
   - `/etc/caddy/Caddyfile`: `0640 root:caddy`, no `:80` listener, `handle_errors { header -Server }`, `@immutableAssets` for `/assets/*.{js,css}` without `/password-gate`.
   - `/opt/web-data/settings.json`: `0600` via `go/internal/store` (`flock` / `LockFileEx`).
   - `/opt/sing-box/{config.json,hy2.key}`: `0640 root:sing-box`.
   - `sing-box.service`: `ConditionPathExists=!/var/lib/ownline/quota-paused`.
   - `scripts/ops/cf_origin_lock.sh`: never blocks ports `22` or `443`.
3. **Unified Preact 10 + Vite Web Build Pipeline**:
   - Edit frontend only under `ui/packages/{core-sdk,ui-kit}/src` and `ui/apps/{web,desktop}/src`; edit shared contracts under `contracts/`.
   - Rebuild `web/*.html`, `web/assets/*`, and `web/backup-crypto.js` with `node ui/scripts/build_entries.mjs` (verify with `--check`), sync Go embeds with `python3 scripts/sync_embed.py --sync`, and run `pnpm --dir ui test`.
