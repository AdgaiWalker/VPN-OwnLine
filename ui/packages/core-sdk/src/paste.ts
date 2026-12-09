import type { ParsedServerInput } from "./types";

const IPV4_RE = /\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b/;
const SSH_CMD_RE = /\bssh\b[^\n]*?(?:-p\s*(\d{1,5})[^\n]*?)?([a-zA-Z_][a-zA-Z0-9_-]{0,31})@([A-Za-z0-9.-]+)(?::(\d{1,5}))?/i;
const PORT_RE = /(?:port|端口)\s*[:=：]\s*(\d{1,5})/i;
const USER_RE = /(?:user(?:name)?|账号|用户名)\s*[:=：]\s*([a-zA-Z_][a-zA-Z0-9_-]{0,31})/i;
const PASS_RE = /(?:pass(?:word)?|密码)\s*[:=：]\s*([^\s]+)/i;
const PEM_RE = /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/;

// Client-side preview parser; returns metadata only without persisting raw secrets.
export function parseServerInput(raw: string): ParsedServerInput {
  const out: ParsedServerInput = {
    host: "",
    port: 22,
    username: "root",
    auth_type: "",
    has_secret: false,
  };
  let text = (raw || "").trim();
  if (!text) return out;

  const pemMatch = text.match(PEM_RE);
  if (pemMatch) {
    out.auth_type = "private_key";
    out.has_secret = true;
    text = text.replace(pemMatch[0], " ");
  }

  const cmdMatch = text.match(SSH_CMD_RE);
  if (cmdMatch) {
    if (cmdMatch[2]) out.username = cmdMatch[2];
    if (cmdMatch[3]) out.host = cmdMatch[3];
    const p = Number(cmdMatch[1] || cmdMatch[4] || 0);
    if (p >= 1 && p <= 65535) out.port = p;
  }

  if (!out.host) {
    const ipMatch = text.match(IPV4_RE);
    if (ipMatch) out.host = ipMatch[0];
  }

  const portMatch = text.match(PORT_RE);
  if (portMatch) {
    const p = Number(portMatch[1]);
    if (p >= 1 && p <= 65535) out.port = p;
  }

  const userMatch = text.match(USER_RE);
  if (userMatch) {
    out.username = userMatch[1];
  } else if (out.username === "root") {
    const low = text.toLowerCase();
    if (low.includes("ubuntu")) out.username = "ubuntu";
    else if (low.includes("debian")) out.username = "debian";
  }

  if (!out.auth_type && PASS_RE.test(text)) {
    out.auth_type = "password";
    out.has_secret = true;
  }

  return out;
}
