# OwnLine Current State

- **Snapshot Date**: `2026-12-28`
- **Baseline**: tag `v1.5.0` / commit `777ec37` + store per-path refcounted mutex deadlock fix (`go/internal/store/store.go`)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release CD (`52108277580`)**: 6/6 PASS; `v1.5.0` release assets published.
- **CI Fix**: Replaced fixed 256-shard hash-stripe mutexes (`lockStripes` / `opLockStripes`) with exact per-canonical-path refcounted mutexes to eliminate AB-AA self-deadlocks that caused the 12s `TestNodeAddSSHFullFlow` / `TestNodeAddRelayAutoPair` timeouts.
- **Production (`v.goodloop.si`)**: Untouched on pre-`v1.5.0` state pending scheduled upgrade and verification.

## Local Workspace State

- **Tracked State Doc**: This file (`docs/CURRENT_STATE.md`) is now tracked on `main`.
- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Verify and upgrade `v.goodloop.si` to `v1.5.0` when ready for production rollout.
2. Triage remaining items in [v1.4.1-deep-engineering-review.md](v1.4.1-deep-engineering-review.md) when scheduled.
