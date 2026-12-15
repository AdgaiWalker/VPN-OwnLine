import { useState } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import { parseServerInput } from "@ownline/core-sdk";
import { copyText, dashboardApi } from "./api";
import { activeModal, notify, scene, trackInstallJob } from "./state";

type SetupTab = "direct" | "tencent" | "join";

export function SetupView() {
  const [tab, setTab] = useState<SetupTab>("direct");
  const [pasteText, setPasteText] = useState("");
  const [host, setHost] = useState("");
  const [port, setPort] = useState(22);
  const [sshUser, setSshUser] = useState("root");
  const [password, setPassword] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [hostKeyFp, setHostKeyFp] = useState("");
  const [nodeName, setNodeName] = useState("");
  const [role, setRole] = useState("standalone");
  const [submitting, setSubmitting] = useState(false);

  // Tencent discovery (kept in memory only, never persisted)
  const [secretId, setSecretId] = useState("");
  const [secretKey, setSecretKey] = useState("");
  const [region, setRegion] = useState("ap-hongkong");
  const [tcList, setTcList] = useState<Array<Record<string, unknown>>>([]);
  const [tcLoading, setTcLoading] = useState(false);

  // Reverse Join
  const [joinName, setJoinName] = useState("");
  const [joinCmd, setJoinCmd] = useState("");
  const [joinLoading, setJoinLoading] = useState(false);

  function handleSmartPaste(raw: string) {
    setPasteText(raw);
    const parsed = parseServerInput(raw);
    if (parsed.host) setHost(parsed.host);
    if (parsed.port) setPort(parsed.port);
    if (parsed.username) setSshUser(parsed.username);
  }

  async function submitDirect(e: Event) {
    e.preventDefault();
    if (!host.trim()) {
      notify("请填写服务器 IP 或域名");
      return;
    }
    setSubmitting(true);
    try {
      const res = await dashboardApi.postAddNode({
        host: host.trim(),
        ssh_port: Number(port) || 22,
        user: sshUser.trim() || "root",
        password,
        private_key: privateKey,
        fingerprint: hostKeyFp.trim(),
        name: nodeName.trim() || host.trim(),
        role,
      });
      setPassword("");
      setPrivateKey("");
      if (res.job_id) {
        trackInstallJob(res.job_id, `正在接入 ${nodeName.trim() || host.trim()}`, true);
      }
      notify(res.message || "已提交节点部署任务");
      scene.value = "dashboard";
    } catch (err) {
      notify(`接入失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSubmitting(false);
    }
  }

  function requestCloudResetPw() {
    if (!host.trim()) {
      notify("请先填写目标服务器 IP");
      return;
    }
    activeModal.value = {
      kind: "confirm",
      title: "确认重置云服务器密码",
      message: `将对 ${host.trim()} 执行云端密码重置并重启实例，确认继续？`,
      confirmLabel: "确认重置密码",
      danger: true,
      onConfirm: async () => {
        const res = await dashboardApi.postResetPw({
          host: host.trim(),
          secret_id: secretId.trim(),
          secret_key: secretKey.trim(),
          region,
          confirm: true,
        });
        notify(res.message || "已提交云端密码重置请求");
      },
    };
  }

  async function discoverTencent(e: Event) {
    e.preventDefault();
    setTcLoading(true);
    try {
      const res = await dashboardApi.postTencentInstances({
        secret_id: secretId.trim(),
        secret_key: secretKey.trim(),
        region,
      });
      setTcList(res.instances || []);
      notify(`发现 ${(res.instances || []).length} 台实例`);
    } catch (err) {
      notify(`查询失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setTcLoading(false);
    }
  }

  async function generateJoin(e: Event) {
    e.preventDefault();
    setJoinLoading(true);
    try {
      const res = await dashboardApi.postJoinToken({ name: joinName.trim() });
      setJoinCmd(res.command || res.url || "");
      notify("一次性反向接入命令已生成");
    } catch (err) {
      notify(`生成失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setJoinLoading(false);
    }
  }

  return (
    <section class="card" id="view-setup" aria-labelledby="setup-title">
      <div class="section-head">
        <div class="node-actions">
          <button
            class="btn tiny"
            type="button"
            id="btn-setup-back"
            onClick={() => {
              scene.value = "dashboard";
            }}
          >
            <Icon name="arrow-left" size={14} />
            <span>返回总览</span>
          </button>
          <h2 class="section-title" id="setup-title">
            接入新服务器
          </h2>
        </div>
        <div class="tabs" role="tablist">
          <button
            type="button"
            role="tab"
            aria-selected={tab === "direct"}
            class={`tab-btn ${tab === "direct" ? "active" : ""}`}
            onClick={() => setTab("direct")}
          >
            直连 SSH
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "tencent"}
            class={`tab-btn ${tab === "tencent" ? "active" : ""}`}
            onClick={() => setTab("tencent")}
          >
            腾讯云 API
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "join"}
            class={`tab-btn ${tab === "join" ? "active" : ""}`}
            onClick={() => setTab("join")}
          >
            反向入网
          </button>
        </div>
      </div>

      {tab === "direct" && (
        <form id="direct-setup-form" autocomplete="off" onSubmit={(e) => void submitDirect(e)}>
          <div class="field">
            <label for="setup-smart-paste">智能粘贴（支持 IP、ssh 命令、多行账号信息）</label>
            <textarea
              id="setup-smart-paste"
              rows={2}
              value={pasteText}
              placeholder="例如：ssh root@203.0.113.10 -p 22"
              onInput={(e) => handleSmartPaste((e.target as HTMLTextAreaElement).value)}
            />
          </div>
          <div class="field-row">
            <div class="field">
              <label for="setup-host">公网 IP / 域名</label>
              <input
                id="setup-host"
                type="text"
                required
                value={host}
                placeholder="203.0.113.10"
                onInput={(e) => setHost((e.target as HTMLInputElement).value)}
              />
            </div>
            <div class="field">
              <label for="setup-port">SSH 端口</label>
              <input
                id="setup-port"
                type="number"
                min={1}
                max={65535}
                value={port}
                onInput={(e) => setPort(Number((e.target as HTMLInputElement).value) || 22)}
              />
            </div>
            <div class="field">
              <label for="setup-user">SSH 用户名</label>
              <input
                id="setup-user"
                type="text"
                value={sshUser}
                onInput={(e) => setSshUser((e.target as HTMLInputElement).value)}
              />
            </div>
          </div>
          <div class="field-row">
            <div class="field">
              <label for="setup-password">SSH 密码（仅本次使用，不落盘）</label>
              <input
                id="setup-password"
                type="password"
                autocomplete="new-password"
                value={password}
                onInput={(e) => setPassword((e.target as HTMLInputElement).value)}
              />
            </div>
            <div class="field">
              <label for="setup-name">节点备注名（可选）</label>
              <input
                id="setup-name"
                type="text"
                value={nodeName}
                placeholder="如 HK-01"
                onInput={(e) => setNodeName((e.target as HTMLInputElement).value)}
              />
            </div>
            <div class="field">
              <label for="setup-role">节点角色</label>
              <select
                id="setup-role"
                value={role}
                onChange={(e) => setRole((e.target as HTMLSelectElement).value)}
              >
                <option value="standalone">直连 (standalone)</option>
                <option value="relay">中转入口 (relay)</option>
                <option value="exit">落地出口 (exit)</option>
              </select>
            </div>
          </div>
          <details style="margin-bottom:12px">
            <summary class="small muted" style="cursor:pointer">
              高级选项（SSH 私钥 / TOFU 指纹校验 / 云端重置密码）
            </summary>
            <div style="margin-top:10px">
              <div class="field">
                <label for="setup-key">SSH 私钥（可选，优先于密码）</label>
                <textarea
                  id="setup-key"
                  rows={3}
                  value={privateKey}
                  placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                  onInput={(e) => setPrivateKey((e.target as HTMLTextAreaElement).value)}
                />
              </div>
              <div class="field">
                <label for="setup-fp">TOFU 主机指纹 SHA256（可选）</label>
                <input
                  id="setup-fp"
                  type="text"
                  value={hostKeyFp}
                  placeholder="SHA256:..."
                  onInput={(e) => setHostKeyFp((e.target as HTMLInputElement).value)}
                />
              </div>
              <button class="btn tiny danger" type="button" onClick={requestCloudResetPw}>
                云端重置实例密码
              </button>
            </div>
          </details>
          <div class="dialog-actions">
            <button class="btn primary" type="submit" id="btn-submit-direct" disabled={submitting}>
              {submitting ? "正在提交..." : "一键部署并接入"}
            </button>
          </div>
        </form>
      )}

      {tab === "tencent" && (
        <form autocomplete="off" onSubmit={(e) => void discoverTencent(e)}>
          <p class="small muted" style="margin-top:0">
            SecretId / SecretKey 仅在当前内存会话用于查询实例，绝不写入磁盘或浏览器存储。
          </p>
          <div class="field-row">
            <div class="field">
              <label for="tc-secret-id">SecretId</label>
              <input
                id="tc-secret-id"
                type="text"
                required
                value={secretId}
                onInput={(e) => setSecretId((e.target as HTMLInputElement).value)}
              />
            </div>
            <div class="field">
              <label for="tc-secret-key">SecretKey</label>
              <input
                id="tc-secret-key"
                type="password"
                autocomplete="new-password"
                required
                value={secretKey}
                onInput={(e) => setSecretKey((e.target as HTMLInputElement).value)}
              />
            </div>
            <div class="field">
              <label for="tc-region">地域</label>
              <select
                id="tc-region"
                value={region}
                onChange={(e) => setRegion((e.target as HTMLSelectElement).value)}
              >
                <option value="ap-hongkong">中国香港 (ap-hongkong)</option>
                <option value="ap-singapore">新加坡 (ap-singapore)</option>
                <option value="ap-tokyo">东京 (ap-tokyo)</option>
                <option value="na-siliconvalley">硅谷 (na-siliconvalley)</option>
              </select>
            </div>
          </div>
          <div class="dialog-actions">
            <button class="btn primary" type="submit" disabled={tcLoading}>
              {tcLoading ? "查询中..." : "发现云主机"}
            </button>
          </div>
          {tcList.length > 0 && (
            <div class="node-list" style="margin-top:12px">
              {tcList.map((inst, idx) => {
                const ip = String(inst.ip || inst.public_ip || "");
                const name = String(inst.name || inst.instance_name || ip || `instance-${idx}`);
                return (
                  <div class="node-row" key={`${ip}-${idx}`}>
                    <div class="node-main">
                      <div>
                        <strong>{name}</strong>
                        <div class="small mono muted">{ip}</div>
                      </div>
                      <button
                        class="btn tiny primary"
                        type="button"
                        onClick={() => {
                          setHost(ip);
                          setNodeName(name);
                          setTab("direct");
                        }}
                      >
                        填入直连部署
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </form>
      )}

      {tab === "join" && (
        <form onSubmit={(e) => void generateJoin(e)}>
          <p class="small muted" style="margin-top:0">
            无需向控制面提供 SSH 密码：生成一次性高熵令牌命令，在目标机器终端执行即可自动回连注册。
          </p>
          <div class="field">
            <label for="join-node-name">节点名称（可选）</label>
            <input
              id="join-node-name"
              type="text"
              value={joinName}
              placeholder="如 JP-Edge-01"
              onInput={(e) => setJoinName((e.target as HTMLInputElement).value)}
            />
          </div>
          <div class="dialog-actions">
            <button class="btn primary" type="submit" disabled={joinLoading}>
              {joinLoading ? "生成中..." : "生成一次性入网命令"}
            </button>
          </div>
          {joinCmd && (
            <div style="margin-top:12px;display:flex;flex-direction:column;gap:8px">
              <div class="copy-box" id="join-cmd-output">
                {joinCmd}
              </div>
              <button
                class="btn tiny"
                type="button"
                onClick={() => void copyText(joinCmd).then((ok) => notify(ok ? "入网命令已复制" : "请手动复制"))}
              >
                <Icon name="copy" size={13} />
                <span>复制命令</span>
              </button>
            </div>
          )}
        </form>
      )}
    </section>
  );
}
