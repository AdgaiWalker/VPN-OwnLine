# OwnLine Current State

- **Snapshot Date**: `2026-12-28`
- **Baseline**: `v1.5.3` (preserves `x509.SystemCertPool()` when appending `master_ca_cert_pem` in `nodeagent.NewHTTPClient` and builds `master-ca-bundle.crt` in `renderOwnlinedDownloadSnippet`, supporting masters with `:8443 tls internal` behind a public 443 proxy)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.5.3` (PR targeting `main`; follows `v1.5.2` CD `52217190877` 6/6 PASS and CI `52217182372` 7/7 PASS).
- **Production (`v.goodloop.si`)**: Running `v1.5.2` with Silicon Valley + Oregon (`136.67.3.190`) `2/2` live metering online (`master_ca_cert_pem` cleared manually on Oregon); ready to upgrade to `v1.5.3` after PR merge and release.
- **Verification Gates**: Offline `./scripts/test.sh`, multi-timezone CI (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), and real compiled `ownlined` E2E (`TestRealBinaryLegacyMigrationAttachHeartbeatAndExport`).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Review and merge the `v1.5.3` TLS CA-pool PR, tag `v1.5.3`, and upgrade `v.goodloop.si` once released.
2. Freeze new features during 3-7 days of live dogfooding; triage code reduction items in [v1.4.1-deep-engineering-review.md](v1.4.1-deep-engineering-review.md) after live stability is confirmed.
