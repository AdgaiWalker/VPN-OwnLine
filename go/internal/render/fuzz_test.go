package render

import (
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func FuzzSubscriptionRender(f *testing.F) {
	f.Add("US-West", "203.0.113.10", 443, "vless", "11111111-1111-4111-8111-111111111111", "pubk123", "abcd1234", "www.apple.com")
	f.Add("US-HY2\r\ninject", "198.51.100.2", 8443, "hysteria2", "", "", "", "www.bing.com")
	f.Add("", "", 0, "vless", "", "", "", "")

	f.Fuzz(func(t *testing.T, name, host string, port int, typ, uid, pbk, sid, sni string) {
		nodes := []core.Node{
			{
				Name:      name,
				Host:      host,
				Port:      port,
				Role:      "exit",
				Type:      typ,
				Enabled:   true,
				UUID:      uid,
				PublicKey: pbk,
				ShortID:   sid,
				SNI:       sni,
				Password:  "hy2-demo-pass",
			},
		}
		_, _ = RenderClashYAML(nodes)
		_, _ = RenderShadowrocketConf(nodes)
		_ = RenderV2RayBase64(nodes)
	})
}
