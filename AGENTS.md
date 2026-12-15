# Domain Rules (Evergreen OwnLine)

- **Control Plane & Concurrency**: All node mutations pass through `core.NodeManager` (`go/internal/core/node_manager.go`) using `store` (`flock`/`LockFileEx`, `0600` for `settings.json`).
- **Provenance & Secrets**: Verify HMAC via `go/internal/provenance/` before `sing-box`/`caddy` restarts or stops. Never persist `SecretId`/`SecretKey`, SSH passwords, or private keys to disk or logs. Use `core.GenerateSelfSignedCertPEM` (RSA >= 2048) for HY2.
- **Domain Seams**: See `docs/domain-seams.md` and `GLOSSARY.md` for `/api/*` + bare route parity, host/systemd permissions, and the Preact `ui/` build pipeline (`node ui/scripts/build_entries.mjs`).
- **Human Confirmation Redlines**: Never delete a node, reset a server password, or reinstall a cloud host OS without explicit user confirmation. Never spoof OS timezone, browser locale, `Intl`, or fonts.
- **Git & Verification**: Stage explicit files only (never `git add .`, `git add -A`, `git reset --hard`, `git clean -fd`, or `--no-verify`). Zero emojis in code or docs. Keep tests offline and pass `./scripts/test.sh`.
