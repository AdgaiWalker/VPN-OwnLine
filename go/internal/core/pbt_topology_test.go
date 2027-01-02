package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// Property F2 / P5 (b10f06bb, 42a37edc, 516d4069): under arbitrary randomized stateful
// CRUD sequences including Edit (isp/warp/rename), Remove, and Restore/SaveAll rollback,
// NodeManager must preserve:
//  1. Case-insensitive name uniqueness
//  2. Zero dangling relay Landing references
//  3. Strict WARP ^ ISP ^ Landing mutual exclusion and zero self-loop relays
//  4. Lossless Node.Extra round-trip preservation
//  5. Snapshot rollback invariance
func TestPBT_F2_StatefulTopologyInvariants(t *testing.T) {
	t.Parallel()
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

	cloneNodes := func(nodes []Node) []Node {
		t.Helper()
		raw, err := json.Marshal(nodes)
		if err != nil {
			t.Fatalf("marshal snapshot: %v", err)
		}
		var cp []Node
		if err := json.Unmarshal(raw, &cp); err != nil {
			t.Fatalf("unmarshal snapshot: %v", err)
		}
		return cp
	}

	isReferencedByRelay := func(nodes []Node, target Node) bool {
		tHost := strings.ToLower(strings.TrimSpace(target.Host))
		hostCount := 0
		for _, n := range nodes {
			if strings.ToLower(strings.TrimSpace(n.Host)) == tHost {
				hostCount++
			}
		}
		for _, n := range nodes {
			if n.Landing == nil {
				continue
			}
			if n.Landing.Name == target.Name || strings.ToLower(strings.TrimSpace(n.Landing.Host)) == tHost {
				if hostCount <= 1 {
					return true
				}
			}
		}
		return false
	}

	// Seed with initial exit + relay + extra field to verify lossless Extra round-trip.
	extraNodeName := "exit-0"
	_ = nm.Add(Node{
		Name: extraNodeName, Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless",
		UUID: "11111111-1111-1111-1111-111111111111", PublicKey: "pbk0", ShortID: "aa", Enabled: true,
		Extra: map[string]json.RawMessage{"legacy_tag": json.RawMessage(`"keep-me"`)},
	})
	_ = nm.Add(Node{
		Name: "relay-0", Host: "198.51.100.10", Port: 8443, Role: "relay", Type: "vless",
		UUID: "22222222-2222-2222-2222-222222222222", PublicKey: "pbk1", ShortID: "bb", Enabled: true,
	})
	checkInvariants(0, "seed")

	for step := 1; step <= 400; step++ {
		nodes, _ := nm.List()
		choice := rng.Intn(13)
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
			_, _ = nm.autoPairRelay()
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
				if n.Name != extraNodeName {
					_, _ = nm.RemoveServer(n.Name, true)
				}
			}
			checkInvariants(step, "RemoveServer")
		case 7: // Edit display name with Extra preservation check
			if _, ok, _ := nm.Get(extraNodeName); ok {
				_, _ = nm.Edit(extraNodeName, func(cur *Node) error {
					cur.DisplayName = fmt.Sprintf("disp-%d", step)
					return nil
				})
				after, ok2, _ := nm.Get(extraNodeName)
				if !ok2 || string(after.Extra["legacy_tag"]) != `"keep-me"` {
					t.Fatalf("step %d: Node.Extra lost across Edit: %+v", step, after.Extra)
				}
			}
			checkInvariants(step, "EditDisplay")
		case 8: // Edit ISP (set/clear; must reject when WARP or Landing is active)
			if len(nodes) > 0 {
				n := nodes[rng.Intn(len(nodes))]
				setISP := rng.Intn(2) == 0
				_, err := nm.Edit(n.Name, func(cur *Node) error {
					if setISP {
						cur.ISP = &ISPConfig{Type: "socks", Server: "192.0.2.1", ServerPort: 1080}
					} else {
						cur.ISP = nil
					}
					return nil
				})
				if setISP && (n.WARPEnabled || n.Landing != nil) && err == nil {
					t.Fatalf("step %d: Edit allowed ISP alongside WARP/Landing on %q", step, n.Name)
				}
			}
			checkInvariants(step, "EditISP")
		case 9: // Edit WARP directly (must reject when ISP or Landing is active)
			if len(nodes) > 0 {
				n := nodes[rng.Intn(len(nodes))]
				enableWARP := rng.Intn(2) == 0
				_, err := nm.Edit(n.Name, func(cur *Node) error {
					cur.WARPEnabled = enableWARP
					return nil
				})
				if enableWARP && (n.ISP != nil || n.Landing != nil) && err == nil {
					t.Fatalf("step %d: Edit allowed WARP alongside ISP/Landing on %q", step, n.Name)
				}
			}
			checkInvariants(step, "EditWARP")
		case 10: // Edit rename (reject case-variant collision; preserve Extra on tracked node)
			if len(nodes) > 0 {
				n := nodes[rng.Intn(len(nodes))]
				if len(nodes) >= 2 && rng.Intn(2) == 0 {
					other := nodes[rng.Intn(len(nodes))]
					if other.Name != n.Name {
						_, err := nm.Edit(n.Name, func(cur *Node) error {
							cur.Name = strings.ToUpper(other.Name)
							return nil
						})
						if err == nil {
							t.Fatalf("step %d: Edit allowed case-insensitive duplicate rename %q -> %q", step, n.Name, other.Name)
						}
					}
				} else {
					newName := fmt.Sprintf("renamed-%d", step)
					updated, err := nm.Edit(n.Name, func(cur *Node) error {
						cur.Name = newName
						return nil
					})
					if err == nil && n.Name == extraNodeName {
						extraNodeName = updated.Name
						if string(updated.Extra["legacy_tag"]) != `"keep-me"` {
							t.Fatalf("step %d: Node.Extra lost across rename: %+v", step, updated.Extra)
						}
					}
				}
			}
			checkInvariants(step, "EditRename")
		case 11: // Remove (check confirmation gate and safe removal of unreferenced entries)
			if len(nodes) > 2 {
				n := nodes[rng.Intn(len(nodes))]
				if err := nm.Remove(n.Name, false); !errors.Is(err, ErrConfirmationRequired) {
					t.Fatalf("step %d: Remove without confirmation returned %v, want ErrConfirmationRequired", step, err)
				}
				if n.Name != extraNodeName && !isReferencedByRelay(nodes, n) {
					if err := nm.Remove(n.Name, true); err != nil {
						t.Fatalf("step %d: Remove(%q, true) failed: %v", step, n.Name, err)
					}
				}
			}
			checkInvariants(step, "Remove")
		case 12: // Restore rollback invariance (SaveAll snapshot + atomic AddBatch failure)
			snap := cloneNodes(nodes)
			badBatch := []Node{
				{Name: fmt.Sprintf("tmp-valid-%d", step), Host: "203.0.113.250", Port: 443, Role: "exit", Type: "vless", Enabled: true},
				{Name: fmt.Sprintf("tmp-bad-%d", step), Host: "203.0.113.251", Port: 443, Role: "exit", WARPEnabled: true, ISP: &ISPConfig{Type: "socks", Server: "192.0.2.1", ServerPort: 1080}},
			}
			if err := nm.AddBatch(badBatch); err == nil {
				t.Fatalf("step %d: AddBatch accepted invalid node", step)
			}
			afterFail, _ := nm.List()
			rawSnap, _ := json.Marshal(snap)
			rawAfterFail, _ := json.Marshal(afterFail)
			if string(rawSnap) != string(rawAfterFail) {
				t.Fatalf("step %d: failed AddBatch mutated topology", step)
			}
			// Mutate then restore via SaveAll and assert exact rollback equality.
			_ = nm.Add(Node{Name: fmt.Sprintf("rollback-tmp-%d", step), Host: "203.0.113.249", Port: 443, Role: "exit", Type: "vless", Enabled: true})
			if err := nm.SaveAll(snap); err != nil {
				t.Fatalf("step %d: Restore SaveAll failed: %v", step, err)
			}
			restored, _ := nm.List()
			rawRestored, _ := json.Marshal(restored)
			if string(rawSnap) != string(rawRestored) {
				t.Fatalf("step %d: Restore mismatch\nwant: %s\ngot:  %s", step, rawSnap, rawRestored)
			}
			checkInvariants(step, "Restore")
		}
	}
}
