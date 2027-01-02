package localsetup

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/agent"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/skillreg"
)

type StateInfo = agent.StateInfo

func DefaultStatePath() string { return agent.DefaultStatePath() }

func DefaultDiagLogPath() string { return agent.DefaultDiagLogPath() }

func DefaultSkillOptOutPath() string { return agent.DefaultSkillOptOutPath() }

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
	return agent.ProbeRunningDaemon(statePath)
}

func IsGUIAvailable() bool {
	return agent.IsGUIAvailable()
}

func OpenBrowser(targetURL string) {
	agent.OpenBrowser(targetURL)
}

type RunOptions struct {
	Port              int
	NoBrowser         bool
	ForceNew          bool
	StateFile         string
	DiagLog           string
	Version           string
	OpenBrowser       func(string)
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
		StatePath:         statePath,
		DiagLogPath:       diagPath,
		OpenLocal:         opts.OpenBrowser,
		OnQuit:            func() { RemoveOwnStateFile(statePath) },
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
