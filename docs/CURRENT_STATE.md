# OwnLine Current State

- **Snapshot Date**: `2026-12-30`
- **Baseline**: `v1.5.10` (merges PR #10 `fdf1a4b`: 3-leg network diagnostics via `POST /api/node/diagnose`, in-place `isp_ai_only` split-mode toggle & UX with `Modals` `closeKind` race fix, `research/` knowledge base, and flaky CI test hardening; builds on `v1.5.9`)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.10` (patch release on `main` following PR #10 `fdf1a4b` 7/7 CI PASS).
- **Production (`v.goodloop.si`)**: Currently running `v1.5.9`; pending upgrade to `v1.5.10` after Release CD completes (Silicon Valley + Oregon `2/2` live metering online).
- **Verification Gates**: Offline `./scripts/test.sh` (98/98 PASS), multi-timezone Go `-race` (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Merge the `v1.5.10` bump PR, tag `v1.5.10`, verify multi-asset Release CD completes green, and upgrade `v.goodloop.si` to `v1.5.10` when confirmed to test `isp_ai_only` and network diagnostics live.
2. Freeze new features during live dogfooding; review remaining Tier B consolidation targets documented in [v1.5.8-deep-engineering-review.md](v1.5.8-deep-engineering-review.md) after stability is confirmed.
