# Evergreen OwnLine Architecture Review v2 (First-Principles)

> **Scope**: Independent staff-level architectural review answering *"If we had infinite time, how would we re-examine Evergreen OwnLine's technical architecture?"* while respecting its core product invariant: **zero-dependency, single-VPS deployability** with fail-closed security and zero plaintext secrets on disk.
> **Related references**: [AGENTS.md](../AGENTS.md) · [domain-seams.md](domain-seams.md) · [invariants-formal-proofs.md](invariants-formal-proofs.md) · [03-交互账本.md](03-交互账本.md) · [perf-and-reduction-report.md](perf-and-reduction-report.md)

---

## 1. Executive Summary

Evergreen OwnLine is a personal and small-team proxy control plane designed to run on a single low-memory VPS (1 vCPU, 512 MB–1 GB RAM) without external databases, message brokers, or container orchestrators. That constraint is a deliberate strength: the entire server control plane runs on Python 3 stdlib behind Caddy (`Caddyfile`), driving `sing-box` on exit and relay nodes.

This review separates **what must stay** (single-binary/stdlib deployability, fail-closed data plane, HMAC provenance before service restarts, zero persisted cloud/SSH credentials) from **where the current design accumulates structural friction** as node counts, concurrent operators, or network topologies grow.

---

## 2. Honest Critique of the Current Architecture

| Subsystem | Current Implementation | Where It Excels | Structural Weaknesses & Ceiling |
| :--- | :--- | :--- | :--- |
| **HTTP Control Plane** | Python `ThreadingHTTPServer` in [server/admin.py](../server/admin.py) behind Caddy `handle_path /api/*` | Zero third-party deps; <25 MB RSS; trivial systemd supervision | Thread-per-request model lacks backpressure for long-lived connections (SSH jobs, SSE); Python GIL limits CPU-bound concurrency; in-memory `JOBS` dict is lost on process restart and cannot coordinate across multiple workers. |
| **State Storage** | Flat JSON files (`nodes.json`, `settings.json`, `status.json`, `quota.json`) under `fcntl.flock` via [server/nodekit/store.py](../server/nodekit/store.py) | Human-inspectable; atomic rename (`mkstemp` + `os.replace`); zero schema migration tooling | Whole-file rewrite on every mutation (`O(N)` I/O); no cross-file transactions (e.g., updating `nodes.json` + `quota.json` atomically); no query indexing or append-only audit log; `flock` is advisory and host-local. |
| **Node Fleet Orchestration** | Imperative SSH push from control plane (`paramiko` / `ssh` in [server/nodekit/remote_config.py](../server/nodekit/remote_config.py) & [server/nodekit/reconcile.py](../server/nodekit/reconcile.py)) | Zero agent footprint on managed nodes; works immediately on stock Debian/Ubuntu VPS | Requires outbound SSH reachability and key/password plumbing; NAT/firewall traversal fails on edge relays without reverse-join; drift convergence is periodic or operator-triggered rather than continuous; partial failures across multi-node relay+exit updates require manual or sequential rollback. |
| **Residential IP Routing** | Exit-node `sing-box` outbound chaining to Webshare SOCKS5/HTTP ([server/nodekit/templates.py](../server/nodekit/templates.py)) with fail-closed `block` on UDP/error | Zero native-IP leak verified by `iptables` + `tcpdump` chaos lab; works uniformly across all clients | Routing *all* overseas traffic through a residential proxy burns residential bandwidth quota on CDNs/video/downloads, inflates P95 latency, and turns any residential upstream hiccup into a full internet outage rather than an AI-only degradation. |
| **UI State Sync** | 3-second `setInterval` polling (`/api/status.json`, `/api/nodes`, `/api/quota/guard`) in [web/src/js/05-state-sync.js](../web/src/js/05-state-sync.js) | Stateless HTTP; survives Caddy reloads and mobile sleep/wake transparently | Wastes requests during idle sessions; introduces up to 3s UI staleness after mutations; forces defensive DOM diffing and dirty-input locking (`OwnlineInputPin`) to avoid clobbering in-progress edits. |
| **Frontend Build Pipeline** | Python string concatenation in [scripts/build_web.py](../scripts/build_web.py) (`web/src/{css,html,js}` -> standalone HTML bundles) | Zero Node/npm build toolchain required in production; sub-25 ms verification; offline single-file delivery | No CSS cascade isolation (`@layer`), no static type checking or component prop contracts across HTML/JS boundaries, and global `var`/window namespace coupling requires strict discipline and custom linters ([scripts/lint_repo_invariants.py](../scripts/lint_repo_invariants.py)). |

