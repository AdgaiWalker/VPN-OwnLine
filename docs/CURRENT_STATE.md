# OwnLine Current State

- **Snapshot Date**: `2026-12-28`
- **Baseline**: `v1.5.1` (includes `store.go` per-path refcounted mutex fix, UTC traffic history parity, `TrafficHeatmap` overlap/UTC fix, `PanelClient` sanitized error tags, real-binary E2E test, and multi-TZ CI gate)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.1` (follows `v1.5.0` CD `52108277580` 6/6 PASS and `c5dc582` CI `52156633164` 7/7 PASS).
- **Production (`v.goodloop.si`)**: Untouched on `v1.4.2` pending manual one-click upgrade to `v1.5.1` and Oregon `ownline-agent` attach.
- **Verification Gates**: Offline `./scripts/test.sh`, multi-timezone CI (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Upgrade `v.goodloop.si` to `v1.5.1` from the panel and attach `ownline-agent` to Oregon for 3-7 days of live dogfooding.
2. Freeze new features during dogfooding; triage code reduction items in [v1.4.1-deep-engineering-review.md](v1.4.1-deep-engineering-review.md) after live stability is confirmed.
