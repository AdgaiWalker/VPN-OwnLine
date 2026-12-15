import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import {
  hasSSHPrivateKeyHeader,
  isSSHPrivateKeyEncrypted,
  parseSSHAddressSpec,
  parseServerBundle,
} from "@ownline/core-sdk/src/domain/ssh";
import {
  MISSING_GUIDES,
  compileOwnlineAiBrief,
  sanitizeAiPromptText,
} from "@ownline/core-sdk/src/domain/security";
import { createImeGuard, createUxTracker } from "@ownline/core-sdk/src/domain/ux";
import { parseJsonResponse } from "@ownline/core-sdk/src/transport";
import onboarding from "@ownline/core-sdk/src/generated/onboarding.json";
import { Icon } from "@ownline/ui-kit/src/components/Icon";

const USER_AI_PROMPT = `我已经准备好一台云服务器，正在接入个人加密网络工具 OwnLine。请你一步步指导我（若支持浏览器协助，也可在我的授权下操作）：
1. 如需通过腾讯云子账号自动读取服务器：带我在「腾讯云控制台 -> 访问管理 CAM -> 用户 -> 新建自定义用户」开启编程访问，仅勾选只读权限策略 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我本人填回本地页面；
2. 带我在云控制台「防火墙 / 安全组」放行必开端口：SSH（默认 22）、80/TCP（自动签发 HTTPS 证书必需）、8443/TCP、443/TCP 与 443/UDP；
3. 如果我找不到公网 IPv4 地址或忘记了登录密码，带我在实例详情页查看公网 IP，或重置 Ubuntu / Debian 登录密码；
4. 安全原则：请勿要求我在对话窗口发送密码、私钥或 SecretKey 明文。`;

const STATUS_UNAVAILABLE =
  "无法获取本地任务状态，页面将在 3 秒后重试。请检查启动窗口，安装可能仍在运行，不要重复安装。";

interface TencentInstance {
  name: string;
  ip: string;
  region: string;
  product?: string;
}

interface JobStage {
  label: string;
  state: string;
  elapsed_seconds?: number;
}

interface JobStatus {
  state: string;
  stage?: string;
  stage_label?: string;
  elapsed_seconds?: number;
  stage_elapsed_seconds?: number;
  stages?: JobStage[];
  message?: string;
  delivery?: { dashboard_url?: string; temp_password?: string };
}

function fmtDuration(sec?: number): string {
  const v = Math.max(0, Math.floor(Number(sec) || 0));
  return v >= 60 ? `${Math.floor(v / 60)} 分 ${v % 60} 秒` : `${v} 秒`;
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fallback below
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.cssText = "position:fixed;opacity:0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  } catch {
    return false;
  }
}

async function apiRequest<T>(path: string, body?: unknown, ctrl = new AbortController()): Promise<T> {
  const timeoutMs = path === "/api/check" || path === "/api/tencent/instances" ? 90000 : 15000;
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  try {
    const resp = await fetch(path, {
      ...(body
        ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
        : { cache: "no-store" }),
      signal: ctrl.signal,
    });
    const data = await parseJsonResponse<Record<string, unknown>>(resp).catch(
      () => ({} as Record<string, unknown>),
    );
    if (!resp.ok) {
      const err = new Error(String(data.message || data.error || `操作未完成（HTTP ${resp.status}）。`)) as Error & {
        data?: Record<string, unknown>;
        status?: number;
      };
      err.data = data;
      err.status = resp.status;
      throw err;
    }
    return data as T;
  } finally {
    clearTimeout(timer);
  }
}

