import { useState } from "preact/hooks";
import { Icon, SecretInput, useAsyncAction } from "@ownline/ui-kit";
import { parseServerInput } from "@ownline/core-sdk";
import { copyText, dashboardApi } from "./api";
import { activeModal, notify, refreshBootstrap, scene, trackInstallJob } from "./state";

type SetupTab = "direct" | "tencent" | "join";
const TABS: ReadonlyArray<[SetupTab, string]> = [["direct", "直连 SSH"], ["tencent", "腾讯云 API"], ["join", "反向入网"]];
const REGIONS: ReadonlyArray<[string, string]> = [
  ["ap-hongkong", "中国香港 (ap-hongkong)"],
  ["ap-singapore", "新加坡 (ap-singapore)"],
  ["ap-tokyo", "东京 (ap-tokyo)"],
  ["na-siliconvalley", "硅谷 (na-siliconvalley)"],
];
const formVal = (e: Event, k: string) => String(new FormData(e.currentTarget as HTMLFormElement).get(k) || "");

export function SetupView() {
  const [tab, setTab] = useState<SetupTab>("direct");
  const [direct, setDirect] = useState({ host: "", port: 22, user: "root", name: "" });
  const [tcList, setTcList] = useState<Array<Record<string, unknown>>>([]);
  const [joinCmd, setJoinCmd] = useState("");
  const [directErr, setDirectErr] = useState("");
  const [directErrField, setDirectErrField] = useState("");
  const { busy, run } = useAsyncAction();

  function failDirect(field: string, message: string) {
    setDirectErr(message);
    setDirectErrField(field);
    window.setTimeout(() => document.getElementById(field)?.focus(), 0);
  }

  function handleSmartPaste(raw: string) {
    const p = parseServerInput(raw);
    setDirect((d) => ({ ...d, host: p.host || d.host, port: p.port || d.port, user: p.username || d.user }));
  }

  function submitDirect(e: Event) {
    e.preventDefault();
    setDirectErr("");
    setDirectErrField("");
    const host = direct.host.trim();
    if (!host) return failDirect("setup-host", "请填写服务器 IP 或域名");
    const sshPass = formVal(e, "password");
    const sshKey = formVal(e, "private_key");
    if (sshPass && sshKey.trim()) return failDirect("setup-key", "SSH 密码和私钥请只填写一项");
    if (!sshPass.trim() && !sshKey.trim()) return failDirect("setup-password", "请填写 SSH 密码或私钥");
    const body = {
      host,
      ssh_port: Number(direct.port) || 22,
      user: direct.user.trim() || "root",
      password: sshPass,
      private_key: sshKey,
      fingerprint: formVal(e, "fingerprint").trim(),
      name: direct.name.trim() || host,
      role: formVal(e, "role") || "exit",
    };
    const formEl = e.currentTarget as HTMLFormElement;
    const submit = async (confirmed = false) => {
      try {
        const res = await dashboardApi.postAddNode(body);
        formEl.reset();
        if (res.job_id) {
          trackInstallJob(res.job_id, `正在接入 ${body.name}`, true);
        } else {
          await refreshBootstrap();
        }
        const msg =
          res.message ||
          (res.job_id
            ? "已提交节点部署任务"
            : res.agent_attached === true
              ? "节点已接入并自动开启流量统计"
              : res.agent_attach_error
                ? "节点已接入（流量统计未自动开启，可在面板按需开启）"
                : "节点已接入");
        notify(msg);
        scene.value = "dashboard";
      } catch (err) {
        const data = (err as { data?: { code?: string; fingerprint?: string } })?.data;
        if (!confirmed && data?.code === "HOST_KEY_CONFIRMATION" && data.fingerprint) {
          const fp = data.fingerprint;
          activeModal.value = {
            kind: "confirm",
            title: "核对 SSH 主机指纹",
            message: `请通过云控制台核对 ${body.host}:${body.ssh_port} 的指纹，确认一致后再部署。\n${fp}`,
            confirmLabel: "指纹一致，继续部署",
            onConfirm: () => { body.fingerprint = fp; return submit(true); },
          };
          return;
        }
        failDirect("setup-host", `接入失败：${err instanceof Error ? err.message : String(err)}`);
      }
    };
    void run(() => submit());
  }

  function requestCloudResetPw(e: Event) {
    e.preventDefault();
    setDirectErr("");
    const host = direct.host.trim();
    if (!host) return failDirect("setup-host", "请先填写目标服务器 IP");
    const password = formVal(e, "reset_password");
    if (!password.trim()) return failDirect("reset-new-password", "请设置新的云服务器密码");
    if (password !== formVal(e, "reset_repeat")) return failDirect("reset-repeat-password", "两次输入的新密码不一致");
    (e.currentTarget as HTMLFormElement).reset();
    activeModal.value = {
      kind: "confirm",
      title: "重置云服务器密码",
      message: `将对 ${host} 执行云端密码重置并重启实例，确认继续？`,
      confirmLabel: "确认重置密码",
      danger: true,
      onConfirm: async () => {
        const res = await dashboardApi.postResetPw({ host, password, confirm: true });
        notify(res.ok ? "已提交云端密码重置请求" : "云端重置请求未成功");
      },
    };
  }

  function discoverTencent(e: Event) {
    e.preventDefault();
    const secret_id = formVal(e, "secret_id").trim();
    const secret_key = formVal(e, "secret_key").trim();
    if (!secret_id) {
      notify("请填写 SecretId");
      document.getElementById("tc-secret-id")?.focus();
      return;
    }
    if (!secret_key) {
      notify("请填写 SecretKey");
      document.getElementById("tc-secret-key")?.focus();
      return;
    }
    const region = formVal(e, "region") || "ap-hongkong";
    void run(async () => {
      try {
        const res = await dashboardApi.postTencentInstances({ secret_id, secret_key, region });
        setTcList(res.instances || []);
        notify(`发现 ${(res.instances || []).length} 台实例`);
      } catch (err) { notify(`查询失败：${err instanceof Error ? err.message : String(err)}`); }
    });
  }

  function generateJoin(e: Event) {
    e.preventDefault();
    const name = formVal(e, "name").trim();
    void run(async () => {
      try {
        const res = await dashboardApi.postJoinToken({ name });
        setJoinCmd(res.command || res.url || "");
        notify("一次性反向接入命令已生成");
      } catch (err) { notify(`生成失败：${err instanceof Error ? err.message : String(err)}`); }
    });
  }

  return (
    <section class="card" id="view-setup" aria-labelledby="setup-title">
      <div class="section-head">
        <div class="node-actions">
          <button class="btn tiny" type="button" id="btn-setup-back" onClick={() => { scene.value = "dashboard"; }}>
            <Icon name="arrow-left" size={14} /><span>返回总览</span>
          </button>
          <h2 class="section-title" id="setup-title">接入新服务器</h2>
        </div>
        <div class="tabs" role="tablist">
          {TABS.map(([id, lbl]) => (
            <button key={id} type="button" role="tab" aria-selected={tab === id} class={`tab-btn ${tab === id ? "active" : ""}`} onClick={() => setTab(id)}>{lbl}</button>
          ))}
        </div>
      </div>

      {tab === "direct" && (
        <form id="direct-setup-form" noValidate autocomplete="off" onSubmit={submitDirect}>
          <div class="field">
            <label for="setup-smart-paste">智能粘贴（支持 IP、ssh 命令、多行账号信息）</label>
            <textarea id="setup-smart-paste" rows={2} placeholder="例如：ssh root@203.0.113.10 -p 22" onInput={(e) => handleSmartPaste(e.currentTarget.value)} />
          </div>
          <div class="field-row">
            <div class="field"><label for="setup-host">公网 IP / 域名</label><input id="setup-host" type="text" required aria-invalid={directErrField === "setup-host" ? "true" : undefined} aria-describedby={directErr ? "setup-direct-error" : undefined} value={direct.host} placeholder="203.0.113.10" onInput={(e) => { setDirectErr(""); setDirectErrField(""); setDirect((d) => ({ ...d, host: e.currentTarget.value })); }} /></div>
            <div class="field"><label for="setup-port">SSH 端口</label><input id="setup-port" type="number" min={1} max={65535} value={direct.port} onInput={(e) => setDirect((d) => ({ ...d, port: Number(e.currentTarget.value) || 22 }))} /></div>
            <div class="field"><label for="setup-user">SSH 用户名</label><input id="setup-user" type="text" value={direct.user} onInput={(e) => setDirect((d) => ({ ...d, user: e.currentTarget.value }))} /></div>
          </div>
          <div class="field-row">
            <div class="field"><label for="setup-password">SSH 密码（仅本次使用，不落盘）</label><SecretInput id="setup-password" name="password" autocomplete="new-password" invalid={directErrField === "setup-password"} describedBy={directErr ? "setup-direct-error" : undefined} /></div>
            <div class="field"><label for="setup-name">节点备注名（可选）</label><input id="setup-name" type="text" value={direct.name} placeholder="如 HK-01" onInput={(e) => setDirect((d) => ({ ...d, name: e.currentTarget.value }))} /></div>
            <div class="field">
              <label for="setup-role">节点角色</label>
              <select id="setup-role" name="role" defaultValue="exit">
                <option value="exit">直连出口 (exit)</option>
                <option value="relay">中转入口 (relay)</option>
                <option value="standalone">独立主机（不加入订阅）</option>
              </select>
            </div>
          </div>
          <details style="margin-bottom:12px">
            <summary class="small muted" style="cursor:pointer">高级选项（SSH 私钥 / 主机指纹）</summary>
            <div style="margin-top:10px">
              <div class="field"><label for="setup-key">SSH 私钥（与密码二选一）</label><textarea id="setup-key" name="private_key" rows={3} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" /></div>
              <div class="field"><label for="setup-fp">TOFU 主机指纹 SHA256（可选）</label><input id="setup-fp" name="fingerprint" type="text" placeholder="SHA256:..." /></div>
            </div>
          </details>
          {directErr && <div id="setup-direct-error" class="small text-bad" role="status">{directErr}</div>}
          <p class="small muted" style="margin:6px 0 0">接入后默认自动开启轻量流量统计（不保存 SSH 凭据）。</p>
          <div class="dialog-actions"><button class="btn primary" type="submit" id="btn-submit-direct" disabled={busy}>{busy ? "正在提交..." : "一键部署并接入"}</button></div>
        </form>
      )}

      {tab === "direct" && (
        <details>
          <summary class="small muted" style="cursor:pointer">云端重置实例密码</summary>
          <form id="cloud-reset-form" noValidate autocomplete="off" onSubmit={requestCloudResetPw}>
            <p class="small muted">仅用于已关联的腾讯云实例。请先保存新密码，重置会中断现有连接。</p>
              <div class="field-row">
                <div class="field"><label for="reset-new-password">云服务器新密码</label><SecretInput id="reset-new-password" name="reset_password" autocomplete="new-password" /></div>
                <div class="field"><label for="reset-repeat-password">再次输入新密码</label><SecretInput id="reset-repeat-password" name="reset_repeat" autocomplete="new-password" /></div>
              </div>
            <button class="btn tiny danger" type="submit" disabled={busy}>核对重置请求</button>
          </form>
        </details>
      )}

      {tab === "tencent" && (
        <form noValidate autocomplete="off" onSubmit={discoverTencent}>
          <p class="small muted" style="margin-top:0">SecretId / SecretKey 仅在当前内存会话用于查询实例，绝不写入磁盘或浏览器存储。</p>
          <div class="field-row">
            <div class="field"><label for="tc-secret-id">SecretId</label><input id="tc-secret-id" name="secret_id" type="text" required autocomplete="off" /></div>
            <div class="field"><label for="tc-secret-key">SecretKey</label><SecretInput id="tc-secret-key" name="secret_key" autocomplete="new-password" required /></div>
            <div class="field"><label for="tc-region">地域</label><select id="tc-region" name="region" defaultValue="ap-hongkong">{REGIONS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></div>
          </div>
          <div class="dialog-actions"><button class="btn primary" type="submit" disabled={busy}>{busy ? "查询中..." : "发现云主机"}</button></div>
          {tcList.length > 0 && (
            <div class="node-list" style="margin-top:12px">
              {tcList.map((inst, idx) => {
                const ip = String(inst.ip || inst.public_ip || "");
                const name = String(inst.name || inst.instance_name || ip || `instance-${idx}`);
                return (
                  <div class="node-row" key={`${ip}-${idx}`}>
                    <div class="node-main">
                      <div><strong>{name}</strong><div class="small mono muted">{ip}</div></div>
                      <button class="btn tiny primary" type="button" onClick={() => { setDirect((d) => ({ ...d, host: ip, name })); setTab("direct"); }}>填入直连部署</button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </form>
      )}

      {tab === "join" && (
        <form noValidate onSubmit={generateJoin}>
          <p class="small muted" style="margin-top:0">无需向控制面提供 SSH 密码：生成一次性高熵令牌命令，在目标机器终端执行即可自动回连注册并默认开启流量统计。</p>
          <div class="field"><label for="join-node-name">节点名称（可选）</label><input id="join-node-name" name="name" type="text" placeholder="如 JP-Edge-01" /></div>
          <div class="dialog-actions"><button class="btn primary" type="submit" disabled={busy}>{busy ? "生成中..." : "生成一次性入网命令"}</button></div>
          {joinCmd && (
            <div style="margin-top:12px;display:flex;flex-direction:column;gap:8px">
              <div class="copy-box" id="join-cmd-output">{joinCmd}</div>
              <button class="btn tiny" type="button" onClick={() => void copyText(joinCmd).then((ok) => notify(ok ? "入网命令已复制" : "请手动复制"))}><Icon name="copy" size={13} /><span>复制命令</span></button>
            </div>
          )}
        </form>
      )}
    </section>
  );
}
