import { useState } from "preact/hooks";
import { useAsyncAction } from "../../kit";
import { parseWebshareProxy } from "../../sdk";
import { dashboardApi } from "../api";
import { isNetworkFailure, nodes, notify, refreshBootstrap, serverViews, waitForConfirmed } from "../state";
import { syncApplied } from "./modalHelpers";

export function IspBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const [raw, setRaw] = useState("");
  const [sshUser, setSshUser] = useState("");
  const [sshPort, setSshPort] = useState("");
  const [sshPass, setSshPass] = useState("");
  const [sshKey, setSshKey] = useState("");
  const [hostKeyPrompt, setHostKeyPrompt] = useState<{ code: string; fingerprint: string; keyType: string; message: string; retry: (fp: string) => void } | null>(null);
  const { busy, run } = useAsyncAction();
  const curView = serverViews.value.find((s) => s.primary.name === nodeName);
  const curNode = curView?.primary || nodes.value.find((n) => n.name === nodeName);
  const curIsp = curView?.isp || curNode?.isp || null;
  const isRemote = Boolean(curNode && !curNode.local && curNode.source !== "external");
  const pendingApply = Boolean(curNode?.remote_apply?.pending_apply);
  const prevAppliedKey = `${curNode?.remote_apply?.config_sha256 || ""}|${curNode?.remote_apply?.applied_at || ""}`;
  const [aiOnly, setAiOnly] = useState<boolean>(curIsp?.server ? Boolean(curIsp.ai_only) : true);
  const parsed = parseWebshareProxy(raw);

  const attachOneTimeSSH = (body: Record<string, unknown>, confirmedFP?: string) => {
    if (!isRemote || (!sshPass && !sshKey.trim())) return body;
    const out: Record<string, unknown> = { ...body };
    if (sshUser.trim()) out.ssh_user = sshUser.trim();
    const p = Number(sshPort);
    if (sshPort.trim() && Number.isInteger(p) && p >= 1 && p <= 65535) out.ssh_port = p;
    if (sshPass) out.ssh_password = sshPass;
    if (sshKey.trim()) out.ssh_private_key = sshKey.trim();
    if (confirmedFP) out.ssh_fingerprint = confirmedFP;
    return out;
  };

  const applyPayload = (
    body: Record<string, unknown>,
    okMsg: string,
    manualMsg: (r: Record<string, unknown>) => string,
    failPrefix: string,
    confirmFn: (snapNodes: typeof nodes.value) => boolean,
    confirmedFP?: string,
  ) =>
    void run(async () => {
      try {
        setHostKeyPrompt(null);
        const res = await dashboardApi.postEditNode(attachOneTimeSSH({ name: nodeName, ...body }, confirmedFP));
        notify(syncApplied(res.config_sync) || res.config_sync === "unchanged" ? okMsg : manualMsg(res));
        await refreshBootstrap(true);
        onClose();
      } catch (err) {
        const errData = (err as { status?: number; data?: Record<string, unknown> })?.data;
        const errStatus = (err as { status?: number })?.status;
        if (
          errStatus === 409 &&
          errData &&
          (errData.code === "HOST_KEY_CONFIRMATION" || errData.code === "HOST_KEY_CHANGED") &&
          typeof errData.fingerprint === "string"
        ) {
          setHostKeyPrompt({
            code: String(errData.code),
            fingerprint: errData.fingerprint,
            keyType: String(errData.host_key_type || "SSH"),
            message: String(errData.error || "请确认服务器 SSH 指纹"),
            retry: (fp: string) => applyPayload(body, okMsg, manualMsg, failPrefix, confirmFn, fp),
          });
          return;
        }
        if (isNetworkFailure(err) && await waitForConfirmed((snap) => confirmFn(snap?.nodes || []))) {
          notify(`${okMsg}（连接重建后已确认）`);
          onClose();
          return;
        }
        notify(`${failPrefix}：${err instanceof Error ? err.message : String(err)}`);
      }
    });

  const isAppliedFresh = (cur: typeof curNode) => {
    if (!cur) return false;
    if (cur.local) return true;
    if (cur.remote_apply?.pending_apply) return false;
    const curKey = `${cur.remote_apply?.config_sha256 || ""}|${cur.remote_apply?.applied_at || ""}`;
    return Boolean(cur.remote_apply?.applied_at) && curKey !== prevAppliedKey;
  };

  const save = (e: Event) => {
    e.preventDefault();
    if (!parsed) return notify("请粘贴有效的 SOCKS5 / HTTP 住宅代理地址");
    applyPayload(
      { isp: { ...parsed, ai_only: aiOnly } },
      `已为 ${nodeName} 切换并生效家宽出口`,
      (res) => `已保存 ${nodeName} 的家宽配置，但远端尚未应用：${String(res.config_sync_reason || "请登录该节点手动应用")}`,
      "保存失败",
      (snapNodes) => {
        const cur = snapNodes.find((n) => n.name === nodeName);
        return Boolean(
          cur?.isp &&
            cur.isp.server === parsed.server &&
            (cur.isp.server_port || 0) === (parsed.server_port || 0) &&
            Boolean(cur.isp.ai_only) === aiOnly &&
            isAppliedFresh(cur),
        );
      },
    );
  };

  const saveSplitMode = (confirmedFP?: string) => applyPayload(
    pendingApply ? { isp_ai_only: aiOnly, retry_apply: true } : { isp_ai_only: aiOnly },
    `已将 ${nodeName} 切换为${aiOnly ? "仅 AI 走家宽" : "全局走家宽"}`,
    (res) => `已保存分流模式，但远端尚未应用：${String(res.config_sync_reason || "请登录该节点手动应用")}`,
    "保存分流失败",
    (snapNodes) => {
      const cur = snapNodes.find((n) => n.name === nodeName);
      return Boolean(cur?.isp && Boolean(cur.isp.ai_only) === aiOnly && isAppliedFresh(cur));
    },
    confirmedFP,
  );

  const clearIsp = () => applyPayload(
    { isp: null },
    `已移除 ${nodeName} 家宽挂载并重载生效`,
    () => `已移除 ${nodeName} 家宽挂载，但远端尚未应用`,
    "移除失败",
    (snapNodes) => {
      const cur = snapNodes.find((n) => n.name === nodeName);
      return Boolean(cur && !cur.isp && isAppliedFresh(cur));
    },
  );

  const hasOneTimeSSH = Boolean(sshPass || sshKey.trim());
  const canApplySplit = Boolean(curIsp?.server) && !raw.trim() && (aiOnly !== Boolean(curIsp?.ai_only) || pendingApply || hasOneTimeSSH);

  return (
    <form onSubmit={save}>
      {pendingApply && (
        <div class="card-subtle small text-warn" role="status" style="margin-bottom:10px">
          配置待应用：{curNode?.remote_apply?.pending_reason || "期望模式已保存，但远端尚未应用生效。"}
        </div>
      )}
      {curIsp?.server && (
        <div class="card-subtle small mono" style="margin-bottom:10px">
          当前已挂载：{(curIsp.type || "socks").toUpperCase()} · {curIsp.server}
          {curIsp.server_port ? `:${curIsp.server_port}` : ""}
          {curIsp.username ? ` · ${curIsp.username}` : ""} · {curIsp.ai_only ? "仅 AI" : "全局"}{pendingApply ? "（待应用）" : ""}
        </div>
      )}
      <label class="billing-toggle-row" for="isp-ai-only-toggle" style="margin-bottom:6px">
        <input
          id="isp-ai-only-toggle"
          type="checkbox"
          checked={aiOnly}
          onChange={(e) => setAiOnly((e.target as HTMLInputElement).checked)}
        />
        <span>仅 AI 域名走家宽（推荐：日常流量直连 VPS，避免跨洲绕行与 429）</span>
      </label>
      <div class="small muted" style="margin-bottom:10px">仅对带域名或 TLS SNI 的 AI 流量生效；纯 IP 直连默认走 VPS 直出。</div>
      <div class="field">
        <label for="isp-raw-input">粘贴代理字符串（支持 host:port:user:pass / socks5:// / curl）</label>
        <textarea id="isp-raw-input" rows={3} value={raw} placeholder="socks5://user:pass@198.51.100.10:1080" onInput={(e) => setRaw((e.target as HTMLTextAreaElement).value)} />
      </div>
      {parsed && <div class="card-subtle small mono">协议: {parsed.type} · 地址: {parsed.server}:{parsed.server_port}{parsed.username ? ` · 用户: ${parsed.username}` : ""} · 分流: {aiOnly ? "仅 AI" : "全局"}</div>}
      {isRemote && (
        <details class="card-subtle" style="margin-top:10px" open={pendingApply}>
          <summary class="small" style="cursor:pointer;font-weight:500">可选：提供一次性 SSH 凭据立即远程应用（仅驻留内存，不落盘）</summary>
          <div class="field-row" style="margin-top:8px">
            <div class="field">
              <label for="isp-ssh-user">SSH 用户</label>
              <input id="isp-ssh-user" type="text" value={sshUser} placeholder="root / ubuntu" onInput={(e) => setSshUser((e.target as HTMLInputElement).value)} />
            </div>
            <div class="field">
              <label for="isp-ssh-port">SSH 端口</label>
              <input id="isp-ssh-port" type="number" min={1} max={65535} value={sshPort} placeholder="22" onInput={(e) => setSshPort((e.target as HTMLInputElement).value)} />
            </div>
          </div>
          <div class="field">
            <label for="isp-ssh-pass">SSH 密码</label>
            <input id="isp-ssh-pass" type="password" value={sshPass} autoComplete="off" onInput={(e) => setSshPass((e.target as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="isp-ssh-key">或 SSH 私钥</label>
            <textarea id="isp-ssh-key" rows={2} value={sshKey} autoComplete="off" placeholder="-----BEGIN ... PRIVATE KEY-----" onInput={(e) => setSshKey((e.target as HTMLTextAreaElement).value)} />
          </div>
        </details>
      )}
      {hostKeyPrompt && (
        <div class="card-subtle small text-warn" role="alert" style="margin-top:10px">
          <div><strong>{hostKeyPrompt.message}</strong></div>
          <div class="mono" style="margin-top:4px;overflow-wrap:anywhere">{hostKeyPrompt.keyType}: {hostKeyPrompt.fingerprint}</div>
          <div class="dialog-actions" style="margin-top:8px">
            <button class="btn tiny" type="button" onClick={() => setHostKeyPrompt(null)}>取消</button>
            <button class="btn tiny primary" type="button" disabled={busy} onClick={() => hostKeyPrompt.retry(hostKeyPrompt.fingerprint)}>确认指纹并应用</button>
          </div>
        </div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny danger" type="button" disabled={busy} onClick={clearIsp}>清除家宽</button>
        {curIsp?.server && !raw.trim() && (
          <button class="btn tiny primary" type="button" disabled={busy || !canApplySplit} onClick={() => saveSplitMode()}>
            {pendingApply ? "应用分流模式" : "保存分流模式"}
          </button>
        )}
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy || !parsed}>挂载保存</button>
      </div>
    </form>
  );
}
