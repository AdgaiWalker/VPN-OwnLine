# Deep Notes: Network Transport, Proxy Chaining & Residential Proxies

Consolidated conclusions and live Oregon + Webshare benchmarks are tracked in [../CONCLUSIONS.md](../CONCLUSIONS.md). See [README.md](README.md) for the master index.

---

## Group A: Congestion Control, High-BDP & Bufferbloat

### 1. The Macroscopic Behavior of the TCP Congestion Avoidance Algorithm (ACM CCR 1997)
- **Authors**: Matthew Mathis, Jeffrey Semke, Jamshid Mahdavi, Teunis J. Ott
- **Venue**: ACM SIGCOMM Computer Communication Review, Vol. 27, No. 3, July 1997 (Test of Time Award)
- **Key Model (Square Root Law)**:
  `Throughput <= (MSS / RTT) * (C / sqrt(p))`
  where `MSS` is segment size (~1460 B), `RTT` is round-trip time, `p` is packet loss probability, and `C` is a constant (~1.22 for classic Reno).
- **Why it matters for OwnLine**: Doubling RTT from `~200 ms` (CN <-> Oregon direct) to `~406 ms` (CN <-> Oregon <-> Webshare EWR) immediately **halves** single-flow loss-constrained TCP throughput even at identical packet loss. Adding `1%` evening loss drops theoretical single-flow Reno down to `< 0.4 Mbps`.

### 2. CUBIC: A New TCP-Friendly High-Speed TCP Variant (ACM SIGOPS 2008 / RFC 9438)
- **Authors**: Sangtae Ha, Injong Rhee, Lisong Xu
- **Venue**: ACM SIGOPS Operating Systems Review, 2008; standardized in RFC 9438 (2023)
- **Core Mechanism**: Replaces Reno's linear window growth with a cubic function of elapsed time since the last loss event, decoupling window recovery speed from RTT in high-BDP paths.
- **Limitation**: CUBIC still treats *every* packet drop as congestion and cuts `cwnd` by `30%`. On long cross-border paths with random (non-congestive) drops or Webshare backhaul loss, throughput stays far below line rate.

### 3. BBR: Congestion-Based Congestion Control (ACM Queue 2016 / CACM 2017) & BBRv3
- **Authors**: Neal Cardwell, Yu-Chung Cheng, C. Stephen Gunn, Soheil Hassas Yeganeh, Van Jacobson
- **Link**: https://research.google/pubs/bbr-congestion-based-congestion-control/
- **Core Mechanism**: Explicitly estimates bottleneck bandwidth (`BtlBw`) and minimum round-trip propagation time (`RTprop`), pacing traffic near Kleinrock's optimal operating point instead of filling router buffers until loss occurs.
- **Evolution (BBRv3)**: Improves fairness against CUBIC on shared bottlenecks, adds native ECN response, and better distinguishes random packet loss from real congestion.
- **OwnLine Applicability**: Directly underpins `go/internal/sshkit/net_tuning.go` and `go/internal/installer/installer.go` (`net.core.default_qdisc = fq`, `net.ipv4.tcp_congestion_control = bbr`, `16 MB` `rmem_max`/`wmem_max`). Action item: verify tuning actually took effect on remote VPS nodes instead of swallowing errors silently.

### 4. Controlling Queue Delay — CoDel (ACM Queue 2012), FQ-CoDel (RFC 8290), and CAKE
- **Authors**: Kathleen Nichols, Van Jacobson (CoDel); T. Hoiland-Jorgensen, P. McKenney, D. Taht, J. Gettys, E. Dumazet (FQ-CoDel, RFC 8290)
- **Core Mechanism**: CoDel tracks packet *sojourn time* in queue rather than byte length, dropping/marking when minimum queueing delay stays above target (`5 ms`) across an interval (`100 ms`). FQ-CoDel hashes flows into isolated queues so bulk downloads cannot starve DNS/ACK/interactive flows. CAKE adds integrated shaping and tighter flow fairness.
- **OwnLine Applicability**: Over-allocating Hysteria 2 Brutal `up_mbps`/`down_mbps` fills upstream buffers and triggers severe latency spikes even when raw download numbers look acceptable.

---

