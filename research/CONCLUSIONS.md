# Network Research & Conclusions (Central Index)

This directory (`research/`) is the persistent knowledge base for OwnLine networking research, live speed/routing measurements, academic papers/RFCs, and GitHub project evaluations. All durable findings and prioritized engineering decisions are consolidated here.

> Hygiene rule: Keep zero emojis, verify relative markdown links, and record dates + exact measurement conditions for every benchmark.

---

## 1. Knowledge Base Layout

| File | Purpose |
| :--- | :--- |
| [CONCLUSIONS.md](CONCLUSIONS.md) | Consolidated conclusions, live Oregon + Webshare diagnosis, and prioritized roadmap (this file) |
| [papers/README.md](papers/README.md) | Paper/RFC catalog, reading template, and quick-reference table (15 entries) |
| [papers/01-network-transport-and-residential-proxy.md](papers/01-network-transport-and-residential-proxy.md) | Deep notes on congestion control, TCP meltdown, split-TCP/PEPs, QUIC/MASQUE, GFW detection, residential proxies, and ECS/CDN triangle routing |
| [github-projects/01-proxy-transport-and-diagnostics.md](github-projects/01-proxy-transport-and-diagnostics.md) | Evaluation of 12 open-source proxy, congestion-control, and diagnostic repositories and how each maps to OwnLine |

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

**Key structural proof**: Even though the VPS is in **Oregon (US West)** and the IP geo-label is **Mesa, AZ (US Southwest)**, Cloudflare serves egress traffic from **`EWR` (Newark, NJ — US East)**. Because both `ipinfo.io` and `speed.cloudflare.com` (non-AI domains) exited through `168.158.184.163`, Oregon is currently running **Global Fail-Closed ISP mode (`ai_only = false`)**, sending all everyday traffic through the Webshare cross-US backhaul.

### 3.2 Measured Benchmark Evidence (`2026-12-29`, via `127.0.0.1:1082`)

| Test | Payload / Streams | Cold TLS | TTFB | Total Time | Avg Throughput | Post-TTFB Steady | Notes |
| :--- | :--- | ---: | ---: | ---: | ---: | ---: | :--- |
| Warm Keep-Alive 1-RTT (`speed.cloudflare.com`) | 4 sequential `1 B` reqs | `0 ms` (reused) | `400-417 ms` | `0.400-0.417 s` | - | - | Baseline end-to-end RTT ~`406 ms` |
| Cold HTTPS 1-RTT (`speed.cloudflare.com`) | `1 B` | `1.618 s` | `2.269 s` | `2.269 s` | - | - | `5.6x` warm RTT (DNS + SOCKS5 + TLS) |
| Single-stream Download (`speed.cloudflare.com`) | `25 MB` | `1.810 s` | `2.545 s` | `8.286 s` | `24.1 Mbps` | `34.8 Mbps` | `3.02 MB/s` avg |
| Single-stream Download (`speed.cloudflare.com`) | `50 MB` | `1.656 s` | `2.268 s` | `10.80 s` | `37.0 Mbps` | `46.9 Mbps` | Larger transfer amortizes cold start |
| Single-stream Upload (`speed.cloudflare.com`) | `10 MB` | - | `2.118 s` | `5.192 s` | `16.1 Mbps` | `26.0 Mbps` | `2.02 MB/s` avg |
| GitHub Release Download (with redirect) | `8.10 MB` | `3.959 s` | `5.676 s` | `9.184 s` | `7.1 Mbps` | `18.5 Mbps` | Redirect doubles cold handshake tax |
| CacheFly US Single-stream | `20.97 MB` | `1.787 s` | `2.209 s` | `15.799 s` | `10.6 Mbps` | `12.3 Mbps` | Route-dependent single-flow limit |
| Hetzner Ashburn, **US East** | `20.97 MB` | `2.008 s` | `2.788 s` | `7.073 s` | `23.7 Mbps` | `39.2 Mbps` | Faster than Oregon despite OR VPS |
| Hetzner Hillsboro, **Oregon (US West)** | `20.97 MB` | `1.779 s` | `2.623 s` | `7.736 s` | `21.7 Mbps` | `32.8 Mbps` | Hair-pinning proof (`OR -> EWR -> OR`) |
| 4-stream Parallel (`speed.cloudflare.com`) | `4 x 25 MB` (`100 MB`) | `1.70-1.81 s` | `2.17-2.36 s` | `12.18 s` | `65.7 Mbps` | `~79.9 Mbps` | Scaling proves VPS is not capped at 20 Mbps |
| 4-stream Parallel (`CacheFly`) | `4 x 10.5 MB` (`41.9 MB`) | - | `2.47-2.56 s` | `7.42 s` | `45.2 Mbps` | `~68.1 Mbps` | `11.3-12.3 Mbps` per stream |
| 4-stream Parallel (`Hetzner Hillsboro OR`) | `4 x 10.5 MB` | - | `2.31-2.80 s` | `6.93 s` | `24.2 Mbps` | - | **2/4 streams returned `HTTP 429`** |
| 8-stream Parallel (`speed.cloudflare.com`) | `8 x 15 MB` (`120 MB`) | - | - | `2.61 s` | `0.00 Mbps` | - | Immediate drop/throttle right after 100 MB burst |
| 8-stream Small Probe (`speed.cloudflare.com`) | `8 x 100 KB` | - | - | `2.83-2.96 s` | - | - | All 8 returned `HTTP 200` (payload burst limit) |

