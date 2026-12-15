interface ParsedWebshareProxy {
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

  const mkProxy = (
    type: "socks" | "http",
    host: string,
    portStr: string,
    username: string,
    password: string,
  ): ParsedWebshareProxy | null => {
    const p = parseInt(portStr, 10);
    const h = host.trim();
    return p > 0 && p < 65536 && isValidProxyHost(h)
      ? { type, server: h, server_port: p, username, password }
      : null;
  };

  t = t.replace(/\/+$/, "");
  const parts = t.split(":");
  if (parts.length >= 4 && /^\d+$/.test(parts[1])) {
    const r = mkProxy("socks", parts[0], parts[1], parts[2].trim(), parts.slice(3).join(":").trim());
    if (r) return r;
  }

  if (parts.length === 2 && /^\d+$/.test(parts[1]) && !t.includes("//") && !t.includes("@")) {
    const r = mkProxy("socks", parts[0], parts[1], curlUser, curlPass);
    if (r) return r;
  }

  const m = t.match(/^(?:(socks5?|https?):\/\/)?(?:([^:@\s]+)(?::([^@\s]+))?@)?([a-zA-Z0-9.-]+):(\d+)$/i);
  if (m) {
    return mkProxy(
      m[1] && m[1].toLowerCase().includes("http") ? "http" : "socks",
      m[4],
      m[5],
      m[2] ? decodeURIComponent(m[2]) : curlUser,
      m[3] ? decodeURIComponent(m[3]) : m[2] ? "" : curlPass,
    );
  }
  return null;
}
