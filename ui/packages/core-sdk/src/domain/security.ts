export function esc(value: unknown): string {
  return String(value == null ? "" : value)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

export function safeUrl(raw: string): string {
  const s = String(raw || "").trim();
  if (!s) return "";
  if (s.startsWith("//")) return "";
  if (s.startsWith("/") || s.startsWith("#")) return s;
  try {
    const u = new URL(s);
    if (
      u.protocol === "https:" ||
      u.protocol === "http:" ||
      u.protocol === "clash:" ||
      u.protocol === "shadowrocket:" ||
      u.protocol === "flclash:" ||
      u.protocol === "mailto:"
    ) {
      return u.toString();
    }
    return "";
  } catch {
    return "";
  }
}

export function isValidUsername(username: string): boolean {
  return /^[A-Za-z0-9_.-]{1,64}$/.test(String(username || ""));
}

export function utf8ToBase64(input: string): string {
  const bytes = new TextEncoder().encode(String(input || ""));
  let bin = "";
  for (let i = 0; i < bytes.length; i += 1) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export function redactLog(raw: string): string {
  return String(raw || "")
    .replace(
      /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/g,
      "[REDACTED_KEY]",
    )
    .replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*/g, "[REDACTED_KEY]")
    .replace(/\bAKID[A-Za-z0-9]{12,}\b/g, "[REDACTED_AKID]")
    .replace(
      /[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^\s/@'"]+:[^\s/@'"]+@[^\s'"]*/g,
      "[REDACTED_URL_CRED]",
    )
    .replace(/\/s\/[A-Za-z0-9_-]{8,}/g, "/s/[REDACTED_TOKEN]")
    .replace(
      /(^|[^A-Za-z0-9_])(password|passwd|secret_key|private_key|token|密码|口令)(\s*[:=]\s*)([A-Za-z0-9_!@#$%^&*+=./-]{4,})/gi,
      "$1$2$3[REDACTED]",
    );
}

export function sanitizeAiPromptText(
  rawText: string,
  extraSecrets?: ReadonlyArray<string>,
  opts?: { ensureGuard?: boolean },
): string {
  let text = String(rawText || "");
  if (!text) return "";

  const cands = (Array.isArray(extraSecrets) ? extraSecrets : [])
    .filter(Boolean)
    .map((s) => String(s).trim())
    .filter((s) => s.length >= 4 && s !== "127.0.0.1" && s !== "203.0.113.10")
    .sort((a, b) => b.length - a.length);

  for (const c of cands) {
    if (text.includes(c)) text = text.split(c).join("[REDACTED_INPUT]");
  }

  text = redactLog(text).replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g, (ip) =>
    ip === "127.0.0.1" || ip === "203.0.113.10" ? ip : "[REDACTED_IP]",
  );

  if (
    opts?.ensureGuard &&
    !/(?:请勿|严禁|切勿|禁止|不要|never|do not)[\s\S]{0,60}(?:密码|私钥|密钥|明文|凭据|secret|password|private key)/i.test(
      text,
    )
  ) {
    text +=
      "\n安全红线：严禁在对话窗口索要、发送或回显任何密码、私钥、SecretKey 或明文凭据。";
  }
  return text;
}

const BRIEF_STAGES: Record<string, [string, string]> = {
  missing_host: [
    "缺少服务器公网 IPv4",
    "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请先确认我是否已有服务器，并一步步带我在云控制台找到公网 IPv4 地址。",
  ],
  missing_ip: [
    "缺少服务器公网 IPv4",
    "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请一步步带我在云控制台找到公网 IPv4 地址，或给出高性价比选购建议。",
  ],
  missing_pwd: [
    "缺少服务器登录凭据",
    "我有一台云服务器需要接入 OwnLine，目前缺少 SSH 登录密码或私钥。请一步步带我在云控制台找到「重置实例密码」并生效，由我本人填回本地页面。",
  ],
  firewall: [
    "SSH 连通超时或云防火墙拦截",
    "我的云服务器接入 OwnLine 时连通超时。请一步步带我在云控制台「防火墙 / 安全组」添加入站放行规则：SSH 端口（默认 22）、80/TCP、8443/TCP、443/TCP 与 443/UDP。",
  ],
  auth: [
    "SSH 密码或私钥验证未通过",
    "我的云服务器 SSH 验证未通过。请核对 Ubuntu 默认用户名是否为 ubuntu（或 root），并一步步带我在云控制台重置实例密码。",
  ],
  tc_subaccount: [
    "缺少或未授权腾讯云只读子账号",
    "我需要在腾讯云后台创建或授权只读子账号以自动读取服务器实例：请带我在「访问管理 CAM -> 用户 -> 自定义创建」勾选编程访问，仅授予 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我本人填回本地页面。",
  ],
  cloud_general: [
    "准备云控制台权限与入站端口",
    "我正在配置 OwnLine 云服务器接入。请根据上述现场卡点，带我完成腾讯云只读子账号（QcloudLHReadOnlyAccess / QcloudCVMReadOnlyAccess）、入站端口（22、80/TCP、8443/TCP、443/TCP、443/UDP）或公网 IP 核查。",
  ],
};

export function compileOwnlineAiBrief(
  kind: string,
  opts: {
    platform?: string;
    surface?: "local_setup" | "dashboard";
    sshPort?: number;
    basePrompt?: string;
    extraSecrets?: ReadonlyArray<string>;
  } = {},
): string {
  const platform = opts.platform || "unknown";
  const surface = opts.surface || "dashboard";
  const [label, defBody] = BRIEF_STAGES[kind] || BRIEF_STAGES.cloud_general;
  const portNum = Number(opts.sshPort) || 0;
  const header = `[现场状态：客户端=${platform} · 入口=${
    surface === "local_setup" ? "本机引导 (8765)" : "管理控制台"
  } · 卡点=${label}${portNum > 0 && portNum !== 22 ? ` · SSH目标端口=${portNum}` : ""}]`;
  const body = String(opts.basePrompt || "").trim() || defBody;
  const footer =
    "安全与操控红线：所有密钥与密码仅由我本人在本地页面输入，严禁在对话窗口要求我发送密码、私钥或 SecretKey 明文；若操作受阻请指引我返回本地页面改填或切回手动方式。";
  return sanitizeAiPromptText(`${header}\n${body}\n${footer}`, opts.extraSecrets);
}

export interface MissingGuideSpec {
  zhTitle: string;
  enTitle: string;
  zhBody: string;
  enBody: string;
  trigger: string;
  infraCode: string;
  showServerGuide: boolean;
}

export const MISSING_GUIDES: Record<string, MissingGuideSpec> = {
  missing_host: {
    zhTitle: "还没有服务器，或不确定地址填什么？",
    enTitle: "Missing a server or public IP?",
    zhBody: "可查看高性价比服务器推荐，或复制提示词发给你的 AI 带你选购并找到公网 IPv4。",
    enBody: "View recommended servers or copy a prompt for your AI to locate your public IPv4.",
    trigger: "missing_host_guide",
    infraCode: "",
    showServerGuide: true,
  },
  missing_pwd: {
    zhTitle: "缺少服务器登录密码",
    enTitle: "Missing server password?",
    zhBody: "在云控制台实例页面点击「重置密码」即可设置新密码；也可复制提示词让你的 AI 一步步带你操作。",
    enBody: "Reset the password in your cloud console, or copy this prompt for your AI.",
    trigger: "missing_pwd_guide",
    infraCode: "",
    showServerGuide: false,
  },
  firewall: {
    zhTitle: "连接未响应 · 云防火墙可能未放行端口",
    enTitle: "Port unreachable · Open cloud firewall",
    zhBody: "请在云厂商后台安全组 / 防火墙放行 22、80/TCP、8443/TCP 与 443(TCP/UDP)，也可复制提示词让 AI 带你操作。",
    enBody: "Allow ports 22, 80/TCP, 8443/TCP, and 443(TCP/UDP) in your cloud firewall.",
    trigger: "firewall_guide",
    infraCode: "ssh_timeout",
    showServerGuide: false,
  },
  auth: {
    zhTitle: "密码或密钥未通过验证",
    enTitle: "Authentication failed",
    zhBody: "如忘记初始密码，可在云控制台重置实例密码并重启生效；也可复制提示词让你的 AI 带你完成。",
    enBody: "Reset your root/ubuntu password in the cloud console, or ask your AI for step-by-step help.",
    trigger: "auth_guide",
    infraCode: "ssh_auth_failed",
    showServerGuide: false,
  },
  tc_subaccount: {
    zhTitle: "还没有腾讯云只读子账号密钥？",
    enTitle: "Missing Tencent Cloud read-only API keys?",
    zhBody: "复制提示词发给你的 AI，让它一步步带你在腾讯云建好只读子账号，拿到密钥填回上方即可。",
    enBody: "Copy a prompt for your AI to guide you through creating a read-only Tencent Cloud CAM sub-account.",
    trigger: "tc_subaccount_guide",
    infraCode: "",
    showServerGuide: false,
  },
};
