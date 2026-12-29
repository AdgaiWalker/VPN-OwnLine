# OwnLine Current State

- **Snapshot Date**: `2026-12-29`
- **Baseline**: `v1.5.9` (merges PR #9 `e7a72bc`: Round 1 & Round 2 audit fixes CE-1..CE-7 & R2-CE-1..R2-CE-5, atomic node join, Caddyfile hardening & IPv6/CRLF support, case-insensitive node uniqueness & acyclic relay validation, hot-path/test speedups, P9-P22 PBTs, and Tier A UI cleanup; builds on `v1.5.8`)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.9` (patch release on `main` following PR #9 `e7a72bc` 7/7 CI PASS).
- **Production (`v.goodloop.si`)**: Currently running `v1.5.8`; pending upgrade to `v1.5.9` after Release CD completes (Silicon Valley + Oregon `2/2` live metering online).
- **Verification Gates**: Offline `./scripts/test.sh` (98/98 PASS), multi-timezone Go `-race` (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Verify `v1.5.9` multi-asset Release CD completes green and upgrade `v.goodloop.si` to `v1.5.9` when confirmed.
2. Freeze new features during live dogfooding; review remaining Tier B consolidation targets documented in [v1.5.8-deep-engineering-review.md](v1.5.8-deep-engineering-review.md) after stability is confirmed.
