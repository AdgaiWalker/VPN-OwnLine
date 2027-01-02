package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	ErrConfirmationRequired = errors.New("confirmation required")
	ErrNodeNotFound         = errors.New("node not found")
	ErrInvalidNode          = errors.New("invalid node")
	ErrNodeExists           = errors.New("node already exists")
)

type ISPConfig struct {
	Type       string `json:"type,omitempty"`
	Server     string `json:"server,omitempty"`
	ServerPort int    `json:"server_port,omitempty"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
	UDP        bool   `json:"udp,omitempty"`
	AIOnly     bool   `json:"ai_only,omitempty"`
}

type LandingTarget struct {
	Name    string `json:"name,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	UUID    string `json:"uuid,omitempty"`
	PBK     string `json:"pbk,omitempty"`
	SID     string `json:"sid,omitempty"`
	SNI     string `json:"sni,omitempty"`
	Country string `json:"country,omitempty"`
}

type nodeAlias struct {
	Name                string         `json:"name"`
	DisplayName         string         `json:"display_name,omitempty"`
	Host                string         `json:"host"`
	IP                  string         `json:"ip,omitempty"`
	ExitIP              string         `json:"exit_ip,omitempty"`
	Port                int            `json:"port"`
	Role                string         `json:"role"`
	Type                string         `json:"type,omitempty"`
	ExitCountry         string         `json:"exit_country,omitempty"`
	Country             string         `json:"country,omitempty"`
	RegionType          string         `json:"region_type,omitempty"`
	Health              string         `json:"health,omitempty"`
	HealthDetail        string         `json:"health_detail,omitempty"`
	Status              string         `json:"status,omitempty"`
	Enabled             *bool          `json:"enabled,omitempty"`
	CleanupPending      bool           `json:"cleanup_pending,omitempty"`
	GroupID             string         `json:"group_id,omitempty"`
	Local               bool           `json:"local,omitempty"`
	OS                  string         `json:"os,omitempty"`
	SSHUser             string         `json:"ssh_user,omitempty"`
	SSHPort             int            `json:"ssh_port,omitempty"`
	Network             string         `json:"network,omitempty"`
	Flow                string         `json:"flow,omitempty"`
	UUID                string         `json:"uuid,omitempty"`
	PublicKey           string         `json:"pbk,omitempty"`
	PrivateKey          string         `json:"private_key,omitempty"`
	ShortID             string         `json:"sid,omitempty"`
	SNI                 string         `json:"sni,omitempty"`
	Password            string         `json:"password,omitempty"`
	ObfsPassword        string         `json:"obfs_password,omitempty"`
	UpMbps              int            `json:"up_mbps,omitempty"`
	DownMbps            int            `json:"down_mbps,omitempty"`
	CertPath            string         `json:"cert_path,omitempty"`
	KeyPath             string         `json:"key_path,omitempty"`
	HY2Enabled          bool           `json:"hy2_enabled,omitempty"`
	WARPEnabled         bool           `json:"warp_enabled,omitempty"`
	WARP                map[string]any `json:"warp,omitempty"`
	ISP                 *ISPConfig     `json:"isp,omitempty"`
	Landing             *LandingTarget `json:"landing,omitempty"`
	LandingPolicy       map[string]any `json:"landing_policy,omitempty"`
	QuotaControlManaged bool           `json:"quota_control_managed,omitempty"`
	ProvenanceID        string         `json:"provenance_id,omitempty"`
	ControlSecret       string         `json:"control_secret,omitempty"`
	Source              string         `json:"source,omitempty"`
	JoinedAt            int64          `json:"joined_at,omitempty"`
	ResetDay            any            `json:"reset_day,omitempty"`
	ExpireAt            string         `json:"expire_at,omitempty"`
}