export function LocalSetupApp() {
  const [view, setView] = useState<"preview" | "connect" | "fingerprint" | "confirm" | "job" | "stopped">("preview");
  const [cvmMode, setCvmMode] = useState(false);
  const [contextNote, setContextNote] = useState("");
  const [status, setStatus] = useState<{ text: string; kind: "" | "error" }>({ text: "", kind: "" });
  const [busy, setBusy] = useState(false);

  const [host, setHost] = useState("");
  const [manualHost, setManualHost] = useState("");
  const [cred, setCred] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [needPassphrase, setNeedPassphrase] = useState(false);
  const [showCred, setShowCred] = useState(false);
  const [invalidId, setInvalidId] = useState("");

  const [tcSid, setTcSid] = useState("");
  const [tcSkey, setTcSkey] = useState("");
  const [tcInstances, setTcInstances] = useState<TencentInstance[]>([]);
  const [tcShowResults, setTcShowResults] = useState(false);
  const [selectedInst, setSelectedInst] = useState<TencentInstance | null>(null);

  const [fpValue, setFpValue] = useState("");
  const fpResolver = useRef<((ok: boolean) => void) | null>(null);

  const [ticket, setTicket] = useState("");
  const [targetSummary, setTargetSummary] = useState("");
  const [job, setJob] = useState<JobStatus | null>(null);
  const [deliveryUrl, setDeliveryUrl] = useState("");
  const [initPw, setInitPw] = useState("");
  const [showInitPw, setShowInitPw] = useState(false);
  const [copyPwStatus, setCopyPwStatus] = useState("");

  const [guideKind, setGuideKind] = useState<string>("");
  const [guideCopied, setGuideCopied] = useState(false);
  const [probeOut, setProbeOut] = useState("");
  const [probing, setProbing] = useState(false);
  const [showSshHelp, setShowSshHelp] = useState(false);
  const [sshHelpOpen, setSshHelpOpen] = useState(false);
  const [noServerOpen, setNoServerOpen] = useState(false);
  const [sshCopyStatus, setSshCopyStatus] = useState("");
  const [aiCopyStatus, setAiCopyStatus] = useState("");
  const [previewAiCopied, setPreviewAiCopied] = useState(false);
  const [updateStatus, setUpdateStatus] = useState("");
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [diagEvents, setDiagEvents] = useState<string[]>([]);
  const [showDiag, setShowDiag] = useState(false);

  const checkCtrlRef = useRef<AbortController | null>(null);
  const cloudCtrlRef = useRef<AbortController | null>(null);
  const pollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const stoppedRef = useRef(false);
  const jobStartedRef = useRef(false);
  const lastJobSigRef = useRef("");
  const uxRef = useRef(createUxTracker({ surface: "local_setup" }));
  const imeRef = useRef(createImeGuard());

  const recordDiag = (label: string, attention = false) => {
    const stamp = new Date().toLocaleTimeString("zh-CN", { hour12: false });
    setDiagEvents((prev) => [`${stamp} · ${label}`, ...prev].slice(0, 12));
    if (attention) setShowDiag(true);
  };

  const clearSecrets = () => {
    setCred("");
    setPrivateKey("");
    setPassphrase("");
    setNeedPassphrase(false);
    setShowCred(false);
  };

  const resetTencent = () => {
    cloudCtrlRef.current?.abort();
    cloudCtrlRef.current = null;
    setSelectedInst(null);
    setTcSid("");
    setTcSkey("");
    setTcInstances([]);
    setTcShowResults(false);
  };

  const applyJob = (nextJob: JobStatus) => {
    const sig = JSON.stringify(nextJob);
    if (jobStartedRef.current && sig === lastJobSigRef.current) return;
    if (nextJob.state === "done") {
      const rawUrl = String(nextJob.delivery?.dashboard_url || "");
      let parsed: URL;
      try {
        parsed = new URL(rawUrl);
      } catch {
        throw new Error("交付地址无效");
      }
      if (parsed.protocol !== "https:") throw new Error("交付地址无效");
      setDeliveryUrl(parsed.href);
      setInitPw(nextJob.delivery?.temp_password || "");
    }
    jobStartedRef.current = true;
    fpResolver.current?.(false);
    clearSecrets();
    setGuideKind("");
    setJob(nextJob);
    setView("job");
    setStatus(
      nextJob.state === "attention"
        ? { text: nextJob.message || "安装未完成", kind: "error" }
        : { text: "", kind: "" },
    );
    lastJobSigRef.current = sig;
  };

  useEffect(() => {
    const ime = imeRef.current;
    const onCompEnd = (e: Event) => ime.markCompositionEnd(e.target);
    const onKeyDown = (e: KeyboardEvent) => {
      if (ime.shouldBlockKeydown(e)) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    document.addEventListener("compositionend", onCompEnd, true);
    document.addEventListener("keydown", onKeyDown, true);

    const poll = async () => {
      if (stoppedRef.current) return;
      try {
        const data = await apiRequest<JobStatus>("/api/status");
        if (stoppedRef.current) return;
        if (data.state === "idle") {
          setStatus((s) => (s.text === STATUS_UNAVAILABLE ? { text: "", kind: "" } : s));
        } else {
          applyJob(data);
        }
      } catch {
        if (!stoppedRef.current && !checkCtrlRef.current && !cloudCtrlRef.current) {
          recordDiag("任务状态读取异常", true);
          setStatus({ text: STATUS_UNAVAILABLE, kind: "error" });
        }
      } finally {
        if (!stoppedRef.current) {
          const delay = document.visibilityState === "hidden" ? 15000 : 3000;
          pollTimerRef.current = setTimeout(poll, delay);
        }
      }
    };
    poll();

    return () => {
      stoppedRef.current = true;
      if (pollTimerRef.current) clearTimeout(pollTimerRef.current);
      document.removeEventListener("compositionend", onCompEnd, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, []);

  const triggerSetup = (intent: "connect" | "copy" | "qr") => {
    uxRef.current.startEpisode("setup_server", { surface: "local_setup", default_attempt: "ssh_direct" });
    uxRef.current.recordTrigger("zero_node_redirect", "setup_server");
    const notes = {
      connect: "尚未接入服务器，填入服务器地址与密码即可连上。",
      copy: "尚未生成连接链接，先接入一台服务器即可自动生成。",
      qr: "尚未生成连接二维码，先接入一台服务器即可扫码连接。",
    };
    setContextNote(notes[intent]);
    setView("connect");
  };

  const applyBundle = (raw: string): boolean => {
    const b = parseServerBundle(raw);
    if (!b.isBundle || !b.host) return false;
    setHost(b.normalizedAddress || b.host);
    if (b.privateKey) {
      setCred("");
      setPrivateKey(b.privateKey);
      setNeedPassphrase(isSSHPrivateKeyEncrypted(b.privateKey));
    } else if (b.password) {
      setPrivateKey("");
      setNeedPassphrase(false);
      setCred(b.password);
    }
    setTicket("");
    setGuideKind("");
    const parts: string[] = [];
    if (b.host) parts.push("地址");
    if (b.explicitUser && b.username) parts.push("用户名");
    if (b.explicitPort) parts.push("端口");
    if (b.privateKey) parts.push("私钥");
    else if (b.password) parts.push("密码");
    setStatus({ text: `已从粘贴文本自动填入${parts.join("、")}，请核对后点击连接。`, kind: "" });
    return true;
  };

  const askFingerprint = (fp: string): Promise<boolean> => {
    setFpValue(fp);
    setView("fingerprint");
    setStatus({ text: "", kind: "" });
    return new Promise((resolve) => {
      fpResolver.current = (ok) => {
        fpResolver.current = null;
        setFpValue("");
        resolve(ok);
      };
    });
  };

  async function onCheckSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || jobStartedRef.current) return;
    setGuideKind("");
    setInvalidId("");

    const spec = parseSSHAddressSpec(host.trim());
    if (!host.trim() || !spec.validPort || !spec.host) {
      setInvalidId("setup-host");
      if (!host.trim() || !spec.host) setGuideKind("missing_host");
      setStatus({
        text: !spec.validPort ? "SSH 端口须为 1–65535 的整数。" : "请输入有效的公网 IPv4 或域名。",
        kind: "error",
      });
      return;
    }
    setHost(spec.normalized || spec.host);
    if (!privateKey && !cred) {
      setInvalidId("ssh-credential");
      setGuideKind("missing_pwd");
      setStatus({ text: "请输入服务器登录密码或粘贴 SSH 私钥。", kind: "error" });
      return;
    }
    if (!privateKey && hasSSHPrivateKeyHeader(cred)) {
      setInvalidId("ssh-credential");
      setStatus({ text: "请在凭据栏粘贴完整的 SSH 私钥。", kind: "error" });
      return;
    }

    const values: Record<string, unknown> = {
      host: spec.host,
      username: spec.username,
      ssh_port: spec.port,
      auto_user: !spec.explicitUser,
      ...(privateKey
        ? { private_key: privateKey, ...(passphrase ? { passphrase } : {}) }
        : { password: cred }),
    };

    const ctrl = new AbortController();
    checkCtrlRef.current = ctrl;
    setBusy(true);
    setTicket("");
    setStatus({ text: "正在检查连接和服务器条件…", kind: "" });
    recordDiag("开始测试 SSH 连接");

    try {
      uxRef.current.startEpisode("setup_server", {
        surface: "local_setup",
        default_attempt: cvmMode ? "tencent_api" : "ssh_direct",
      });
      let data: {
        check_token?: string;
        result?: { username?: string; address?: string; ssh_port?: number; os?: string; version?: string; message?: string; root?: boolean; sudo_nopasswd?: boolean };
      };
      try {
        uxRef.current.beginNetWait();
        data = await apiRequest("/api/check", values, ctrl);
      } catch (err) {
        uxRef.current.endNetWait();
        const e2 = err as Error & { data?: { code?: string; fingerprint?: string } };
        const fp = e2.data?.fingerprint || "";
        if (e2.data?.code !== "HOST_KEY_CONFIRMATION" || !/^SHA256:[A-Za-z0-9+/_-]{43,44}=?$/.test(fp)) {
          throw err;
        }
        const ok = await askFingerprint(fp);
        setView("connect");
        if (!ok) {
          uxRef.current.finishEpisode("cancelled", { redline: "ssh_fingerprint", infra_code: "host_key_untrusted" });
          recordDiag("取消 SSH 指纹确认", true);
          setStatus({ text: "请核对服务器指纹后重新测试连接。", kind: "error" });
          return;
        }
        setStatus({ text: "正在检查连接和服务器条件…", kind: "" });
        values.fingerprint = fp;
        uxRef.current.beginNetWait();
        data = await apiRequest("/api/check", values, ctrl);
      } finally {
        uxRef.current.endNetWait();
      }

      if (!data.check_token) {
        recordDiag("服务器条件检查未通过", true);
        const msg =
          (data.result?.message || "检查未通过") +
          (data.result?.root === false && data.result?.sudo_nopasswd !== true
            ? "\n可使用 user@IP 指定带免密 sudo 权限的账号后重试。"
            : "");
        setStatus({ text: msg, kind: "error" });
        return;
      }

      uxRef.current.finishEpisode("direct_hit");
      clearSecrets();
      recordDiag("SSH 连接检查通过");
      setTicket(data.check_token);
      setTargetSummary(
        `${data.result?.username || "root"}@${data.result?.address || spec.host}:${data.result?.ssh_port || spec.port} · ${data.result?.os || ""} ${data.result?.version || ""}`.trim(),
      );
      setShowDiag(false);
      setView("confirm");
      setStatus({ text: "", kind: "" });
    } catch (err) {
      if (checkCtrlRef.current === ctrl && !jobStartedRef.current && !stoppedRef.current) {
        const e2 = err as Error & { data?: { code?: string } };
        const msg = e2.data ? e2.message : "连接检查超时或中断。请检查服务器地址和 SSH 端口后重试。";
        if (e2.data?.code === "INVALID_KEY" && privateKey) {
          setNeedPassphrase(true);
        } else {
          setGuideKind(/密码|认证|auth|permission/i.test(msg) ? "auth" : "firewall");
        }
        recordDiag("SSH 连接检查失败", true);
        setStatus({ text: msg, kind: "error" });
      }
    } finally {
      values.password = values.private_key = values.passphrase = "";
      if (checkCtrlRef.current === ctrl) {
        checkCtrlRef.current = null;
        setBusy(false);
      }
    }
  }

  async function onTencentSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || cloudCtrlRef.current || !cvmMode) return;
    setGuideKind("");
    if (!tcSid.trim() || !tcSkey.trim()) {
      setGuideKind("tc_subaccount");
      setStatus({ text: "请填写腾讯云只读子账号 SecretId 与 SecretKey。", kind: "error" });
      return;
    }
    const ctrl = new AbortController();
    cloudCtrlRef.current = ctrl;
    setBusy(true);
    setStatus({ text: "正在读取腾讯云实例…", kind: "" });
    recordDiag("开始读取腾讯云实例");
    try {
      const data = await apiRequest<{ instances?: TencentInstance[]; incomplete_regions?: string[] }>(
        "/api/tencent/instances",
        { secret_id: tcSid.trim(), secret_key: tcSkey.trim() },
        ctrl,
      );
      setTcSid("");
      setTcSkey("");
      const insts = data.instances || [];
      const inc = (data.incomplete_regions || []).length > 0;
      if (!insts.length) {
        recordDiag(inc ? "部分腾讯云实例未读取" : "没有可连接的腾讯云实例", true);
        setStatus({
          text: inc
            ? "部分实例未能读取。请检查腾讯云只读权限，或改用直接填服务器。"
            : "未找到带公网 IPv4 的实例。可检查实例网络，或改用直接填服务器。",
          kind: "error",
        });
        if (inc) setGuideKind("tc_subaccount");
        return;
      }
      setTcInstances(insts);
      setTcShowResults(true);
      recordDiag(inc ? "部分腾讯云实例未读取" : "腾讯云实例读取完成", inc);
      if (!inc && insts.length === 1) {
        setSelectedInst(insts[0]);
        setHost(insts[0].ip);
        setStatus({ text: "", kind: "" });
      } else {
        setStatus({
          text: inc ? "列表可能不完整。可选择已读取的实例，或检查权限后重新读取。" : "",
          kind: inc ? "error" : "",
        });
      }
    } catch (err) {
      if (cloudCtrlRef.current === ctrl) {
        recordDiag("腾讯云实例读取失败", true);
        setStatus({
          text: (err as Error & { data?: unknown })?.data
            ? (err as Error).message
            : "读取实例超时或连接中断。可重试，或改用直接填服务器。",
          kind: "error",
        });
        setGuideKind("tc_subaccount");
      }
    } finally {
      if (cloudCtrlRef.current === ctrl) {
        cloudCtrlRef.current = null;
        setBusy(false);
      }
    }
  }

  async function onStartInstall() {
    if (busy || !ticket) return;
    const ct = ticket;
    setTicket("");
    setBusy(true);
    setStatus({ text: "正在提交安装请求…", kind: "" });
    try {
      await apiRequest("/api/install", { check_token: ct, confirm: true });
      if (!jobStartedRef.current && !stoppedRef.current) applyJob({ state: "running" });
    } catch (err) {
      const e2 = err as Error & { data?: unknown };
      recordDiag("创建请求未确认", true);
      setStatus({
        text: e2.data
          ? `${e2.message}\n请查看任务状态，或修改连接后重新检查。`
          : "暂时无法确认安装请求是否送达。页面会继续读取任务状态，请勿重复提交。",
        kind: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  async function onQuit() {
    try {
      await apiRequest("/api/quit", {});
      stoppedRef.current = true;
      if (pollTimerRef.current) clearTimeout(pollTimerRef.current);
      fpResolver.current?.(false);
      clearSecrets();
      resetTencent();
      setInitPw("");
      setView("stopped");
      setStatus({ text: "本地服务已关闭，可以关闭此页面和启动窗口。", kind: "" });
    } catch (err) {
      setStatus({ text: (err as Error).message, kind: "error" });
    }
  }

  async function onProbePorts() {
    const sp = parseSSHAddressSpec(host);
    if (!sp.host) {
      setProbeOut("请先填写服务器公网 IPv4 或域名。");
      return;
    }
    setProbing(true);
    setProbeOut("正在从本机探测常用端口…");
    try {
      const res = await apiRequest<{
        results?: Array<{ port: number; proto?: string; display_label?: string; reachable?: boolean; firewall_open?: boolean; status?: string }>;
        caveat?: string;
      }>("/api/probe-ports", {
        host: sp.host,
        ports: [
          { port: sp.port || 22, proto: "tcp" },
          { port: 80, proto: "tcp" },
          { port: 8443, proto: "tcp" },
          { port: 443, proto: "tcp" },
          { port: 443, proto: "udp" },
        ],
      });
      const summary = (res.results || [])
        .map((r) => {
          const lbl =
            r.display_label ||
            (r.reachable
              ? "已连通"
              : r.firewall_open
                ? "防火墙已放行(未监听)"
                : r.status === "uncertain"
                  ? "待确认"
                  : "疑似拦截");
          return `${r.port}/${String(r.proto || "tcp").toUpperCase()}:${lbl}`;
        })
        .join(" · ");
      setProbeOut(`${summary}${res.caveat ? `（${res.caveat}）` : ""}`);
    } catch (err) {
      setProbeOut((err as Error)?.message || "端口探测失败，请核对地址后重试。");
    } finally {
      setProbing(false);
    }
  }

  const activeStep =
    view === "preview" || view === "stopped"
      ? 0
      : view === "connect" || view === "fingerprint"
        ? 1
        : view === "confirm"
          ? 2
          : job?.state === "done"
            ? 4
            : 3;

  const activeGuide = guideKind ? MISSING_GUIDES[guideKind] : null;
  const showSshForm = view === "connect" && (!cvmMode || Boolean(selectedInst));
  const showTencentSection = view === "connect" && cvmMode && !selectedInst;

  return (
    <main>
      <header>
        <div class="brand-lockup">
          <span class="brand-mark" aria-hidden="true">
            <svg width="15" height="15" viewBox="0 0 32 32" fill="none">
              <path
                d="M9.5 12C7.3 12 5.8 13.7 5.8 16C5.8 18.3 7.3 20 9.5 20C12.8 20 15.6 16 16 16C16.4 16 19.2 20 22.5 20C24.7 20 26.2 18.3 26.2 16C26.2 13.7 24.7 12 22.5 12C19.2 12 16.4 16 16 16C15.6 16 12.8 12 9.5 12Z"
                stroke="#ffffff"
                stroke-width="2.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </span>
          <strong>
            OwnLine <small>Evergreen</small>
          </strong>
        </div>
        <span id="header-stage-label" hidden />
      </header>

      <div class="stage-card">
        <p id="startup-fallback" class="notice" hidden role="status">
          页面尚未就绪，请启用 JavaScript 后重新打开安装器。
        </p>
        <section id="experience-preview" class="experience-preview" hidden={view !== "preview"} aria-labelledby="preview-title">
          <h1 id="preview-title">OwnLine</h1>
          <button id="start-setup" type="button" onClick={() => triggerSetup("connect")}>
            <Icon name="zap" />
            <span>连接本机</span>
          </button>
          <div class="preview-quiet-links">
            <button id="preview-copy-link" class="text-button" type="button" onClick={() => triggerSetup("copy")}>
              <Icon name="copy" />
              <span>复制链接</span>
            </button>
            <button id="preview-qr-link" class="text-button" type="button" onClick={() => triggerSetup("qr")}>
              <Icon name="qr" />
              <span>扫码连接</span>
            </button>
            <button
              id="preview-ai-prompt"
              class="text-button"
              type="button"
              onClick={async () => {
                const text = compileOwnlineAiBrief("cloud_general", {
                  surface: "local_setup",
                  basePrompt: USER_AI_PROMPT,
                });
                const ok = await copyText(text);
                if (ok) uxRef.current.recordTrigger("ai_prompt_copied", "setup_server");
                setPreviewAiCopied(ok);
                setTimeout(() => setPreviewAiCopied(false), 2200);
              }}
            >
              <Icon name="terminal" />
              <span>{previewAiCopied ? "已复制" : "复制 AI 提示词"}</span>
            </button>
          </div>
        </section>

        <ol id="step-rail" class="step-rail" aria-label="安装步骤" hidden={activeStep <= 0}>
          {[
            [1, "1 接入服务器"],
            [2, "2 确认创建"],
            [3, "3 完成启用"],
          ].map(([num, label]) => (
            <li
              key={num}
              id={`step-${num}`}
              data-state={activeStep > Number(num) ? "done" : activeStep === Number(num) ? "active" : "pending"}
            >
              {label}
            </li>
          ))}
        </ol>

        <div id="connection-intro" hidden={view !== "connect"}>
          <div class="setup-top-row">
            <h1>
              <Icon name="server" />
              接入服务器
            </h1>
            <button
              id="back-to-preview"
              class="text-button"
              type="button"
              onClick={() => {
                if (busy) return;
                uxRef.current.finishEpisode("cancelled");
                clearSecrets();
                resetTencent();
                setGuideKind("");
                setStatus({ text: "", kind: "" });
                setView("preview");
              }}
            >
              <Icon name="arrow-left" />
              <span>返回</span>
            </button>
          </div>
          <p id="setup-context-note" class="setup-context-note" hidden={!contextNote}>
            {contextNote}
          </p>
        </div>

        <div id="connection-methods" role="group" aria-label="服务器连接方式" hidden={view !== "connect"}>
          <button
            id="method-ssh"
            type="button"
            aria-pressed={cvmMode ? "false" : "true"}
            aria-controls="connection"
            disabled={busy}
            onClick={() => {
              if (busy || !cvmMode) return;
              uxRef.current.noteModeSwitch();
              clearSecrets();
              resetTencent();
              setGuideKind("");
              setHost(manualHost);
              setCvmMode(false);
              setStatus({ text: "", kind: "" });
            }}
          >
            <Icon name="terminal" />
            <span>直接填写</span>
          </button>
          <button
            id="method-cvm"
            type="button"
            aria-pressed={cvmMode ? "true" : "false"}
            aria-controls="tencent connection"
            disabled={busy}
            onClick={() => {
              if (busy || cvmMode) return;
              uxRef.current.noteModeSwitch();
              setManualHost(host);
              clearSecrets();
              setGuideKind("");
              setCvmMode(true);
              setStatus({ text: "", kind: "" });
            }}
          >
            <Icon name="cloud" />
            <span>腾讯云 API</span>
          </button>
        </div>

        <div id="user-ai-strip" class="ai-helper-strip" hidden={view !== "connect"}>
          <pre id="user-ai-prompt" hidden>
            {USER_AI_PROMPT}
          </pre>
          <button
            id="copy-user-ai-prompt"
            class="secondary"
            type="button"
            onClick={async () => {
              const text = compileOwnlineAiBrief("cloud_general", {
                surface: "local_setup",
                basePrompt: USER_AI_PROMPT,
              });
              const ok = await copyText(text);
              if (ok) uxRef.current.recordTrigger("ai_prompt_copied", "setup_server");
              setAiCopyStatus(ok ? "提示词已复制，直接发给你的 AI 即可。" : "复制受限，请稍后重试。");
            }}
          >
            <Icon name="copy" />
            <span>复制提示词发给我的 AI</span>
          </button>
          <span id="user-ai-copy-status" class="field-note" role="status">
            {aiCopyStatus}
          </span>
        </div>

        <form id="connection" method="post" hidden={!showSshForm} noValidate onSubmit={onCheckSubmit}>
          <fieldset id="connection-fields" disabled={busy} aria-label="连接信息">
            <label id="server-address" hidden={Boolean(selectedInst)}>
              服务器地址
              <input
                id="setup-host"
                name="host"
                required
                placeholder="公网 IPv4，如 203.0.113.10"
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                value={host}
                aria-invalid={invalidId === "setup-host" ? "true" : undefined}
                onInput={(e) => {
                  setHost(e.currentTarget.value);
                  setTicket("");
                  setGuideKind("");
                }}
                onPaste={(e) => {
                  const t = e.clipboardData?.getData("text/plain") || "";
                  if (t && applyBundle(t)) e.preventDefault();
                }}
              />
            </label>

            <div id="selected-instance" class="target-card" hidden={!selectedInst}>
              <div>
                <strong id="selected-name">{selectedInst?.name || ""}</strong>
                <span id="selected-address">
                  {selectedInst ? `${selectedInst.ip} · ${selectedInst.region}` : ""}
                </span>
              </div>
              <button
                id="change-instance"
                class="text-button"
                type="button"
                onClick={() => {
                  setSelectedInst(null);
                  clearSecrets();
                  setStatus({ text: "", kind: "" });
                }}
              >
                更换实例
              </button>
            </div>

            <label for="ssh-credential" class="secret-label">
              服务器密码或 SSH 私钥
            </label>
            <div class="secret-field">
              <input
                id="ssh-credential"
                name="password"
                type={showCred ? "text" : "password"}
                required={!privateKey}
                placeholder="输入密码或粘贴整段 SSH 私钥"
                autocomplete="off"
                spellcheck={false}
                aria-describedby="ssh-key-status"
                aria-invalid={invalidId === "ssh-credential" ? "true" : undefined}
                value={cred}
                onInput={(e) => {
                  setCred(e.currentTarget.value);
                  setPrivateKey("");
                  setNeedPassphrase(false);
                  setTicket("");
                }}
                onPaste={(e) => {
                  const t = e.clipboardData?.getData("text/plain") || "";
                  if (!t) return;
                  if (applyBundle(t)) {
                    e.preventDefault();
                    return;
                  }
                  if (hasSSHPrivateKeyHeader(t)) {
                    e.preventDefault();
                    setCred("");
                    setPrivateKey(t);
                    setNeedPassphrase(isSSHPrivateKeyEncrypted(t));
                  }
                }}
              />
              <button
                type="button"
                class="pw-toggle"
                data-toggle-secret="ssh-credential"
                aria-label={showCred ? "隐藏密码" : "显示密码"}
                aria-pressed={showCred ? "true" : "false"}
                onClick={() => setShowCred((v) => !v)}
              >
                <Icon name={showCred ? "eye-off" : "eye"} />
              </button>
            </div>
            <div class="key-status-row">
              <span id="ssh-key-status" role="status">
                {privateKey ? "已粘贴 SSH 私钥" : ""}
              </span>
              <button
                id="clear-ssh-key"
                class="text-button"
                type="button"
                hidden={!privateKey}
                onClick={clearSecrets}
              >
                清除私钥
              </button>
            </div>
            <div id="ssh-passphrase-wrap" hidden={!needPassphrase}>
              <label for="ssh-passphrase">
                私钥密码
                <input
                  id="ssh-passphrase"
                  name="passphrase"
                  type="password"
                  autocomplete="off"
                  value={passphrase}
                  onInput={(e) => setPassphrase(e.currentTarget.value)}
                />
              </label>
            </div>

            <div class="actions">
              <button id="check" type="submit" disabled={busy}>
                连接
              </button>
            </div>
          </fieldset>
        </form>

        <section id="tencent" hidden={!showTencentSection} aria-label="选择腾讯云实例">
          <form
            id="tencent-credentials"
            method="post"
            hidden={tcShowResults}
            noValidate
            onSubmit={onTencentSubmit}
          >
            <fieldset id="tencent-fields" disabled={busy} aria-label="腾讯云 API 密钥">
              <div class="row">
                <label>
                  SecretId
                  <input
                    id="tencent-secret-id"
                    name="secret_id"
                    type="password"
                    required
                    maxLength={256}
                    autocomplete="off"
                    spellcheck={false}
                    placeholder="只读子账号 SecretId"
                    value={tcSid}
                    onInput={(e) => setTcSid(e.currentTarget.value)}
                  />
                </label>
                <label>
                  SecretKey
                  <input
                    id="tencent-secret-key"
                    name="secret_key"
                    type="password"
                    required
                    maxLength={256}
                    autocomplete="off"
                    spellcheck={false}
                    placeholder="只读子账号 SecretKey"
                    value={tcSkey}
                    onInput={(e) => setTcSkey(e.currentTarget.value)}
                  />
                </label>
              </div>
              <div class="actions">
                <button id="tencent-read" type="submit" disabled={busy}>
                  读取实例
                </button>
              </div>
            </fieldset>
          </form>

          <section id="tencent-results" hidden={!tcShowResults} aria-labelledby="tencent-results-title">
            <h2 id="tencent-results-title" tabIndex={-1}>
              选择实例
            </h2>
            <ul id="tencent-instances">
              {tcInstances.map((inst) => (
                <li key={`${inst.ip}-${inst.name}`}>
                  <button
                    type="button"
                    onClick={() => {
                      setSelectedInst(inst);
                      setHost(inst.ip);
                      clearSecrets();
                      setStatus({ text: "", kind: "" });
                    }}
                  >
                    {inst.product
                      ? `${inst.name}（${inst.product}）· ${inst.ip} · ${inst.region}`
                      : `${inst.name} · ${inst.ip} · ${inst.region}`}
                  </button>
                </li>
              ))}
            </ul>
            <button
              id="tencent-retry"
              class="text-button"
              type="button"
              onClick={() => {
                setTcShowResults(false);
                setTcInstances([]);
                setStatus({ text: "", kind: "" });
              }}
            >
              重新读取
            </button>
          </section>
        </section>

        <section id="fingerprint" hidden={view !== "fingerprint"} aria-labelledby="fingerprint-title">
          <h1 id="fingerprint-title" tabIndex={-1}>
            <Icon name="shield" />
            首次连接 · 锁定指纹
          </h1>
          <code id="fingerprint-value" class="target-card">
            {fpValue}
          </code>
          <div class="actions">
            <button id="trust-host" type="button" onClick={() => fpResolver.current?.(true)}>
              信任并锁定，继续检查
            </button>
            <button id="reject-host" class="secondary" type="button" onClick={() => fpResolver.current?.(false)}>
              返回修改
            </button>
          </div>
        </section>

        <section id="confirmation" hidden={view !== "confirm"} aria-labelledby="confirmation-title">
          <h1 id="confirmation-title" tabIndex={-1}>
            <Icon name="server" />
            确认创建节点
          </h1>
          <p id="target" class="target-card">
            {targetSummary}
          </p>
          <p id="install-scope">将部署代理内核与 HTTPS 控制台。</p>
          <div class="actions">
            <button id="install" type="button" disabled={busy || !ticket} onClick={onStartInstall}>
              确认创建
            </button>
            <button
              id="edit-connection"
              class="secondary"
              type="button"
              disabled={busy}
              onClick={() => {
                setTicket("");
                setView("connect");
              }}
            >
              修改连接
            </button>
          </div>
        </section>

        <section id="progress" hidden={view !== "job" || job?.state === "done"} aria-labelledby="progress-title">
          <h1>
            <Icon name="refresh" className="spin-ico" />
            <span id="progress-title" tabIndex={-1}>
              {job?.state === "running" ? "正在创建节点" : "创建未完成"}
            </span>
          </h1>
          <p id="progress-stage" role="status">
            {job?.stage_label || ""}
          </p>
          <p id="progress-time">
            {job?.stage
              ? `总耗时 ${fmtDuration(job.elapsed_seconds)} · ${job.state === "running" ? "当前阶段" : "失败阶段"} ${fmtDuration(job.stage_elapsed_seconds)}`
              : ""}
          </p>
          <p id="progress-keep-open" hidden={job?.state !== "running"}>
            安装期间请保持本机和启动窗口运行。
          </p>
        </section>

        <section id="delivery" hidden={view !== "job" || job?.state !== "done"} aria-labelledby="delivery-title">
          <h1 id="delivery-title" tabIndex={-1}>
            <Icon name="check" />
            节点已创建
          </h1>
          <div class="delivery-credentials">
            <p>
              账号 <strong>admin</strong>
            </p>
            <label>
              初始密码
              <input id="initial-password" type={showInitPw ? "text" : "password"} readOnly value={initPw} />
            </label>
            <div class="actions">
              <button
                id="reveal"
                class="text-button"
                type="button"
                aria-pressed={showInitPw ? "true" : "false"}
                onClick={() => setShowInitPw((v) => !v)}
              >
                {showInitPw ? "隐藏密码" : "显示密码"}
              </button>
              <button
                id="copy-password"
                class="text-button"
                type="button"
                onClick={async () => {
                  const ok = initPw ? await copyText(initPw) : false;
                  setCopyPwStatus(ok ? "初始密码已复制，请妥善保存。" : "请先点击“显示密码”后手动复制。");
                }}
              >
                复制密码
              </button>
            </div>
            <span id="copy-password-status" class="field-note" role="status">
              {copyPwStatus}
            </span>
            <p class="field-note">保存初始密码后登录改密，完毕点击页脚「关闭本地服务」。</p>
          </div>
          <a
            id="dashboard"
            class="primary-link"
            href={deliveryUrl || "#"}
            hidden={!deliveryUrl}
            target="_blank"
            rel="noreferrer"
          >
            <span>打开管理后台</span>
            <Icon name="external-link" />
          </a>
        </section>

        <p id="status" data-kind={status.kind} role="status" aria-live="polite">
          {status.text}
        </p>

        <button
          id="cancel-check"
          class="text-button"
          type="button"
          hidden={!busy}
          onClick={() => {
            checkCtrlRef.current?.abort();
            cloudCtrlRef.current?.abort();
            checkCtrlRef.current = null;
            cloudCtrlRef.current = null;
            setBusy(false);
            setStatus({ text: "已取消检查，可修改信息后重试。", kind: "" });
          }}
        >
          取消检查
        </button>

        <div id="missing-guidance" class="missing-guidance" hidden={!activeGuide} role="status">
          {activeGuide && (
            <>
              <strong>{activeGuide.zhTitle}</strong>
              <span>{activeGuide.zhBody}</span>
              <div class="actions">
                <button
                  type="button"
                  class="secondary"
                  onClick={async () => {
                    const sp = parseSSHAddressSpec(host);
                    const bp = guideKind === "tc_subaccount" ? USER_AI_PROMPT : "";
                    const ok = await copyText(
                      compileOwnlineAiBrief(guideKind, {
                        surface: "local_setup",
                        basePrompt: bp,
                        sshPort: sp.port,
                      }),
                    );
                    if (ok) uxRef.current.recordTrigger("ai_prompt_copied", "setup_server");
                    setGuideCopied(ok);
                  }}
                >
                  {guideCopied ? "已复制提示词" : "复制提示词发给我的 AI"}
                </button>
                {guideKind === "firewall" && (
                  <button type="button" class="secondary" disabled={probing} onClick={onProbePorts}>
                    检测端口连通性
                  </button>
                )}
                {activeGuide.showServerGuide && (
                  <button
                    type="button"
                    class="text-button"
                    onClick={() => {
                      setShowSshHelp(true);
                      setNoServerOpen(true);
                    }}
                  >
                    查看推荐服务器 →
                  </button>
                )}
              </div>
              {probeOut && <span class="field-note">{probeOut}</span>}
            </>
          )}
        </div>

        <details id="setup-diagnostics" hidden={!showDiag}>
          <summary>查看连接诊断</summary>
          <ol id="setup-events">
            {diagEvents.map((ev, i) => (
              <li key={i}>{ev}</li>
            ))}
          </ol>
        </details>

        <details id="progress-details" hidden={!job?.stages?.length}>
          <summary id="progress-summary">
            {job?.state === "done"
              ? `查看安装记录 · 总耗时 ${fmtDuration(job.elapsed_seconds)}`
              : "查看安装记录"}
          </summary>
          <ol id="progress-stages">
            {(job?.stages || []).map((st, idx) => (
              <li key={idx} data-state={st.state}>
                {st.label} · {st.state === "done" ? "已完成" : st.state === "attention" ? "未完成" : "进行中"} ·{" "}
                {fmtDuration(st.elapsed_seconds)}
              </li>
            ))}
          </ol>
        </details>

        <section id="ssh-help" aria-label="准备工作与选型参考" hidden={!showSshHelp}>
          <details id="no-server-guide" class="guide-disclosure" open={noServerOpen}>
            <summary>还没有服务器？查看 0~99 元/年选型与必开端口</summary>
            <div class="guide-body">
              <ul class="guide-list">
                {onboarding.vps_options.map((v) => (
                  <li key={v.name}>
                    <a href={v.url} target="_blank" rel="noopener noreferrer">
                      {v.name}
                    </a>{" "}
                    （{v.cost_range}）：{v.note}
                  </li>
                ))}
              </ul>
              <p>
                <strong>系统与端口：</strong>
                {onboarding.server_requirements.os}；放行 {onboarding.server_requirements.ports.join("、")}。
              </p>
              <p class="field-note">
                核实日期：{onboarding.checked_at} · {onboarding.price_note}
              </p>
            </div>
          </details>

          <details id="ssh-help-details" open={sshHelpOpen}>
            <summary>端口放行清单与本地编程 Agent 任务书（可选）</summary>
            <div class="guide-body">
              <p>使用空白 Ubuntu 22.04+ 或 Debian 12+，放行 SSH（22）、80/TCP、8443/TCP、443/TCP 与 443/UDP。</p>
              <p id="ssh-agent-purpose" class="field-note">
                可复制任务书交由本地 AI 协助；密码与私钥始终在本机网页填写。
              </p>
              <div class="actions">
                <button
                  id="copy-ssh-prompt"
                  class="secondary"
                  type="button"
                  onClick={async () => {
                    const ok = await copyText(sanitizeAiPromptText(onboarding.agent_brief));
                    setSshCopyStatus(ok ? "已复制" : "请手动选择任务书文字复制。");
                    if (!ok) {
                      setShowSshHelp(true);
                      setSshHelpOpen(true);
                    }
                  }}
                >
                  <Icon name="copy" />
                  <span>复制 Agent 任务书</span>
                </button>
                <span id="ssh-copy-status" class="field-note" role="status">
                  {sshCopyStatus}
                </span>
              </div>
              <pre id="ssh-prompt" aria-label="Agent 任务书">
                {onboarding.agent_brief}
              </pre>
            </div>
          </details>
        </section>
      </div>

      <footer hidden={view === "stopped"}>
        <div class="footer-left">
          <button
            id="check-update"
            class="text-button"
            type="button"
            disabled={checkingUpdate}
            onClick={async () => {
              setCheckingUpdate(true);
              setUpdateStatus("正在检查更新…");
              try {
                const i = await apiRequest<{ ok?: boolean; error?: string; has_update?: boolean; latest_version?: string; current_version?: string }>("/api/update");
                setUpdateStatus(
                  !i.ok
                    ? i.error || "当前处于离线或受限网络，无法检查更新。"
                    : i.has_update
                      ? `发现新版本 ${i.latest_version}（当前 ${i.current_version}），请到发布页或更新仓库。`
                      : `当前已是最新版本 ${i.current_version || ""}`.trim(),
                );
              } catch (err) {
                setUpdateStatus((err as Error)?.message || "无法检查更新。");
              } finally {
                setCheckingUpdate(false);
              }
            }}
          >
            <Icon name="refresh" />
            <span>检查更新</span>
          </button>
          <span id="update-status" class="field-note" role="status" hidden={!updateStatus}>
            {updateStatus}
          </span>
        </div>
        <button
          id="quit"
          class="text-button"
          type="button"
          disabled={busy || job?.state === "running"}
          onClick={onQuit}
        >
          关闭本地服务
        </button>
      </footer>
    </main>
  );
}
