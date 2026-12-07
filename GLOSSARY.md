# Domain Glossary

- **Node**: Server record (`name`, `host`, `port`, `role`, `type`, `health`, `enabled`, `cleanup_pending`).
- **NodeManager**: Single control-plane deep module in `server/nodekit/node_manager.py` wrapping atomic `nodes.json` transactions, remote verification, and subscription rendering.
- **Role**: `exit` (overseas egress node), `relay` (domestic forwarding node), `standalone` (unlinked host, excluded from outbound subscriptions).
- **Protocol Type**: `vless` (TCP Reality, port 443) or `hysteria2` (UDP QUIC).
- **Relay Binding**: Tunnel from `relay` to overseas `landing` using `landing_policy` (`fixed` or `dual` primary/fallback failover).
- **ISP Proxy**: Residential SOCKS5/HTTP egress proxy attached downstream of an exit node.
- **Quota & Circuit Breaker**: `quota_guard.py` evaluates `usage.json` freshness (`<= 30m`) and threshold (default 85% tripped, 75% warning); tripped controllable hosts (`quota_control_managed` and not `external`/`reverse_join`/Windows) pause `sing-box` and exit subscriptions.
- **Probe**: `verify.py` checks TCP/TLS/proxy health; `BAD_HEALTH` nodes are excluded by `subscriptions.in_subscription`.