var knownNodeKeys = map[string]struct{}{
	"name": {}, "display_name": {}, "host": {}, "ip": {}, "exit_ip": {}, "port": {},
	"role": {}, "type": {}, "exit_country": {}, "country": {}, "region_type": {},
	"health": {}, "health_detail": {}, "status": {}, "enabled": {}, "cleanup_pending": {},
	"group_id": {}, "local": {}, "os": {}, "ssh_user": {}, "ssh_port": {},
	"network": {}, "flow": {}, "uuid": {}, "pbk": {}, "private_key": {}, "sid": {}, "sni": {},
	"password": {}, "obfs_password": {}, "up_mbps": {}, "down_mbps": {},
	"cert_path": {}, "key_path": {}, "hy2_enabled": {}, "warp_enabled": {}, "warp": {},
	"isp": {}, "landing": {}, "landing_policy": {}, "quota_control_managed": {},
	"provenance_id": {}, "control_secret": {}, "source": {}, "joined_at": {}, "reset_day": {}, "expire_at": {},
}

// Node preserves any unknown/legacy Python JSON fields in Extra for lossless rollback compatibility.
type Node struct {
	Name                string                     `json:"name"`
	DisplayName         string                     `json:"display_name,omitempty"`
	Host                string                     `json:"host"`
	IP                  string                     `json:"ip,omitempty"`
	ExitIP              string                     `json:"exit_ip,omitempty"`
	Port                int                        `json:"port"`
	Role                string                     `json:"role"`
	Type                string                     `json:"type,omitempty"`
	ExitCountry         string                     `json:"exit_country,omitempty"`
	Country             string                     `json:"country,omitempty"`
	RegionType          string                     `json:"region_type,omitempty"`
	Health              string                     `json:"health,omitempty"`
	HealthDetail        string                     `json:"health_detail,omitempty"`
	Status              string                     `json:"status,omitempty"`
	Enabled             bool                       `json:"enabled"`
	CleanupPending      bool                       `json:"cleanup_pending,omitempty"`
	GroupID             string                     `json:"group_id,omitempty"`
	Local               bool                       `json:"local,omitempty"`
	OS                  string                     `json:"os,omitempty"`
	SSHUser             string                     `json:"ssh_user,omitempty"`
	SSHPort             int                        `json:"ssh_port,omitempty"`
	Network             string                     `json:"network,omitempty"`
	Flow                string                     `json:"flow,omitempty"`
	UUID                string                     `json:"uuid,omitempty"`
	PublicKey           string                     `json:"pbk,omitempty"`
	PrivateKey          string                     `json:"private_key,omitempty"`
	ShortID             string                     `json:"sid,omitempty"`
	SNI                 string                     `json:"sni,omitempty"`
	Password            string                     `json:"password,omitempty"`
	ObfsPassword        string                     `json:"obfs_password,omitempty"`
	UpMbps              int                        `json:"up_mbps,omitempty"`
	DownMbps            int                        `json:"down_mbps,omitempty"`
	CertPath            string                     `json:"cert_path,omitempty"`
	KeyPath             string                     `json:"key_path,omitempty"`
	HY2Enabled          bool                       `json:"hy2_enabled,omitempty"`
	WARPEnabled         bool                       `json:"warp_enabled,omitempty"`
	WARP                map[string]any             `json:"warp,omitempty"`
	ISP                 *ISPConfig                 `json:"isp,omitempty"`
	Landing             *LandingTarget             `json:"landing,omitempty"`
	LandingPolicy       map[string]any             `json:"landing_policy,omitempty"`
	QuotaControlManaged bool                       `json:"quota_control_managed,omitempty"`
	ProvenanceID        string                     `json:"provenance_id,omitempty"`
	ControlSecret       string                     `json:"control_secret,omitempty"`
	Source              string                     `json:"source,omitempty"`
	JoinedAt            int64                      `json:"joined_at,omitempty"`
	ResetDay            any                        `json:"reset_day,omitempty"`
	ExpireAt            string                     `json:"expire_at,omitempty"`
	Extra               map[string]json.RawMessage `json:"-"`
}

