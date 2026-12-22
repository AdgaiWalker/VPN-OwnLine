package skillreg

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	OwnLineSkillName     = "ownline-local"
	OwnLineManagedMarker = "<!-- managed-by: ownline skill setup -->"
	SkipAutoSetupEnvVar  = "OWNLINE_SKIP_SKILL_AUTOSETUP"
)

// Spec defines an application's self-registering Agent Skill stub.
// This package uses Go stdlib only so it can be reused across projects.
type Spec struct {
	Name          string
	Title         string
	Description   string
	ManagedMarker string
	BinaryName    string
	SkillArgs     string
	StatusArgs    string
	RemoveArgs    string
	Hint          string
}

// OwnLineSpec returns the default registration spec for OwnLine.
func OwnLineSpec() Spec {
	return Spec{
		Name:          OwnLineSkillName,
		Title:         "OwnLine Local Assistant",
		Description:   "当用户需要安装自有 Linux VPS 专线、配置 OwnLine、查节点或面板状态、或给 iPhone/Shadowrocket 接入专线时使用（OwnLine local CLI & MCP）。",
		ManagedMarker: OwnLineManagedMarker,
		BinaryName:    "ownline",
		SkillArgs:     "skill",
		StatusArgs:    "skill status",
		RemoveArgs:    "skill remove",
		Hint:          "OwnLine is installed locally on this computer.",
	}
}

type Options struct {
	Spec       Spec
	HomeDir    string
	ExecPath   string
	GOOS       string
	SkipLink   bool
	OptOutFile string
}

type Target struct {
	Host       string
	RootDir    string
	SkillDir   string
	SkillFile  string
	AutoCreate bool
}

type TargetStatus struct {
	Host    string `json:"host"`
	Path    string `json:"path"`
	State   string `json:"state"`
	Managed bool   `json:"managed"`
	Error   string `json:"error,omitempty"`
}

type Result struct {
	OK           bool           `json:"ok"`
	Action       string         `json:"action"`
	SkillName    string         `json:"skill_name"`
	ExecPath     string         `json:"exec_path"`
	Command      string         `json:"command"`
	BinLink      string         `json:"bin_link,omitempty"`
	BinLinkState string         `json:"bin_link_state,omitempty"`
	Translocated bool           `json:"translocated,omitempty"`
	Skipped      bool           `json:"skipped,omitempty"`
	Registered   bool           `json:"registered"`
	ManagedCount int            `json:"managed_count"`
	Targets      []TargetStatus `json:"targets"`
	Message      string         `json:"message,omitempty"`
}

// SkipAutoSetupEnv reports whether automatic skill registration is opted out via env.
func SkipAutoSetupEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(SkipAutoSetupEnvVar)))
	return v == "1" || v == "true" || v == "yes"
}

// IsTranslocatedPath reports whether path runs inside macOS Gatekeeper AppTranslocation.
func IsTranslocatedPath(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	return strings.Contains(filepath.ToSlash(p), "/AppTranslocation/")
}