---

## 3. What Has Already Been Hardened in This Release

Before proposing larger structural shifts, the current release eliminated the sharpest operational hazards within the existing zero-dependency footprint:

1. **Thread-Safe Cached `AtomicJsonStore`** ([server/nodekit/store.py](../server/nodekit/store.py)): Protected `_READ_CACHE` with `_CACHE_LOCK` (verified under concurrent multi-thread read/write/update stress), deep-cloned mutable defaults to prevent cross-caller state aliasing, added corrupt/empty JSON recovery in `update()`, and enforced `0o600` permissions on sensitive files (`settings.json`, `tc.json`, secret/token files).
2. **Zero-Roundtrip Raw-Bytes Snapshot Serving** ([server/nodekit/http_utils.py](../server/nodekit/http_utils.py), [server/admin.py](../server/admin.py)): Added `send_raw_json` and mtime/ino/size-keyed raw UTF-8 snapshot caching (`_serve_snapshot_json`) for `/status.json`, `/servers.json`, `/usage.json`, `/quota.json`, and `/traffic_stats.json` (~13.8x faster on 40-node payloads, eliminating redundant JSON parse/dump cycles). Refactored `do_GET`/`do_POST` into declarative dispatch tables with strict non-dict JSON body HTTP 400 validation and bounded `JOBS` eviction (`_MAX_JOBS=128`).
3. **Content-Fingerprint O(1) Subscription & Template Caches** ([server/nodekit/subscriptions.py](../server/nodekit/subscriptions.py), [server/nodekit/templates.py](../server/nodekit/templates.py)): Bounded `marshal.dumps` content-fingerprint caches auto-invalidate on any in-place node or option mutation, delivering 35x–44x speedups (`render_clash_yaml`: `378.3 us -> 8.5 us`, `handle_request`: `456.7 us -> 11.0 us`, `render_config_json`: `195.8 us -> 5.5 us`) alongside hardened IPv6 URI/YAML formatting, control-char escaping, port `1..65535` validation, and self-referencing relay loop rejection.
4. **Bounded BlindVault & Tail-Seek Diagnostics** ([server/nodekit/local_vault.py](../server/nodekit/local_vault.py), [server/nodekit/local_diag.py](../server/nodekit/local_diag.py)): Capped pending vault requests at `max_requests=64` (HTTP 429) with ASCII control-char/CRLF rejection; added mtime/ino/size-cached EOF tail-seek log reading (`_tail_lines_from_eof`, ~17.7x faster on 5,000-line logs).
5. **Breathable Frame UX & Zero-Emoji Visual System** ([web/src/css/01-variables.css](../web/src/css/01-variables.css), [web/src/css/02-layout.css](../web/src/css/02-layout.css)): Unified 15%–20% desktop horizontal viewport frame tokens (`--frame-margin-x: clamp(20px, 16vw, 260px)`, collapsing to `20px` on mobile), strict 3-tier hierarchy (focal hero -> tabular operational data -> collapsed disclosures), uniform Lucide SVG icons, `novalidate` on all forms, and `0ms` reduced-motion compliance.

---

## 4. First-Principles Evaluation of Architectural Alternatives

### 4.1 SQLite WAL Control Plane vs Flat JSON + `flock`

* **Proposal**: Replace `nodes.json`, `settings.json`, `quota.json`, `traffic_stats.json`, and `jobs` with a single SQLite database (`control.db`, `PRAGMA journal_mode=WAL; synchronous=NORMAL; busy_timeout=5000`, file mode `0600`) using Python's built-in `sqlite3` module (still zero external dependencies).
* **Benefits**:
  * Real ACID transactions across node mutations, quota state, and job records (eliminates multi-file torn state).
  * Concurrent readers never block writers under WAL; `O(1)` indexed point updates instead of full-file rewrites.
  * Persistent job history and audit log survive `admin.service` restarts.
* **Trade-offs**:
  * Loses trivial `cat /opt/web-data/nodes.json` human debuggability (mitigated by a one-line `sqlite3` dump or `/api/backup` JSON export).
  * Requires an explicit `PRAGMA user_version` migration table and backup-via-`sqlite3.Connection.backup()` instead of raw file copy.
* **Verdict**: **High leverage, zero dependency cost.** Worth adopting in Phase 1 once node count exceeds ~25 or multi-process workers (e.g., separate cron/probe daemon + HTTP server) contend on state writes.

### 4.2 Pull-Based Signed Node Agent vs SSH Push