func (n *Node) UnmarshalJSON(data []byte) error {
	var a nodeAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	enabled := true
	if a.Enabled != nil {
		enabled = *a.Enabled
	}
	*n = Node{
		Name: a.Name, DisplayName: a.DisplayName, Host: a.Host, IP: a.IP, ExitIP: a.ExitIP,
		Port: a.Port, Role: a.Role, Type: a.Type, ExitCountry: a.ExitCountry, Country: a.Country,
		RegionType: a.RegionType, Health: a.Health, HealthDetail: a.HealthDetail, Status: a.Status,
		Enabled: enabled, CleanupPending: a.CleanupPending, GroupID: a.GroupID, Local: a.Local,
		OS: a.OS, SSHUser: a.SSHUser, SSHPort: a.SSHPort, Network: a.Network, Flow: a.Flow,
		UUID: a.UUID, PublicKey: a.PublicKey, PrivateKey: a.PrivateKey, ShortID: a.ShortID,
		SNI: a.SNI, Password: a.Password, ObfsPassword: a.ObfsPassword,
		UpMbps: a.UpMbps, DownMbps: a.DownMbps, CertPath: a.CertPath, KeyPath: a.KeyPath,
		HY2Enabled: a.HY2Enabled, WARPEnabled: a.WARPEnabled, WARP: a.WARP,
		ISP: a.ISP, Landing: a.Landing, LandingPolicy: a.LandingPolicy,
		QuotaControlManaged: a.QuotaControlManaged, ProvenanceID: a.ProvenanceID,
		ControlSecret: a.ControlSecret, Source: a.Source, JoinedAt: a.JoinedAt, ResetDay: a.ResetDay, ExpireAt: a.ExpireAt,
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return err
	}
	if rawMap == nil {
		return ErrInvalidNode
	}
	for k, v := range rawMap {
		if _, known := knownNodeKeys[k]; !known {
			if n.Extra == nil {
				n.Extra = make(map[string]json.RawMessage)
			}
			cp := make([]byte, len(v))
			copy(cp, v)
			n.Extra[k] = cp
		}
	}
	return nil
}

