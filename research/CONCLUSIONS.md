# Network Research & Conclusions (Central Index)

This directory (`research/`) is the persistent knowledge base for OwnLine networking research, live speed/routing measurements, academic papers/RFCs, and GitHub project evaluations. All durable findings and prioritized engineering decisions are consolidated here.

> Hygiene rule: Keep zero emojis, verify relative markdown links, and record dates + exact measurement conditions for every benchmark.

---

## 1. Knowledge Base Layout

| File | Purpose |
| :--- | :--- |
| [CONCLUSIONS.md](CONCLUSIONS.md) | Consolidated conclusions, live Oregon + Webshare diagnosis, and prioritized roadmap (this file) |
| [papers/README.md](papers/README.md) | Paper/RFC catalog, reading template, and quick-reference table (19 entries) |
| [papers/01-network-transport-and-residential-proxy.md](papers/01-network-transport-and-residential-proxy.md) | Deep notes on congestion control, TCP meltdown, split-TCP/PEPs, QUIC/MASQUE, GFW detection, residential proxies, and ECS/CDN triangle routing |
| [papers/02-architecture-and-control-plane.md](papers/02-architecture-and-control-plane.md) | Deep notes on DeepSeek Cordis (`arXiv:2608.25512`), Borg/Kubernetes declarative reconciliation, Out of the Tar Pit, and APoSD |
| [github-projects/01-proxy-transport-and-diagnostics.md](github-projects/01-proxy-transport-and-diagnostics.md) | Evaluation of 12 open-source proxy, congestion-control, and diagnostic repositories and how each maps to OwnLine |
| [github-projects/02-self-hosted-vpn-and-control-planes.md](github-projects/02-self-hosted-vpn-and-control-planes.md) | Comparison of 8 mature composability, control-plane, and self-hosted VPN repositories (Cordis, Caddy, Tailscale/Headscale, Outline, Amnezia, S-UI/3x-ui, Marzban/Remnawave, Komari) |

---

## 2. General Network Bottleneck Taxonomy (Personal Proxy + Residential-IP Chain)

For a chain of `Client -> Local Proxy -> VPS (Oregon) -> Residential/ISP Proxy (Webshare) -> Target`, perceived "throttling" or slowness comes from 7 distinct layers:

1. **Cross-border transit & evening packet loss (Layer 3 / peering)**: Shared CN-to-US links (163/4837/CMI) experience congestion bursts and random loss. Under Mathis' Square Root Law, even `1%` loss at `200 ms` RTT caps standard loss-based TCP (Reno/CUBIC) dramatically.
2. **VPS kernel, socket buffers & bufferbloat**: Default `cubic`, missing `fq` qdisc, or undersized `rmem_max` / `wmem_max` / `tcp_rmem` / `tcp_wmem` prevent filling the Bandwidth-Delay Product (`BDP = BW * RTT`). Oversized FIFO buffers cause queueing delay spikes (bufferbloat).
3. **Transport protocol & congestion control mismatch**: `TCP-over-TCP` meltdown (outer and inner retransmission timers racing), TLS-in-TLS framing overhead, or mis-tuned Hysteria 2 Brutal (`up_mbps` / `down_mbps` either starving or flooding the real bottleneck).
4. **Residential / ISP proxy chaining & triangle routing**: Commercial static/residential ISP proxies frequently run backhaul architecture (`VPS -> Entry/Superproxy -> Backhaul -> ISP Gateway -> Egress`). Crossing the continental US adds `~60-230 ms` extra RTT per hop and slashes single-stream TCP throughput.
5. **DNS resolution, ECS & CDN mapping mismatch**: In OwnLine fail-closed ISP mode, `dns` uses DoH via `isp-out` without EDNS Client Subnet alignment to the user or VPS location, so CDNs steer traffic to PoPs near the ISP backhaul exit (e.g., US East `EWR`) instead of US West (`SJC`/`LAX`/`SEA`).
6. **UDP / HTTP/3 blocking & cold-start amplification**: When `isp.UDP` is `false` (or HTTP proxy type is used), OwnLine rejects outbound UDP (`go/internal/render/render.go`), forcing browsers off HTTP/3 (QUIC) back onto TCP+TLS over a high-RTT chain where every cold request pays multiple RTTs.
7. **Shared IP reputation, Fair Usage throttling & rate limits (`HTTP 429`)**: Commercial ISP proxies impose per-IP/plan burst throttling (Webshare documents 10 TB FUP sliding to 100 Mbps and down to 10 Kbps for heavy abuse) and share egress IPs with other users, triggering CDN `HTTP 429` or connection drops during parallel bursts.

