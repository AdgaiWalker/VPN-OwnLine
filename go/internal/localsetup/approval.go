package localsetup

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

// Only the per-request browser fragment carries the capability to decide.
// The CLI-visible identifier is a lookup key and cannot approve an action.
type approval struct {
	id, action, subject, fingerprint, hostKeyType, jobID, planDigest string
	proofHash, payloadHash                                           [32]byte
	expires                                                          time.Time
	decision                                                         string
}
type approvalStore struct {
	mu      sync.Mutex
	pending map[string]*approval
	now     func() time.Time
}

var jobPattern = regexp.MustCompile(`^job_[0-9a-f]{32}$`)
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func textField(m map[string]any, k string) string { v, _ := m[k].(string); return v }
func bindingOf(body map[string]any) (jobBinding, bool) {
	b := jobBinding{textField(body, "job_id"), textField(body, "plan_digest")}
	return b, jobPattern.MatchString(b.jobID) && digestPattern.MatchString(b.digest)
}
func (s *Server) reject(w http.ResponseWriter, status int, code string) {
	s.writeJSON(w, status, map[string]any{"ok": false, "code": code})
}

func (a *approvalStore) purgeLocked() {
	now := a.now()
	for id, x := range a.pending {
		if !now.Before(x.expires) {
			delete(a.pending, id)
		}
	}
}

func approvalPayload(body map[string]any, action, subject string) [32]byte {
	payload := make(map[string]any, len(body))
	for k, v := range body {
		if k != "approval_id" {
			payload[k] = v
		}
	}
	b, _ := json.Marshal([]any{action, subject, payload})
	return sha256.Sum256(b)
}

func (s *Server) requireApproval(w http.ResponseWriter, body map[string]any, action, subject, fp, hostKeyType string) bool {
	_, ok := s.approve(w, body, action, subject, fp, hostKeyType)
	return ok
}

func (s *Server) approve(w http.ResponseWriter, body map[string]any, action, subject, fp, hostKeyType string) (string, bool) {
	status, out, approvedFP, ok := s.approveOutcome(body, action, subject, fp, hostKeyType)
	if !ok && status != 202 {
		s.writeJSON(w, status, out)
		return "", false
	}
	if status == 202 {
		s.writeJSON(w, 202, out)
		return "", false
	}
	return approvedFP, true
}

func (s *Server) approveOutcome(body map[string]any, action, subject, fp, hostKeyType string) (int, map[string]any, string, bool) {
	b, ok := bindingOf(body)
	if !ok {
		return 400, map[string]any{"ok": false, "code": "INVALID_JOB"}, "", false
	}
	if s.openLocal == nil {
		return 409, map[string]any{"ok": false, "code": "APPROVAL_UI_UNAVAILABLE"}, "", false
	}
	if _, ok := body["confirm"]; ok {
		return 400, map[string]any{"ok": false, "code": "INVALID_APPROVAL"}, "", false
	}
	hash := approvalPayload(body, action, subject)
	a := &s.approvals
	a.mu.Lock()
	a.purgeLocked()
	id := textField(body, "approval_id")
	x := a.pending[id]
	var link string
	if id == "" {
		// A repeated request while the browser is open returns the same pending
		// identifier. Omission of the identifier can never consume an approval.
		for _, entry := range a.pending {
			if entry.payloadHash == hash && entry.decision == "" && entry.fingerprint == fp && entry.hostKeyType == hostKeyType {
				x = entry
				break
			}
		}
		if x == nil {
			if len(a.pending) >= 32 {
				a.mu.Unlock()
				return 429, map[string]any{"ok": false, "code": "APPROVAL_LIMIT"}, "", false
			}
			proof := rand.Text()
			x = &approval{id: rand.Text(), action: action, subject: subject, fingerprint: fp, hostKeyType: hostKeyType, jobID: b.jobID, planDigest: b.digest, proofHash: sha256.Sum256([]byte(proof)), payloadHash: hash, expires: a.now().Add(5 * time.Minute)}
			a.pending[x.id] = x
			link = s.Guard.Origin + "/approval#" + x.id + "." + proof
		}
	} else {
		if x == nil {
			a.mu.Unlock()
			return 409, map[string]any{"ok": false, "code": "APPROVAL_EXPIRED"}, "", false
		}
		if x.payloadHash != hash || (fp != "" && x.fingerprint != fp) {
			a.mu.Unlock()
			return 409, map[string]any{"ok": false, "code": "APPROVAL_MISMATCH"}, "", false
		}
		if x.decision != "" {
			delete(a.pending, id)
			a.mu.Unlock()
			if x.decision != "approve" {
				return 403, map[string]any{"ok": false, "code": "APPROVAL_DENIED"}, "", false
			}
			return 200, map[string]any{"ok": true, "approved": true, "code": "APPROVED"}, x.fingerprint, true
		}
	}
	pendingID := x.id
	pendingHostKeyType := x.hostKeyType
	expiration := x.expires.Unix()
	a.mu.Unlock()
	if link != "" {
		s.openLocal(link)
	}
	out := map[string]any{"ok": true, "code": strings.ToUpper(action) + "_CONFIRMATION_REQUIRED", "requires_confirmation": true, "approval_id": pendingID, "expires_at": expiration}
	if pendingHostKeyType != "" {
		out["host_key_type"] = pendingHostKeyType
	}
	return 202, out, "", false
}