func (n Node) MarshalJSON() ([]byte, error) {
	en := n.Enabled
	a := nodeAlias{
		Name: n.Name, DisplayName: n.DisplayName, Host: n.Host, IP: n.IP, ExitIP: n.ExitIP,
		Port: n.Port, Role: n.Role, Type: n.Type, ExitCountry: n.ExitCountry, Country: n.Country,
		RegionType: n.RegionType, Health: n.Health, HealthDetail: n.HealthDetail, Status: n.Status,
		Enabled: &en, CleanupPending: n.CleanupPending, GroupID: n.GroupID, Local: n.Local,
		OS: n.OS, SSHUser: n.SSHUser, SSHPort: n.SSHPort, Network: n.Network, Flow: n.Flow,
		UUID: n.UUID, PublicKey: n.PublicKey, PrivateKey: n.PrivateKey, ShortID: n.ShortID,
		SNI: n.SNI, Password: n.Password, ObfsPassword: n.ObfsPassword,
		UpMbps: n.UpMbps, DownMbps: n.DownMbps, CertPath: n.CertPath, KeyPath: n.KeyPath,
		HY2Enabled: n.HY2Enabled, WARPEnabled: n.WARPEnabled, WARP: n.WARP,
		ISP: n.ISP, Landing: n.Landing, LandingPolicy: n.LandingPolicy,
		QuotaControlManaged: n.QuotaControlManaged, ProvenanceID: n.ProvenanceID,
		ControlSecret: n.ControlSecret, Source: n.Source, JoinedAt: n.JoinedAt, ResetDay: n.ResetDay, ExpireAt: n.ExpireAt,
	}
	baseBytes, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(n.Extra) == 0 {
		return baseBytes, nil
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(baseBytes, &merged); err != nil {
		return nil, err
	}
	for k, v := range n.Extra {
		if _, known := knownNodeKeys[k]; !known {
			merged[k] = v
		}
	}
	return json.Marshal(merged)
}

type NodeManager struct {
	nodesPath string
	exclusive bool
}

func NewNodeManager(dataDir string) *NodeManager {
	return &NodeManager{nodesPath: filepath.Join(dataDir, "nodes.json")}
}

func (m *NodeManager) NodesPath() string {
	return m.nodesPath
}

func (m *NodeManager) List() ([]Node, error) {
	return store.LoadJSON(m.nodesPath, []Node{})
}

func sameNodeName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func sameNodeHost(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// ValidateRelayTopology checks exit mode mutual exclusion, prevents relay-to-relay
// targeting, and rejects relay cycles of any length (including length >= 2).
func validateRelayTopology(nodes []Node) error {
	byName := make(map[string]Node, len(nodes))
	byHost := make(map[string][]Node, len(nodes))
	for _, n := range nodes {
		if err := n.ValidateExitMode(); err != nil {
			return err
		}
		if nk := strings.ToLower(strings.TrimSpace(n.Name)); nk != "" {
			byName[nk] = n
		}
		if hk := strings.ToLower(strings.TrimSpace(n.Host)); hk != "" {
			byHost[hk] = append(byHost[hk], n)
		}
	}

	edges := make(map[string][]string)
	for _, n := range nodes {
		if n.Landing == nil {
			continue
		}
		uHost := strings.ToLower(strings.TrimSpace(n.Host))
		targetHost := strings.ToLower(strings.TrimSpace(n.Landing.Host))
		targetName := strings.ToLower(strings.TrimSpace(n.Landing.Name))
		if targetHost == "" && targetName != "" {
			if t, ok := byName[targetName]; ok {
				targetHost = strings.ToLower(strings.TrimSpace(t.Host))
			}
		}
		if targetHost != "" && targetHost == uHost {
			return fmt.Errorf("%w: relay landing host cannot equal node host", ErrInvalidNode)
		}
		if targetName != "" {
			if t, ok := byName[targetName]; ok && (strings.EqualFold(t.Role, "relay") || t.Landing != nil) {
				return fmt.Errorf("%w: relay landing target cannot be another relay", ErrInvalidNode)
			}
		}
		if targetHost != "" {
			for _, t := range byHost[targetHost] {
				if strings.EqualFold(t.Role, "relay") || t.Landing != nil {
					return fmt.Errorf("%w: relay landing target cannot be another relay", ErrInvalidNode)
				}
			}
			edges[uHost] = append(edges[uHost], targetHost)
		}
	}

	// 3-color DFS: 0=unvisited, 1=visiting, 2=done.
	state := make(map[string]uint8, len(edges))
	var visit func(u string) bool
	visit = func(u string) bool {
		state[u] = 1
		for _, v := range edges[u] {
			switch state[v] {
			case 1:
				return true
			case 0:
				if visit(v) {
					return true
				}
			}
		}
		state[u] = 2
		return false
	}
	for u := range edges {
		if state[u] == 0 && visit(u) {
			return fmt.Errorf("%w: relay topology cycle detected", ErrInvalidNode)
		}
	}
	return nil
}

// ValidateNodeSet validates required node fields, case-insensitive name uniqueness,
// and acyclic relay topology across an entire candidate nodes slice.
func ValidateNodeSet(nodes []Node) error {
	seen := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		name := strings.TrimSpace(n.Name)
		host := strings.TrimSpace(n.Host)
		if name == "" || host == "" {
			return ErrInvalidNode
		}
		key := strings.ToLower(name)
		if seen[key] {
			return fmt.Errorf("%w: duplicate node name %q", ErrNodeExists, n.Name)
		}
		seen[key] = true
	}
	return validateRelayTopology(nodes)
}

func (m *NodeManager) Get(name string) (Node, bool, error) {
	nodes, err := m.List()
	if err != nil {
		return Node{}, false, err
	}
	for _, n := range nodes {
		if sameNodeName(n.Name, name) {
			return n, true, nil
		}
	}
	return Node{}, false, nil
}

// WithExclusive serializes writers across the entire apply/rollback operation.
// Only use the supplied manager inside fn. Readers keep their short JSON lock.
func (m *NodeManager) WithExclusive(fn func(*NodeManager) error) error {
	if m.exclusive {
		return fn(m)
	}
	return store.WithFileLock(m.nodesPath+".operation", func(string) error {
		return fn(&NodeManager{nodesPath: m.nodesPath, exclusive: true})
	})
}

func (m *NodeManager) WithExclusiveCtx(ctx context.Context, fn func(*NodeManager) error) error {
	if m.exclusive {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fn(m)
	}
	return store.WithFileLockCtx(ctx, m.nodesPath+".operation", func(string) error {
		return fn(&NodeManager{nodesPath: m.nodesPath, exclusive: true})
	})
}

func (m *NodeManager) SaveAll(nodes []Node) error {
	if nodes == nil {
		nodes = []Node{}
	}
	if err := ValidateNodeSet(nodes); err != nil {
		return err
	}
	_, err := m.Update(func([]Node) ([]Node, error) { return nodes, nil })
	return err
}

func (m *NodeManager) Update(fn func([]Node) ([]Node, error)) (nodes []Node, err error) {
	err = m.WithExclusive(func(tx *NodeManager) error {
		var e error
		nodes, e = store.UpdateJSON(tx.nodesPath, []Node{}, func(cur []Node) ([]Node, error) {
			next, ferr := fn(cur)
			if ferr != nil {
				return cur, ferr
			}
			if terr := validateRelayTopology(next); terr != nil {
				return cur, terr
			}
			return next, nil
		})
		return e
	})
	return
}

func (m *NodeManager) Add(node Node) error { return m.AddBatch([]Node{node}) }

// ValidateExitMode enforces mutual exclusion across WARP, ISP, and Landing relay targets
// and rejects self-referencing relay loops.
func (n Node) ValidateExitMode() error {
	modes := 0
	if n.WARPEnabled {
		modes++
	}
	if n.ISP != nil {
		modes++
	}
	if n.Landing != nil {
		modes++
		if strings.TrimSpace(n.Landing.Host) != "" && strings.EqualFold(strings.TrimSpace(n.Landing.Host), strings.TrimSpace(n.Host)) {
			return fmt.Errorf("%w: relay landing host cannot equal node host", ErrInvalidNode)
		}
	}
	if modes > 1 {
		return fmt.Errorf("%w: node exit modes (WARP, ISP, Landing) are mutually exclusive", ErrInvalidNode)
	}
	return nil
}

func (m *NodeManager) AddBatch(nodes []Node) error {
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		names := map[string]bool{}
		for _, n := range cur {
			names[strings.ToLower(strings.TrimSpace(n.Name))] = true
		}
		for _, n := range nodes {
			if strings.TrimSpace(n.Name) == "" || strings.TrimSpace(n.Host) == "" {
				return cur, ErrInvalidNode
			}
			if err := n.ValidateExitMode(); err != nil {
				return cur, err
			}
			key := strings.ToLower(strings.TrimSpace(n.Name))
			if names[key] {
				return cur, ErrNodeExists
			}
			names[key] = true
		}
		next := append(append([]Node(nil), cur...), nodes...)
		if err := validateRelayTopology(next); err != nil {
			return cur, err
		}
		return next, nil
	})
	return err
}

