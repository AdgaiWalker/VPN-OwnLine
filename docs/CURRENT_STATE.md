# OwnLine Current State

- **Snapshot Date**: `2026-12-28`
- **Baseline**: `v1.5.2` (default-on traffic metering: immediate `local_nic` startup baseline, zero-GB non-Tencent single-master UI display, `tls internal` `cacert` pin + China mirror fallback in agent download snippet, loopback `resolveMasterBaseURL` fallback, and fail-loud `handlePostAddNode` attach error)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.2` (follows `v1.5.1` CD `52205146407` 6/6 PASS and CI `52205146064` 7/7 PASS).
- **Production (`v.goodloop.si`)**: Upgrading from `v1.4.2` to `v1.5.2` via Web UI one-click updater; Oregon (`136.67.3.190`) pending one-time `ownline-agent` attach.
- **Verification Gates**: Offline `./scripts/test.sh`, multi-timezone CI (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Upgrade `v.goodloop.si` to `v1.5.2` from the panel and attach `ownline-agent` to Oregon for 3-7 days of live dogfooding.
2. Freeze new features during dogfooding; triage code reduction items in [v1.4.1-deep-engineering-review.md](v1.4.1-deep-engineering-review.md) after live stability is confirmed.
