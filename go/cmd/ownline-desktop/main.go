package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/vault"
)

const Version = "v1.3.11"

// App exposes Wails-bindable methods for ui/apps/desktop.
type App struct {
	vault *vault.BlindVault
}

func NewApp() *App {
	return &App{vault: vault.New()}
}

func (a *App) Doctor() map[string]any {
	ob, obErr := contracts.LoadOnboarding()
	cat, errErr := contracts.LoadErrors()
	return map[string]any{
		"ok":              obErr == nil && errErr == nil,
		"version":         Version,
		"platform":        runtime.GOOS,
		"arch":            runtime.GOARCH,
		"contracts_ready": obErr == nil && errErr == nil && len(ob.VPSOptions) > 0 && len(cat.Errors) > 0,
	}
}

func (a *App) ParsePaste(raw string) sshkit.ParsedServerInput {
	return sshkit.ParseServerInput(raw)
}

func (a *App) ValidatePassword(password string) sshkit.PasswordStrengthResult {
	return sshkit.ValidatePasswordStrength(password)
}

func (a *App) ProbePorts(host string, sshPort int) []sshkit.PortProbeResult {
	if sshPort < 1 || sshPort > 65535 {
		sshPort = 22
	}
	specs := []sshkit.PortSpec{
		{Port: sshPort, Proto: "tcp"},
		{Port: 80, Proto: "tcp"},
		{Port: 443, Proto: "tcp"},
		{Port: 443, Proto: "udp"},
		{Port: 8443, Proto: "tcp"},
	}
	timeout := 2 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout*time.Duration(len(specs)+1))
	defer cancel()
	return sshkit.ProbePorts(ctx, host, specs, timeout)
}

func (a *App) GetNodes() []map[string]any {
	return []map[string]any{}
}

func (a *App) GetStatus() map[string]any {
	return map[string]any{"ok": false, "service_active": false, "connected": false}
}

func (a *App) GetQuotaGuard() map[string]any {
	return map[string]any{
		"ok":          false,
		"usage_fresh": false,
		"watermarks":  map[string]int{"warning": 75, "tripped": 85},
		"guards":      []any{},
	}
}

func (a *App) Onboarding() (contracts.Onboarding, error) {
	return contracts.LoadOnboarding()
}

func (a *App) LookupError(code string) (contracts.ErrorSpec, bool, error) {
	return contracts.LookupError(code)
}

func (a *App) VaultCreateHandle(slot string, payload map[string]string) (vault.HandleSummary, error) {
	return a.vault.CreateHandle(slot, payload)
}

func (a *App) VaultList() []vault.HandleSummary {
	return a.vault.ListSummaries()
}

func (a *App) VaultClear(handle string) bool {
	return a.vault.Clear(handle)
}

func (a *App) VaultClearAll() int {
	return a.vault.ClearAll()
}

// Shutdown is invoked on native window close to wipe in-memory credentials.
func (a *App) Shutdown() {
	a.vault.ClearAll()
}

func main() {
	selfCheck := flag.Bool("self-check", false, "run headless desktop binding self-check and exit")
	flag.Parse()

	app := NewApp()
	defer app.Shutdown()

	if *selfCheck {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(app.Doctor())
		return
	}

	fmt.Fprintln(os.Stderr, "ownline-desktop scaffold ready; wire Wails v2 runtime in P1 (use --self-check for headless verification)")
}
