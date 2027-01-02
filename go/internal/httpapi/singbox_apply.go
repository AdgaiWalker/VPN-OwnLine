package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/providers"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const sharedServiceLockPath = "/run/ownline-service.lock"

var (
	singBoxCheckFn        = defaultSingBoxCheck
	restartSingBoxFn      = defaultRestartSingBox
	verifySingBoxActiveFn = defaultVerifySingBoxActive
	stopSingBoxFn         = defaultStopSingBox
	chownSingBoxFileFn    = func(path string) error {
		return chownRootGroup(path, "sing-box")
	}
	chownRootFileFn = func(path string) error {
		if os.Geteuid() != 0 {
			return nil
		}
		return os.Chown(path, 0, 0)
	}
)

func resolveServiceLockPath(dataDir string) string {
	if f, err := os.OpenFile(sharedServiceLockPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
		return sharedServiceLockPath
	}
	// Derive the fallback lock from the installation dataDir so sing-box,
	// Caddy, and /repair share one lock per installation without splitting
	// across service subdirectories when /run is not writable.
	if strings.TrimSpace(dataDir) != "" {
		return filepath.Join(dataDir, ".ownline-service.lock")
	}
	return filepath.Join(os.TempDir(), "ownline-service.lock")
}

func withServiceLockCtx(ctx context.Context, configDir string, fn func() error) error {
	lockPath := resolveServiceLockPath(configDir)
	// store.WithFileLockCtx appends ".lock", so trim it to lock the exact path.
	return store.WithFileLockCtx(ctx, strings.TrimSuffix(lockPath, ".lock"), func(string) error {
		return fn()
	})
}

