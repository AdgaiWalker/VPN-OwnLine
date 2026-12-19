package core

import (
	"encoding/json"
	"strings"
)

// SubscriptionEligible is deliberately separate from server-side inbound
// rendering. A failed health check must not remove the service being repaired.
func (n Node) SubscriptionEligible() bool {
	if !n.Enabled || n.CleanupPending || strings.EqualFold(n.Role, "standalone") || n.Host == "" || n.Port <= 0 || n.Port > 65535 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(n.Health)) {
	case "", "ok", "healthy", "unknown", "normal", "up":
	default:
		return false
	}
	if raw := n.Extra["lifecycle"]; len(raw) > 0 {
		var lc struct {
			State string `json:"state"`
		}
		if json.Unmarshal(raw, &lc) != nil || (lc.State != "" && lc.State != "active") {
			return false
		}
	}
	return !strings.EqualFold(n.Role, "relay") || n.Landing != nil
}

// SubscriptionNodes filters the entire host, including companion protocols.
// A relay cannot be advertised if its configured destination is unavailable.
func SubscriptionNodes(nodes []Node, blockedHosts, failedNames map[string]bool) []Node {
	exits := map[string]bool{}
	available := func(n Node) bool { return n.SubscriptionEligible() && !blockedHosts[n.Host] && !failedNames[n.Name] }
	for _, n := range nodes {
		if available(n) && isExitCandidate(n) {
			exits[n.Host] = true
		}
	}
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		if !available(n) {
			continue
		}
		if strings.EqualFold(n.Role, "relay") && (n.Landing == nil || !exits[n.Landing.Host]) {
			continue
		}
		out = append(out, n)
	}
	return out
}
