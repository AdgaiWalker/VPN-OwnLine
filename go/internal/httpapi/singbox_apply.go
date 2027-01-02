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
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/dataplane"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/ops"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/providers"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const sharedServiceLockPath = dataplane.SharedServiceLockPath

var (
	singBoxCheckFn        = defaultSingBoxCheck
	restartSingBoxFn      = defaultRestartSingBox
	verifySingBoxActiveFn = defaultVerifySingBoxActive
	stopSingBoxFn         = defaultStopSingBox
	chownSingBoxFileFn    = func(path string) error {
		return dataplane.ChownRootGroup(path, "sing-box")
	}
	chownRootFileFn = dataplane.ChownRoot
)

func resolveServiceLockPath(dataDir string) string {
	return dataplane.ResolveServiceLockPath(dataDir)
}

func withServiceLockCtx(ctx context.Context, configDir string, fn func() error) error {
	return dataplane.WithServiceLockCtx(ctx, configDir, fn)
}

func defaultSingBoxCheck(ctx context.Context, singBoxDir, cfgPath string) error {
	return dataplane.DefaultSingBoxCheck(ctx, singBoxDir, cfgPath)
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

func defaultVerifySingBoxActive(ctx context.Context, _ string, cfgBytes []byte) error {
	return dataplane.DefaultVerifySingBoxActive(ctx, "/proc", cfgBytes, guard.IsQuotaPaused())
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

	desiredBytes, _, err := s.renderDesiredLocalSingBoxConfig()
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

		// Stage missing HY2 cert/key pairs in temporary files for sing-box check -c
		// so validation failures never touch live TLS material.
		hy2Pairs, err := dataplane.StageMissingHY2Pairs(desiredBytes)
		if err != nil {
			return err
		}
		if err := dataplane.CheckSingBoxConfig(ctx, sbDir, sbDir, desiredBytes, hy2Pairs, func(c context.Context, cfgPath string) error {
			return singBoxCheckFn(c, sbDir, cfgPath)
		}); err != nil {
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
		return applySingBoxWithTxnPairs(ctx, s.dataDir, livePath, provPath, prevCfg, prevProv, true, desiredBytes, append(dualManifest, '\n'), append(finalManifest, '\n'), hy2Pairs)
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
	return applySingBoxWithTxnPairs(ctx, dataDir, livePath, provPath, prevCfg, prevProv, hadPrevProv, desiredBytes, dualManifest, finalManifest, nil)
}

func applySingBoxWithTxnHY2(
	ctx context.Context,
	dataDir, livePath, provPath string,
	prevCfg, prevProv []byte,
	hadPrevProv bool,
	desiredBytes, dualManifest, finalManifest []byte,
	hy2 *hy2TLSPair,
) error {
	var pairs []dataplane.HY2TLSPair
	if hy2 != nil {
		pairs = []dataplane.HY2TLSPair{{
			CertPath: hy2.crtPath,
			KeyPath:  hy2.keyPath,
			CertPEM:  hy2.certPEM,
			KeyPEM:   hy2.keyPEM,
		}}
	}
	return applySingBoxWithTxnPairs(ctx, dataDir, livePath, provPath, prevCfg, prevProv, hadPrevProv, desiredBytes, dualManifest, finalManifest, pairs)
}

func applySingBoxWithTxnPairs(
	ctx context.Context,
	dataDir, livePath, provPath string,
	prevCfg, prevProv []byte,
	hadPrevProv bool,
	desiredBytes, dualManifest, finalManifest []byte,
	hy2Pairs []dataplane.HY2TLSPair,
) error {
	err := dataplane.ApplySingBoxConfig(ctx, dataplane.SingBoxApplySpec{
		ConfigPath:      livePath,
		ProvenancePath:  provPath,
		PrevConfig:      prevCfg,
		HadPrevConfig:   true,
		PrevManifest:    prevProv,
		HadPrevManifest: hadPrevProv,
		DesiredConfig:   desiredBytes,
		DualManifest:    dualManifest,
		FinalManifest:   finalManifest,
		HY2Pairs:        hy2Pairs,
		SkipCheck:       true,
		RollbackTimeout: 20 * time.Second,
		RestartFn: func(c context.Context) error {
			return restartSingBoxFn(c, dataDir)
		},
		VerifyReadyFn: func(c context.Context, cfg []byte) error {
			return verifySingBoxActiveFn(c, dataDir, cfg)
		},
		ChownConfigFn: chownSingBoxFileFn,
		ChownRootFn:   chownRootFileFn,
	})
	if errors.Is(err, dataplane.ErrStateReconcileRequired) {
		return errors.Join(errStateReconcileRequired, err)
	}
	return err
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
		if name != "" {
			if strings.EqualFold(strings.TrimSpace(n.Name), strings.TrimSpace(name)) {
				return true
			}
			continue
		}
		if host != "" && strings.EqualFold(strings.TrimSpace(n.Host), strings.TrimSpace(host)) {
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
	err := s.nodeWrite.WithExclusive(r.Context(), s.nodes, func(tx *core.NodeManager) error {
		fn(tx)
		return nil
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, ops.ErrNodeWriteBusy) {
			writeErr(w, http.StatusServiceUnavailable, err.Error())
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
			targetHost := ""
			var targetISP *core.ISPConfig
			if all, lerr := tx.List(); lerr == nil {
				for _, cand := range all {
					if cand.Local || cand.Source == "external" {
						continue
					}
					matched := false
					if name != "" {
						matched = strings.EqualFold(strings.TrimSpace(cand.Name), strings.TrimSpace(name))
					} else if host != "" {
						matched = strings.EqualFold(strings.TrimSpace(cand.Host), strings.TrimSpace(host))
					}
					if matched {
						if targetHost == "" {
							targetHost = strings.TrimSpace(cand.Host)
						}
						if cand.ISP != nil && targetISP == nil {
							targetISP = cand.ISP
						}
					}
				}
			}
			if targetHost != "" && s.hostSupportsConfigPull(targetHost) {
				rec, qerr := s.queueRemoteConfigPull(tx, targetHost, remoteApplyModeForISP(targetISP))
				if qerr != nil {
					if err := tx.SaveAll(prevNodes); err != nil {
						writeErr(w, 500, "config pull queue and node rollback failed")
						return
					}
					writeErr(w, 500, "failed to queue config pull (nodes.json rolled back): "+qerr.Error())
					return
				}
				res["config_sync"] = "queued_pull"
				res["mode"] = "queued_pull"
				res["revision"] = rec.Revision
			} else {
				res["config_sync"] = "remote_manual_required"
				res["upgrade_agent_hint"] = "升级远端 ownlined agent 至支持 config_pull_v1 的版本后可免 SSH 自动生效"
			}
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
