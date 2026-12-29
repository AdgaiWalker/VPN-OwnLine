import type { ParsedServerInput } from "../types";

interface ParsedSSHAddressSpec {
  host: string;
  username: string;
  port: number;
  explicitUser: boolean;
  explicitPort: boolean;
  validPort: boolean;
  normalized: string;
}

interface ParsedServerBundle {
  host: string;
  username: string;
  port: number;
  explicitPort: boolean;
  explicitUser: boolean;
  password: string;
  privateKey: string;
  normalizedAddress: string;
  matchedFields: string[];
  isBundle: boolean;
}

const PEM_HEADER_RE = /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[ \t]*\r?\n/;
const PEM_BLOCK_RE =
  /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/;
const MASKED_PWD_RE =
  /^(?:\*+|•+|●+|未设置|已隐藏|隐藏|无|none|null|n\/a|\(hidden\)|<hidden>)$/i;

export function hasSSHPrivateKeyHeader(text: string): boolean {
  return PEM_HEADER_RE.test(String(text || ""));
}

export function isSSHPrivateKeyEncrypted(text: string): boolean {
  const s = String(text || "");
  if (!s || !hasSSHPrivateKeyHeader(s)) return false;
  if (
    /-----BEGIN ENCRYPTED PRIVATE KEY-----/.test(s) ||
    /Proc-Type:\s*4,\s*ENCRYPTED/i.test(s) ||
    /DEK-Info:/i.test(s)
  ) {
    return true;
  }
  if (/-----BEGIN OPENSSH PRIVATE KEY-----/.test(s)) {
    const body = s
      .replace(/-----BEGIN OPENSSH PRIVATE KEY-----/, "")
      .replace(/-----END OPENSSH PRIVATE KEY-----[\s\S]*$/, "")
      .replace(/\s+/g, "");
    return body.length > 0 && !body.startsWith("b3BlbnNzaC1rZXktdjEAAAAABG5vbmU");
  }
  return false;
}