func defaultSingBoxCheck(ctx context.Context, singBoxDir, cfgPath string) error {
	bin := filepath.Join(singBoxDir, "sing-box")
	if _, err := os.Stat(bin); err != nil {
		if p, lerr := exec.LookPath("sing-box"); lerr == nil {
			bin = p
		} else {
			return errors.New("sing-box binary unavailable")
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "check", "-c", cfgPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("sing-box check failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func defaultControlSingBox(ctx context.Context, dataDir, action string) error {
	if os.Getenv("LADDER_SKIP_SYSTEMCTL") == "1" {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl unavailable")
	}
	if _, err := os.Stat("/etc/systemd/system/sing-box.service"); err != nil {
		if _, err2 := os.Stat("/lib/systemd/system/sing-box.service"); err2 != nil {
			return errors.New("sing-box.service unavailable")
		}
	}
	return provenance.VerifyLocalAndRunSystemctl(ctx, dataDir, action, "sing-box")
}

func defaultRestartSingBox(ctx context.Context, dataDir string) error {
	return defaultControlSingBox(ctx, dataDir, "restart")
}

type expectedEndpoint struct {
	proto string
	port  int
}

func parseExpectedEndpoints(cfgBytes []byte) []expectedEndpoint {
	var doc struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Network    string `json:"network"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
	}
	if len(cfgBytes) == 0 || json.Unmarshal(cfgBytes, &doc) != nil {
		return nil
	}
	seen := map[expectedEndpoint]bool{}
	eps := make([]expectedEndpoint, 0, len(doc.Inbounds))
	for _, ib := range doc.Inbounds {
		if ib.ListenPort <= 0 || ib.ListenPort > 65535 {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(ib.Type))
		netw := strings.ToLower(strings.TrimSpace(ib.Network))
		proto := "tcp"
		if typ == "hysteria2" || typ == "tuic" || netw == "udp" {
			proto = "udp"
		}
		ep := expectedEndpoint{proto: proto, port: ib.ListenPort}
		if !seen[ep] {
			seen[ep] = true
			eps = append(eps, ep)
		}
	}
	return eps
}

func parseProcNetPorts(content string, requireListen bool) map[string]int {
	ports := map[string]int{}
	for idx, line := range strings.Split(content, "\n") {
		if idx == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		state := strings.ToUpper(fields[3])
		if requireListen && state != "0A" {
			continue
		}
		colon := strings.LastIndexByte(fields[1], ':')
		if colon < 0 || colon+1 >= len(fields[1]) {
			continue
		}
		p, err := strconv.ParseInt(fields[1][colon+1:], 16, 32)
		if err != nil || p <= 0 || p > 65535 {
			continue
		}
		inode := fields[9]
		if inode == "" || inode == "0" {
			continue
		}
		ports[inode] = int(p)
	}
	return ports
}

func verifyPIDOwnsEndpoints(procRoot string, pid int, endpoints []expectedEndpoint) error {
	if len(endpoints) == 0 {
		return nil
	}
	fdDir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return fmt.Errorf("read %s: %w", fdDir, err)
	}
	pidInodes := map[string]bool{}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
			inode := target[len("socket:[") : len(target)-1]
			if inode != "" {
				pidInodes[inode] = true
			}
		}
	}
	readPorts := func(files []string, requireListen bool) (map[int]bool, error) {
		owned := map[int]bool{}
		anyRead := false
		for _, rel := range files {
			raw, rerr := os.ReadFile(filepath.Join(procRoot, rel))
			if rerr != nil {
				if errors.Is(rerr, os.ErrNotExist) {
					continue
				}
				return nil, fmt.Errorf("read %s: %w", rel, rerr)
			}
			anyRead = true
			for inode, port := range parseProcNetPorts(string(raw), requireListen) {
				if pidInodes[inode] {
					owned[port] = true
				}
			}
		}
		if !anyRead {
			return nil, fmt.Errorf("no proc net tables available under %s for %v", procRoot, files)
		}
		return owned, nil
	}
	var tcpPorts, udpPorts map[int]bool
	for _, ep := range endpoints {
		if ep.proto == "tcp" && tcpPorts == nil {
			tcpPorts, err = readPorts([]string{"net/tcp", "net/tcp6"}, true)
			if err != nil {
				return err
			}
		}
		if ep.proto == "udp" && udpPorts == nil {
			udpPorts, err = readPorts([]string{"net/udp", "net/udp6"}, false)
			if err != nil {
				return err
			}
		}
		if ep.proto == "tcp" && !tcpPorts[ep.port] {
			return fmt.Errorf("pid %d does not own tcp listen port %d", pid, ep.port)
		}
		if ep.proto == "udp" && !udpPorts[ep.port] {
			return fmt.Errorf("pid %d does not own udp bound port %d", pid, ep.port)
		}
	}
	return nil
}

func querySingBoxServiceState(ctx context.Context) (activeState, subState string, mainPID int, err error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "show", "--property=ActiveState", "--property=SubState", "--property=MainPID", "sing-box").Output()
	if err != nil {
		return "", "", 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ActiveState":
			activeState = v
		case "SubState":
			subState = v
		case "MainPID":
			pid, perr := strconv.Atoi(v)
			if perr == nil {
				mainPID = pid
			}
		}
	}
	return activeState, subState, mainPID, nil
}

func defaultVerifySingBoxActive(ctx context.Context, _ string, cfgBytes []byte) error {
	if os.Getenv("LADDER_SKIP_SYSTEMCTL") == "1" {
		return nil
	}
	// When quota is paused, sing-box.service is intentionally held stopped via
	// ConditionPathExists=!/var/lib/ownline/quota-paused.
	if guard.IsQuotaPaused() {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl unavailable")
	}
	if _, err := os.Stat("/etc/systemd/system/sing-box.service"); err != nil {
		if _, err2 := os.Stat("/lib/systemd/system/sing-box.service"); err2 != nil {
			return errors.New("sing-box.service unavailable")
		}
	}
	endpoints := parseExpectedEndpoints(cfgBytes)
	deadline := time.Now().Add(5 * time.Second)
	for {
		active, sub, pid, err := querySingBoxServiceState(ctx)
		if err == nil && (active != "active" || sub != "running" || pid <= 0) {
			err = fmt.Errorf("unit state active=%q sub=%q pid=%d", active, sub, pid)
		}
		if err == nil && len(endpoints) > 0 {
			err = verifyPIDOwnsEndpoints("/proc", pid, endpoints)
		}
		if err == nil {
			// Guard against Type=simple units that briefly look active before exiting.
			settle := 200 * time.Millisecond
			if len(endpoints) == 0 {
				settle = 400 * time.Millisecond
			}
			select {
			case <-time.After(settle):
			case <-ctx.Done():
				return fmt.Errorf("sing-box failed active health check after restart: %w", ctx.Err())
			}
			active2, sub2, pid2, err2 := querySingBoxServiceState(ctx)
			if err2 == nil && active2 == "active" && sub2 == "running" && pid2 == pid {
				return nil
			}
			if err2 != nil {
				err = err2
			} else {
				err = fmt.Errorf("unit did not remain stable (active=%q sub=%q pid=%d->%d)", active2, sub2, pid, pid2)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("sing-box failed active health check after restart: %w", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func defaultStopSingBox(ctx context.Context, dataDir string) error {
	return defaultControlSingBox(ctx, dataDir, "stop")
}

func (s *Server) singBoxDirPath() string {
	if d := strings.TrimSpace(os.Getenv("OWNLINE_SINGBOX_DIR")); d != "" {
		return d
	}
	return "/opt/sing-box"
}

func (s *Server) provenanceFilePath() string {
	if p := strings.TrimSpace(os.Getenv("OWNLINE_PROVENANCE_PATH")); p != "" {
		return p
	}
	return provenance.ProvenancePathLinux
}

func extractLiveRealityPrivateKey(cfgBytes []byte) string {
	var doc map[string]any
	if err := json.Unmarshal(cfgBytes, &doc); err != nil {
		return ""
	}
	ibs, _ := doc["inbounds"].([]any)
	for _, item := range ibs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tlsMap, _ := m["tls"].(map[string]any)
		rl, _ := tlsMap["reality"].(map[string]any)
		if pk, ok := rl["private_key"].(string); ok && strings.TrimSpace(pk) != "" {
			return strings.TrimSpace(pk)
		}
	}
	return ""
}

func (s *Server) renderDesiredLocalSingBoxConfig() ([]byte, []core.Node, error) {
	allNodes, err := s.nodes.List()
	if err != nil {
		return nil, nil, err
	}
	var localNodes []core.Node
	for _, n := range allNodes {
		if n.Local && n.Enabled {
			localNodes = append(localNodes, n)
		}
	}
	if len(localNodes) == 0 {
		return nil, nil, errors.New("no enabled local nodes to render")
	}

	sbDir := s.singBoxDirPath()
	liveCfgBytes, _ := os.ReadFile(filepath.Join(sbDir, "config.json"))
	livePriv := extractLiveRealityPrivateKey(liveCfgBytes)

	var opts render.SingBoxOptions
	for i := range localNodes {
		if strings.EqualFold(localNodes[i].Type, "hysteria2") {
			if localNodes[i].CertPath == "" {
				localNodes[i].CertPath = filepath.Join(sbDir, "hy2.crt")
			}
			if localNodes[i].KeyPath == "" {
				localNodes[i].KeyPath = filepath.Join(sbDir, "hy2.key")
			}
		} else if localNodes[i].PrivateKey == "" && livePriv != "" {
			localNodes[i].PrivateKey = livePriv
		}
		if localNodes[i].ISP != nil && opts.ISP == nil {
			opts.ISP = localNodes[i].ISP
		}
	}
	rendered, err := render.RenderSingBoxConfig(localNodes, opts)
	if err != nil {
		return nil, localNodes, err
	}
	return rendered, localNodes, nil
}

// inspectLocalSingBoxDrift compares the live /opt/sing-box/config.json against desired rendered JSON.
func (s *Server) inspectLocalSingBoxDrift() (status string, diffKeys []string, err error) {
	desiredBytes, _, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		return "error", nil, err
	}
	livePath := filepath.Join(s.singBoxDirPath(), "config.json")
	liveBytes, rerr := os.ReadFile(livePath)
	if rerr != nil {
		return "drifted", []string{"config.json(missing)"}, nil
	}
	var liveObj, wantObj map[string]any
	if json.Unmarshal(liveBytes, &liveObj) != nil || json.Unmarshal(desiredBytes, &wantObj) != nil {
		return "drifted", []string{"config.json(invalid_json)"}, nil
	}
	keys := map[string]bool{}
	for k := range liveObj {
		keys[k] = true
	}
	for k := range wantObj {
		keys[k] = true
	}
	for k := range keys {
		lb, _ := json.Marshal(liveObj[k])
		wb, _ := json.Marshal(wantObj[k])
		if !bytes.Equal(lb, wb) {
			diffKeys = append(diffKeys, k)
		}
	}
	sort.Strings(diffKeys)
	if len(diffKeys) == 0 {
		return "in_sync", nil, nil
	}
	return "drifted", diffKeys, nil
}

// applyLocalSingBoxConfig renders, validates via sing-box check -c, verifies/updates HMAC provenance,
// writes 0640 root:sing-box atomically, and restarts sing-box (rolling back on failure).
func (s *Server) applyLocalSingBoxConfig(ctx context.Context) error {
	// Applying a config restarts sing-box, which drops the control connection
	// that requested it when the operator's browser is connected through this
	// very node. Detach from the HTTP request cancellation so validation,
	// provenance signing, restart and rollback still run to completion after
	// the response is lost.
	applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	ctx = applyCtx

	desiredBytes, localNodes, err := s.renderDesiredLocalSingBoxConfig()
	if err != nil {
		return err
	}
	sbDir := s.singBoxDirPath()
	livePath := filepath.Join(sbDir, "config.json")
	provPath := s.provenanceFilePath()
	return withServiceLockCtx(ctx, s.dataDir, func() error {
		if err := provenance.VerifyLocal(s.dataDir, provPath, livePath); err != nil {
			return err
		}

		// Stage HY2 cert/key pair in temporary files for sing-box check -c so
		// validation failures never touch live TLS material.
		var hy2Stage *hy2TLSPair
		for _, n := range localNodes {
			if strings.EqualFold(n.Type, "hysteria2") {
				crtPath := filepath.Join(sbDir, "hy2.crt")
				keyPath := filepath.Join(sbDir, "hy2.key")
				_, e1 := os.Stat(crtPath)
				_, e2 := os.Stat(keyPath)
				if e1 != nil || e2 != nil {
					sni := n.SNI
					if sni == "" {
						sni = "www.apple.com"
					}
					certPEM, keyPEM, cerr := core.GenerateSelfSignedCertPEM(sni)
					if cerr != nil {
						return fmt.Errorf("generate hy2 cert: %w", cerr)
					}
					hy2Stage = &hy2TLSPair{
						crtPath: crtPath,
						keyPath: keyPath,
						certPEM: certPEM,
						keyPEM:  keyPEM,
					}
				}
				break
			}
		}

		// Validate staged config (and staged temp HY2 pair, if any) with real
		// sing-box check -c before touching any live file.
		checkBytes := desiredBytes
		if hy2Stage != nil {
			tmpCrt, err := os.CreateTemp(sbDir, ".hy2.crt.stage-*")
			if err != nil {
				return err
			}
			tmpCrtPath := tmpCrt.Name()
			_ = tmpCrt.Close()
			defer os.Remove(tmpCrtPath)
			if err := store.AtomicWriteFile(tmpCrtPath, hy2Stage.certPEM, 0o644); err != nil {
				return err
			}
			tmpKey, err := os.CreateTemp(sbDir, ".hy2.key.stage-*")
			if err != nil {
				return err
			}
			tmpKeyPath := tmpKey.Name()
			_ = tmpKey.Close()
			defer os.Remove(tmpKeyPath)
			if err := store.AtomicWriteFile(tmpKeyPath, hy2Stage.keyPEM, 0o600); err != nil {
				return err
			}
			checkBytes = bytes.ReplaceAll(checkBytes, []byte(hy2Stage.crtPath), []byte(tmpCrtPath))
			checkBytes = bytes.ReplaceAll(checkBytes, []byte(hy2Stage.keyPath), []byte(tmpKeyPath))
		}

		stageFile, err := os.CreateTemp(sbDir, ".config.json.stage-*")
		if err != nil {
			return err
		}
		stagePath := stageFile.Name()
		_ = stageFile.Close()
		if err := store.AtomicWriteFile(stagePath, checkBytes, 0o640); err != nil {
			_ = os.Remove(stagePath)
			return err
		}
		defer os.Remove(stagePath)
		if err := singBoxCheckFn(ctx, sbDir, stagePath); err != nil {
			return err
		}

		// Verify the exact bytes that will be used for rollback and signing.
		prevCfg, err := os.ReadFile(livePath)
		if err != nil {
			return err
		}
		prevProv, err := os.ReadFile(provPath)
		if err != nil {
			return err
		}
		secret, err := provenance.LoadMasterSecret(s.dataDir, false)
		if err != nil {
			return err
		}
		var prior provenance.Manifest
		if err := json.Unmarshal(prevProv, &prior); err != nil {
			return err
		}
		prevSHA := provenance.ComputeConfigSHA256(prevCfg)
		validPrior := false
		if ok, _ := provenance.VerifyProvenance(prior, secret); ok {
			if prior.ConfigSHA256 == prevSHA {
				validPrior = true
			} else if prior.PrevConfigSHA256 == prevSHA && prior.PrevSignature == provenance.ComputeSignature(prior.NodeID, prior.InstalledAt, prevSHA, secret) {
				validPrior = true
			}
		}
		if !validPrior {
			return errors.New("live configuration no longer matches the signed manifest")
		}
		next := provenance.SignProvenance(prior.NodeID, provenance.ComputeConfigSHA256(desiredBytes), secret, prior.InstalledAt, prior.MasterID)
		dual := next
		dual.PrevConfigSHA256 = prevSHA
		dual.PrevSignature = provenance.ComputeSignature(prior.NodeID, prior.InstalledAt, prevSHA, secret)
		dualManifest, err := json.MarshalIndent(dual, "", "  ")
		if err != nil {
			return err
		}
		finalManifest, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		return applySingBoxWithTxnHY2(ctx, s.dataDir, livePath, provPath, prevCfg, prevProv, true, desiredBytes, append(dualManifest, '\n'), append(finalManifest, '\n'), hy2Stage)
	})
}

type hy2TLSPair struct {
	crtPath string
	keyPath string
	certPEM []byte
	keyPEM  []byte
}

func applySingBoxWithTxn(
	ctx context.Context,
	dataDir, livePath, provPath string,
	prevCfg, prevProv []byte,
	hadPrevProv bool,
	desiredBytes, dualManifest, finalManifest []byte,
) error {
	return applySingBoxWithTxnHY2(ctx, dataDir, livePath, provPath, prevCfg, prevProv, hadPrevProv, desiredBytes, dualManifest, finalManifest, nil)
}

func applySingBoxWithTxnHY2(
	ctx context.Context,
	dataDir, livePath, provPath string,
	prevCfg, prevProv []byte,
	hadPrevProv bool,
	desiredBytes, dualManifest, finalManifest []byte,
	hy2 *hy2TLSPair,
) error {
	writeConfig := func(data []byte) error {
		return store.AtomicWriteFileWithPrepare(livePath, data, 0o640, chownSingBoxFileFn)
	}
	writeManifest := func(data []byte) error {
		return store.AtomicWriteFileWithPrepare(provPath, data, 0o600, chownRootFileFn)
	}

	var tx core.Txn
	defer func() {
		rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer rbCancel()
		_ = tx.Rollback(rbCtx)
	}()

	var (
		restartAttempted bool
		configRestoreErr error
		rollbackErr      error
	)

	// Step 0: register restart undo first so LIFO unwind restores live config,
	// manifest, and HY2 TLS material before restarting sing-box on prevCfg.
	if err := tx.Do(ctx, "arm_restart_rollback", nil, func(rbCtx context.Context) error {
		if !restartAttempted || configRestoreErr != nil {
			return nil
		}
		undoCtx, cancel := context.WithTimeout(context.WithoutCancel(rbCtx), 20*time.Second)
		defer cancel()
		if err := restartSingBoxFn(undoCtx, dataDir); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		if err := verifySingBoxActiveFn(undoCtx, dataDir, prevCfg); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	// Step 0.5: publish HY2 cert/key pair inside the same transaction so LIFO
	// unwind only removes/reverts TLS material when live config was restored.
	if hy2 != nil {
		prevCrt, prevCrtErr := os.ReadFile(hy2.crtPath)
		if prevCrtErr != nil && !errors.Is(prevCrtErr, os.ErrNotExist) {
			return prevCrtErr
		}
		hadPrevCrt := prevCrtErr == nil
		prevKey, prevKeyErr := os.ReadFile(hy2.keyPath)
		if prevKeyErr != nil && !errors.Is(prevKeyErr, os.ErrNotExist) {
			return prevKeyErr
		}
		hadPrevKey := prevKeyErr == nil
		restoreFile := func(path string, prev []byte, had bool, mode os.FileMode, prepare func(string) error) error {
			if had {
				if prepare != nil {
					return store.AtomicWriteFileWithPrepare(path, prev, mode, prepare)
				}
				return store.AtomicWriteFile(path, prev, mode)
			}
			if remErr := os.Remove(path); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
				return remErr
			}
			return nil
		}
		if err := tx.Do(ctx, "write_hy2_crt", func(context.Context) error {
			return store.AtomicWriteFile(hy2.crtPath, hy2.certPEM, 0o644)
		}, func(context.Context) error {
			// Keep newly installed cert if config restore failed so the
			// unrecovered config on disk keeps matching TLS material.
			if configRestoreErr != nil {
				return nil
			}
			if rerr := restoreFile(hy2.crtPath, prevCrt, hadPrevCrt, 0o644, nil); rerr != nil {
				rollbackErr = errors.Join(rollbackErr, rerr)
				return rerr
			}
			return nil
		}); err != nil {
			return err
		}
		if err := tx.Do(ctx, "write_hy2_key", func(context.Context) error {
			return store.AtomicWriteFileWithPrepare(hy2.keyPath, hy2.keyPEM, 0o640, chownSingBoxFileFn)
		}, func(context.Context) error {
			if configRestoreErr != nil {
				return nil
			}
			if rerr := restoreFile(hy2.keyPath, prevKey, hadPrevKey, 0o640, chownSingBoxFileFn); rerr != nil {
				rollbackErr = errors.Join(rollbackErr, rerr)
				return rerr
			}
			return nil
		}); err != nil {
			if rollbackErr != nil {
				return errors.Join(errStateReconcileRequired, err, rollbackErr)
			}
			return err
		}
	}

	// Step 1: write dual-signed manifest first so a crash before or after config rename
	// always leaves livePath verified by provenance.VerifyLocal (prevents control-plane bricking).
	if err := tx.Do(ctx, "write_dual_manifest", func(context.Context) error {
		return writeManifest(dualManifest)
	}, func(context.Context) error {
		// If restoring live config failed, keep dualManifest intact so VerifyLocal still matches livePath.
		if configRestoreErr != nil {
			return nil
		}
		if hadPrevProv {
			if err := writeManifest(prevProv); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
				return err
			}
			return nil
		}
		if err := os.Remove(provPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	// Step 2: atomically swap live config.json (0640 root:sing-box).
	if err := tx.Do(ctx, "write_config", func(context.Context) error {
		return writeConfig(desiredBytes)
	}, func(context.Context) error {
		if err := writeConfig(prevCfg); err != nil {
			configRestoreErr = err
			rollbackErr = errors.Join(rollbackErr, err)
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	// Step 3: restart sing-box and confirm it remains active before narrowing
	// the dual-signed manifest (sing-box.service uses Type=simple).
	if err := tx.Do(ctx, "restart_singbox", func(c context.Context) error {
		restartAttempted = true
		if err := restartSingBoxFn(c, dataDir); err != nil {
			return err
		}
		return verifySingBoxActiveFn(c, dataDir, desiredBytes)
	}, nil); err != nil {
		if configRestoreErr != nil || rollbackErr != nil {
			return errors.Join(errStateReconcileRequired, fmt.Errorf("sing-box restart failed and recovery failed: %w", err), rollbackErr)
		}
		return fmt.Errorf("sing-box restart failed (rolled back): %w", err)
	}

	// Step 4: commit clean single-hash manifest (0600 root:root) now that restart succeeded.
	if err := tx.Do(ctx, "commit_manifest", func(context.Context) error {
		return writeManifest(finalManifest)
	}, nil); err != nil {
		if configRestoreErr != nil || rollbackErr != nil {
			return errors.Join(errStateReconcileRequired, fmt.Errorf("manifest commit failed and recovery failed: %w", err), rollbackErr)
		}
		return fmt.Errorf("manifest commit failed (rolled back): %w", err)
	}

	tx.Commit()
	return nil
}

func (s *Server) hasAffectedLocalNode(name, host string) bool {
	nodes, err := s.nodes.List()
	if err != nil {
		return false
	}
	for _, n := range nodes {
		if !n.Local {
			continue
		}
		if name == "" && host == "" {
			return true
		}
		if (name != "" && n.Name == name) || (host != "" && n.Host == host) {
			return true
		}
	}
	return false
}

func (s *Server) withNodeWrite(w http.ResponseWriter, fn func(*core.NodeManager)) {
	err := s.nodes.WithExclusive(func(tx *core.NodeManager) error { fn(tx); return nil })
	if err != nil {
		writeErr(w, 500, "cannot lock node data")
	}
}

func (s *Server) withNodeWriteCtx(w http.ResponseWriter, r *http.Request, fn func(*core.NodeManager)) {
	if err := r.Context().Err(); err != nil {
		return
	}
	waitCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if s.nodeWriteSem != nil {
		select {
		case s.nodeWriteSem <- struct{}{}:
			defer func() { <-s.nodeWriteSem }()
		case <-waitCtx.Done():
			if r.Context().Err() != nil {
				return
			}
			writeErr(w, http.StatusServiceUnavailable, "another node operation is in progress")
			return
		}
		if r.Context().Err() != nil {
			return
		}
	}
	err := s.nodes.WithExclusiveCtx(waitCtx, func(tx *core.NodeManager) error {
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		fn(tx)
		return nil
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeErr(w, http.StatusServiceUnavailable, "another node operation is in progress")
			return
		}
		writeErr(w, 500, "cannot lock node data")
	}
}

func (s *Server) mutateAndSyncSingBox(w http.ResponseWriter, r *http.Request, name, host string, mutate func(*core.NodeManager) (map[string]any, error)) {
	s.withNodeWriteCtx(w, r, func(tx *core.NodeManager) {
		prevNodes, readErr := tx.List()
		if readErr != nil {
			writeErr(w, 500, "cannot read nodes")
			return
		}
		res, err := mutate(tx)
		if err != nil {
			mapNodeMgrErr(w, err)
			return
		}
		if name == "" && host == "" {
			name, _ = res["node"].(string)
			if paired, known := res["paired"].(bool); known && !paired {
				res["config_sync"] = "unchanged"
				writeJSON(w, 200, res)
				return
			}
		}
		op := strings.TrimPrefix(NormalizeAPIPath(r.URL.Path), "/")
		if s.hasAffectedLocalNode(name, host) {
			if aerr := s.applyLocalSingBoxConfig(r.Context()); aerr != nil {
				if err := tx.SaveAll(prevNodes); err != nil {
					writeErr(w, 500, "apply and node rollback failed")
					return
				}
				s.events.Log(core.EventLevelError, core.EventSrcControl, "config_sync_failed", host, fmt.Sprintf("op=%s name=%s rolled_back=true err=%s", op, name, aerr.Error()))
				writeErr(w, http.StatusInternalServerError, "sing-box apply failed (nodes.json rolled back): "+aerr.Error())
				return
			}
			res["config_sync"] = "applied_local"
		} else {
			res["config_sync"] = "remote_manual_required"
		}
		s.invalidateSubCache()
		s.events.Log(core.EventLevelInfo, core.EventSrcControl, "config_synced", host, fmt.Sprintf("op=%s name=%s config_sync=%v", op, name, res["config_sync"]))
		writeJSON(w, http.StatusOK, res)
	})
}

func (s *Server) handlePostCloudResetPassword(w http.ResponseWriter, r *http.Request, body map[string]any) {
	ip := stringField(body, "ip")
	if ip == "" {
		ip = stringField(body, "host")
	}
	newPass, _ := body["password"].(string)
	if strings.TrimSpace(newPass) == "" || hasControlChars(newPass) {
		writeCodeErr(w, http.StatusBadRequest, "NEW_PASSWORD_REQUIRED", "请先设置新的云服务器密码")
		return
	}
	sid := stringField(body, "secret_id")
	skey := stringField(body, "secret_key")
	if sid == "" || skey == "" {
		tc, _ := store.LoadJSON(filepath.Join(s.dataDir, "tc.json"), map[string]any{})
		if sid == "" {
			sid = stringField(tc, "secret_id")
		}
		if skey == "" {
			skey = stringField(tc, "secret_key")
		}
	}
	if sid == "" || skey == "" {
		writeErr(w, http.StatusBadRequest, "cloud provider credentials required in request or tc.json")
		return
	}
	region := stringField(body, "region")
	instID := stringField(body, "instance_id")
	if (region == "" || instID == "") && ip != "" {
		srvDoc, _ := store.LoadJSON(filepath.Join(s.dataDir, "servers.json"), map[string]any{})
		if list, ok := srvDoc["servers"].([]any); ok {
			for _, item := range list {
				m, ok := item.(map[string]any)
				if ok && stringField(m, "ip") == ip {
					if region == "" {
						region = stringField(m, "regionId")
					}
					if instID == "" {
						instID = stringField(m, "id")
					}
					break
				}
			}
		}
	}
	if region == "" || instID == "" {
		writeErr(w, http.StatusBadRequest, "target cloud instance_id and region could not be resolved")
		return
	}
	cli, err := providers.NewTencentClient(sid, skey, providers.TencentOptions{Product: "lighthouse"})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defer cli.Close()
	if err := cli.ResetLighthousePassword(r.Context(), region, instID, newPass); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "instance_id": instID, "region": region, "message": "cloud password reset submitted"})
}
