# OwnLine Current State

- **Snapshot Date**: `2026-12-30`
- **Baseline**: `v1.5.11` (merges PR #12 `8603940` on top of `v1.5.10`: two-round Codex `gpt-6.2-sol` security and reliability hardening across remote apply locking/rollback/dual-baseline egress verification, one-time SSH host-key confirmation, SSRF/SOCKS5 policy, public node/SWR secret allowlists, Clash pending-apply gating, modal & reconcile state correctness)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.11` (patch release on `main` following PR #12 `8603940` 7/7 CI PASS).
- **Production (`v.goodloop.si`)**: Currently running `v1.5.9`; skipped `v1.5.10` intentionally and ready to upgrade directly to `v1.5.11` once Release CD completes (Silicon Valley + Oregon `2/2` live metering online).
- **Verification Gates**: Offline `./scripts/test.sh` (98/98 PASS), multi-timezone Go `-race` (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Merge the `v1.5.11` bump PR, tag `v1.5.11`, verify 6-asset Release CD completes green, and upgrade `v.goodloop.si` directly from `v1.5.9` to `v1.5.11` when user confirms to test `isp_ai_only` and 3-leg network diagnostics live.
2. Freeze new features during live dogfooding; review remaining Tier B consolidation targets documented in [v1.5.8-deep-engineering-review.md](v1.5.8-deep-engineering-review.md) after stability is confirmed.