var forbiddenApprovalKeys = map[string]bool{
	"password": true, "passwd": true, "passphrase": true, "private_key": true,
	"secret": true, "secret_id": true, "secret_key": true, "token": true,
	"join_token": true, "join-token": true, "command": true, "sub_token": true,
	"sub_url": true, "vault_handle": true, "confirm": true,
}

func formatNodeAddApprovalSubject(action string, body map[string]any) (string, string, string, string) {
	for k := range body {
		if forbiddenApprovalKeys[strings.ToLower(strings.TrimSpace(k))] {
			return "", "", "", "INVALID_APPROVAL"
		}
	}
	targetHost := strings.TrimSpace(textField(body, "target_host"))
	if targetHost == "" || strings.ContainsAny(targetHost, "\r\n\x00") {
		return "", "", "", "INVALID_APPROVAL"
	}
	masterRaw := strings.TrimSpace(textField(body, "master_origin"))
	masterOrigin := ""
	if masterRaw != "" {
		orig, err := sshkit.PanelOrigin(masterRaw)
		if err != nil {
			return "", "", "", "INVALID_APPROVAL"
		}
		masterOrigin = orig
	}
	nodeName := strings.TrimSpace(textField(body, "node_name"))
	nodeRole := strings.TrimSpace(textField(body, "node_role"))
	if strings.ContainsAny(nodeName+nodeRole, "\r\n\x00") {
		return "", "", "", "INVALID_APPROVAL"
	}
	fp := strings.TrimSpace(textField(body, "fingerprint"))
	hkType := sshkit.FormatHostKeyType(textField(body, "host_key_type"))
	if action == "trust_fingerprint" {
		if fp == "" || strings.ContainsAny(fp, "\r\n\x00") {
			return "", "", "", "INVALID_APPROVAL"
		}
		lines := []string{"目标节点：" + targetHost}
		if masterOrigin != "" {
			lines = append(lines, "总控面板："+masterOrigin)
		}
		if nodeName != "" {
			roleLabel := nodeRole
			if roleLabel == "" {
				roleLabel = "exit"
			}
			lines = append(lines, fmt.Sprintf("节点名称：%s（角色：%s）", nodeName, roleLabel))
		}
		return strings.Join(lines, "\n"), fp, hkType, ""
	}
	if action == "node_add" {
		if masterOrigin == "" || nodeName == "" || (nodeRole != "exit" && nodeRole != "relay") {
			return "", "", "", "INVALID_APPROVAL"
		}
		port := 443
		if nodeRole == "relay" {
			port = 8443
		}
		if rawPort, ok := body["node_port"].(float64); ok && rawPort >= 1 && rawPort <= 65535 {
			port = int(rawPort)
		}
		lines := []string{
			"总控面板：" + masterOrigin,
			"新节点：" + targetHost,
			"节点名称：" + nodeName,
			fmt.Sprintf("节点角色：%s（端口 %d）", nodeRole, port),
		}
		if nodeRole == "relay" {
			if body["auto_pair"] == true {
				lines = append(lines, "自动配对：是")
			} else if lh := strings.TrimSpace(textField(body, "landing_host")); lh != "" && !strings.ContainsAny(lh, "\r\n\x00") {
				lines = append(lines, "指定落地节点："+lh)
			} else {
				lines = append(lines, "自动配对：否")
			}
		}
		return strings.Join(lines, "\n"), fp, hkType, ""
	}
	return "", "", "", "APPROVAL_ACTION_UNSUPPORTED"
}

func (s *Server) handleApprovalRequest(w http.ResponseWriter, body map[string]any) {
	action := strings.TrimSpace(textField(body, "action"))
	if action != "trust_fingerprint" && action != "node_add" {
		s.reject(w, 400, "APPROVAL_ACTION_UNSUPPORTED")
		return
	}
	subject, fp, hkType, errCode := formatNodeAddApprovalSubject(action, body)
	if errCode != "" {
		s.reject(w, 400, errCode)
		return
	}
	status, out, approvedFP, ok := s.approveOutcome(body, action, subject, fp, hkType)
	if status == 202 {
		// Never include the browser-only #id.proof fragment in API responses.
		out["approval_url"] = s.Guard.Origin + "/approval"
		s.writeJSON(w, 202, out)
		return
	}
	if ok && approvedFP != "" {
		out["fingerprint"] = approvedFP
	}
	s.writeJSON(w, status, out)
}