func (m *NodeManager) Upsert(node Node) error {
	if strings.TrimSpace(node.Name) == "" || strings.TrimSpace(node.Host) == "" {
		return ErrInvalidNode
	}
	if err := node.ValidateExitMode(); err != nil {
		return err
	}
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		next := append([]Node(nil), cur...)
		for i := range next {
			if sameNodeName(next[i].Name, node.Name) {
				if len(node.Extra) == 0 && len(next[i].Extra) > 0 {
					node.Extra = next[i].Extra
				}
				next[i] = node
				if err := validateRelayTopology(next); err != nil {
					return cur, err
				}
				return next, nil
			}
		}
		next = append(next, node)
		if err := validateRelayTopology(next); err != nil {
			return cur, err
		}
		return next, nil
	})
	return err
}

func (m *NodeManager) Edit(name string, mutate func(n *Node) error) (Node, error) {
	if strings.TrimSpace(name) == "" {
		return Node{}, ErrInvalidNode
	}
	var updated Node
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		idx := -1
		for i := range cur {
			if sameNodeName(cur[i].Name, name) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return cur, ErrNodeNotFound
		}
		candidate := cur[idx]
		if err := mutate(&candidate); err != nil {
			return cur, err
		}
		if strings.TrimSpace(candidate.Name) == "" || strings.TrimSpace(candidate.Host) == "" {
			return cur, ErrInvalidNode
		}
		if err := candidate.ValidateExitMode(); err != nil {
			return cur, err
		}
		for i := range cur {
			if i != idx && sameNodeName(cur[i].Name, candidate.Name) {
				return cur, ErrInvalidNode
			}
		}
		next := append([]Node(nil), cur...)
		next[idx] = candidate
		if err := validateRelayTopology(next); err != nil {
			return cur, err
		}
		updated = candidate
		return next, nil
	})
	return updated, err
}

