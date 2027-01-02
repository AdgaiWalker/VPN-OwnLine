# OwnLine Current State

- **Snapshot Date**: `2027-01-02`
- **Baseline**: `main` post PR #25 (`898ffef`), `v1.6.0` tagged & published (6/6 assets verified in Release CD Run `53300717074`, wall clock `2m 15s`)
- **Rules Entrypoint**: [AGENTS.md](../AGENTS.md)

## Release, CI & Online Status

- **Release Published**: `v1.6.0` (`https://github.com/AdgaiWalker/VPN-OwnLine/releases/tag/v1.6.0`) includes Phase 1 boundary/SSOT/`ApplyTxn`/`Modals` split, Phase 2 `config_pull_v1` declarative pull, Phase 3A `ops`/`core`/`httpapi` consolidation, Phase 3B `agent -> localsetup` decoupling, `AC-REL-01` 3 P1 fixes, `ownlinecli` `internal/redact` unification (PR #22), Phase 4 `internal/dataplane` (`AC-P4-01`) & in-process `localsetup` workflows (`AC-P4-03`, PR #23), and CI/CD speedup (PR #24).
- **Production (`v.goodloop.si`)**: Untouched on `v1.5.9` (`AC-G08`); ready for user-confirmed atomic upgrade to `v1.6.0`.
- **Verification Gates**: Offline `./scripts/test.sh` (104/104 PASS in `22.85s`, down from `47.39s`), multi-timezone Go `-race` (`UTC`, `Asia/Shanghai`, `America/Los_Angeles`), 3-platform `CGO_ENABLED=0` cross-compile, PR #25 CI 8/8 green (`53300124206`), and Release CD 6/6 green (`53300717074`, `2m 15s` vs `10m 11s` on `v1.5.11`).
- **Active Plans**: [2027-01-02-zero-downtime-architecture-simplification.md](plans/2027-01-02-zero-downtime-architecture-simplification.md) | [2027-01-02-architecture-simplification-acceptance.md](plans/2027-01-02-architecture-simplification-acceptance.md).

## Local Workspace State

- **Preserved Local Artifacts**: `.archify/` and `docs/v1.4.1-deep-engineering-review.md` kept untracked and unmodified.

## Next Steps

1. After explicit user confirmation, atomically upgrade `https://v.goodloop.si/` to `v1.6.0` and verify Oregon zero-SSH `config_pull_v1` convergence and 3-leg diagnostics (`AC-REL-04` ~ `AC-REL-06`).
2. Once online nodes run `config_pull_v1` stably, complete the remaining Phase 4 items (`v1.6.1`, `AC-P4-02` & `AC-P4-04`): retire legacy SSH push in `remote_apply.go` and `Server.remoteSSH` (`httpapi` <= 7,500 LOC) for net production LOC reduction while keeping 100% of AI Agent CLI capabilities (`node-billing` / `attach-agent`).