func (s *Server) openDelivery(w http.ResponseWriter) {
	_, d := s.Session.privateReceipt()
	if textField(d, "password") == "" {
		s.reject(w, 409, "RECEIPT_UNAVAILABLE")
		return
	}
	if s.openLocal == nil && !s.noBrowser {
		s.reject(w, 409, "RECEIPT_UNAVAILABLE")
		return
	}
	// The browser proof is single-use. A newly opened page supersedes the old one.
	a := &s.approvals
	a.mu.Lock()
	a.purgeLocked()
	for id, x := range a.pending {
		if x.action == "receipt" {
			delete(a.pending, id)
		}
	}
	proof := rand.Text()
	x := &approval{id: rand.Text(), action: "receipt", subject: textField(d, "dashboard_url"), proofHash: sha256.Sum256([]byte(proof)), expires: a.now().Add(2 * time.Minute)}
	a.pending[x.id] = x
	a.mu.Unlock()
	receiptURL := s.Guard.Origin + "/approval#" + x.id + "." + proof
	if s.noBrowser {
		s.writeJSON(w, 202, map[string]any{
			"ok":             true,
			"code":           "RECEIPT_MANUAL_OPEN_REQUIRED",
			"browser_opened": false,
			"receipt_url":    receiptURL,
			"message":        "当前为无自动打开浏览器模式（serve），请点击下方链接在本机查看账号与初始密码。",
		})
		return
	}
	s.openLocal(receiptURL)
	// Never return the browser-only #id.proof fragment in API responses when the browser is opened directly.
	s.writeJSON(w, 202, map[string]any{"ok": true, "code": "RECEIPT_OPENED", "browser_opened": true})
}