---

## 3. Live Diagnosis: Oregon VPS + Webshare (`2026-12-29`)

### 3.1 Observed Topology & Egress Identity

- Local macOS system proxy: `127.0.0.1:1082` (HTTP/HTTPS, active during benchmark).
- Egress IP: `168.158.184.163` (`AS20012 Interworks Networking Services`, geolocation `Mesa, Arizona, US`).
- Cloudflare PoP (`speed.cloudflare.com/cdn-cgi/trace`): **`colo=EWR` (Newark, NJ — US East Coast)**.
- Direct local TCP handshake latency to `43.153.56.137`, `136.67.3.190`, and `168.158.184.163` returned `~0.14-0.52 ms` (local TUN/virtual interface interception), so true end-to-end RTT was isolated via warm HTTP keep-alive requests inside the proxy tunnel.

**Hypothesis (unverified from a single vantage)**: Even though the VPS is in **Oregon (US West)** and the IP geo-label is **Mesa, AZ (US Southwest)**, Cloudflare returned **`colo=EWR` (Newark, NJ — US East)** while both `ipinfo.io` and `speed.cloudflare.com` exited through `168.158.184.163` via `127.0.0.1:1082`. This observation is consistent with global fail-closed ISP mode (`ai_only = false`) routing traffic through an east-coast exit PoP, though active client selection and live server-side config must be verified independently on the VPS.

### 3.2 Measured Benchmark Evidence (`2026-12-29`, via `127.0.0.1:1082`)

| Test | Payload / Streams | Cold TLS | TTFB | Total Time | Avg Throughput | Post-TTFB Avg | Notes |
| :--- | :--- | ---: | ---: | ---: | ---: | ---: | :--- |
| Reused-conn 1-RTT (`speed.cloudflare.com`) | 4 sequential `1 B` reqs | `0 ms` (reused) | `400-417 ms` | `0.400-0.417 s` | - | - | Reused-conn HTTP TTFB ~`406 ms` via local proxy |
| Cold HTTPS 1-RTT (`speed.cloudflare.com`) | `1 B` | `1.618 s` | `2.269 s` | `2.269 s` | - | - | `5.6x` warm RTT (DNS + SOCKS5 + TLS) |
| Single-stream Download (`speed.cloudflare.com`) | `25 MB` | `1.810 s` | `2.545 s` | `8.286 s` | `24.1 Mbps` | `34.8 Mbps` | `3.02 MB/s` avg |
| Single-stream Download (`speed.cloudflare.com`) | `50 MB` | `1.656 s` | `2.268 s` | `10.80 s` | `37.0 Mbps` | `46.9 Mbps` | Larger transfer amortizes cold start |
| Single-stream Upload (`speed.cloudflare.com`) | `10 MB` | - | `2.118 s` | `5.192 s` | `16.1 Mbps` | `26.0 Mbps` | `2.02 MB/s` avg |
| GitHub Release Download (with redirect) | `8.10 MB` | `3.959 s` | `5.676 s` | `9.184 s` | `7.1 Mbps` | `18.5 Mbps` | Redirect doubles cold handshake tax |
| CacheFly US Single-stream | `20.97 MB` | `1.787 s` | `2.209 s` | `15.799 s` | `10.6 Mbps` | `12.3 Mbps` | Route-dependent single-flow limit |
| Hetzner Ashburn, **US East** | `20.97 MB` | `2.008 s` | `2.788 s` | `7.073 s` | `23.7 Mbps` | `39.2 Mbps` | Faster than Oregon despite OR VPS |
| Hetzner Hillsboro, **Oregon (US West)** | `20.97 MB` | `1.779 s` | `2.623 s` | `7.736 s` | `21.7 Mbps` | `32.8 Mbps` | Path divergence observation (slower than Ashburn) |
| 4-stream Parallel (`speed.cloudflare.com`) | `4 x 25 MB` (`100 MB`) | `1.70-1.81 s` | `2.17-2.36 s` | `12.18 s` | `65.7 Mbps` | `~79.9 Mbps` | Scaling proves VPS is not capped at 20 Mbps |
| 4-stream Parallel (`CacheFly`) | `4 x 10.5 MB` (`41.9 MB`) | - | `2.47-2.56 s` | `7.42 s` | `45.2 Mbps` | `~68.1 Mbps` | `11.3-12.3 Mbps` per stream |
| 4-stream Parallel (`Hetzner Hillsboro OR`) | `4 x 10.5 MB` | - | `2.31-2.80 s` | `6.93 s` | `24.2 Mbps` | - | **2/4 streams returned `HTTP 429`** |
| 8-stream Parallel (`speed.cloudflare.com`) | `8 x 15 MB` (`120 MB`) | - | - | `2.61 s` | `0.00 Mbps` | - | Immediate drop/throttle right after 100 MB burst |
| 8-stream Small Probe (`speed.cloudflare.com`) | `8 x 100 KB` | - | - | `2.83-2.96 s` | - | - | All 8 returned `HTTP 200` (payload burst limit) |