func resolveOptions(opts Options) (Options, error) {
	if opts.Spec.Name == "" {
		opts.Spec = OwnLineSpec()
	}
	if opts.Spec.ManagedMarker == "" {
		opts.Spec.ManagedMarker = fmt.Sprintf("<!-- managed-by: %s skill setup -->", opts.Spec.Name)
	}
	if opts.Spec.SkillArgs == "" {
		opts.Spec.SkillArgs = "skill"
	}
	if opts.Spec.StatusArgs == "" {
		opts.Spec.StatusArgs = "skill status"
	}
	if opts.Spec.RemoveArgs == "" {
		opts.Spec.RemoveArgs = "skill remove"
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	if strings.TrimSpace(opts.HomeDir) == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return opts, err
		}
		opts.HomeDir = h
	}
	if strings.TrimSpace(opts.ExecPath) == "" {
		exe, err := os.Executable()
		if err != nil {
			return opts, err
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			exe = resolved
		}
		opts.ExecPath = filepath.Clean(exe)
	} else {
		opts.ExecPath = filepath.Clean(opts.ExecPath)
	}
	return opts, nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func pathExistsLstat(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// CandidateTargets returns all supported Agent skill target locations for homeDir.
func CandidateTargets(homeDir, skillName string) []Target {
	return []Target{
		{
			Host:       "agents",
			RootDir:    homeDir,
			SkillDir:   filepath.Join(homeDir, ".agents", "skills", skillName),
			SkillFile:  filepath.Join(homeDir, ".agents", "skills", skillName, "SKILL.md"),
			AutoCreate: true,
		},
		{
			Host:      "claude",
			RootDir:   filepath.Join(homeDir, ".claude"),
			SkillDir:  filepath.Join(homeDir, ".claude", "skills", skillName),
			SkillFile: filepath.Join(homeDir, ".claude", "skills", skillName, "SKILL.md"),
		},
		{
			Host:      "gemini",
			RootDir:   filepath.Join(homeDir, ".gemini", "config"),
			SkillDir:  filepath.Join(homeDir, ".gemini", "config", "skills", skillName),
			SkillFile: filepath.Join(homeDir, ".gemini", "config", "skills", skillName, "SKILL.md"),
		},
		{
			Host:      "codex",
			RootDir:   filepath.Join(homeDir, ".codex"),
			SkillDir:  filepath.Join(homeDir, ".codex", "skills", skillName),
			SkillFile: filepath.Join(homeDir, ".codex", "skills", skillName, "SKILL.md"),
		},
	}
}

// ShellCommand formats an executable path safely for shell snippets in SKILL.md.
func ShellCommand(execPath, goos string) string {
	if execPath == "" {
		return "ownline"
	}
	if goos == "windows" {
		if strings.ContainsAny(execPath, " \t&()[]{}^=;!'+,`~") {
			return `"` + strings.ReplaceAll(execPath, `"`, `\"`) + `"`
		}
		return execPath
	}
	safe := true
	for _, r := range execPath {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("_./:-@+", r)) {
			safe = false
			break
		}
	}
	if safe {
		return execPath
	}
	return "'" + strings.ReplaceAll(execPath, "'", `'\''`) + "'"
}

// yamlScalar returns a safe single-line YAML scalar for frontmatter fields.
func yamlScalar(s string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " ")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(clean, `:#"'[]{}|>*&!%@`+"`") || strings.HasPrefix(clean, "-") || strings.HasPrefix(clean, "?")
	if !needsQuote {
		return clean
	}
	escaped := strings.ReplaceAll(clean, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// RenderStub produces the compact SKILL.md pointer file placed in Agent skill directories.
func RenderStub(spec Spec, execPath, binLink, goos string) string {
	cmd := ShellCommand(execPath, goos)
	title := spec.Title
	if title == "" {
		title = spec.Name
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + yamlScalar(spec.Name) + "\n")
	b.WriteString("description: " + yamlScalar(spec.Description) + "\n")
	b.WriteString("---\n\n")
	b.WriteString(spec.ManagedMarker + "\n\n")
	b.WriteString("# " + title + "\n\n")
	if spec.Hint != "" {
		b.WriteString(spec.Hint + "\n\n")
	}
	b.WriteString("Before running any OwnLine task, execute the command below to load the full, version-matched instructions and safety rules:\n\n")
	b.WriteString("```sh\n")
	b.WriteString(cmd + " " + spec.SkillArgs + "\n")
	b.WriteString("```\n\n")
	if binLink != "" && spec.BinaryName != "" {
		b.WriteString("If `~/.local/bin` is on `PATH`, you can also run `" + spec.BinaryName + " " + spec.SkillArgs + "`.\n\n")
	}
	b.WriteString("- Check skill status: `" + cmd + " " + spec.StatusArgs + "`\n")
	b.WriteString("- Remove this registered skill: `" + cmd + " " + spec.RemoveArgs + "`\n")
	return b.String()
}

// FormatGuide renders the full runtime skill guide printed by `<bin> skill`.
func FormatGuide(rawSkillMD, version, execPath, goos string) string {
	body := strings.TrimSpace(stripFrontmatter(rawSkillMD))
	cmd := ShellCommand(execPath, goos)
	var b strings.Builder
	b.WriteString("# OwnLine Runtime Skill Manual")
	if strings.TrimSpace(version) != "" {
		b.WriteString(" (" + strings.TrimSpace(version) + ")")
	}
	b.WriteString("\n\n")
	b.WriteString("- Executable: `" + cmd + "`\n")
	b.WriteString("- All `ownline ...` commands below can be invoked directly with `" + cmd + " ...` (for example `" + cmd + " doctor --json`, `" + cmd + " install --step prepare`, `" + cmd + " status --json`, `" + cmd + " mcp`).\n")
	b.WriteString("- Skill management: `" + cmd + " skill status` | `" + cmd + " skill setup` | `" + cmd + " skill remove`\n\n")
	b.WriteString(body)
	b.WriteString("\n")
	return b.String()
}

func stripFrontmatter(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return s
	}
	rest := s[4:]
	idx := strings.Index(rest, "\n---\n")
	if idx < 0 {
		return s
	}
	return rest[idx+5:]
}

