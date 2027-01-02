# Research Papers & RFC Index

Catalog of networking, congestion control, proxy chaining, censorship-resistance, and residential-proxy measurement literature tracked for OwnLine. Consolidated conclusions live in [../CONCLUSIONS.md](../CONCLUSIONS.md).

## Master Index (19 Entries)

| # | Year | Venue | Short Title | Authors | Group | OwnLine Takeaway |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 1 | 1997 | ACM CCR | Macroscopic Behavior of TCP Congestion Avoidance (Square Root Law) | Mathis, Semke, Mahdavi, Ott | Congestion / BDP | Explains why high RTT + small loss collapses Reno/CUBIC single-flow speed |
| 2 | 2008 / 2023 | ACM SIGOPS / RFC 9438 | CUBIC: A New TCP-Friendly High-Speed TCP Variant | Ha, Rhee, Xu | Congestion / BDP | Default Linux CC; still loss-sensitive on long CN-US links without BBR |
| 3 | 2016 / 2017 | ACM Queue / CACM | BBR: Congestion-Based Congestion Control (and BBRv3) | Cardwell, Cheng, Gunn, Yeganeh, Jacobson | Congestion / BDP | Basis for OwnLine `tcp_bbr` + `fq` tuning in `net_tuning.go`; BBRv3 improves fairness/loss |
| 4 | 2012 / 2018 | ACM Queue / RFC 8290 | CoDel / FQ-CoDel / CAKE (Controlling Queue Delay) | Nichols, Jacobson; Hoiland-Jorgensen et al. | Bufferbloat | Prevents full-buffer latency spikes on routers and shaping bottlenecks |
| 5 | 2001 | Technical Memo | Why TCP Over TCP Is A Bad Idea (TCP Meltdown) | Olaf Titz (also Ostermann) | Proxy Chaining | Explains timer collisions when nesting reliable TCP tunnels |
| 6 | 2001 | RFC 3135 | Performance Enhancing Proxies (PEPs) | Border, Kojo, Griner, Montenegro, Shelby | Proxy Chaining | Formalizes split-TCP and local ACK isolation over high-BDP paths |
| 7 | 2025 | USENIX ATC | Internet Connection Splitting: What's Old is New Again | Yuan, Rossman, Winstein | Proxy Chaining | Re-evaluates split-TCP PEPs with modern BBR under high packet loss |
| 8 | 2024 / 2026 | USENIX NSDI / CoNEXT | Sidekick & In-Network Retransmissions for Encrypted Transports | Yuan, Sotoudeh, Zhang, Welzl, Mazieres, Winstein | Proxy Chaining | Shows how to improve loss recovery without breaking E2E encryption |
| 9 | 2017 / 2021 | ACM SIGCOMM / RFC 9000 | The QUIC Transport Protocol: Design & Deployment | Langley, Swett, Riddoch et al. | QUIC / MASQUE | Eliminates head-of-line blocking and cuts handshake RTT; basis of Hysteria 2 |
| 10 | 2023 | ACM IMC | Containing the Cambrian Explosion in QUIC Congestion Control | Mishra, Leong | QUIC / MASQUE | Empirical wild behavior of divergent QUIC CCs under loss |
| 11 | 2022 / 2023 | RFC 9298 / RFC 9484 | MASQUE: `CONNECT-UDP` and `CONNECT-IP` in HTTP/3 | Schinazi, Pauly et al. | QUIC / MASQUE | Standardized HTTP/3 tunneling for UDP and L3 IP packets |
| 12 | 2023 | USENIX Security | How the GFW Detects and Blocks Fully Encrypted Traffic | Wu, Sippe, Sivakumar et al. | Censorship | Explains popcount/ASCII exemption heuristics on first TCP payload |
| 13 | 2019 | IEEE S&P | Resident Evil: Understanding Residential IP Proxy as a Dark Service | Mi, Feng, Liao, Liu, Wang, Qian, Li et al. | Residential Proxy | First large-scale map of RESIP pools, asymmetrical peer bottlenecks, and abuse |
| 14 | 2023 / 2024 | IEEE EuroS&PW / IMC-area | Inside Residential IP Proxies & User-Installed RESIPs | Chiapponi, Dacier, Thonnard; Khan et al. | Residential Proxy | Details multi-hop Superproxy -> backend -> gateway backhaul latency inflation |
| 15 | 2012 / 2013 / 2019 | ACM IMC / TMA / RFC 7871 | Remote DNS, CDN Mapping, EDNS Client Subnet & CalcuLatency | Otto et al.; Calder et al.; USENIX Security | DNS / Latency | Explains why remote DNS/proxy causes triangle routing (`OR -> EWR`) |
| 16 | 2026 | arXiv:2608.25512 | Spatiotemporal Composability (Cordis) | Yifan Shi, Wei Zhang, Tianyi Cui | Architecture / Control Plane | Revertible Effects (`ApplyTxn`) and Reactive Coeffects (`inject` boundaries) |
| 17 | 2015 / 2016 | EuroSys / ACM Queue | Borg, Omega, and Kubernetes | Verma et al.; Burns, Grant, Oppenheimer, Brewer, Wilkes | Architecture / Control Plane | Level-triggered declarative pull over `nodeagent` heartbeat instead of SSH push |
| 18 | 2006 | Technical Paper | Out of the Tar Pit | Ben Moseley, Peter Marks | Architecture / Control Plane | Cut accidental state/cache/wrapper complexity; separate state, pure render, control |
| 19 | 2018 / 2021 | Book (Stanford) | A Philosophy of Software Design (APoSD) | John Ousterhout | Architecture / Control Plane | Consolidate 19 packages into 5 deep acyclic modules; remove pass-through adapters |

Detailed notes live in [01-network-transport-and-residential-proxy.md](01-network-transport-and-residential-proxy.md) and [02-architecture-and-control-plane.md](02-architecture-and-control-plane.md).

---

## Ingestion Template (Copy for Future Papers)

```markdown
### <Short Title> (<Venue Year>)
- **Authors**: ...
- **Link**: <official URL / PDF / DOI>
- **Problem**: What exact network bottleneck or threat does it analyze?
- **Core Mechanism / Formula**: Key model, algorithm, or measurement setup.
- **Key Quantitative Findings**: Numbers that matter for real-world links.
- **OwnLine Applicability**: Direct file/config impact or "reference only".
```
