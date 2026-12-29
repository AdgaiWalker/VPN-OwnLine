# Open-Source GitHub Projects: Proxy Transport, CC & Diagnostics

Curated benchmark of 12 GitHub repositories relevant to OwnLine's networking stack, high-latency optimization, and residential-proxy diagnostics. Consolidated conclusions live in [../CONCLUSIONS.md](../CONCLUSIONS.md).

## Quick Comparison Matrix

| Repository | Language | Primary Role | Already Used in OwnLine? | Adopt / Track Verdict |
| :--- | :--- | :--- | :--- | :--- |
| [SagerNet/sing-box](https://github.com/SagerNet/sing-box) | Go | Universal proxy core (VLESS, Hy2, routing, DNS) | Yes (core data plane) | Keep; optimize `AIOnly` default & UDP/DNS rules |
| [XTLS/Xray-core](https://github.com/XTLS/Xray-core) | Go | VLESS + REALITY + XTLS-Vision reference | Protocol compat | Reference for REALITY/Vision updates |
| [apernet/hysteria](https://github.com/apernet/hysteria) | Go | Hysteria 2 (QUIC + Brutal CC + Salamander) | Yes (via sing-box) | Tune `up_mbps`/`down_mbps` to measured bottleneck |
| [apernet/tcp-brutal](https://github.com/apernet/tcp-brutal) | C (Linux kmod) | Fixed-rate Brutal CC ported to Linux TCP | No | Optional experiment only; avoid by default (kernel taint + fingerprint) |
| [google/bbr](https://github.com/google/bbr) | C (Linux kernel) | BBRv3 congestion control | BBRv1 via `net_tuning.go` | Track distro kernel inclusion; verify BBR actually enabled |
| [quic-go/quic-go](https://github.com/quic-go/quic-go) | Go | Pure-Go QUIC + HTTP/3 engine | Indirect (via sing-box) | Keep sing-box updated for flow-control & ACK fixes |
| [quic-go/connect-ip-go](https://github.com/quic-go/connect-ip-go) | Go | MASQUE `CONNECT-IP` (RFC 9484) | No | Track for future standards-based L3/UDP tunneling |
| [Diniboy1123/usque](https://github.com/Diniboy1123/usque) | Go | Open-source WARP MASQUE client | No | Candidate benchmark vs WireGuard-based WARP |
| [daeuniverse/dae](https://github.com/daeuniverse/dae) | Go + eBPF | High-throughput Linux transparent proxy | No | Reference for low-overhead routing/sniffing ideas |
| [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) | Go | Clash Meta client core | Subscription target | Maintain Clash YAML parity (`up`/`down`, `udp`) |
| [nxtrace/NTrace-core](https://github.com/nxtrace/NTrace-core) | Go | Visual TCP/UDP/ICMP traceroute + ASN/GeoIP | No | Top pick for diagnosing CN-US & OR-Webshare hops |
| [esnet/iperf](https://github.com/esnet/iperf) | C | Active TCP/UDP bandwidth & loss testing | No | Use for isolating raw VPS NIC vs ISP-proxy caps |

---

## Detailed Notes & OwnLine Fit

### 1. `SagerNet/sing-box`
- **Role**: OwnLine's server data plane (`go/internal/render/render.go`).
- **Strengths**: Clean unified config schema supporting VLESS Reality, Hysteria 2, DoH with `detour`, and fail-closed routing without deprecated `block` outbounds.
- **Current OwnLine Gap**: Fail-closed ISP mode (`ai_only = false`) routes *all* traffic and DNS through `isp-out` and drops all UDP when `isp.UDP == false`. Switching Oregon to `AIOnly: true` immediately keeps non-AI traffic on fast direct Oregon egress while keeping AI traffic strictly on the residential IP.

### 2. `XTLS/Xray-core`
- **Role**: Reference implementation for `VLESS + REALITY + XTLS-Vision`.
- **Why it matters**: Mitigates TLS-in-TLS detection and aligns with the USENIX Security 2023 GFW exemption heuristics (authentic TLS ClientHello framing). Track Vision/REALITY compatibility fixes when upgrading sing-box.

### 3. `apernet/hysteria` (Hysteria 2 + Brutal)
- **Role**: QUIC/UDP transport using fixed-rate **Brutal** congestion control that compensates for measured packet loss instead of halving `cwnd`.
- **Critical Tuning Rule**: `up_mbps` and `down_mbps` must closely match the *actual* bottleneck bandwidth. Setting `200/500 Mbps` (OwnLine's current sing-box default) on a congested or throttled path creates bufferbloat, packet drops, and avoidable ISP policing.
- **Caveat**: Fixed-rate non-backing-off flows carry behavioral fingerprints on heavily monitored links (prefer fallback to VLESS Reality when UDP is throttled).

### 4. `apernet/tcp-brutal`
- **Role**: Linux kernel module porting Brutal congestion control to standard TCP.
- **Verdict for OwnLine**: **Do not enable by default**. Requires out-of-tree DKMS/kernel module builds (breaks minimal pure-Go reproducibility and cloud kernel upgrades) and increases detection risk vs standard BBR.

### 5. `google/bbr` (BBRv3)
- **Role**: Upstream Linux congestion control tree for BBRv3.
- **Verdict for OwnLine**: OwnLine already enables kernel `tcp_bbr` + `fq` in `go/internal/sshkit/net_tuning.go` and `go/internal/installer/installer.go`. Ensure diagnostics report the active `net.ipv4.tcp_congestion_control`, `net.core.default_qdisc`, and `rmem_max`/`wmem_max` so silently skipped tuning is never invisible.

### 6. `quic-go/quic-go` & `quic-go/connect-ip-go`
- **Role**: Core Go QUIC stack powering Hysteria 2 / sing-box, plus RFC 9484 `CONNECT-IP` (MASQUE) implementation.
- **Verdict for OwnLine**: Keep sing-box current to inherit `quic-go` flow-control/ACK improvements; track `connect-ip-go` as a clean Go-native building block if MASQUE support is ever added.

### 7. `Diniboy1123/usque`
- **Role**: Open-source Cloudflare WARP client over MASQUE (`CONNECT-IP`).
- **Verdict for OwnLine**: Worth benchmarking against WireGuard-based WARP when UDP/WireGuard is throttled on certain VPS providers.

### 8. `daeuniverse/dae`
- **Role**: eBPF-based Linux transparent proxy with low CPU overhead.
- **Verdict for OwnLine**: Out of scope for OwnLine's simple user-space VPS footprint today, useful only as a design reference if transparent Linux gateway performance becomes a bottleneck.

### 9. `MetaCubeX/mihomo`
- **Role**: Primary Clash-compatible client engine consuming OwnLine's `/s/<token>/clash` output.
- **Verdict for OwnLine**: Keep `render.RenderClashYAML` aligned with measured Hysteria 2 `up`/`down` caps and per-node `udp` capability (`go/internal/render/render.go`).

### 10. `nxtrace/NTrace-core` (NextTrace)
- **Role**: Fast Go traceroute supporting TCP/UDP/ICMP with ASN and GeoIP annotations.
- **Verdict for OwnLine**: Best tool for diagnosing **where** packet loss or triangle routing happens (`CN -> Oregon` vs `Oregon -> Webshare EWR`). TCP SYN tracing (`nexttrace -T`) bypasses ICMP rate-limiting on intermediate routers.

### 11. `esnet/iperf` (`iperf3`)
- **Role**: Active end-to-end TCP/UDP bandwidth, jitter, and retransmission measurement.
- **Verdict for OwnLine**: Standard tool for separating **VPS raw NIC capacity** from **ISP proxy throughput** (`iperf3 -c` vs single/multi-stream HTTP proxy download).

### 12. `showwin/speedtest-go` / Cloudflare Speed Endpoints
- **Role**: Lightweight Go/HTTP throughput, latency, jitter, and PoP (`colo=`) probing.
- **Verdict for OwnLine**: Ideal pattern for adding a built-in zero-dependency Go 3-leg A/B diagnostic inside `ownlined` / `ownline` CLI (testing `VPS direct` vs `VPS -> ISP proxy` with `colo`, warm RTT, cold TTFB, steady-state Mbps, and `HTTP 429` reporting).
