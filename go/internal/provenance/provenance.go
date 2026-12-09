package provenance

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	SystemIdentifier    = "Evergreen-OwnLine"
	ProvenancePathLinux = "/etc/sing-box/.evergreen-provenance.json"
	ProvenancePathWin   = `C:\ProgramData\sing-box\.evergreen-provenance.json`
)

type Manifest struct {
	System       string `json:"system"`
	MasterID     string `json:"master_id"`
	NodeID       string `json:"node_id"`
	InstalledAt  int64  `json:"installed_at"`
	ConfigSHA256 string `json:"config_sha256"`
	Signature    string `json:"signature"`
}

func ComputeConfigSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ComputeSignature(nodeID string, installedAt int64, configSHA256 string, masterSecret []byte) string {
	mac := hmac.New(sha256.New, masterSecret)
	msg := SystemIdentifier + ":" + nodeID + ":" + strconv.FormatInt(installedAt, 10) + ":" + configSHA256
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func SignProvenance(nodeID, configSHA256 string, masterSecret []byte, installedAt int64, masterID string) Manifest {
	if installedAt == 0 {
		installedAt = time.Now().Unix()
	}
	if masterID == "" {
		masterID = "walker-master-01"
	}
	return Manifest{
		System:       SystemIdentifier,
		MasterID:     masterID,
		NodeID:       nodeID,
		InstalledAt:  installedAt,
		ConfigSHA256: configSHA256,
		Signature:    ComputeSignature(nodeID, installedAt, configSHA256, masterSecret),
	}
}

func VerifyProvenance(m Manifest, masterSecret []byte) (bool, string) {
	if len(masterSecret) == 0 {
		return false, "missing master secret"
	}
	if m.System != SystemIdentifier {
		return false, fmt.Sprintf("system identifier mismatch: %s", m.System)
	}
	if m.NodeID == "" || m.InstalledAt == 0 || m.ConfigSHA256 == "" || m.Signature == "" {
		return false, "missing required provenance fields"
	}
	expected := ComputeSignature(m.NodeID, m.InstalledAt, m.ConfigSHA256, masterSecret)
	if !hmac.Equal([]byte(expected), []byte(m.Signature)) {
		return false, "HMAC-SHA256 provenance signature mismatch"
	}
	return true, "ok"
}

func LoadMasterSecret(dataDir string, create bool) ([]byte, error) {
	if dataDir == "" {
		dataDir = "/opt/web-data"
	}
	path := filepath.Join(dataDir, "master_secret")
	if create {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				return nil, err
			}
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err == nil {
				_, werr := f.WriteString(hex.EncodeToString(buf) + "\n")
				_ = f.Sync()
				_ = f.Close()
				if werr != nil {
					return nil, werr
				}
			}
		}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("master_secret must be a regular file")
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("master_secret permissions must be 0600")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	val := strings.TrimSpace(string(raw))
	if len(val) != 64 {
		return nil, errors.New("invalid master_secret hex length")
	}
	return hex.DecodeString(val)
}
