# Deep Notes: Architecture, Composability & Declarative Control Planes

Consolidated conclusions and the measured OwnLine baseline are tracked in [../CONCLUSIONS.md](../CONCLUSIONS.md). See [README.md](README.md) for the master index and [../../docs/plans/2027-01-02-zero-downtime-architecture-simplification.md](../../docs/plans/2027-01-02-zero-downtime-architecture-simplification.md) for the zero-downtime technical specification.

---

## Group G: Architecture, Dynamic Composition & Control Planes

### 16. A Programming Paradigm for Spatiotemporal Composability (Cordis, arXiv:2608.25512, Aug 2026)
- **Authors**: Yifan Shi (Peking University / DeepSeek-AI), Wei Zhang (Peking University), Tianyi Cui (DeepSeek-AI)
- **Links**: https://arxiv.org/abs/2608.25512 | https://github.com/cordiverse/cordis | https://github.com/cordiverse/paper | https://github.com/deepseek-ai/deepseek-harness
- **Problem**: Complex modular runtimes and self-evolving AI harnesses frequently load, update, and remove components at runtime. Without formal lifecycle boundaries, partial failures and hot swaps leave orphaned listeners, half-written configs, implicit startup ordering, and tangled concrete imports.
- **Core Mechanism**:
  - **Temporal Composability (Revertible Effects)**: Every context transformation or side effect executed by a component carries a runtime-tracked inverse function (rollback chain). When a component fails or is disposed, its effects unwind completely in reverse order so zero orphan state remains.
  - **Spatial Composability (Reactive Coeffects)**: Components declare what capabilities they *need* (`inject`) via a unified Context rather than hard-importing concrete peer implementations. Lightweight Fibers transition reactively (`PENDING -> ACTIVE -> DISPOSED`) as dependencies appear or vanish.
  - **The Context Paradigm**: Mediates both effects and coeffects through one unified Context so distinct components interleave safely without conflicting.
- **OwnLine Applicability**:
  - *What NOT to copy*: Do not port a dynamic TypeScript plugin runtime into OwnLine's static, zero-CGO Go binary (`ownlined`).
  - *What to adopt directly*:
    1. Implement a minimal Go **revertible-effect transaction primitive (`ApplyTxn`)** for `sing-box` and `Caddy` mutations (`Prepare -> Validate -> AtomicSwap -> Verify -> ReverseRollback`), replacing duplicated ad-hoc rollback branches across `go/internal/httpapi/singbox_apply.go`, `go/internal/httpapi/remote_apply.go`, and `go/internal/httpapi/caddy.go`.
    2. Use explicit narrow capability interfaces (coeffect mindset) instead of concrete upward imports to eliminate the `installer -> httpapi` and `agent -> localsetup` dependency inversions.

### 17. Large-Scale Cluster Management with Borg (EuroSys 2015) & Borg, Omega, and Kubernetes (ACM Queue 2016)
- **Authors**: Abhishek Verma, Luis Pedrosa, Madhukar Korupolu, David Oppenheimer, Eric Tune, John Wilkes (2015); Brendan Burns, Brian Grant, David Oppenheimer, Eric Brewer, John Wilkes (2016)
- **Core Mechanism**:
  - **Level-Triggered Declarative Reconciliation** over **Edge-Triggered Imperative Push**: The control plane stores a versioned *desired state*; edge agents independently observe current local state, pull the target snapshot over outbound authenticated channels, converge locally, and report observed status/version back.
  - Because reconciliation is idempotent and level-triggered, transient network drops, server restarts, and concurrent edits self-heal on the next loop without distributed locking across SSH sessions.
- **Why Imperative Push Breaks**: Pushing multi-step shell scripts over SSH (`sudo -n bash -c 'sh -s'`) couples availability to ephemeral credentials, remote quoting rules, host-key prompts, and partial rollback windows.
- **OwnLine Applicability**: Replace daily imperative SSH pushes (`go/internal/httpapi/remote_apply.go`) with declarative pull convergence (`config_pull_v1`) carried inside the existing outbound HTTPS `POST /join/agent/heartbeat` protocol (`go/internal/nodeagent/protocol.go`). Keep SSH strictly for one-time 0-to-1 cold-start bootstrap.

### 18. Out of the Tar Pit (2006 Technical Paper)
- **Authors**: Ben Moseley, Peter Marks
- **Core Mechanism**:
  - Categorizes software complexity into **Essential Complexity** (inherent to the problem: nodes, billing rules, proxy config semantics) vs **Accidental Complexity** (introduced by implementation choices: mutable state scatter, ordering, manual caching, shallow wrappers, duplicate definitions).
  - Recommends isolating a minimal **Essential State**, deriving everything else through pure functions, and containing imperative **Control** in thin edge adapters.
- **OwnLine Applicability**: Explains why `go/internal/httpapi/server.go` (42 fields, 8 locks/semaphores, 6 manual `FileMeta` caches), shallow pass-through `BillingStore` / `TelemetryStore` wrappers, `splitFleetStateDoc`, parallel `traffic_local.json` writes, and duplicated UX/redaction definitions add heavy cognitive load without adding any product capability.

### 19. A Philosophy of Software Design (APoSD, 2018 / 2021)
- **Author**: John Ousterhout (Stanford University)
- **Core Mechanism**:
  - **Deep Modules**: A module earns its boundary by hiding substantial internal complexity behind a small, stable interface. Splitting code into many tiny packages increases interface surface area and change amplification without hiding information.
  - **Pass-Through Tax**: Wrapper types and 1:1 mirror adapters that copy fields or forward identical method signatures without adding invariants or meaning are pure complexity overhead.
  - **Define Errors Out of Existence**: Shape APIs and state transitions so invalid/intermediate states cannot occur (e.g. unified `ApplyTxn` and strict allowlist DTOs) instead of sprinkling defensive checks across callers.
- **OwnLine Applicability**: Rejects expanding 19 tangled Go packages into 23 smaller ones; favors consolidating into **5 deep, acyclic modules** (`core`, `ops`, `panel`, `setup`, `nodeagent`), deleting the 80-line 7-method `nodeAddControl` mirror adapter in `go/internal/ownlinecli/node.go`, and retiring `InstallWorkflowFactory` / `NodeWorkflowFactory` callback inversion in `go/internal/localsetup/server.go`.
