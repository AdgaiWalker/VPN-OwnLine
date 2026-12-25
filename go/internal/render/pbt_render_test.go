package render

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// Property F6 (89b1555b, 516d4069): for arbitrary valid VLESS/Hysteria2 node sets,
// RenderV2RayBase64 and RenderClashYAML must be deterministic and preserve exact node count.
func TestPBT_F6_SubscriptionRenderDeterminismAndCountEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	for iter := 0; iter < 50; iter++ {
		nCount := 1 + rng.Intn(12)
		nodes := make([]core.Node, 0, nCount)
		for i := 0; i < nCount; i++ {
			if rng.Intn(2) == 0 {
				nodes = append(nodes, core.Node{
					Name:      fmt.Sprintf("vless-%d-%d", iter, i),
					Host:      fmt.Sprintf("203.0.113.%d", 10+i),
					Port:      443 + i,
					Role:      "exit",
					Type:      "vless",
					UUID:      "11111111-1111-1111-1111-111111111111",
					PublicKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
					ShortID:   "aabbccdd",
					SNI:       "www.apple.com",
					Enabled:   true,
				})
			} else {
				nodes = append(nodes, core.Node{
					Name:         fmt.Sprintf("hy2-%d-%d", iter, i),
					Host:         fmt.Sprintf("198.51.100.%d", 10+i),
					Port:         8443 + i,
					Role:         "exit",
					Type:         "hysteria2",
					Password:     "pass12345678",
					ObfsPassword: "obfs12345678",
					SNI:          "www.apple.com",
					Enabled:      true,
				})
			}
		}

		v1 := RenderV2RayBase64(nodes)
		v2 := RenderV2RayBase64(nodes)
		if v1 != v2 {
			t.Fatalf("iter %d: RenderV2RayBase64 non-deterministic", iter)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v1))
		if err != nil {
			t.Fatalf("iter %d: invalid base64: %v", iter, err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != nCount {
			t.Fatalf("iter %d: V2Ray URI count %d != node count %d", iter, len(lines), nCount)
		}

		c1, err := RenderClashYAML(nodes)
		if err != nil {
			t.Fatalf("iter %d: RenderClashYAML failed: %v", iter, err)
		}
		c2, err := RenderClashYAML(nodes)
		if err != nil || !bytes.Equal(c1, c2) {
			t.Fatalf("iter %d: RenderClashYAML non-deterministic", iter)
		}
		for _, n := range nodes {
			if !strings.Contains(string(c1), n.Name) {
				t.Fatalf("iter %d: Clash YAML missing node %q", iter, n.Name)
			}
		}
	}
}