### 3.3 Working Hypotheses (Pending Same-Vantage Verification)

Observed 4-stream parallel scaling through the full chain reached **`~80 Mbps` post-TTFB average** (`65.7 Mbps` wall-clock including cold start), which suggests the path is **not** hard-capped at `10-20 Mbps` at the time of testing. The perceived slowness is hypothesized to stem from four compounding factors (to be confirmed with same-vantage direct vs ISP A/B measurements on the Oregon VPS itself):

1. **Global Fail-Closed ISP (`ai_only = false`) + Cross-US Path Divergence**: General traffic exiting via `EWR` instead of a US West PoP adds latency. Hetzner Ashburn outperforming Hetzner Hillsboro is consistent with cross-US hair-pinning, but does not independently expose Webshare's internal backhaul topology.
2. **High End-to-End RTT (`~406 ms` via local proxy) & Cold-Start Tax (`2.2-5.7 s`)**: New connections through the chain pay proxy setup, DNS (when uncached/un-prefetched), and TLS handshakes over higher RTT, dragging down short transfers and single-flow TCP ramp-up.
3. **UDP / HTTP/3 Rejection**: In `go/internal/render/render.go`, when `isp.UDP` is `false` in global mode, outbound UDP is rejected, preventing HTTP/3 (QUIC) on general traffic.
4. **Possible Burst Throttling & Rate Limiting (`HTTP 429`)**: An 8-stream `15 MB` burst dropping to `0 B` after a `100 MB` download and 2/4 Hetzner streams returning `HTTP 429` are consistent with burst throttling or shared-IP rate limiting, though CDN/target policies cannot be isolated from a single sample.

---

## 4. Prioritized Action Roadmap for OwnLine

### P0 — Immediate (Implemented in OwnLine; Live Verification Pending)
1. **Switch Oregon ISP mode to `AIOnly: true`** (`go/internal/render/render.go`): Only AI domains (matched by domain/SNI; bare-IP flows fall through to `direct`) traverse Webshare (`isp-out`). Acceptance targets after live switch: lower warm RTT toward normal CN-US direct latency (target range `~160-200 ms`, to be measured), lower cold TTFB, verify HTTP/3 (UDP) recovery on non-AI Clash/sing-box traffic, and check whether `HTTP 429` drops.
2. **Re-select Webshare egress only if global residential IP is required**: Pick a dedicated/static US West endpoint (CA/OR/WA) whose Cloudflare trace reports `colo=SJC`, `LAX`, or `SEA` rather than `EWR`.

### P1 — Diagnostic Scope & Engineering Roadmap
1. **Diagnostic Status by Vantage (Current vs Planned)**:
   - *Implemented (`POST /api/node/diagnose`)*: Master-side TCP reachability, direct/ISP HTTP egress probe (`colo`, cold TTFB, reused-connection TTFB, post-TTFB average Mbps), and executing-host kernel sysctl defaults. For remote nodes, this reflects the **master** vantage, not the remote VPS.
   - *Planned*: Target-host remote agent probe executing direct/ISP A/B benchmarks and kernel checks on the remote VPS itself.
   - *Planned*: Client-side probe measuring true `Client -> VPS` RTT and packet loss.
2. **Remote Kernel Tuning Verification**: Verify `99-ownline-net.conf` (`fq` + `bbr` + `16 MB` buffers in `go/internal/sshkit/net_tuning.go`) is actually active on remote nodes (`sysctl net.ipv4.tcp_congestion_control net.core.default_qdisc`). Note: `net_tuning.go` currently applies silently on error (`|| true`), and `/proc/sys` reflects system defaults rather than per-socket congestion control.
3. **Default ISP UX to `AIOnly` & Evaluate UDP Probe**: Default new residential ISP bindings to `AIOnly: true` in the UI with explicit latency and domain-matching tradeoff copy; optionally probe whether the configured SOCKS5 ISP supports `UDP ASSOCIATE` before disabling UDP unconditionally.
4. **Tune Hysteria 2 `up_mbps` / `down_mbps`**: Current defaults in `go/internal/render/render.go` (`200/500 Mbps` server, `100/300 Mbps` Clash) should be matched closer to the measured real bottleneck to prevent Brutal from inducing bufferbloat or packet loss spikes.

