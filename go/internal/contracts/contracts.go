package contracts

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed embedded/*.json
var embeddedFS embed.FS

// Version is the application release version sourced from embedded/version.json.
// It may be overridden at build time via:
// -ldflags "-X github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts.Version=vX.Y.Z"
// When unset at link time, init loads it from embedded/version.json.
var Version string

func init() {
	if Version == "" {
		Version = loadEmbeddedVersion()
	}
}

type versionDoc struct {
	Version string `json:"version"`
}

func loadEmbeddedVersion() string {
	raw, err := embeddedFS.ReadFile("embedded/version.json")
	if err != nil {
		panic(fmt.Sprintf("read embedded version.json: %v", err))
	}
	var doc versionDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version == "" {
		panic(fmt.Sprintf("parse embedded version.json: %v", err))
	}
	return doc.Version
}

type UXSchema struct {
	SchemaVersion int      `json:"schema_version"`
	UpdatedAt     string   `json:"updated_at"`
	Episodes      []string `json:"episodes"`
	Outcomes      []string `json:"outcomes"`
	Triggers      []string `json:"triggers"`
	Surfaces      []string `json:"surfaces"`
	Platforms     []string `json:"platforms"`
	FrictionKeys  []string `json:"friction_keys"`
}

type VPSOption struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	CostRange string `json:"cost_range"`
	Note      string `json:"note"`
	CheckedAt string `json:"checked_at"`
}

type ServerRequirements struct {
	OS    string   `json:"os"`
	Ports []string `json:"ports"`
}

type Onboarding struct {
	SchemaVersion      int                `json:"schema_version"`
	CheckedAt          string             `json:"checked_at"`
	PriceNote          string             `json:"price_note"`
	VPSOptions         []VPSOption        `json:"vps_options"`
	ServerRequirements ServerRequirements `json:"server_requirements"`
	AgentBrief         string             `json:"agent_brief"`
}

type ErrorSpec struct {
	Title      string            `json:"title"`
	Cause      string            `json:"cause"`
	Uncertain  bool              `json:"uncertain"`
	Steps      []string          `json:"steps"`
	CloudHints map[string]string `json:"cloud_hints"`
}

type ErrorCatalog struct {
	SchemaVersion int                  `json:"schema_version"`
	UpdatedAt     string               `json:"updated_at"`
	Errors        map[string]ErrorSpec `json:"errors"`
}

type AIDomains struct {
	SchemaVersion int      `json:"schema_version"`
	UpdatedAt     string   `json:"updated_at"`
	Keywords      []string `json:"keywords"`
	Suffixes      []string `json:"suffixes"`
}

type PasswordPolicy struct {
	SchemaVersion     int      `json:"schema_version"`
	UpdatedAt         string   `json:"updated_at"`
	MinLength         int      `json:"min_length"`
	MinVarietyUnder16 int      `json:"min_variety_under_16"`
	WeakPrefixes      []string `json:"weak_prefixes"`
	Blocklist         []string `json:"blocklist"`
}

type DependencyComponent struct {
	Repo                  string            `json:"repo"`
	Version               string            `json:"version"`
	MinCompatibleVersion  string            `json:"min_compatible_version"`
	BinaryPath            string            `json:"binary_path"`
	ServiceName           string            `json:"service_name"`
	HashAlgorithm         string            `json:"hash_algorithm"`
	URLTemplate           string            `json:"url_template"`
	ArchiveMemberTemplate string            `json:"archive_member_template"`
	Checksums             map[string]string `json:"checksums"`
}

type Dependencies struct {
	SchemaVersion int                            `json:"schema_version"`
	UpdatedAt     string                         `json:"updated_at"`
	Components    map[string]DependencyComponent `json:"components"`
}

func readContractBytes(overrideDir, name string) ([]byte, error) {
	if overrideDir != "" {
		if data, err := os.ReadFile(filepath.Join(overrideDir, name)); err == nil {
			return data, nil
		}
	}
	return embeddedFS.ReadFile("embedded/" + name)
}

func LoadOnboarding(overrideDir ...string) (Onboarding, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "onboarding.json")
	if err != nil {
		return Onboarding{}, err
	}
	var out Onboarding
	if err := json.Unmarshal(raw, &out); err != nil {
		return Onboarding{}, fmt.Errorf("parse onboarding.json: %w", err)
	}
	return out, nil
}

func LoadErrors(overrideDir ...string) (ErrorCatalog, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "errors.json")
	if err != nil {
		return ErrorCatalog{}, err
	}
	var out ErrorCatalog
	if err := json.Unmarshal(raw, &out); err != nil {
		return ErrorCatalog{}, fmt.Errorf("parse errors.json: %w", err)
	}
	return out, nil
}

func LookupError(code string, overrideDir ...string) (ErrorSpec, bool, error) {
	cat, err := LoadErrors(overrideDir...)
	if err != nil {
		return ErrorSpec{}, false, err
	}
	spec, ok := cat.Errors[code]
	return spec, ok, nil
}

func LoadAIDomains(overrideDir ...string) (AIDomains, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "ai-domains.json")
	if err != nil {
		return AIDomains{}, err
	}
	var out AIDomains
	if err := json.Unmarshal(raw, &out); err != nil {
		return AIDomains{}, fmt.Errorf("parse ai-domains.json: %w", err)
	}
	return out, nil
}

func LoadPasswordPolicy(overrideDir ...string) (PasswordPolicy, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "password-policy.json")
	if err != nil {
		return PasswordPolicy{}, err
	}
	var out PasswordPolicy
	if err := json.Unmarshal(raw, &out); err != nil {
		return PasswordPolicy{}, fmt.Errorf("parse password-policy.json: %w", err)
	}
	return out, nil
}

func LoadDependencies(overrideDir ...string) (Dependencies, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "dependencies.json")
	if err != nil {
		return Dependencies{}, err
	}
	var out Dependencies
	if err := json.Unmarshal(raw, &out); err != nil {
		return Dependencies{}, fmt.Errorf("parse dependencies.json: %w", err)
	}
	return out, nil
}

func LoadUXSchema(overrideDir ...string) (UXSchema, error) {
	dir := ""
	if len(overrideDir) > 0 {
		dir = overrideDir[0]
	}
	raw, err := readContractBytes(dir, "ux-schema.json")
	if err != nil {
		return UXSchema{}, err
	}
	var out UXSchema
	if err := json.Unmarshal(raw, &out); err != nil {
		return UXSchema{}, fmt.Errorf("parse ux-schema.json: %w", err)
	}
	return out, nil
}
