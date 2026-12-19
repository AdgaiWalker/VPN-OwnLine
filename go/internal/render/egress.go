package render

import (
	"errors"
	"fmt"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// A local sing-box instance shares an egress across its companion protocols.
// Reject contradictory choices instead of silently falling back to direct.
func explicitEgress(nodes []core.Node, isp *core.ISPConfig) (map[string]any, error) {
	var out map[string]any
	for _, n := range nodes {
		if n.WARPEnabled {
			if isp != nil || out != nil || n.Landing != nil {
				return nil, errors.New("WARP 不能与其他出口同时启用")
			}
			port, err := n.WARPPort()
			if err != nil {
				return nil, err
			}
			out = map[string]any{"type": "socks", "tag": "warp-out", "server": "127.0.0.1", "server_port": port, "version": "5"}
		}
		if n.Role != "relay" || n.Landing == nil {
			continue
		}
		if out != nil || isp != nil {
			return nil, errors.New("中转不能与其他出口同时启用")
		}
		target := n.Landing
		if target.Host == n.Host || bareHost(target.Host) == "" || !validPort(target.Port) || target.UUID == "" || target.PBK == "" {
			return nil, fmt.Errorf("节点 %s 的落地出口配置不完整", n.Name)
		}
		sni := target.SNI
		if sni == "" {
			sni = "www.apple.com"
		}
		out = map[string]any{
			"type": "vless", "tag": "relay-out", "server": bareHost(target.Host), "server_port": target.Port,
			"uuid": target.UUID, "flow": "xtls-rprx-vision",
			"tls": map[string]any{"enabled": true, "server_name": sni,
				"utls":    map[string]any{"enabled": true, "fingerprint": "chrome"},
				"reality": map[string]any{"enabled": true, "public_key": target.PBK, "short_id": target.SID}},
		}
	}
	return out, nil
}
