package core

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// Property F2 (b10f06bb, 42a37edc, 516d4069): under arbitrary randomized stateful CRUD sequences,
// NodeManager must preserve:
//  1. Case-insensitive name uniqueness
//  2. Zero dangling relay Landing references
//  3. Strict WARP ^ ISP ^ Landing mutual exclusion and zero self-loop relays
//  4. Lossless Node.Extra round-trip preservation
func TestPBT_F2_StatefulTopologyInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	nm := NewNodeManager(t.TempDir())

	checkInvariants := func(step int, op string) {
		t.Helper()
		nodes, err := nm.List()
		if err != nil {
			t.Fatalf("step %d (%s): List failed: %v", step, op, err)
		}
		seenNames := map[string]bool{}
		byName := map[string]Node{}
		byHost := map[string]bool{}
		for _, n := range nodes {
			k := strings.ToLower(strings.TrimSpace(n.Name))
			if seenNames[k] {
				t.Fatalf("step %d (%s): duplicate case-insensitive node name %q", step, op, n.Name)
			}
			seenNames[k] = true
			byName[n.Name] = n
			byHost[strings.ToLower(strings.TrimSpace(n.Host))] = true
			if err := n.ValidateExitMode(); err != nil {
				t.Fatalf("step %d (%s): exit-mode invariant violated on %q: %v", step, op, n.Name, err)
			}
		}
		for _, n := range nodes {
			if n.Landing != nil {
				_, nameOK := byName[n.Landing.Name]
				hostOK := byHost[strings.ToLower(strings.TrimSpace(n.Landing.Host))]
				if !nameOK && !hostOK {
					t.Fatalf("step %d (%s): dangling relay landing %+v on node %q", step, op, n.Landing, n.Name)
				}
			}
		}
	}

	// Seed with initial exit + relay + extra field to verify lossless Extra round-trip.
	_ = nm.Add(Node{
		Name: "exit-0", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-1111-1111-111111111111", PublicKey: "pbk0", ShortID: "aa", Enabled: true,
		Extra: map[string]json.RawMessage{"legacy_tag": json.RawMessage(`"keep-me"`)},
	})
	_ = nm.Add(Node{
		Name: "relay-0", Host: "198.51.100.10", Port: 8443, Role: "relay", Type: "vless",
		UUID: "22222222-2222-2222-2222-222222222222", PublicKey: "pbk1", ShortID: "bb", Enabled: true,
	})
	checkInvariants(0, "seed")

	for step := 1; step <= 250; step++ {
		nodes, _ := nm.List()
		choice := rng.Intn(8)
		switch choice {
		case 0: // Add exit or relay (including case-variant collisions and conflicting modes)
			idx := rng.Intn(8)
			name := fmt.Sprintf("node-%d", idx)
			if rng.Intn(3) == 0 {
				name = strings.ToUpper(name)
			}
			role := "exit"
			if rng.Intn(2) == 0 {
				role = "relay"
			}
			n := Node{
				Name: name, Host: fmt.Sprintf("203.0.113.%d", 20+idx), Port: 443,
				Role: role, Type: "vless", UUID: "33333333-3333-3333-3333-333333333333",
				PublicKey: "pbk", ShortID: "cc", Enabled: true,
			}
			if rng.Intn(5) == 0 {
				// Deliberately inject conflicting exit modes; must be rejected.
				n.WARPEnabled = true
				n.ISP = &ISPConfig{Type: "socks", Server: "192.0.2.1", ServerPort: 1080}
				if err := nm.Add(n); err == nil {
					t.Fatalf("step %d: Add accepted conflicting WARP+ISP node", step)
				}
			} else {
				_ = nm.Add(n)
			}
			checkInvariants(step, "Add")
		case 1: // BindRelay
			if len(nodes) >= 2 {
				r := nodes[rng.Intn(len(nodes))]
				tgt := nodes[rng.Intn(len(nodes))]
				_, _ = nm.BindRelay(r.Name, tgt.Name, "")
			}
			checkInvariants(step, "BindRelay")
		case 2: // UnbindRelay
			if len(nodes) > 0 {
				r := nodes[rng.Intn(len(nodes))]
				_, _ = nm.UnbindRelay(r.Name)
			}
			checkInvariants(step, "UnbindRelay")
		case 3: // AutoPairRelay
			_, _ = nm.AutoPairRelay()
			checkInvariants(step, "AutoPairRelay")
		case 4: // ToggleWARP
			if len(nodes) > 0 {
				n := nodes[rng.Intn(len(nodes))]
				_, _ = nm.ToggleWARP(n.Name, rng.Intn(2) == 0)
			}
			checkInvariants(step, "ToggleWARP")
		case 5: // ToggleHY2
			if len(nodes) > 0 {
				n := nodes[rng.Intn(len(nodes))]
				_, _ = nm.ToggleHY2(n.Name, n.Host, rng.Intn(2) == 0)
			}
			checkInvariants(step, "ToggleHY2")
		case 6: // RemoveServer (must cascade companion HY2 & clear dangling relay Landing)
			if len(nodes) > 2 {
				n := nodes[rng.Intn(len(nodes))]
				if n.Name != "exit-0" {
					_, _ = nm.RemoveServer(n.Name, true)
				}
			}
			checkInvariants(step, "RemoveServer")
		case 7: // Edit with Extra preservation check
			if n, ok, _ := nm.Get("exit-0"); ok {
				_, _ = nm.Edit("exit-0", func(cur *Node) error {
					cur.DisplayName = fmt.Sprintf("disp-%d", step)
					return nil
				})
				after, ok2, _ := nm.Get("exit-0")
				if !ok2 || string(after.Extra["legacy_tag"]) != `"keep-me"` {
					t.Fatalf("step %d: Node.Extra lost across Edit: %+v", step, after.Extra)
				}
				_ = n
			}
			checkInvariants(step, "Edit")
		}
	}
}
