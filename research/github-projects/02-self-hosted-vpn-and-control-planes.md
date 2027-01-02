# Open-Source GitHub Projects: Self-Hosted VPNs & Control Planes

Curated comparison of 8 mature open-source repositories relevant to OwnLine's core goals: enabling non-technical beginners to deploy and manage dedicated proxies from 0 to 1 while standing on proven upstream software (`sing-box`, `Caddy`). Consolidated conclusions live in [../CONCLUSIONS.md](../CONCLUSIONS.md).

## Quick Comparison Matrix

| Repository | Language | Core Pattern | SSH Usage | Multi-Node Sync Model | Key Lesson for OwnLine |
| :--- | :--- | :--- | :--- | :--- | :--- |
| [cordiverse/cordis](https://github.com/cordiverse/cordis) & [deepseek-ai/deepseek-harness](https://github.com/deepseek-ai/deepseek-harness) | TypeScript | Revertible Effects + Reactive Coeffects (`inject`) | N/A | Context / Fiber lifecycle | Extract `ApplyTxn` reversible rollback chain + narrow capability interfaces |
| [caddyserver/caddy](https://github.com/caddyserver/caddy) | Go | `Provision -> Validate -> Atomic Swap -> Cleanup` | None | Make-Before-Break reload | Unified zero-downtime config swap with automatic rollback on failure |
| [tailscale/tailscale](https://github.com/tailscale/tailscale) & [juanfont/headscale](https://github.com/juanfont/headscale) | Go | Versioned `NetMap` declarative state | None for sync | Outbound HTTPS long-poll pull | Reuse `POST /join/agent/heartbeat` for `config_pull_v1`; retire daily SSH push |
| [Jigsaw-Code/outline-server](https://github.com/Jigsaw-Code/outline-server) | TS / Node / Go | Beginner desktop Manager + thin server container | Bootstrap only | Management API | Keep local installer strictly 0-to-1; do not duplicate panel backend locally |
| [amnezia-vpn/amnezia-client](https://github.com/amnezia-vpn/amnezia-client) | C++ / Qt | IP + root password automated VPS provisioning | Bootstrap only | Client manages containers | Confine SSH to initial cold start; rely on mature upstream runtimes |
| [alireza0/s-ui](https://github.com/alireza0/s-ui) & [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui) | Go + Embedded SPA | Single-binary `Store -> Render -> Supervisor -> UI` | None | Local core supervision / API | Keep single-binary deployment and thin 4-layer panel core |
| [Gozargah/Marzban](https://github.com/Gozargah/Marzban) (`Marzban-node`) & [remnawave](https://github.com/remnawave) | Python / TS / Go | Central Panel + authenticated Edge Node daemon | None for sync | gRPC / mTLS / Token API | Strictly separate Master Panel from Edge Node execution contract |
| [komari-monitor/komari](https://github.com/komari-monitor/komari) | Go | Single-binary agent dialing outbound to master | None for sync | Outbound HTTP/WS telemetry | Extend existing Komari-inspired heartbeat agent with declarative config pull |

---

## Detailed Notes & OwnLine Fit

### 1. `cordiverse/cordis` & `deepseek-ai/deepseek-harness`
- **Role**: Theoretical and production realization of spatiotemporal composability (`arXiv:2608.25512`), treating tools, LLM adapters, and workflows as composable plugins with tracked side-effect inverses.
- **What to borrow**:
  - Track an explicit undo closure alongside every state-mutating step so failures unwind cleanly in LIFO order (`ApplyTxn`).
  - Pass narrow declared capabilities instead of upward package imports between layers.
- **What to skip**: Dynamic runtime plugin loading and YAML composition graphs — unnecessary inside OwnLine's static, single-binary, vendored Go daemon.

### 2. `caddyserver/caddy`
- **Role**: Mature Go web/TLS server already deployed directly by OwnLine as the reverse proxy and HTTPS terminator.
- **Winning Pattern**: Make-Before-Break configuration updates. New config trees are parsed, provisioned, and validated in isolation *before* replacing active state; any error aborts cleanly while active traffic stays untouched.
- **OwnLine Fit**: Mirror this exact sequence inside a shared `ApplyTxn` used by both master-local and remote `nodeagent` `sing-box` / `Caddy` updates.

### 3. `tailscale/tailscale` & `juanfont/headscale`
- **Role**: Industry benchmark for simple, self-healable multi-node coordination behind NATs and firewalls.
- **Winning Pattern**: Control plane computes a versioned desired state (`NetMap`). Edge nodes initiate **outbound HTTPS** connections to pull updates, apply locally, and report convergence — zero inbound SSH ports or stored root passwords on the master.
- **OwnLine Fit**: OwnLine already deploys an outbound-dialing agent (`ownlined agent`) authenticating with per-host SHA-256 Bearer tokens over HTTPS at `POST /join/agent/heartbeat`. Adding optional `DesiredConfig` pull closes the loop with minimal code and retires `remote_apply.go`'s SSH shell scripts.

### 4. `Jigsaw-Code/outline-server`
- **Role**: Google Jigsaw's reference product for non-technical beginners deploying self-hosted VPNs.
- **Winning Pattern**: Radical boundary simplicity — the desktop Manager exists only to bootstrap the VPS and manage access keys via a tiny server API. No duplicate local billing/workflow engine exists on the user's laptop.
- **OwnLine Fit**: Confine `OwnLine-Setup` / `localsetup` strictly to 0-to-1 cold start (preserving blind-vault safety), while keeping daily node operations, billing, and diagnostics exclusively inside the Web panel (`ownlined`).

### 5. `amnezia-vpn/amnezia-client`
- **Role**: Consumer-friendly self-hosted anti-censorship client automating VPS installation from IP + password.
- **Winning Pattern**: SSH is a **cold-start tool**, never a runtime control-plane transport. Once provisioned, mature upstream protocols and containers carry daily operations.
- **OwnLine Fit**: Eliminate SSH password caching (`Server.remoteSSH`) and `409 HOST_KEY_CONFIRMATION` modals from daily `ai_only` / `hy2` / `relay` toggles.

### 6. `alireza0/s-ui` & `MHSanaei/3x-ui`
- **Role**: Widely adopted single-binary Go proxy panels (`sing-box` and `Xray` respectively) embedding a built SPA directly into the Go binary.
- **Winning Pattern**: Simple mental model — `Store -> Render -> Supervisor -> UI`. Zero external database servers, zero Python runtime dependencies on VPS hosts.
- **OwnLine Fit**: Validates OwnLine's pure-Go `CGO_ENABLED=0` + embedded Preact SPA choice; argues strongly against layering redundant wrapper stores (`BillingStore`, `TelemetryStore`, `splitFleetStateDoc`) and 19 tangled internal packages.

### 7. `Gozargah/Marzban` (`Marzban-node`) & `remnawave` (`remnawave-node`)
- **Role**: Multi-node commercial-grade proxy control planes managing geographically distributed `Xray` / `sing-box` nodes.
- **Winning Pattern**: Explicit typed contract between Central Panel and Remote Node daemon; node agents own local core execution, reload validation, and traffic stats collection.
- **OwnLine Fit**: Reuse OwnLine's existing `go/internal/nodeagent/protocol.go` (instead of introducing a second gRPC stack and external protobuf dependencies) to stay within the 2-module `go.mod` allowlist (`x/crypto`, `x/sys`).

### 8. `komari-monitor/komari` (`komari-agent`)
- **Role**: Lightweight single-binary monitoring agent using outbound heartbeats and kernel counter rebound protection.
- **Winning Pattern**: OwnLine already adapted Komari's counter rebound logic in `go/internal/core/traffic_counter.go`. Completing the pattern means letting that same outbound agent own local config convergence and target-vantage network diagnostics (instead of probing remote VPS latency from the master vantage).

---

## Synthesis: Mapping Mature Patterns to OwnLine's Simplification

| OwnLine Pain Point | Winning Pattern | Source |
| :--- | :--- | :--- |
| Ad-hoc partial rollbacks in `singbox_apply.go` / `remote_apply.go` | `ApplyTxn` Revertible Effects + Make-Before-Break | Cordis + Caddy |
| Daily SSH shell push + cached passwords + `409` host-key prompts | Declarative `config_pull_v1` over existing HTTPS heartbeat | Tailscale NetMap + Marzban/Remnawave |
| 11.3k LOC local second backend duplicating panel logic | Strict 0-to-1 bootstrap vs daily Web panel separation | Outline + AmneziaVPN |
| 19 tangled Go packages + 2 inverted edges + 4 SSOT fractures | 5 deep acyclic modules + single `VERSION` / `redact` / `ux-schema` | APoSD + Out of the Tar Pit + 3x-ui/s-ui |
| Master-vantage blind spot when diagnosing remote VPS links | Target-vantage agent probe hook (future `PendingTask`) | Komari Agent |
