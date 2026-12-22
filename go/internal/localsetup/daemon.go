package localsetup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/skillreg"
)

type StateInfo struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	Origin    string `json:"origin"`
	Token     string `json:"token"`
	StartedAt string `json:"started_at"`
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

func WriteStateFile(path string, srv *Server) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	st := StateInfo{
		PID:       os.Getpid(),
		Port:      srv.Port(),
		Origin:    srv.Guard.Origin,
		Token:     srv.Guard.Token,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	return os.Rename(tmp, path)
}

func RemoveOwnStateFile(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var st StateInfo
	if json.Unmarshal(raw, &st) == nil && st.PID == os.Getpid() {
		_ = os.Remove(path)
	}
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
	// Accept only the exact origin emitted by WriteStateFile, never URL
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

type RunOptions struct {
	Port              int
	NoBrowser         bool
	ForceNew          bool
	StateFile         string
	DiagLog           string
	Version           string
	OpenBrowser       func(string)
	InstallWorkflow   InstallWorkflowFactory
	NodeWorkflow      NodeWorkflowFactory
	AutoRegisterSkill bool
	SkillOptions      *skillreg.Options
}

func RunUI(opts RunOptions) int {
	statePath := opts.StateFile
	if statePath == "" {
		statePath = DefaultStatePath()
	}
	diagPath := opts.DiagLog
	if diagPath == "" {
		diagPath = DefaultDiagLogPath()
	}
	openFn := opts.OpenBrowser
	if openFn == nil {
		openFn = OpenBrowser
	}

	if !opts.ForceNew {
		if existing := ProbeRunningDaemon(statePath); existing != nil {
			if opts.AutoRegisterSkill {
				var skOpts skillreg.Options
				if opts.SkillOptions != nil {
					skOpts = *opts.SkillOptions
				}
				if skOpts.OptOutFile == "" {
					skOpts.OptOutFile = filepath.Join(filepath.Dir(statePath), "skill_autosetup_disabled")
				}
				_ = skillreg.Ensure(skOpts)
			}
			fmt.Println("已接管正在运行的本地安装服务：" + existing.Origin)
			if !opts.NoBrowser {
				openFn(existing.Origin)
			}
			return 0
		}
	}

	skOpts := opts.SkillOptions
	if skOpts == nil {
		skOpts = &skillreg.Options{OptOutFile: filepath.Join(filepath.Dir(statePath), "skill_autosetup_disabled")}
	} else if skOpts.OptOutFile == "" {
		cp := *skOpts
		cp.OptOutFile = filepath.Join(filepath.Dir(statePath), "skill_autosetup_disabled")
		skOpts = &cp
	}
	srv, err := NewServer(ServerOptions{
		Port:              opts.Port,
		NoBrowser:         opts.NoBrowser,
		Version:           opts.Version,
		DiagLogPath:       diagPath,
		OpenLocal:         opts.OpenBrowser,
		OnQuit:            func() { RemoveOwnStateFile(statePath) },
		InstallWorkflow:   opts.InstallWorkflow,
		NodeWorkflow:      opts.NodeWorkflow,
		AutoRegisterSkill: opts.AutoRegisterSkill,
		SkillOptions:      skOpts,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动本地安装服务失败: %v\n", err)
		return 1
	}
	if err := WriteStateFile(statePath, srv); err != nil {
		_ = srv.Close()
		fmt.Fprintf(os.Stderr, "写入本地状态文件失败: %v\n", err)
		return 1
	}
	srv.Diag.Emit("local_ui_started", map[string]any{"port": srv.Port(), "headless": opts.NoBrowser})
	fmt.Println("本地安装入口：" + srv.Guard.Origin)
	if !opts.NoBrowser {
		openFn(srv.Guard.Origin)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		RemoveOwnStateFile(statePath)
		_ = srv.Close()
	}()

	err = srv.Serve()
	RemoveOwnStateFile(statePath)
	if err != nil {
		return 1
	}
	return 0
}
