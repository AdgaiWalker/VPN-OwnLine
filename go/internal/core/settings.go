package core

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

// SettingsStore is the single-writer boundary for settings.json and quota_settings.json.
type SettingsStore struct {
	dataDir string
}

func NewSettingsStore(dataDir string) *SettingsStore {
	return &SettingsStore{dataDir: dataDir}
}

func (s *SettingsStore) SettingsPath() string {
	return filepath.Join(s.dataDir, "settings.json")
}

func (s *SettingsStore) QuotaSettingsPath() string {
	return filepath.Join(s.dataDir, "quota_settings.json")
}

func (s *SettingsStore) LoadSettings() (map[string]any, error) {
	m, err := store.LoadJSON(s.SettingsPath(), map[string]any{})
	if m == nil {
		m = map[string]any{}
	}
	return m, err
}

func (s *SettingsStore) UpdateSettings(fn func(map[string]any) (map[string]any, error)) (map[string]any, error) {
	return store.UpdateJSON(s.SettingsPath(), map[string]any{}, func(cur map[string]any) (map[string]any, error) {
		if cur == nil {
			cur = map[string]any{}
		}
		return fn(cur)
	})
}

func (s *SettingsStore) SetSubToken(tok string) (map[string]any, error) {
	return s.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["sub_token"] = tok
		return cur, nil
	})
}

func (s *SettingsStore) SetDomain(domain string) (map[string]any, error) {
	return s.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["domain"] = domain
		return cur, nil
	})
}

func (s *SettingsStore) SetProbeVantage(vantage string) (map[string]any, error) {
	return s.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		cur["probe_vantage"] = vantage
		return cur, nil
	})
}

func (s *SettingsStore) LoadQuotaThreshold() int {
	m, _ := store.LoadJSON(s.QuotaSettingsPath(), map[string]any{})
	if raw, ok := m["threshold"]; ok {
		if f, ok := raw.(float64); ok && f >= 1 && f <= 100 && f == math.Trunc(f) {
			return int(f)
		}
	}
	return 85
}

func (s *SettingsStore) SaveQuotaThreshold(threshold int) error {
	if threshold < 1 || threshold > 100 {
		return errors.New("quota threshold must be between 1 and 100")
	}
	return store.DumpJSON(s.QuotaSettingsPath(), map[string]any{"threshold": threshold})
}

// SeedOptions controls idempotent control-plane initialization (`ownlined seed`).
type SeedOptions struct {
	PubIP           string
	Domain          string
	SubToken        string
	SubPort         int
	RequireInitPass bool
	Node            *Node
}

// Seed initializes settings.json, nodes.json, and optional .initial-password-required marker atomically (0600).
func (s *SettingsStore) Seed(nm *NodeManager, opts SeedOptions) (map[string]any, error) {
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return nil, err
	}
	subTok := ""
	settings, err := s.UpdateSettings(func(cur map[string]any) (map[string]any, error) {
		if existing, ok := cur["sub_token"].(string); ok && strings.TrimSpace(existing) != "" {
			subTok = strings.TrimSpace(existing)
		} else if strings.TrimSpace(opts.SubToken) != "" {
			subTok = strings.TrimSpace(opts.SubToken)
			cur["sub_token"] = subTok
		} else {
			buf := make([]byte, 32)
			if _, rerr := rand.Read(buf); rerr != nil {
				return cur, rerr
			}
			subTok = hex.EncodeToString(buf)
			cur["sub_token"] = subTok
		}
		if opts.Domain != "" {
			cur["domain"] = opts.Domain
		} else if _, hasDom := cur["domain"]; !hasDom && opts.PubIP != "" {
			cur["domain"] = opts.PubIP
		}
		if opts.SubPort > 0 {
			cur["sub_port"] = opts.SubPort
		}
		return cur, nil
	})
	if err != nil {
		return nil, err
	}
	if nm != nil {
		if opts.Node != nil {
			if err := nm.Upsert(*opts.Node); err != nil {
				return nil, err
			}
		} else {
			if _, err := os.Stat(nm.NodesPath()); os.IsNotExist(err) {
				if err := nm.SaveAll([]Node{}); err != nil {
					return nil, err
				}
			}
		}
	}
	if opts.RequireInitPass {
		marker := filepath.Join(s.dataDir, ".initial-password-required")
		if err := store.AtomicWriteFile(marker, []byte("1\n"), 0o600); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"ok":        true,
		"sub_token": subTok,
		"domain":    settings["domain"],
	}, nil
}

// GenerateSelfSignedCertPEM creates a >= 2048-bit RSA self-signed TLS certificate for Hysteria2.
func GenerateSelfSignedCertPEM(cn string) (certPEM, keyPEM []byte, err error) {
	if strings.TrimSpace(cn) == "" {
		cn = "www.apple.com"
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("generate rsa-2048 key: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("generate serial: %w", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              []string{cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM, nil
}