* **Proposal**: Run a minimal, stateless pull agent (a ~200-line Python or Go systemd timer/daemon) on each managed node that polls `GET /api/agent/desired?node=<id>` over HTTPS using a per-node Ed25519/HMAC-signed bearer token, verifies the HMAC provenance envelope locally ([server/nodekit/provenance.py](../server/nodekit/provenance.py)), validates via `sing-box check`, and atomically reloads.
* **Benefits**:
  * **Eliminates inbound SSH requirements** on managed nodes (works cleanly behind CGNAT, strict cloud firewalls, and ephemeral IP relays).
  * Continuous self-healing convergence (drift is corrected within 60s without central SSH fan-out).
  * Central control plane never holds or touches long-lived SSH private keys or passwords for routine ops.
* **Trade-offs**:
  * Adds a second moving part to upgrade and supervise on every node (bootstrap still requires initial SSH or one-shot `join_token.py` curl install).
  * Debugging a wedge where the agent itself fails to boot still falls back to SSH or cloud console.
* **Verdict**: **Strongest long-term reliability upgrade** for fleets >= 5 nodes or NAT-constrained relays. Keep SSH push as the zero-footprint bootstrap and break-glass path; evolve existing `join_token.py` into a pull-based reconciliation loop in Phase 2.

### 4.3 AI-Only Residential Split Routing vs All-Traffic Residential Tunnel

* **Proposal**: Offer a first-class **"AI-Only Residential Split"** mode on exit nodes alongside the existing **"All-Traffic Residential"** mode: route high-risk AI/antifraud domains (`openai.com`, `anthropic.com`, `claude.ai`, `gemini.google.com`, `perplexity.ai`, etc., via `sing-box` `rule_set` / `domain_suffix` + matching remote DoH tag) through the residential SOCKS5/HTTP outbound (strictly fail-closed with `block` on error), while general overseas web/CDN/media traffic exits directly via the VPS IP (or WARP).
* **Benefits**:
  * Cuts residential proxy bandwidth spend by **80%–95%** (streaming/updates stay on cheap VPS egress).
  * Cuts median latency for general browsing by eliminating an extra proxy hop.
  * Isolates blast radius: if the residential upstream goes down, AI endpoints fail closed (zero IP leak) while general browsing remains uninterrupted.
* **Trade-offs**:
  * Domain lists drift as AI providers add API/CDN/auth subdomains (e.g., `oaistatic.com`, `auth0.com`, `challenges.cloudflare.com`), risking split-IP correlation if an auth flow hits VPS IP while the API hits residential IP.
  * DNS resolution must remain strictly partitioned by route tag so AI domains never resolve via VPS-egress DoH (already proven feasible by Suite 6 DNS anti-leak tests in [scripts/verify_real_binaries.py](../scripts/verify_real_binaries.py)).
* **Verdict**: **Adopt as an opt-in exit policy** (defaulting to strict all-traffic residential when the user explicitly requests maximum IP uniformity, and AI-only split when optimizing cost/latency). Backed by a versioned domain/rule-set manifest and fail-closed leak tests.

### 4.4 SSE / WebSocket State Push vs 3-Second Polling

* **Proposal**: Replace the 3-second `setInterval` poll in [web/src/js/05-state-sync.js](../web/src/js/05-state-sync.js) with a single **Server-Sent Events (SSE)** stream (`GET /api/events`) carrying `status`, `job_progress`, and `quota` delta frames, with automatic exponential-backoff reconnect and `EventSource` fallback to polling.
* **Benefits**:
  * Sub-100 ms UI feedback for async jobs (install, probe, repair, reconcile) instead of 0–3 s poll jitter.
  * Zero idle HTTP traffic when nothing changes; dramatically lower mobile radio wakeups.
  * Simpler than WebSockets: standard HTTP/1.1 & HTTP/2 over Caddy, automatic browser reconnection, no bidirectional framing complexity.
* **Trade-offs**:
  * Under Python `ThreadingHTTPServer`, each open SSE stream holds one OS thread; 10 open browser tabs = 10 pinned threads. Requires either capping concurrent SSE subscribers (e.g., 16) or moving `admin.py` to `asyncio` (stdlib `asyncio.start_server` or lightweight ASGI).
  * Caddy reverse proxy requires `flush_interval -1` on `/api/events` to avoid response buffering.