func (s *Server) handleDecision(w http.ResponseWriter, body map[string]any, decide bool) {
	a := &s.approvals
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeLocked()
	id := textField(body, "id")
	x := a.pending[id]
	h := sha256.Sum256([]byte(textField(body, "proof")))
	if x == nil || x.decision != "" || subtle.ConstantTimeCompare(x.proofHash[:], h[:]) != 1 {
		s.reject(w, 403, "INVALID_BROWSER_PROOF")
		return
	}
	if !decide {
		out := map[string]any{"ok": true, "action": x.action, "subject": x.subject, "fingerprint": x.fingerprint, "job_id": x.jobID, "plan_digest": x.planDigest, "expires_at": x.expires.Unix()}
		if x.hostKeyType != "" {
			out["host_key_type"] = x.hostKeyType
		}
		s.writeJSON(w, 200, out)
		return
	}
	decision := textField(body, "decision")
	if decision != "approve" && decision != "deny" {
		s.reject(w, 400, "INVALID_DECISION")
		return
	}
	x.decision = decision
	if x.action == "receipt" {
		delete(a.pending, id)
		if decision == "approve" {
			_, d := s.Session.privateReceipt()
			if textField(d, "dashboard_url") != x.subject || textField(d, "password") == "" {
				s.reject(w, 409, "RECEIPT_UNAVAILABLE")
				return
			}
			username := textField(d, "username")
			if username == "" {
				username = "admin"
			}
			s.writeJSON(w, 200, map[string]any{"ok": true, "username": username, "initial": textField(d, "password")})
			return
		}
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}

const approvalPage = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>OwnLine 本机确认</title>
<style>
:root{font:16px/1.6 system-ui,sans-serif;color-scheme:light dark}body{max-width:34rem;margin:12vh auto;padding:0 1.5rem}
small{opacity:.75}h1{font-size:1.55rem}pre{white-space:pre-wrap;overflow-wrap:anywhere;padding:1rem;border:1px solid #8886;border-radius:12px}
button{padding:.7rem 1.2rem;border:0;border-radius:.6rem;cursor:pointer;font:inherit;margin-right:.5rem}#yes{background:#166749;color:white}
</style><main><small>OwnLine · 本机授权</small><h1 id="title">正在核对请求</h1><p id="hint"></p><pre id="details" hidden></pre>
<section id="actions" hidden><button id="yes">确认</button><button id="no">拒绝</button></section><button id="copy-pw" hidden>复制密码</button><p id="result" role="status"></p></main>
<script>
let activeID="",activeProof="",clearTimer=0;
const el=id=>document.getElementById(id);
const copy={
 fingerprint:["核对 SSH 主机指纹","请与云控制台或其他可信来源核对（注意核对算法类型，如 ED25519 / ECDSA）。确认后仅登录并预检，不会安装。","信任此指纹"],
 trust_fingerprint:["核对新节点 SSH 主机指纹","请与云控制台或其他可信来源核对（注意核对算法类型，如 ED25519 / ECDSA）。确认后仅连接并预检，不会安装面板。","信任此指纹"],
 node_add:["确认添加新节点到总控面板","将通过一次性入网脚本把新节点接入下方总控面板，不在新节点安装第二个管理面板。请核对总控面板域名、新节点地址与角色后再继续。","确认添加"],
 install:["在此服务器安装 OwnLine","将安装节点与管理后台，修改服务和防火墙。确认目标为空白测试服务器后再继续。","确认安装"],
 pair:["授权一台新设备","允许在该面板创建一次性配对，扫码者可使用你的线路。请只向自己的设备展示二维码。","允许配对"],
 apply:["验证面板与订阅","仅在你指定的面板检查登录状态、节点和订阅是否可用。","确认验证"],
 receipt:["查看初始账号与密码","请妥善保存，首次登录后立即修改初始密码，不要截图发给他人。","显示一次"],
};
async function post(path,decision,id,proof){
 const resp=await fetch(path,{method:"POST",cache:"no-store",headers:{"Content-Type":"application/json"},body:JSON.stringify({id,proof,decision})});
 if(!resp.ok)throw Error();return resp.json()
}
function resetView(){
 if(clearTimer){clearTimeout(clearTimer);clearTimer=0}
 el("title").textContent="正在核对请求";el("hint").textContent="";
 el("details").textContent="";el("details").hidden=true;
 el("actions").hidden=true;el("copy-pw").hidden=true;el("copy-pw").onclick=null;el("result").textContent="";
 el("yes").onclick=null;el("no").onclick=null;
}
function expired(){el("title").textContent="请求无效或已过期";el("actions").hidden=true;el("copy-pw").hidden=true;el("details").hidden=true;el("hint").textContent="请回到原任务重新申请。"}
async function decide(decision,curID,curProof){
 if(curID!==activeID||curProof!==activeProof)return;
 el("actions").hidden=true;
 try{const r=await post("/api/approval/decide",decision,curID,curProof);
 if(curID!==activeID||curProof!==activeProof)return;
 if(r.initial){const u=r.username||"admin";el("details").textContent="用户名："+u+"\n初始密码："+r.initial;el("details").hidden=false;el("copy-pw").hidden=false;el("copy-pw").onclick=()=>{navigator.clipboard&&navigator.clipboard.writeText(r.initial).then(()=>{el("result").textContent="已复制初始密码"}).catch(()=>{el("result").textContent="请手动复制"})};el("hint").textContent="首次登录后请立即修改初始密码。此页面将在一分钟后清除显示。";clearTimer=setTimeout(()=>{el("details").textContent="已清除";el("copy-pw").hidden=true;el("copy-pw").onclick=null},60000)}
 else {el("hint").textContent=decision==="approve"?"已确认，请回到原任务继续。":"已拒绝。";el("details").hidden=true}}
 catch{if(curID===activeID&&curProof===activeProof)expired()}}
function loadFromHash(){
 const raw=location.hash.slice(1);
 if(!raw)return;
 const [id,proof]=raw.split(".");
 history.replaceState(null,"","/approval");
 activeID=id||"";activeProof=proof||"";
 resetView();
 if(!activeID||!activeProof){expired();return}
 const curID=activeID,curProof=activeProof;
 post("/api/approval/view",undefined,curID,curProof).then(v=>{
  if(curID!==activeID||curProof!==activeProof)return;
  const [title,hint,button]=copy[v.action];
  el("title").textContent=title;el("hint").textContent=hint;el("yes").textContent=button;
  el("details").textContent=[v.subject,v.fingerprint&&(v.host_key_type?v.host_key_type+" ":"")+v.fingerprint,v.job_id&&"任务 "+v.job_id,v.plan_digest&&"计划 "+v.plan_digest,"到期 "+new Date(v.expires_at*1000).toLocaleTimeString()].filter(Boolean).join("\n");
  el("details").hidden=false;el("actions").hidden=false;
  el("yes").onclick=()=>decide("approve",curID,curProof);el("no").onclick=()=>decide("deny",curID,curProof);
 }).catch(()=>{if(curID===activeID&&curProof===activeProof)expired()});
}
addEventListener("hashchange",loadFromHash);
if(location.hash.slice(1)){loadFromHash()}else{expired()}
addEventListener("pagehide",()=>{if(clearTimer){clearTimeout(clearTimer);clearTimer=0}el("details").textContent=""})
</script></html>`