func (m *NodeManager) Remove(name string, cleanupConfirmed bool) error {
	if !cleanupConfirmed {
		return ErrConfirmationRequired
	}
	if strings.TrimSpace(name) == "" {
		return ErrInvalidNode
	}
	found := false
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		next := make([]Node, 0, len(cur))
		for _, n := range cur {
			if sameNodeName(n.Name, name) {
				found = true
				continue
			}
			next = append(next, n)
		}
		if !found {
			return cur, ErrNodeNotFound
		}
		return next, nil
	})
	return err
}

// RemoveServer removes the named node together with every protocol entry sharing
// the same host (for example the companion "<name>-HY2" hysteria2 record), so a
// grouped server card cannot resurrect itself through a leftover companion.
func (m *NodeManager) RemoveServer(name string, cleanupConfirmed bool) ([]string, error) {
	if !cleanupConfirmed {
		return nil, ErrConfirmationRequired
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidNode
	}
	var removed []string
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		targetHost := ""
		found := false
		for _, n := range cur {
			if sameNodeName(n.Name, name) {
				targetHost = strings.TrimSpace(n.Host)
				found = true
				break
			}
		}
		if !found {
			return cur, ErrNodeNotFound
		}
		removedNames := map[string]bool{}
		removedHosts := map[string]bool{}
		next := make([]Node, 0, len(cur))
		removed = removed[:0]
		for _, n := range cur {
			if sameNodeName(n.Name, name) || (targetHost != "" && sameNodeHost(n.Host, targetHost)) {
				removed = append(removed, n.Name)
				removedNames[strings.ToLower(strings.TrimSpace(n.Name))] = true
				if h := strings.ToLower(strings.TrimSpace(n.Host)); h != "" {
					removedHosts[h] = true
				}
				continue
			}
			next = append(next, n)
		}
		// Clear relay bindings that pointed at the removed server so no dangling
		// landing target survives in nodes.json or downstream configs.
		for i := range next {
			lt := next[i].Landing
			if lt == nil {
				continue
			}
			if removedNames[strings.ToLower(strings.TrimSpace(lt.Name))] || removedHosts[strings.ToLower(strings.TrimSpace(lt.Host))] {
				next[i].Landing = nil
				next[i].LandingPolicy = nil
			}
		}
		return next, nil
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}

func toLandingTarget(n Node) *LandingTarget {
	port := n.Port
	if port <= 0 {
		port = 443
	}
	sni := n.SNI
	if sni == "" {
		sni = "www.apple.com"
	}
	return &LandingTarget{
		Name:    n.Name,
		Host:    n.Host,
		Port:    port,
		UUID:    n.UUID,
		PBK:     n.PublicKey,
		SID:     n.ShortID,
		SNI:     sni,
		Country: n.ExitCountry,
	}
}

func isExitCandidate(n Node) bool {
	if (n.Type != "" && !strings.EqualFold(n.Type, "vless")) || strings.EqualFold(n.Role, "relay") || strings.EqualFold(n.Role, "standalone") {
		return false
	}
	if strings.EqualFold(n.ExitCountry, "CN") || strings.EqualFold(n.Country, "CN") {
		return false
	}
	return n.SubscriptionEligible()
}

