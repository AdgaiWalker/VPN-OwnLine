import { ai_prompts } from "../generated/onboarding.json";

export function safeUrl(raw: string): string {
  const s = String(raw || "").trim();
  if (!s || s.startsWith("//")) return "";
  if (s.startsWith("/") || s.startsWith("#")) return s;
  try {
    const u = new URL(s);
    if (["https:", "http:", "clash:", "shadowrocket:", "flclash:", "mailto:"].includes(u.protocol)) {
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
  for (let i = 0; i < bytes.length; i += 1) bin += String.fromCharCode(bytes[i]);
  return btoa(bin);
}

export function redactLog(raw: string): string {
  return String(raw || "")
    .replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/g, "[REDACTED_KEY]")
    .replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*/g, "[REDACTED_KEY]")
    .replace(/\b(Basic|Bearer)\s+[^\s"';,]{4,}/gi, "$1 [REDACTED]")
    .replace(/\bAKID[A-Za-z0-9]{12,}\b/g, "[REDACTED_AKID]")
    .replace(/[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^\s/@'"]+:[^\s/@'"]+@[^\s'"]*/g, "[REDACTED_URL_CRED]")
    .replace(/\/s\/[A-Za-z0-9_-]{8,}/g, "/s/[REDACTED_TOKEN]")
    .replace(/(\/join\/(?:attach\/|attach-binary\/)?)[0-9a-fA-F]{16,}/g, "$1[REDACTED_TOKEN]")
    .replace(/(^|[^A-Za-z0-9_])(password|passwd|secret_key|private_key|agent_token|sub_token|token|密码|口令)(\s*[:=]\s*)([A-Za-z0-9_!@#$%^&*+=./-]{4,})/gi, "$1$2$3[REDACTED]");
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
    !/(?:请勿|严禁|切勿|禁止|不要|never|do not)[\s\S]{0,60}(?:密码|私钥|密钥|明文|凭据|secret|password|private key)/i.test(text)
  ) {
    text += "\n安全红线：严禁在对话窗口索要、发送或回显任何密码、私钥、SecretKey 或明文凭据。";
  }
  return text;
}

interface MissingGuideSpec {
  zhTitle: string;
  enTitle: string;
  zhBody: string;
  enBody: string;
  trigger: string;
  infraCode: string;
  showServerGuide: boolean;
}

const aiPrompts = ai_prompts as unknown as {
  user_setup_prompt: string;
  safety_footer: string;
  brief_stages: Record<string, string[]>;
  missing_guides: Record<string, MissingGuideSpec>;
};

export const MISSING_GUIDES: Record<string, MissingGuideSpec> = aiPrompts.missing_guides;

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
  const [label, defBody] = aiPrompts.brief_stages[kind] || aiPrompts.brief_stages.cloud_general;
  const portNum = Number(opts.sshPort) || 0;
  const header = `[现场状态：客户端=${opts.platform || "unknown"} · 入口=${
    opts.surface === "local_setup" ? "本机引导 (8765)" : "管理控制台"
  } · 卡点=${label}${portNum > 0 && portNum !== 22 ? ` · SSH目标端口=${portNum}` : ""}]`;
  const body = String(opts.basePrompt || "").trim() || defBody;
  return sanitizeAiPromptText(`${header}\n${body}\n${aiPrompts.safety_footer}`, opts.extraSecrets);
}