* **Verdict**: **Prefer SSE over WebSockets**, but only after migrating `admin.py` HTTP serving to `asyncio` (or bounding SSE threads to <= 16 with automatic fallback to 10s polling). Do **not** add WebSockets: control-plane mutations remain cleaner and easier to CSRF-guard as idempotent HTTP `POST`s.

### 4.5 Build-Time CSS `@layer` & Component Contracts vs String Concatenation

* **Proposal**: Keep zero-npm Python synthesis in [scripts/build_web.py](../scripts/build_web.py), but formalize two lightweight contracts:
  1. Wrap synthesized CSS in explicit `@layer reset, tokens, layout, components, utilities;` so specificity wars cannot recur as surfaces evolve.
  2. Introduce a tiny declarative `web/src/manifest.json` defining page templates, required DOM IDs, i18n keys, and tombstone selectors, checked at build time by `build_web.py --check` and [scripts/lint_repo_invariants.py](../scripts/lint_repo_invariants.py).
* **Benefits**:
  * Preserves sub-25 ms zero-Node builds and single-file offline HTML delivery.
  * Eliminates silent CSS specificity regressions and HTML/JS selector drift at build time rather than runtime.
* **Trade-offs**:
  * `@layer` requires modern browsers (Safari 15.4+, Chrome 99+, Firefox 97+), which already matches the baseline required by `<dialog>`, `[popover]`, and `svh`/`clamp()`.
* **Verdict**: **Adopt immediately in Phase 1** — near-zero complexity, high long-term maintainability.

---

## 5. Pragmatic Phased Evolution Roadmap

Every phase preserves **single-VPS, zero-external-service deployability** (`python3` stdlib + `caddy` + `sing-box`) and keeps all 13 static/AST invariants in [scripts/lint_repo_invariants.py](../scripts/lint_repo_invariants.py) passing.

| Phase | Trigger Threshold | Concrete Deliverables | Rollback / Escape Hatch |
| :--- | :--- | :--- | :--- |
| **Phase 0 (Current Release)** | Active now (1–15 nodes, 1–3 operators) | Thread-safe cached `AtomicJsonStore`, raw-bytes snapshots, O(1) fingerprint subscription/template caches, bounded vault/jobs, EOF tail-seek logs, 15%–20% breathable frame UX. | Baseline stable release. |
| **Phase 1 (Control-Plane & CSS Foundations)** | >15 nodes, multi-process state contention, or >3 UI surfaces | 1) Migrate `/opt/web-data/*.json` to stdlib `sqlite3` WAL (`control.db`, `0600`) with `/api/backup` JSON compatibility; 2) Add `@layer` cascade ordering + `web/src/manifest.json` contract check in [scripts/build_web.py](../scripts/build_web.py); 3) Add opt-in **AI-Only Residential Split** outbound policy with DNS-partitioned leak verification. | Auto-export `nodes.json`/`settings.json` snapshot on every SQLite commit during transition window. |
| **Phase 2 (Event-Driven Runtime & Pull Agent)** | >=5 managed nodes, NAT/firewalled relays, or frequent async jobs | 1) Port `server/admin.py` HTTP loop to stdlib `asyncio` and add `GET /api/events` SSE stream (keeping 10s poll fallback); 2) Evolve [server/nodekit/join_token.py](../server/nodekit/join_token.py) into a pull-based signed desired-state agent (`systemd` timer + HMAC provenance verification). | Feature-flag `OWNLINE_USE_SSE=0` reverts to polling; SSH push remains intact as break-glass transport. |
| **Phase 3 (Multi-Region Resilience)** | Multi-operator or high-availability control plane | Active-passive control-plane standby via Litestream/WAL snapshot replication to encrypted object storage + signed subscription mirror on edge CDN. | Single-VPS restore from encrypted PBKDF2 + AES-256-GCM backup bundle. |

---

## 6. Architectural Redlines (Non-Negotiable Across All Phases)

1. **Zero plaintext credentials at rest or in prompts**: Cloud keys, SSH passwords/private keys, and backup passphrases remain memory-only (`BlindVault`) and are never serialized to SQLite, JSON, logs, or AI handoff prompts.
2. **Fail-closed data plane**: Residential proxy outages or UDP-over-SOCKS5 mismatches must drop traffic rather than silently falling back to the VPS native IP.
3. **Provenance before lifecycle mutation**: No `sing-box` or `caddy` restart/stop may execute without HMAC provenance verification ([server/nodekit/provenance.py](../server/nodekit/provenance.py)).
4. **Zero-dependency single-VPS deployability**: Never require Docker, Redis, PostgreSQL, or Node.js on the target VPS to install, run, or upgrade OwnLine.