func (m *NodeManager) BindRelay(name, target, fallback string) (map[string]any, error) {
	if strings.TrimSpace(target) == "" {
		return nil, fmt.Errorf("%w: missing relay target", ErrInvalidNode)
	}
	var out map[string]any
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		relayIdx := -1
		targetIdx := -1
		fbIdx := -1
		for i := range cur {
			if (name != "" && sameNodeName(cur[i].Name, name)) || (name == "" && cur[i].Role == "relay") {
				if relayIdx < 0 {
					relayIdx = i
				}
			}
			if sameNodeName(cur[i].Name, target) || (sameNodeHost(cur[i].Host, target) && isExitCandidate(cur[i])) {
				targetIdx = i
			}
			if fallback != "" && (sameNodeName(cur[i].Name, fallback) || (sameNodeHost(cur[i].Host, fallback) && isExitCandidate(cur[i]))) {
				fbIdx = i
			}
		}
		if relayIdx < 0 || targetIdx < 0 {
			return cur, ErrNodeNotFound
		}
		if !cur[relayIdx].Enabled || !isExitCandidate(cur[targetIdx]) || sameNodeHost(cur[relayIdx].Host, cur[targetIdx].Host) || cur[relayIdx].Type == "hysteria2" || cur[relayIdx].WARPEnabled || cur[relayIdx].ISP != nil {
			return cur, fmt.Errorf("%w: 请选择其他主机上已启用的 VLESS 出口，且先关闭冲突的出口配置", ErrInvalidNode)
		}
		if fallback != "" && (fbIdx < 0 || !isExitCandidate(cur[fbIdx]) || sameNodeHost(cur[fbIdx].Host, cur[targetIdx].Host) || sameNodeHost(cur[fbIdx].Host, cur[relayIdx].Host)) {
			return cur, ErrInvalidNode
		}
		lt := toLandingTarget(cur[targetIdx])
		cur[relayIdx].Role = "relay"
		cur[relayIdx].Landing = lt
		lp := map[string]any{
			"primary":       map[string]any{"name": lt.Name, "host": lt.Host, "port": lt.Port},
			"active_target": lt.Host,
		}
		if fbIdx >= 0 && fbIdx != targetIdx && fbIdx != relayIdx {
			fb := toLandingTarget(cur[fbIdx])
			lp["fallback"] = map[string]any{"name": fb.Name, "host": fb.Host, "port": fb.Port}
		}
		cur[relayIdx].LandingPolicy = lp
		out = map[string]any{
			"ok":            true,
			"node":          cur[relayIdx].Name,
			"active_target": lt.Host,
			"landing":       lt,
		}
		return cur, nil
	})
	return out, err
}

func (m *NodeManager) SwitchRelay(name, target string) (map[string]any, error) {
	return m.BindRelay(name, target, "")
}

func (m *NodeManager) UnbindRelay(name string) (map[string]any, error) {
	var out map[string]any
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		relayIdx := -1
		for i := range cur {
			if (name != "" && sameNodeName(cur[i].Name, name)) || (name == "" && cur[i].Role == "relay") {
				relayIdx = i
				break
			}
		}
		if relayIdx < 0 {
			return cur, ErrNodeNotFound
		}
		cur[relayIdx].Landing = nil
		cur[relayIdx].LandingPolicy = nil
		out = map[string]any{"ok": true, "node": cur[relayIdx].Name, "unbound": true}
		return cur, nil
	})
	return out, err
}

func (m *NodeManager) autoPairRelay() (map[string]any, error) {
	return m.AutoPairRelayFor("")
}

func (m *NodeManager) AutoPairRelayFor(name string) (map[string]any, error) {
	targetName := strings.TrimSpace(name)
	var out map[string]any
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		relayIdx := -1
		exits := make([]int, 0)
		for i := range cur {
			if cur[i].Role == "relay" {
				if targetName != "" {
					if strings.EqualFold(cur[i].Name, targetName) && relayIdx < 0 {
						relayIdx = i
					}
				} else if relayIdx < 0 {
					relayIdx = i
				}
			} else if isExitCandidate(cur[i]) {
				exits = append(exits, i)
			}
		}
		if relayIdx < 0 || len(exits) == 0 {
			out = map[string]any{"ok": true, "paired": false, "message": "no relay and exit pair available"}
			return cur, store.ErrNoChange
		}
		if !cur[relayIdx].Enabled || cur[relayIdx].ISP != nil || cur[relayIdx].WARPEnabled {
			return cur, ErrInvalidNode
		}
		eligible := exits[:0]
		for _, i := range exits {
			if cur[i].Host != cur[relayIdx].Host {
				eligible = append(eligible, i)
			}
		}
		exits = eligible
		if len(exits) == 0 {
			return cur, ErrInvalidNode
		}
		pri := toLandingTarget(cur[exits[0]])
		cur[relayIdx].Landing = pri
		lp := map[string]any{
			"primary":       map[string]any{"name": pri.Name, "host": pri.Host, "port": pri.Port},
			"active_target": pri.Host,
		}
		if len(exits) > 1 {
			fb := toLandingTarget(cur[exits[1]])
			lp["fallback"] = map[string]any{"name": fb.Name, "host": fb.Host, "port": fb.Port}
		}
		cur[relayIdx].LandingPolicy = lp
		out = map[string]any{
			"ok":            true,
			"paired":        true,
			"node":          cur[relayIdx].Name,
			"active_target": pri.Host,
		}
		return cur, nil
	})
	return out, err
}