export function parseSSHAddressSpec(raw: string): ParsedSSHAddressSpec {
  let s = String(raw || "").trim();
  if (!s) {
    return {
      host: "",
      username: "root",
      port: 22,
      explicitUser: false,
      explicitPort: false,
      validPort: true,
      normalized: "",
    };
  }
  s = s.replace(/^ssh\s+/i, "");
  let explicitPort = false;
  let portNum = 22;
  let validPort = true;
  let explicitUser = false;
  let username = "root";
  let isBracketedIpv6 = false;

  const dashPort = s.match(/(?:^|\s)-p\s*(\d+)\b/i);
  if (dashPort) {
    explicitPort = true;
    portNum = Number(dashPort[1]);
    s = s.replace(/(?:^|\s)-p\s*\d+\b/gi, " ").trim();
  }

  s = s
    .replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "")
    .replace(/[/?#][\s\S]*$/, "")
    .trim()
    .replace(/：/g, ":")
    .replace(/\s+/g, "");

  const atIdx = s.lastIndexOf("@");
  if (atIdx > 0) {
    const cand = s.slice(0, atIdx);
    if (/^[A-Za-z0-9_.-]{1,32}$/.test(cand)) {
      username = cand;
      explicitUser = true;
      s = s.slice(atIdx + 1);
    }
  }

  const bracket = s.match(/^\[([^\[\]]+)\](?::([^:]*))?$/);
  if (bracket) {
    s = bracket[1];
    isBracketedIpv6 = s.includes(":");
    if (bracket[2]) {
      explicitPort = true;
      if (/^\d+$/.test(bracket[2])) portNum = Number(bracket[2]);
      else validPort = false;
    }
  } else if ((s.match(/:/g) || []).length === 1) {
    const pm = s.match(/^([^:]+):(\d+)$/);
    if (pm) {
      s = pm[1];
      explicitPort = true;
      portNum = Number(pm[2]);
    } else if (/:$/.test(s)) {
      s = s.slice(0, -1);
    } else {
      s = s.split(":")[0];
      explicitPort = true;
      validPort = false;
    }
  }

  if (explicitPort && (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535)) {
    validPort = false;
  }

  const host =
    Boolean(s) &&
    s.length <= 253 &&
    !/[\s\x00-\x1f\x7f\\/@]/.test(s) &&
    (/^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$/.test(s) || /^[0-9a-fA-F:]+$/.test(s))
      ? s
      : "";
  const normHost =
    host && (isBracketedIpv6 || (host.includes(":") && explicitPort && portNum !== 22))
      ? `[${host}]`
      : host;
  const normalized = host
    ? (explicitUser && username !== "root" ? `${username}@` : "") +
      normHost +
      (explicitPort && validPort && portNum !== 22 ? `:${portNum}` : "")
    : "";

  return { host, username, port: portNum, explicitUser, explicitPort, validPort, normalized };
}

function isPrivateIPv4(ip: string): boolean {
  const p = String(ip || "").split(".").map(Number);
  if (p.length !== 4 || p.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return false;
  return (
    p[0] === 10 ||
    p[0] === 127 ||
    p[0] === 0 ||
    (p[0] === 172 && p[1] >= 16 && p[1] <= 31) ||
    (p[0] === 192 && p[1] === 168) ||
    (p[0] === 169 && p[1] === 254)
  );
}

function extractValidIPv4s(text: string): string[] {
  const out: string[] = [];
  for (const m of String(text || "").matchAll(/\b((?:\d{1,3}\.){3}\d{1,3})\b/g)) {
    const octs = m[1].split(".").map(Number);
    if (octs.every((n) => Number.isInteger(n) && n >= 0 && n <= 255)) out.push(m[1]);
  }
  return out;
}

export function parseServerBundle(raw: string): ParsedServerBundle {
  let text = String(raw || "").replace(/\r\n?/g, "\n");
  const trimmed = text.trim();
  const empty: ParsedServerBundle = {
    host: "",
    username: "",
    port: 22,
    explicitPort: false,
    explicitUser: false,
    password: "",
    privateKey: "",
    normalizedAddress: "",
    matchedFields: [],
    isBundle: false,
  };
  if (!trimmed) return empty;

  let privateKey = "";
  const pemMatch = text.match(PEM_BLOCK_RE);
  if (pemMatch) {
    privateKey = pemMatch[0].trim();
    text = text.replace(pemMatch[0], "\n");
  }

  let host = "";
  let username = "";
  let port = 22;
  let explicitPort = false;
  let explicitUser = false;
  let password = "";
  let labeledHost = false;
  let fallbackHost = "";
  const lines = text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

  const mergeSpec = (sp: ParsedSSHAddressSpec, forceHost = false) => {
    if (!sp.host) return false;
    if (forceHost || !host) host = sp.host;
    if (sp.explicitUser && !explicitUser) { username = sp.username; explicitUser = true; }
    if (sp.explicitPort && sp.validPort && !explicitPort) { port = sp.port; explicitPort = true; }
    return true;
  };

  for (const line of lines) {
    if (/^ssh\s+/i.test(line)) {
      mergeSpec(parseSSHAddressSpec(line));
      continue;
    }

    const pwdM = line.match(
      /^(?:初始密码|登录密码|root\s*密码|服务器密码|密码|口令|password|passwd|pass|pwd)\s*[:：=]\s*(.+)$/i,
    );
    if (pwdM) {
      const cand = pwdM[1].trim().replace(/^["'`]|["'`]$/g, "");
      if (cand && !MASKED_PWD_RE.test(cand) && !password) password = cand;
      continue;
    }

    const userM = line.match(
      /^(?:用户名|登录用户(?:名)?|账号|账户|系统用户|user(?:name)?|login(?:\s*user)?)\s*[:：=]\s*([A-Za-z0-9_.-]{1,32})\b/i,
    );
    if (userM && !explicitUser) {
      username = userM[1];
      explicitUser = true;
      continue;
    }

    const portM = line.match(/^(?:ssh\s*端口|端口号|端口|ssh\s*port|port)\s*[:：=]\s*(\d{1,5})\b/i);
    if (portM && !explicitPort) {
      const pn = Number(portM[1]);
      if (Number.isInteger(pn) && pn >= 1 && pn <= 65535) {
        port = pn;
        explicitPort = true;
      }
      continue;
    }

    if (/(?:内网|私网|局域网|private\s*ip|internal\s*ip|lan\s*ip)/i.test(line)) {
      const ips = extractValidIPv4s(line);
      if (ips.length && !fallbackHost) fallbackHost = ips[0];
      continue;
    }

    const hostM = line.match(
      /^(?:公网\s*ip(?:v4)?|外网\s*ip(?:v4)?|服务器(?:地址|ip)?|主机(?:地址|名)?|ip\s*(?:地址|address)?|public\s*ip(?:v4)?|host(?:name)?|server(?:\s*address)?|address)\s*[:：=]\s*(.+)$/i,
    );
    if (hostM) {
      if (mergeSpec(parseSSHAddressSpec(hostM[1].trim()), true)) labeledHost = true;
      continue;
    }

    for (const ip of extractValidIPv4s(line)) {
      if (!isPrivateIPv4(ip)) {
        if (!host) host = ip;
      } else if (!fallbackHost) {
        fallbackHost = ip;
      }
    }
  }

  if (!host && fallbackHost) host = fallbackHost;
  if (!host && lines.length === 1) mergeSpec(parseSSHAddressSpec(lines[0]), true);

  const matchedFields: string[] = [];
  if (host) matchedFields.push("host");
  if (explicitUser && username) matchedFields.push("username");
  if (explicitPort) matchedFields.push("port");
  if (password) matchedFields.push("password");
  if (privateKey) matchedFields.push("privateKey");

  const normHost = host && host.includes(":") && explicitPort && port !== 22 ? `[${host}]` : host;
  const normalizedAddress = host
    ? (explicitUser && username && username !== "root" ? `${username}@` : "") +
      normHost +
      (explicitPort && port !== 22 ? `:${port}` : "")
    : "";
  const isBundle = Boolean(
    host &&
      (labeledHost ||
        matchedFields.length >= 2 ||
        (lines.length >= 2 && (Boolean(password) || Boolean(privateKey) || explicitUser || explicitPort))),
  );

  return {
    host,
    username,
    port,
    explicitPort,
    explicitUser,
    password,
    privateKey,
    normalizedAddress,
    matchedFields,
    isBundle,
  };
}

export function parseServerInput(raw: string): ParsedServerInput {
  const b = parseServerBundle(raw);
  let username = b.username || "root";
  if (!b.explicitUser && username === "root") {
    const low = String(raw || "").toLowerCase();
    if (low.includes("ubuntu")) username = "ubuntu";
    else if (low.includes("debian")) username = "debian";
  }
  const auth_type = b.privateKey ? "private_key" : b.password ? "password" : "";
  return {
    host: b.host,
    port: b.port >= 1 && b.port <= 65535 ? b.port : 22,
    username,
    auth_type,
    has_secret: Boolean(auth_type),
  };
}
