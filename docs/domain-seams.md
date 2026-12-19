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

4. **Node mutations and recovery**
   - Only an absent JSON file permits initialization. Read or decode failures abort updates. Use `NodeManager.AddBatch` for primary and companion records and `WithExclusive` for mutations that may need rollback after applying configuration.
   - Run network probes outside the write transaction. Merge the new exit IP only when the node, host, ISP and prior exit IP still match.
   - Local service changes require a signed ownership manifest. A sing-box change also requires a matching digest of the live config. Cloud password resets require explicit confirmation and a user-supplied new password.
5. **Routing and subscription state**
   - The dashboard defaults to an exit. Standalone hosts, unavailable nodes and paused hosts are excluded from subscriptions. A relay requires an available landing. A remote manual change stays pending until applied on that host.
   - A local instance uses one egress across its protocol entries. Relay, ISP and WARP are mutually exclusive. Enabling WARP requires an existing loopback SOCKS5 proxy (default port 40000) and a successful Cloudflare trace through that proxy. OwnLine does not install or enroll a WARP client.
6. **Traffic and quota**
   - The scheduler records daily samples by host and package start date. HTTP queries only read history. Missing prior dates, incomplete samples and the transition from aggregate-only history are marked as baselines. An unknown daily total is returned as `null`.
   - Local TX is a separate estimate across interfaces, including other applications. It never drives billing or service control. The quota breaker only acts on a fresh sample for the local managed host. It persists pending operations and retries after service failures.
   - The offline regression suite runs with `./scripts/test.sh`. Verify the generated configs with the pinned sing-box using the existing `ownlined --render-compat-dir` fixtures. An isolated configuration check does not establish live cloud or systemd behavior.