func isOwnBinaryTarget(target, execPath, binName string) bool {
	if target == execPath {
		return true
	}
	base := strings.ToLower(filepath.Base(target))
	want := strings.ToLower(strings.TrimSpace(binName))
	if want != "" && (base == want || base == want+".exe") {
		return true
	}
	return base == "ownline" || base == "ownline-setup" || base == "ownline-setup-linux"
}

func ensureBinLink(opts Options) (string, string) {
	if opts.SkipLink || opts.GOOS == "windows" || strings.TrimSpace(opts.Spec.BinaryName) == "" {
		return "", "skipped"
	}
	binDir := filepath.Join(opts.HomeDir, ".local", "bin")
	linkPath := filepath.Join(binDir, opts.Spec.BinaryName)
	if filepath.Clean(opts.ExecPath) == filepath.Clean(linkPath) {
		return linkPath, "unchanged"
	}
	info, err := os.Lstat(linkPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return "", "conflict"
		}
		cur, rerr := os.Readlink(linkPath)
		if rerr != nil {
			return "", "conflict"
		}
		if cur == opts.ExecPath {
			return linkPath, "unchanged"
		}
		if !isOwnBinaryTarget(cur, opts.ExecPath, opts.Spec.BinaryName) {
			return "", "conflict"
		}
	} else if !os.IsNotExist(err) {
		return "", "skipped"
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", "skipped"
	}
	tmpLink := fmt.Sprintf("%s.tmp-%d", linkPath, os.Getpid())
	_ = os.Remove(tmpLink)
	if err := os.Symlink(opts.ExecPath, tmpLink); err != nil {
		return "", "skipped"
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return "", "skipped"
	}
	return linkPath, "linked"
}

func inspectBinLink(opts Options) (string, string) {
	if opts.SkipLink || opts.GOOS == "windows" || strings.TrimSpace(opts.Spec.BinaryName) == "" {
		return "", "skipped"
	}
	linkPath := filepath.Join(opts.HomeDir, ".local", "bin", opts.Spec.BinaryName)
	info, err := os.Lstat(linkPath)
	if os.IsNotExist(err) {
		return "", "missing"
	}
	if err != nil {
		return "", "skipped"
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", "conflict"
	}
	cur, rerr := os.Readlink(linkPath)
	if rerr != nil {
		return "", "conflict"
	}
	if cur == opts.ExecPath {
		return linkPath, "linked"
	}
	if isOwnBinaryTarget(cur, opts.ExecPath, opts.Spec.BinaryName) {
		return linkPath, "stale"
	}
	return "", "conflict"
}

func removeBinLink(opts Options) (string, string) {
	if opts.SkipLink || opts.GOOS == "windows" || strings.TrimSpace(opts.Spec.BinaryName) == "" {
		return "", "skipped"
	}
	linkPath := filepath.Join(opts.HomeDir, ".local", "bin", opts.Spec.BinaryName)
	info, err := os.Lstat(linkPath)
	if os.IsNotExist(err) {
		return "", "missing"
	}
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", "conflict"
	}
	cur, rerr := os.Readlink(linkPath)
	if rerr != nil || !isOwnBinaryTarget(cur, opts.ExecPath, opts.Spec.BinaryName) {
		return "", "conflict"
	}
	if err := os.Remove(linkPath); err != nil {
		return "", "error"
	}
	return linkPath, "removed"
}