## Group B: Proxy Chaining, TCP-over-TCP & Connection Splitting

### 5. Why TCP Over TCP Is A Bad Idea (2001)
- **Author**: Olaf Titz (also widely cited alongside Shawn Ostermann's PPP-over-SSH memo)
- **Core Mechanism ("TCP Meltdown")**: When reliable TCP runs inside another reliable TCP tunnel, outer-layer packet loss pauses delivery while retransmitting. Inner-layer timers interpret the stall as congestion/loss and inject duplicate packets while cutting inner `cwnd`.
- **OwnLine Applicability**: `VLESS` over TCP with `xtls-rprx-vision` avoids naive double-retransmission framing overhead compared to full-tunnel VPN-over-TCP, while `Hysteria 2` uses QUIC/UDP natively. However, chaining `VLESS/TCP -> SOCKS5/TCP (Webshare)` still splits and buffers two independent TCP control loops across Oregon and EWR.

### 6. Performance Enhancing Proxies Intended to Mitigate Link-Related Degradations (RFC 3135, 2001)
- **Authors**: J. Border, M. Kojo, J. Griner, G. Montenegro, Z. Shelby
- **Link**: https://www.rfc-editor.org/rfc/rfc3135
- **Core Concept**: Formalizes Split-TCP PEPs that terminate and isolate high-RTT or lossy segments so each hop runs its own acknowledgment loop and congestion control.
- **Trade-off**: Improves bulk throughput when the split point is *close* to the bottleneck transition, but adds buffer delay, breaks E2E semantics, and worsens latency when the proxy introduces a geographic detour (as seen in `Oregon -> Webshare EWR`).

### 7. Internet Connection Splitting: What's Old is New Again (USENIX ATC 2025)
- **Authors**: Gina Yuan, Thea Rossman, Keith Winstein (Stanford University)
- **Venue**: USENIX ATC 2025
- **Key Insight**: Re-evaluates classic connection-splitting PEPs in the modern era where endpoints run BBR rather than Reno. Splitting helps most when isolating high-loss wireless/cross-border segments, but careless intermediate buffering or asymmetric CCs between hops degrade fairness and tail latency.

### 8. Sidekick (USENIX NSDI 2024) & In-Network Retransmissions for Encrypted Transports (CoNEXT 2026)
- **Authors**: Gina Yuan, Matthew Sotoudeh, David K. Zhang, Michael Welzl, David Mazieres, Keith Winstein
- **Venue**: USENIX NSDI 2024 (Outstanding Paper Award); ACM CoNEXT 2026
- **Key Insight**: Demonstrates how in-network nodes can accelerate loss recovery for encrypted transports (QUIC/TLS) without decrypting payloads or breaking end-to-end security guarantees. Track as long-term reference for encrypted multi-hop relays.

---

## Group C: QUIC, MASQUE & Censorship-Resistant Transports

### 9. The QUIC Transport Protocol: Design and Internet-Scale Deployment (ACM SIGCOMM 2017 / RFC 9000)
- **Authors**: Adam Langley, Ian Swett, Alistair Riddoch et al. (Google)
- **Core Findings**: Encrypted multiplexed transport over UDP reduces handshake RTT (1-RTT/0-RTT), eliminates cross-stream head-of-line blocking, and supports connection migration.
- **OwnLine Applicability**: Explains why disabling UDP/HTTP/3 on `isp-out` (when `isp.UDP == false` in `go/internal/render/render.go`) materially hurts browser responsiveness over a `~406 ms` RTT path.

### 10. Containing the Cambrian Explosion in QUIC Congestion Control (ACM IMC 2023)
- **Authors**: Ayush Mishra, Ben Leong
- **Venue**: ACM IMC 2023
- **Key Insight**: Measures wide behavioral divergence among deployed QUIC congestion controllers under packet loss. Aggressive non-backing-off controllers can hurt competing flows and trigger policing/throttling when mismatched to the real link rate.

### 11. MASQUE: `CONNECT-UDP` (RFC 9298, 2022) & `CONNECT-IP` (RFC 9484, 2023)
- **Authors**: David Schinazi, Tommy Pauly et al.
- **Links**: https://www.rfc-editor.org/rfc/rfc9298 , https://www.rfc-editor.org/rfc/rfc9484
- **Core Mechanism**: Standardizes proxying UDP datagrams and Layer 3 IP packets over HTTP/3 using QUIC `DATAGRAM` frames (used in Apple iCloud Private Relay and Cloudflare WARP MASQUE).
- **Trade-off**: Nested encapsulation ("QUIC-in-UDP-in-IP-in-QUIC") raises CPU overhead and requires MTU care; promising future option if OwnLine adds native standards-based UDP/IP proxying.

### 12. How the Great Firewall of China Detects and Blocks Fully Encrypted Traffic (USENIX Security 2023)
- **Authors**: Mingshi Wu, Jackson Sippe, Danesh Sivakumar, Jack Burg, Peter Anderson, Xiaokang Wang, Kevin Bock, Amir Houmansadr, Dave Levin, Eric Wustrow
- **Link**: https://www.usenix.org/conference/usenixsecurity23/presentation/wu-mingshi
- **Core Mechanism**: Passive detector blocks high-entropy uniform traffic on the first TCP payload unless it matches benign exemption heuristics:
  - Popcount/bit-density bounds (`<= 3.4` or `>= 4.6` bits/byte).
  - First `>= 6` bytes printable ASCII (`0x20..0x7E`).
  - `> 50%` printable ASCII across payload, or `>= 20` contiguous printable ASCII bytes.
  - Known plaintext protocol fingerprint (TLS ClientHello / HTTP).
- **OwnLine Applicability**: Validates keeping `VLESS + REALITY + xtls-rprx-vision` (real TLS ClientHello framing) as the default TCP transport, and cautions that custom aggressive rate-based CC signatures (`Brutal` / `tcp-brutal`) carry distinct behavioral fingerprints if over-used.

---

## Group D: Residential Proxies, Latency Fingerprinting & CDN Triangle Routing

### 13. Resident Evil: Understanding Residential IP Proxy as a Dark Service (IEEE S&P 2019)
- **Authors**: Xianghang Mi, Xuan Feng, Xiaojing Liao, Baojun Liu, XiaoFeng Wang, Feng Qian, Zhou Li et al.
- **Venue**: IEEE Symposium on Security and Privacy, 2019
- **Key Findings**: First large-scale study (>6M RESIP IPs across 230+ countries). Residential peer exits suffer asymmetric upstream caps, unpredictable jitter, high churn, and shared-IP abuse (driving downstream rate limits and `HTTP 429` blocks).

### 14. Inside Residential IP Proxies (IEEE EuroS&PW 2023) & User-Installed RESIPs (2024)
- **Authors**: Elisa Chiapponi, Marc Dacier, Olivier Thonnard (2023); Etienne Khan, Elisa Chiapponi et al. (2024)
- **Core Architecture Finding**: Back-connected commercial residential/ISP proxy platforms route traffic through a multi-hop internal chain:
  `Client (VPS) -> Entry / Superproxy -> Internal Backend Relay -> Gateway -> Exit IP`
- **OwnLine Applicability**: Directly explains our live `2026-12-29` finding where an Oregon VPS using a Mesa, AZ ISP IP (`168.158.184.163`) actually exited to Cloudflare at **`EWR` (Newark, NJ — US East)** with `~200-230 ms` of extra latency per RTT.

### 15. Remote DNS, EDNS Client Subnet (RFC 7871) & CalcuLatency
- **Key Papers**:
  - John S. Otto et al., *"Content Delivery and the Natural Evolution of DNS"*, ACM IMC 2012.
  - Matt Calder et al., *"Mapping the Expansion of Google's Serving Infrastructure"*, ACM IMC 2013 & *"A Cloud Provider's View of ECS Adoption"*, TMA 2019.
  - *CalcuLatency: Leveraging Cross-Layer Network Latency Measurements to Detect Proxy-Enabled Abuse*, USENIX Security.
- **Core Findings**:
  - When recursive DNS resolution happens far from the user or through a proxy exit without matching ECS, CDNs assign suboptimal PoPs causing **triangle routing** and inflated TTFB.
  - Cross-layer RTT gaps between TCP handshake and application-layer responses are a reliable indicator of hidden proxy hops — useful both for understanding detection risk and for building OwnLine's own diagnostic probe.