func (m *NodeManager) ToggleWARP(name string, enabled bool) (map[string]any, error) {
	updated, err := m.Edit(name, func(n *Node) error {
		if enabled && (!n.Enabled || n.Landing != nil || n.ISP != nil) {
			return fmt.Errorf("%w: 请先启用节点并解绑其他出口", ErrInvalidNode)
		}
		n.WARPEnabled = enabled
		if n.WARP == nil {
			n.WARP = map[string]any{}
		}
		n.WARP["enabled"] = enabled
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "node": updated.Name, "warp_enabled": enabled}, nil
}

func (m *NodeManager) ToggleHY2(name, host string, enabled bool) (map[string]any, error) {
	var out map[string]any
	_, err := m.Update(func(cur []Node) ([]Node, error) {
		idx := -1
		for i := range cur {
			if (name != "" && sameNodeName(cur[i].Name, name)) || (name == "" && host != "" && sameNodeHost(cur[i].Host, host) && cur[i].Type != "hysteria2") {
				idx = i
				break
			}
		}
		if idx < 0 {
			return cur, ErrNodeNotFound
		}
		cur[idx].HY2Enabled = enabled
		hyName := cur[idx].Name + "-HY2"
		foundHY := false
		for i := range cur {
			if sameNodeName(cur[i].Name, hyName) || (sameNodeHost(cur[i].Host, cur[idx].Host) && cur[i].Type == "hysteria2") {
				cur[i].Enabled = enabled
				if enabled {
					if cur[idx].ISP != nil {
						ispCopy := *cur[idx].ISP
						cur[i].ISP = &ispCopy
					} else {
						cur[i].ISP = nil
					}
					cur[i].ExitIP = cur[idx].ExitIP
				}
				foundHY = true
			}
		}
		if enabled && !foundHY {
			base := cur[idx]
			var ispCopy *ISPConfig
			if base.ISP != nil {
				c := *base.ISP
				ispCopy = &c
			}
			pwBuf := make([]byte, 12)
			obfsBuf := make([]byte, 12)
			_, _ = rand.Read(pwBuf)
			_, _ = rand.Read(obfsBuf)
			cur = append(cur, Node{
				Name:                hyName,
				Host:                base.Host,
				IP:                  base.IP,
				ExitIP:              base.ExitIP,
				Port:                base.Port,
				Role:                base.Role,
				Type:                "hysteria2",
				SNI:                 base.SNI,
				Enabled:             true,
				Local:               base.Local,
				GroupID:             base.GroupID,
				ProvenanceID:        base.ProvenanceID,
				Password:            hex.EncodeToString(pwBuf),
				ObfsPassword:        hex.EncodeToString(obfsBuf),
				ISP:                 ispCopy,
				QuotaControlManaged: base.QuotaControlManaged,
			})
		}
		out = map[string]any{"ok": true, "node": cur[idx].Name, "hy2_enabled": enabled}
		return cur, nil
	})
	return out, err
}

func (n Node) QuotaManaged() bool {
	return n.QuotaControlManaged && n.Source != "external" && n.Source != "reverse_join" && !strings.EqualFold(n.OS, "windows") && !strings.EqualFold(n.SSHUser, "Administrator")
}

// WARPPort only selects a port on the local machine.
func (n Node) WARPPort() (int, error) {
	raw, exists := n.WARP["server_port"]
	if !exists {
		return 40000, nil
	}
	var port int
	switch v := raw.(type) {
	case int:
		port = v
	case float64:
		if v == float64(int(v)) {
			port = int(v)
		}
	}
	if port < 1 || port > 65535 {
		return 0, errors.New("无效的 WARP 代理端口")
	}
	return port, nil
}
