package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// StateInfo describes a running localsetup daemon persisted in local_agent.json.
type StateInfo struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	Origin    string `json:"origin"`
	Token     string `json:"token"`
	StartedAt string `json:"started_at"`
}

func CookieNameForPort(port int) string {
	return fmt.Sprintf("ownline_setup_%d", port)
}

func DefaultStatePath() string {
	if ov := strings.TrimSpace(os.Getenv("OWNLINE_LOCAL_STATE")); ov != "" {
		return ov
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		cfgDir = os.TempDir()
	}
	return filepath.Join(cfgDir, "ownline", "local_agent.json")
}

func DefaultDiagLogPath() string {
	if ov := strings.TrimSpace(os.Getenv("OWNLINE_DIAG_LOG")); ov != "" {
		return ov
	}
	return filepath.Join(filepath.Dir(DefaultStatePath()), "local_diag.jsonl")
}

func DefaultSkillOptOutPath() string {
	return filepath.Join(filepath.Dir(DefaultStatePath()), "skill_autosetup_disabled")
}

func ProbeRunningDaemon(statePath string) *StateInfo {
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return nil
	}
	var st StateInfo
	if err := json.Unmarshal(raw, &st); err != nil || st.Origin == "" || st.Token == "" {
		return nil
	}
	// Accept only the exact loopback origin emitted by WriteStateFile, never URL
	// credentials, an alternate authority, query, fragment or subpath.
	if st.Port < 1 || st.Port > 65535 || st.Origin != fmt.Sprintf("http://127.0.0.1:%d", st.Port) || strings.ContainsAny(st.Token, ";\r\n") {
		return nil
	}
	cli := &http.Client{
		Timeout: 1500 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(st.Origin, "/")+"/api/status", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Cookie", CookieNameForPort(st.Port)+"="+st.Token)
	resp, err := cli.Do(req)
	if err != nil {
		return nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return &st
	}
	return nil
}

func IsGUIAvailable() bool {
	if strings.TrimSpace(os.Getenv("OWNLINE_HEADLESS")) == "1" {
		return false
	}
	hasDisp := strings.TrimSpace(os.Getenv("DISPLAY")) != "" || strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		inSSH := strings.TrimSpace(os.Getenv("SSH_CONNECTION")) != "" || strings.TrimSpace(os.Getenv("SSH_TTY")) != ""
		return !(inSSH && !hasDisp)
	}
	return hasDisp
}

func OpenBrowser(targetURL string) {
	if !IsGUIAvailable() {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		if p, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command(p, targetURL)
		}
	}
	if cmd != nil {
		_ = cmd.Start()
	}
}

// ReadRecentDiagEvents reads up to limit (clamped to 1..200) recent JSONL entries
// from the local diagnostic log without importing localsetup.
func ReadRecentDiagEvents(path string, limit int) []map[string]any {
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return []map[string]any{}
	}
	f, err := os.Open(path)
	if err != nil {
		return []map[string]any{}
	}
	defer f.Close()
	out := make([]map[string]any, 0, limit)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" {
			continue
		}
		var item map[string]any
		if err := json.Unmarshal([]byte(ln), &item); err == nil && item != nil {
			out = append(out, item)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
