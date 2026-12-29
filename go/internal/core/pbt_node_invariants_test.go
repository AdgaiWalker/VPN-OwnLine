package core

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
)

func TestPBT_P21_CaseInsensitiveUniquenessAndAcyclicRelay(t *testing.T) {
	nm := NewNodeManager(t.TempDir())

	// Seed HK-1 and verify Upsert/Get/RemoveServer/BindRelay/UnbindRelay/ToggleHY2 are case-insensitive.
	if err := nm.Add(Node{Name: "HK-1", Host: "198.51.100.1", Port: 443, Role: "exit", Type: "vless", UUID: "u1", PublicKey: "p1", ShortID: "s1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := nm.Upsert(Node{Name: "hk-1", Host: "198.51.100.1", Port: 8443, Role: "exit", Type: "vless", UUID: "u1", PublicKey: "p1", ShortID: "s1", Enabled: true}); err != nil {
		t.Fatalf("Upsert case-variant failed: %v", err)
	}
	nodes, err := nm.List()
	if err != nil || len(nodes) != 1 || nodes[0].Port != 8443 {
		t.Fatalf("Upsert created duplicate instead of updating in place: %+v err=%v", nodes, err)
	}
	if got, ok, err := nm.Get("HK-1"); err != nil || !ok || got.Port != 8443 {
		t.Fatalf("case-insensitive Get failed: ok=%v node=%+v err=%v", ok, got, err)
	}
	if err := nm.Add(Node{Name: "RELAY-1", Host: "198.51.100.10", Port: 443, Role: "relay", Type: "vless", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := nm.BindRelay("relay-1", "HK-1", ""); err != nil {
		t.Fatalf("case-insensitive BindRelay failed: %v", err)
	}
	if _, err := nm.ToggleHY2("HK-1", "", true); err != nil {
		t.Fatalf("case-insensitive ToggleHY2 failed: %v", err)
	}
	if _, err := nm.UnbindRelay("Relay-1"); err != nil {
		t.Fatalf("case-insensitive UnbindRelay failed: %v", err)
	}
	if removed, err := nm.RemoveServer("HK-1", true); err != nil || len(removed) != 2 {
		t.Fatalf("case-insensitive RemoveServer failed: removed=%v err=%v", removed, err)
	}

	// Cycle rejection across AddBatch, Upsert, Edit, and SaveAll for lengths 1, 2, 3.
	cycleSets := []struct {
		name  string
		nodes []Node
	}{
		{
			name: "length_1_self_loop",
			nodes: []Node{
				{Name: "A", Host: "203.0.113.1", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "A", Host: "203.0.113.1", Port: 443}},
			},
		},
		{
			name: "length_2_cycle",
			nodes: []Node{
				{Name: "A", Host: "203.0.113.1", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "B", Host: "203.0.113.2", Port: 443}},
				{Name: "B", Host: "203.0.113.2", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "A", Host: "203.0.113.1", Port: 443}},
			},
		},
		{
			name: "length_3_cycle",
			nodes: []Node{
				{Name: "A", Host: "203.0.113.1", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "B", Host: "203.0.113.2", Port: 443}},
				{Name: "B", Host: "203.0.113.2", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "C", Host: "203.0.113.3", Port: 443}},
				{Name: "C", Host: "203.0.113.3", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "A", Host: "203.0.113.1", Port: 443}},
			},
		},
		{
			name: "relay_to_relay_chain",
			nodes: []Node{
				{Name: "R1", Host: "203.0.113.1", Port: 443, Role: "relay", Type: "vless", Enabled: true,
					Landing: &LandingTarget{Name: "R2", Host: "203.0.113.2", Port: 443}},
				{Name: "R2", Host: "203.0.113.2", Port: 443, Role: "relay", Type: "vless", Enabled: true},
			},
		},
	}
	for _, cs := range cycleSets {
		if err := ValidateNodeSet(cs.nodes); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("%s: ValidateNodeSet got %v, want ErrInvalidNode", cs.name, err)
		}
		m2 := NewNodeManager(t.TempDir())
		if err := m2.SaveAll(cs.nodes); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("%s: SaveAll got %v, want ErrInvalidNode", cs.name, err)
		}
		m3 := NewNodeManager(t.TempDir())
		if err := m3.AddBatch(cs.nodes); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("%s: AddBatch got %v, want ErrInvalidNode", cs.name, err)
		}
	}

	// Edit/Upsert turning an existing landing target into a relay pointing back must be rejected.
	mCycle := NewNodeManager(t.TempDir())
	if err := mCycle.AddBatch([]Node{
		{Name: "A", Host: "203.0.113.1", Port: 443, Role: "relay", Type: "vless", Enabled: true,
			Landing: &LandingTarget{Name: "B", Host: "203.0.113.2", Port: 443}},
		{Name: "B", Host: "203.0.113.2", Port: 443, Role: "exit", Type: "vless", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mCycle.Edit("B", func(n *Node) error {
		n.Role = "relay"
		n.Landing = &LandingTarget{Name: "A", Host: "203.0.113.1", Port: 443}
		return nil
	}); !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("Edit creating 2-cycle must fail with ErrInvalidNode, got %v", err)
	}
	if err := mCycle.Upsert(Node{
		Name: "b", Host: "203.0.113.2", Port: 443, Role: "relay", Type: "vless", Enabled: true,
		Landing: &LandingTarget{Name: "a", Host: "203.0.113.1", Port: 443},
	}); !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("Upsert creating 2-cycle must fail with ErrInvalidNode, got %v", err)
	}

	// Randomized stress across mixed-case names and topology edits.
	rng := rand.New(rand.NewSource(2026122921))
	mRand := NewNodeManager(t.TempDir())
	baseNames := []string{"alpha", "beta", "gamma", "delta"}
	baseHosts := []string{"198.51.100.11", "198.51.100.12", "198.51.100.13", "198.51.100.14"}
	varyCase := func(s string) string {
		if rng.Intn(2) == 0 {
			return strings.ToUpper(s)
		}
		return strings.ToLower(s)
	}
	for step := 0; step < 80; step++ {
		i := rng.Intn(len(baseNames))
		j := rng.Intn(len(baseNames))
		name := varyCase(baseNames[i])
		host := baseHosts[i]
		switch rng.Intn(4) {
		case 0:
			_ = mRand.Upsert(Node{Name: name, Host: host, Port: 443 + step, Role: "exit", Type: "vless", Enabled: true})
		case 1:
			_ = mRand.Upsert(Node{
				Name: name, Host: host, Port: 443, Role: "relay", Type: "vless", Enabled: true,
				Landing: &LandingTarget{Name: varyCase(baseNames[j]), Host: baseHosts[j], Port: 443},
			})
		case 2:
			_, _ = mRand.Edit(name, func(n *Node) error {
				n.Role = "relay"
				n.Landing = &LandingTarget{Name: varyCase(baseNames[j]), Host: baseHosts[j], Port: 443}
				return nil
			})
		case 3:
			_ = mRand.Remove(name, true)
		}
		cur, err := mRand.List()
		if err != nil {
			t.Fatalf("step %d list: %v", step, err)
		}
		if err := ValidateNodeSet(cur); err != nil {
			t.Fatalf("step %d invariant violated: %v (nodes=%+v)", step, err, cur)
		}
	}
}