### 3.3 Root Cause Verdict

The Oregon VPS NIC is **not** hard-capped at `10-20 Mbps`. Evidence: 4 parallel streams through the full chain reached **`~80 Mbps` steady-state** (`65.7 Mbps` wall-clock including cold start). Instead, the perceived "throttling" is caused by four compounding factors in the **Oregon -> Webshare** leg:

1. **Global Fail-Closed ISP (`ai_only = false`) + Cross-US Triangle Routing**: All traffic takes `Client -> Oregon -> Webshare backhaul -> EWR (US East) -> Target`. Hetzner Ashburn (US East) beating Hetzner Hillsboro (Oregon) directly confirms cross-US hair-pinning.
2. **High RTT (`~406 ms`) & Cold-Start Amplification (`2.2-5.7 s`)**: Every new connection pays DoH over `isp-out`, SOCKS5 setup, and TLS over `~406 ms` RTT, severely dragging down short transfers, browsing, and GitHub redirects while capping single-flow TCP ramp-up.
3. **UDP / HTTP/3 Rejection**: In `go/internal/render/render.go`, when `isp.UDP` is `false`, outbound UDP is rejected, disabling HTTP/3 (QUIC) and forcing browsers onto TCP+TLS head-of-line blocking over the `406 ms` path.
4. **Webshare Shared IP Burst Throttling & Reputation (`HTTP 429`)**: Immediately after a `100 MB` 4-stream download, an 8-stream `15 MB` burst dropped to `0 B`, while Hetzner rate-limited 2/4 streams with `HTTP 429` due to shared egress IP reputation.

---

## 4. Prioritized Action Roadmap for OwnLine

### P0 — Immediate (Already Implemented in OwnLine)
1. **Switch Oregon ISP mode to `AIOnly: true`** (`go/internal/render/render.go`): Only AI domains traverse Webshare (`isp-out`); general web, GitHub, video, and CDN traffic exit directly from Oregon (`direct`). Expected impact: cut warm RTT from `~406 ms` to normal CN-US direct (`~160-200 ms`), cut cold TTFB ~`3-4x`, restore HTTP/3 (QUIC/UDP), and avoid Webshare FUP / `HTTP 429` on everyday downloads.
2. **Re-select Webshare egress only if global residential IP is required**: Pick a dedicated/static US West endpoint (CA/OR/WA) whose Cloudflare trace reports `colo=SJC`, `LAX`, or `SEA` rather than `EWR`.

### P1 — Short-Term Engineering Improvements
1. **3-Leg Automated Diagnostic (CLI / Panel)**: Add a read-only A/B benchmark separating: (a) `Client -> VPS` RTT/loss, (b) `VPS direct -> Target` speed/colo, and (c) `VPS -> ISP proxy -> Target` speed/colo/`HTTP 429` status. This instantly distinguishes VPS limits from ISP-proxy limits.
2. **Remote Kernel Tuning Verification**: Verify `99-ownline-net.conf` (`fq` + `bbr` + `16 MB` buffers in `go/internal/sshkit/net_tuning.go`) is actually active on remote nodes (`sysctl net.ipv4.tcp_congestion_control net.core.default_qdisc`). Note: `net_tuning.go` currently applies silently on error (`|| true`).
3. **Default ISP UX to `AIOnly` & Evaluate UDP Probe**: Default new residential ISP bindings to `AIOnly: true` in the UI with explicit latency tradeoff copy; optionally probe whether the configured SOCKS5 ISP supports `UDP ASSOCIATE` before disabling UDP unconditionally.
4. **Tune Hysteria 2 `up_mbps` / `down_mbps`**: Current defaults in `go/internal/render/render.go` (`200/500 Mbps` server, `100/300 Mbps` Clash) should be matched closer to the measured real bottleneck to prevent Brutal from inducing bufferbloat or packet loss spikes.

### P2 — Medium-Term Transport Evolution
1. **Compare `Hysteria 2` (tuned Brutal) vs `VLESS Reality` + BBRv3 / `tcp-brutal`** on evening peak CN-US transit (high random loss window).
2. **Track MASQUE (`RFC 9298` / `RFC 9484`) and Split-Connection research** (`USENIX ATC 2025`, `NSDI 2024`, `CoNEXT 2026`) for future encrypted-proxy latency and loss-recovery improvements without breaking end-to-end security.
3. **Keep an eye on GFW passive entropy/framing research** (`USENIX Security 2023`) to avoid introducing detectable fixed-rate or uniform-entropy regressions.