### P2 — Medium-Term Transport Evolution
1. **Compare `Hysteria 2` (tuned Brutal) vs `VLESS Reality` + BBRv3 / `tcp-brutal`** on evening peak CN-US transit (high random loss window).
2. **Track MASQUE (`RFC 9298` / `RFC 9484`) and Split-Connection research** (`USENIX ATC 2025`, `NSDI 2024`, `CoNEXT 2026`) for future encrypted-proxy latency and loss-recovery improvements without breaking end-to-end security.
3. **Keep an eye on GFW passive entropy/framing research** (`USENIX Security 2023`) to avoid introducing detectable fixed-rate or uniform-entropy regressions.

---

## 5. Architecture & Control-Plane Simplification Conclusions (`2027-01-02`)

### 5.1 Measured Codebase Baseline (`main @ 5c7653c`)

- Total non-test production code: **`49,708` LOC** across 19 internal Go packages, 3 Go binaries (`ownlined`, `ownline`, `ownline-setup`), embedded Preact 10 SPA, and build/lint scripts:
  - Server panel core (`ownlined` + Dashboard UI): **`29,841` LOC (60%)**
  - Local installer / CLI / agent / blind vault / skill registry: **`11,322` LOC (23%)**
  - Shared cross-host/cloud/contracts/SDK: **`5,651` LOC (11%)**
  - Scripts & deploy glue: **`2,894` LOC (6%)**
- Structural complexity centers verified in source:
  - Two inverted dependency edges: `internal/installer -> internal/httpapi` and `internal/agent -> internal/localsetup`.
  - Oversized hub packages: `internal/httpapi` (`10,875` LOC, fan-out 10, 42 `Server` fields, 6 manual `FileMeta` caches) and `localsetup` + `agent` + `ownlinecli` (`8,902` LOC with callback inversion and an 80-line 1:1 mirror adapter).
  - Four SSOT fractures: 14-file hardcoded version scatter, 3 redaction implementations (`localsetup/diag.go` missing `AKID`, `vless://`, `socks5://`, `host:port:user:pass`), UX outcome enum drift (`6` vs `9`), and dual `traffic_local.json` writes.

### 5.2 Four Converging Architectural Lessons

1. **Revertible Effects + Make-Before-Break** ([Cordis `arXiv:2608.25512`](papers/02-architecture-and-control-plane.md) + `caddyserver/caddy`): Replace duplicated ad-hoc rollback branches with one minimal `ApplyTxn` primitive (`Prepare -> Validate -> AtomicSwap -> Verify -> ReverseRollback`) shared by local master and remote edge agents.
2. **Declarative Pull over Imperative SSH Push** (Borg/Kubernetes + `tailscale/tailscale` / `headscale` + `komari`): Extend the existing authenticated `POST /join/agent/heartbeat` protocol with optional `config_pull_v1` so remote nodes pull desired config, converge locally, and report `applied_sha`. Retire daily SSH shell-push scripts and cached SSH passwords once the fleet upgrades.
3. **Strict 0-to-1 Bootstrap vs Daily Operations Separation** (`outline-server` + `amnezia-client`): Keep `OwnLine-Setup` strictly focused on safe beginner cold-start provisioning; keep daily operations, billing, and diagnostics exclusively in the Web panel.
4. **Compress to 5 Deep Acyclic Modules** (APoSD + *Out of the Tar Pit* + `s-ui`/`3x-ui`): Instead of splitting 19 packages into 23 smaller ones, eliminate shallow wrappers and consolidate toward 5 deep unidirectional modules (`core`, `ops`, `panel`, `setup`, `nodeagent`) backed by single-source `VERSION`, `redact`, and `ux-schema` contracts.

### 5.3 Execution Blueprint

Full zero-downtime phased design (frozen wire/disk schemas, mixed-fleet compatibility, verification gates, and rollback plan): [../docs/plans/2027-01-02-zero-downtime-architecture-simplification.md](../docs/plans/2027-01-02-zero-downtime-architecture-simplification.md).