func isSymlinkPath(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func writeStubTarget(t Target, marker string, content []byte) TargetStatus {
	st := TargetStatus{Host: t.Host, Path: t.SkillFile}
	if isSymlinkPath(t.SkillDir) || isSymlinkPath(t.SkillFile) {
		st.State = "unmanaged"
		return st
	}
	existed := false
	if existing, err := os.ReadFile(t.SkillFile); err == nil {
		existed = true
		if !bytes.Contains(existing, []byte(marker)) {
			st.State = "unmanaged"
			return st
		}
		if bytes.Equal(existing, content) {
			st.State = "unchanged"
			st.Managed = true
			return st
		}
	} else if !os.IsNotExist(err) {
		st.State = "error"
		st.Error = err.Error()
		return st
	}

	if err := os.MkdirAll(t.SkillDir, 0o755); err != nil {
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	tmp, err := os.CreateTemp(t.SkillDir, ".skill-*.tmp")
	if err != nil {
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	if err := os.Rename(tmpName, t.SkillFile); err != nil {
		_ = os.Remove(tmpName)
		st.State = "error"
		st.Error = err.Error()
		return st
	}
	st.Managed = true
	if existed {
		st.State = "updated"
	} else {
		st.State = "installed"
	}
	return st
}

// Setup installs or refreshes the managed thin SKILL.md stubs in active Agent skill dirs.
func Setup(opts Options) Result {
	res := Result{Action: "setup", Targets: []TargetStatus{}}
	resolved, err := resolveOptions(opts)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	res.SkillName = resolved.Spec.Name
	res.ExecPath = resolved.ExecPath
	res.Command = ShellCommand(resolved.ExecPath, resolved.GOOS)

	if IsTranslocatedPath(resolved.ExecPath) {
		cur := Status(resolved)
		cur.Action = "setup"
		cur.OK = false
		cur.Translocated = true
		cur.Message = "检测到程序正在临时沙盒路径（AppTranslocation）运行。请先将 OwnLine-Setup 拖到「应用程序」文件夹后再打开，以便为本机 AI 助手注册稳定路径。"
		return cur
	}

	if strings.TrimSpace(resolved.OptOutFile) != "" {
		_ = os.Remove(resolved.OptOutFile)
	}

	binLink, binState := ensureBinLink(resolved)
	res.BinLink = binLink
	res.BinLinkState = binState
	stub := []byte(RenderStub(resolved.Spec, resolved.ExecPath, binLink, resolved.GOOS))

	anyErr := false
	for _, t := range CandidateTargets(resolved.HomeDir, resolved.Spec.Name) {
		if !t.AutoCreate && !isDir(t.RootDir) {
			continue
		}
		st := writeStubTarget(t, resolved.Spec.ManagedMarker, stub)
		if st.Managed {
			res.ManagedCount++
		}
		if st.State == "error" {
			anyErr = true
		}
		res.Targets = append(res.Targets, st)
	}
	res.Registered = res.ManagedCount > 0
	res.OK = res.Registered && !anyErr
	if res.OK {
		res.Message = fmt.Sprintf("已为 %d 个本机 AI 助手目录注册 OwnLine Skill。", res.ManagedCount)
	} else if !res.Registered {
		res.Message = "未写入任何受管 Skill 文件（目标目录已有手动维护的文件或无法写入）。"
	}
	return res
}

// Ensure performs idempotent auto-registration unless opted out via env or opt-out marker.
func Ensure(opts Options) Result {
	if SkipAutoSetupEnv() {
		st := Status(opts)
		st.Action = "setup"
		st.Skipped = true
		st.Message = "已根据环境变量跳过自动 Skill 注册。"
		return st
	}
	if strings.TrimSpace(opts.OptOutFile) != "" && pathExistsLstat(opts.OptOutFile) {
		st := Status(opts)
		st.Action = "setup"
		st.Skipped = true
		st.Message = "用户已手动移除自动 Skill 注册；如需重新启用，请运行 skill setup 或点击页面底部「接入本机 AI」。"
		return st
	}
	return Setup(opts)
}

// Status inspects current registration state without modifying disk.
func Status(opts Options) Result {
	res := Result{Action: "status", Targets: []TargetStatus{}}
	resolved, err := resolveOptions(opts)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	res.SkillName = resolved.Spec.Name
	res.ExecPath = resolved.ExecPath
	res.Command = ShellCommand(resolved.ExecPath, resolved.GOOS)
	res.Translocated = IsTranslocatedPath(resolved.ExecPath)
	res.BinLink, res.BinLinkState = inspectBinLink(resolved)

	for _, t := range CandidateTargets(resolved.HomeDir, resolved.Spec.Name) {
		exists := pathExistsLstat(t.SkillFile)
		if !t.AutoCreate && !isDir(t.RootDir) && !exists {
			continue
		}
		st := TargetStatus{Host: t.Host, Path: t.SkillFile}
		if !exists {
			st.State = "missing"
		} else if isSymlinkPath(t.SkillDir) || isSymlinkPath(t.SkillFile) {
			st.State = "unmanaged"
		} else if raw, rerr := os.ReadFile(t.SkillFile); rerr != nil {
			st.State = "error"
			st.Error = rerr.Error()
		} else if bytes.Contains(raw, []byte(resolved.Spec.ManagedMarker)) {
			st.State = "installed"
			st.Managed = true
			res.ManagedCount++
		} else {
			st.State = "unmanaged"
		}
		res.Targets = append(res.Targets, st)
	}
	res.Registered = res.ManagedCount > 0
	res.OK = true
	if res.Translocated {
		res.Message = "当前正从 macOS 临时沙盒路径运行，请先将 OwnLine-Setup 拖到「应用程序」文件夹后再打开。"
	} else if res.Registered {
		res.Message = fmt.Sprintf("已接入 %d 个本机 AI 助手目录。", res.ManagedCount)
	} else {
		res.Message = "尚未接入本机 AI 助手。"
	}
	return res
}

// Remove deletes only SKILL.md stubs carrying our ManagedMarker and our own bin symlink.
func Remove(opts Options) Result {
	res := Result{Action: "remove", Targets: []TargetStatus{}}
	resolved, err := resolveOptions(opts)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	res.SkillName = resolved.Spec.Name
	res.ExecPath = resolved.ExecPath
	res.Command = ShellCommand(resolved.ExecPath, resolved.GOOS)
	res.BinLink, res.BinLinkState = removeBinLink(resolved)

	removedCount := 0
	remainingManaged := 0
	anyErr := false
	for _, t := range CandidateTargets(resolved.HomeDir, resolved.Spec.Name) {
		exists := pathExistsLstat(t.SkillFile)
		if !exists {
			continue
		}
		st := TargetStatus{Host: t.Host, Path: t.SkillFile}
		if isSymlinkPath(t.SkillDir) || isSymlinkPath(t.SkillFile) {
			st.State = "unmanaged"
			res.Targets = append(res.Targets, st)
			continue
		}
		raw, rerr := os.ReadFile(t.SkillFile)
		if rerr != nil {
			st.State = "error"
			st.Error = rerr.Error()
			anyErr = true
			res.Targets = append(res.Targets, st)
			continue
		}
		if !bytes.Contains(raw, []byte(resolved.Spec.ManagedMarker)) {
			st.State = "unmanaged"
			res.Targets = append(res.Targets, st)
			continue
		}
		if err := os.Remove(t.SkillFile); err != nil {
			st.State = "error"
			st.Error = err.Error()
			st.Managed = true
			remainingManaged++
			anyErr = true
		} else {
			_ = os.Remove(t.SkillDir)
			st.State = "removed"
			removedCount++
		}
		res.Targets = append(res.Targets, st)
	}
	if strings.TrimSpace(resolved.OptOutFile) != "" && !anyErr {
		if err := os.MkdirAll(filepath.Dir(resolved.OptOutFile), 0o700); err == nil {
			_ = os.WriteFile(resolved.OptOutFile, []byte("disabled\n"), 0o600)
		}
	}
	res.OK = !anyErr
	res.Registered = remainingManaged > 0
	res.ManagedCount = remainingManaged
	if removedCount > 0 {
		res.Message = fmt.Sprintf("已移除 %d 个本机 AI 助手目录中的 OwnLine Skill。", removedCount)
	} else {
		res.Message = "未发现需要移除的受管 OwnLine Skill。"
	}
	return res
}
