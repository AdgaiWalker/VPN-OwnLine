# OwnLine Current State

- **Snapshot Date**: `2027-01-02`
- **Baseline**: `main` post PR #16–#21 (`d2cef3e`), preparing `v1.6.0` release (PR #22 aligns architecture docs and unifies `ownlinecli` secret pre-flight checks onto `internal/redact`)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Target**: `v1.6.0` (includes Phase 1 boundary/SSOT/`ApplyTxn`/`Modals` split, Phase 2 `config_pull_v1` declarative pull, Phase 3A `ops`/`core`/`httpapi` consolidation, Phase 3B `agent -> localsetup` decoupling, `AC-REL-01` 3 P1 fixes, and `ownlinecli` `internal/redact` unification).
- **Production (`v.goodloop.si`)**: Untouched on `v1.5.9` (`AC-G08`); ready for user-confirmed atomic upgrade once `v1.6.0` Release CD completes with all 6 assets.
- **Verification Gates**: Offline `./scripts/test.sh` (103+ checks/tests PASS), multi-timezone Go `-race` (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), 3-platform `CGO_ENABLED=0` cross-compile, and 6/6 PR CI with 0 annotations across PR #16–#21.
- **Active Plans**: [2027-01-02-zero-downtime-architecture-simplification.md](plans/2027-01-02-zero-downtime-architecture-simplification.md) | [2027-01-02-architecture-simplification-acceptance.md](plans/2027-01-02-architecture-simplification-acceptance.md).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. Merge PR #22 (`P2-1` + doc realignment), bump root `VERSION` to `v1.6.0` via PR #23, tag `v1.6.0`, and verify 6-asset Release CD completes green (`AC-REL-02` / `AC-REL-03`).
2. After explicit user confirmation, atomically upgrade `https://v.goodloop.si/` to `v1.6.0` and verify Oregon zero-SSH `config_pull_v1` convergence and 3-leg diagnostics (`AC-REL-04` ~ `AC-REL-06`).
3. Once online nodes run `config_pull_v1` stably, execute Phase 4 (`v1.6.1`, `AC-P4-01` ~ `AC-P4-04`): extract `internal/dataplane`, retire legacy SSH push in `remote_apply.go` (`httpapi` <= 7,500 LOC), and remove `localsetup <-> agent` same-process loopback HTTP while preserving all AI Agent CLI capabilities (`node-billing` / `attach-agent`).
