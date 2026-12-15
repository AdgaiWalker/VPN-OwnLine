export interface ParsedWebshareProxy {
  type: "socks" | "http";
  server: string;
  server_port: number;
  username: string;
  password: string;
}

export function isValidProxyHost(host: string): boolean {
  const s = String(host || "").trim();
  if (!s || s.length > 253 || /[\s\x00-\x1f\x7f\\/@]/.test(s) || s.includes("://")) return false;
  const ipv4 = s.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
  if (ipv4) {
    return [1, 2, 3, 4].every((k) => Number(ipv4[k]) >= 0 && Number(ipv4[k]) <= 255);
  }
  return (
    /^\[[0-9a-fA-F:]+\]$/.test(s) ||
    (s.includes(":") && /^[0-9a-fA-F:]+$/.test(s)) ||
    /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/.test(
      s,
    )
  );
}

export function parseWebshareProxy(raw: string): ParsedWebshareProxy | null {
  if (!raw || !String(raw).trim()) return null;
  let t = String(raw).trim();
  let curlUser = "";
  let curlPass = "";

  if ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'"))) {
    t = t.slice(1, -1).trim();
  }

  if (t.includes("curl")) {
    const mUser = t.match(/(?:--proxy-user|-U)(?:=|\s+)(?:"([^"]+)"|'([^']+)'|([^\s"']+))/);
    if (mUser) {
      const rc = String(mUser[1] ?? mUser[2] ?? mUser[3] ?? "").trim();
      const ci = rc.indexOf(":");
      if (ci >= 0) {
        curlUser = rc.slice(0, ci).trim();
        curlPass = rc.slice(ci + 1).trim();
      } else if (rc) {
        curlUser = rc;
      }
    }
    const mCurl = t.match(/(?:--proxy|-x)(?:=|\s+)["']?([^"'\s]+)["']?/i);
    if (mCurl) t = mCurl[1].trim();
  }

  t = t.replace(/\/+$/, "");
  const parts = t.split(":");
  if (parts.length >= 4 && /^\d+$/.test(parts[1])) {
    const p4 = parseInt(parts[1], 10);
    const h4 = parts[0].trim();
    if (p4 > 0 && p4 < 65536 && isValidProxyHost(h4)) {
      return {
        type: "socks",
        server: h4,
        server_port: p4,
        username: parts[2].trim(),
        password: parts.slice(3).join(":").trim(),
      };
    }
  }

  if (parts.length === 2 && /^\d+$/.test(parts[1]) && !t.includes("//") && !t.includes("@")) {
    const p2 = parseInt(parts[1], 10);
    const h2 = parts[0].trim();
    if (p2 > 0 && p2 < 65536 && isValidProxyHost(h2)) {
      return { type: "socks", server: h2, server_port: p2, username: curlUser, password: curlPass };
    }
  }

  const m = t.match(/^(?:(socks5?|https?):\/\/)?(?:([^:@\s]+)(?::([^@\s]+))?@)?([a-zA-Z0-9.-]+):(\d+)$/i);
  if (m) {
    const pNum = parseInt(m[5], 10);
    const hm = m[4].trim();
    if (pNum > 0 && pNum < 65536 && isValidProxyHost(hm)) {
      return {
        type: m[1] && m[1].toLowerCase().includes("http") ? "http" : "socks",
        server: hm,
        server_port: pNum,
        username: m[2] ? decodeURIComponent(m[2]) : curlUser,
        password: m[3] ? decodeURIComponent(m[3]) : m[2] ? "" : curlPass,
      };
    }
  }
  return null;
}
