package core

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var (
	ErrConfirmationRequired = errors.New("confirmation required")
	ErrNodeNotFound         = errors.New("node not found")
	ErrInvalidNode          = errors.New("invalid node")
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
	Type                string         `json:"type"`
	ExitCountry         string         `json:"exit_country,omitempty"`
	Health              string         `json:"health,omitempty"`
	Enabled             bool           `json:"enabled"`
	CleanupPending      bool           `json:"cleanup_pending,omitempty"`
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
	ISP                 *ISPConfig     `json:"isp,omitempty"`
	Landing             *LandingTarget `json:"landing,omitempty"`
	LandingPolicy       map[string]any `json:"landing_policy,omitempty"`
	QuotaControlManaged bool           `json:"quota_control_managed,omitempty"`
	Source              string         `json:"source,omitempty"`
	ResetDay            any            `json:"reset_day,omitempty"`
}

var knownNodeKeys = map[string]struct{}{
	"name": {}, "display_name": {}, "host": {}, "ip": {}, "exit_ip": {}, "port": {},
	"role": {}, "type": {}, "exit_country": {}, "health": {}, "enabled": {}, "cleanup_pending": {},
	"uuid": {}, "pbk": {}, "private_key": {}, "sid": {}, "sni": {}, "password": {},
	"obfs_password": {}, "up_mbps": {}, "down_mbps": {}, "cert_path": {}, "key_path": {},
	"isp": {}, "landing": {}, "landing_policy": {}, "quota_control_managed": {}, "source": {}, "reset_day": {},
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
	Type                string                     `json:"type"`
	ExitCountry         string                     `json:"exit_country,omitempty"`
	Health              string                     `json:"health,omitempty"`
	Enabled             bool                       `json:"enabled"`
	CleanupPending      bool                       `json:"cleanup_pending,omitempty"`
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
	ISP                 *ISPConfig                 `json:"isp,omitempty"`
	Landing             *LandingTarget             `json:"landing,omitempty"`
	LandingPolicy       map[string]any             `json:"landing_policy,omitempty"`
	QuotaControlManaged bool                       `json:"quota_control_managed,omitempty"`
	Source              string                     `json:"source,omitempty"`
	ResetDay            any                        `json:"reset_day,omitempty"`
	Extra               map[string]json.RawMessage `json:"-"`
}

func (n *Node) UnmarshalJSON(data []byte) error {
	var a nodeAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*n = Node{
		Name: a.Name, DisplayName: a.DisplayName, Host: a.Host, IP: a.IP, ExitIP: a.ExitIP,
		Port: a.Port, Role: a.Role, Type: a.Type, ExitCountry: a.ExitCountry, Health: a.Health,
		Enabled: a.Enabled, CleanupPending: a.CleanupPending, UUID: a.UUID, PublicKey: a.PublicKey,
		PrivateKey: a.PrivateKey, ShortID: a.ShortID, SNI: a.SNI, Password: a.Password,
		ObfsPassword: a.ObfsPassword, UpMbps: a.UpMbps, DownMbps: a.DownMbps,
		CertPath: a.CertPath, KeyPath: a.KeyPath, ISP: a.ISP, Landing: a.Landing,
		LandingPolicy: a.LandingPolicy, QuotaControlManaged: a.QuotaControlManaged,
		Source: a.Source, ResetDay: a.ResetDay,
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return err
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
	a := nodeAlias{
		Name: n.Name, DisplayName: n.DisplayName, Host: n.Host, IP: n.IP, ExitIP: n.ExitIP,
		Port: n.Port, Role: n.Role, Type: n.Type, ExitCountry: n.ExitCountry, Health: n.Health,
		Enabled: n.Enabled, CleanupPending: n.CleanupPending, UUID: n.UUID, PublicKey: n.PublicKey,
		PrivateKey: n.PrivateKey, ShortID: n.ShortID, SNI: n.SNI, Password: n.Password,
		ObfsPassword: n.ObfsPassword, UpMbps: n.UpMbps, DownMbps: n.DownMbps,
		CertPath: n.CertPath, KeyPath: n.KeyPath, ISP: n.ISP, Landing: n.Landing,
		LandingPolicy: n.LandingPolicy, QuotaControlManaged: n.QuotaControlManaged,
		Source: n.Source, ResetDay: n.ResetDay,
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
}

func NewNodeManager(dataDir string) *NodeManager {
	return &NodeManager{nodesPath: filepath.Join(dataDir, "nodes.json")}
}

func (m *NodeManager) List() ([]Node, error) {
	return store.LoadJSON(m.nodesPath, []Node{})
}

func (m *NodeManager) Get(name string) (Node, bool, error) {
	nodes, err := m.List()
	if err != nil {
		return Node{}, false, err
	}
	for _, n := range nodes {
		if n.Name == name {
			return n, true, nil
		}
	}
	return Node{}, false, nil
}

func (m *NodeManager) Upsert(node Node) error {
	if node.Name == "" || node.Host == "" {
		return ErrInvalidNode
	}
	_, err := store.UpdateJSON(m.nodesPath, []Node{}, func(cur []Node) ([]Node, error) {
		for i := range cur {
			if cur[i].Name == node.Name {
				if len(node.Extra) == 0 && len(cur[i].Extra) > 0 {
					node.Extra = cur[i].Extra
				}
				cur[i] = node
				return cur, nil
			}
		}
		return append(cur, node), nil
	})
	return err
}

func (m *NodeManager) Edit(name string, mutate func(n *Node) error) (Node, error) {
	if name == "" {
		return Node{}, ErrInvalidNode
	}
	var updated Node
	_, err := store.UpdateJSON(m.nodesPath, []Node{}, func(cur []Node) ([]Node, error) {
		idx := -1
		for i := range cur {
			if cur[i].Name == name {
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
		if candidate.Name == "" || candidate.Host == "" {
			return cur, ErrInvalidNode
		}
		for i := range cur {
			if i != idx && cur[i].Name == candidate.Name {
				return cur, ErrInvalidNode
			}
		}
		cur[idx] = candidate
		updated = candidate
		return cur, nil
	})
	return updated, err
}

func (m *NodeManager) Remove(name string, cleanupConfirmed bool) error {
	if !cleanupConfirmed {
		return ErrConfirmationRequired
	}
	if name == "" {
		return ErrInvalidNode
	}
	found := false
	_, err := store.UpdateJSON(m.nodesPath, []Node{}, func(cur []Node) ([]Node, error) {
		next := make([]Node, 0, len(cur))
		for _, n := range cur {
			if n.Name == name {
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
