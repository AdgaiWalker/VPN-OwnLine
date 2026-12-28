import type { LogEntry, NodeIpHealth, NodeRecord, QuotaGuardItem, QuotaGuardSummary } from "../types";

export interface NodeStatusEntry {
  ok?: boolean;
  ms?: number | null;
  cn_ok?: boolean;
  cn_ms?: number | null;
  cn_latency?: number | null;
  latency?: number | null;
  reason?: string;
  self_probe?: boolean;
  vantage?: string;
  exit_ip?: string;
}

export interface ServerView {
  key: string;
  primary: NodeRecord;
  companions: NodeRecord[];
  hy2Node: NodeRecord | null;
  host: string;
  exitIp: string;
  isp: NodeRecord["isp"];
  ipHealth: NodeIpHealth | null;
  protocols: string[];
  roleLabel: string;
  derived: DerivedNodeState;
  latencyMs: number | null;
  quota: Partial<QuotaGuardItem> | null;
  healthy: boolean;
  unhealthyReason: string;
}

interface DerivedNodeState {
  host: string;
  st: NodeStatusEntry;
  isBad: boolean;
  expiryKind: "none" | "draining" | "expired" | "paused" | "expiring";
  expiryDaysLeft: number | null;
  expiryLabel: string;
  hasHy2: boolean;
  isHy2Active: boolean;
  isDomestic: boolean;
  isBondedRelay: boolean;
  targetText: string;
  qInfo: Partial<QuotaGuardItem> | null;
  ms: number | null;
  isCongested: boolean;
  isReverseJoin: boolean;
  isWindowsFrozen: boolean;
  canRemoteMutate: boolean;
}

export function getQuotaThreshold(
  quota?: QuotaGuardSummary | null,
  settingsThreshold?: number | null,
): number {
  const cand =
    quota?.watermarks?.tripped ??
    (typeof settingsThreshold === "number" ? settingsThreshold : undefined);
  const n = Number(cand);
  return Number.isFinite(n) && n >= 1 && n <= 100 ? n : 85;
}

export function deriveNodeState(
  n: NodeRecord,
  nodes: ReadonlyArray<NodeRecord> = [],
  status: Record<string, NodeStatusEntry> = {},
  qMap: Record<string, QuotaGuardItem> = {},
  zh = true,
  nowMs: number = Date.now(),
): DerivedNodeState {
  const host = n.host || n.ip || "";
  const st = (status && status[n.name]) || {};
  const cap = n.capability || null;
  const lc = n.lifecycle || {};
  const isBad = Boolean(
    (n.health && n.health !== "ok" && n.health !== "unknown") ||
      st.ok === false ||
      st.cn_ok === false,
  );
  const isReverseJoin = n.source === "reverse_join" || cap?.mode === "reverse_join";
  const isWindowsFrozen =
    n.os === "windows" || n.ssh_user === "Administrator" || cap?.mode === "windows_frozen";
  const canRemoteMutate =
    typeof cap?.controllable === "boolean"
      ? cap.controllable
      : n.source !== "external" && !isReverseJoin && !isWindowsFrozen && !n.cleanup_pending;

  let expiryKind: DerivedNodeState["expiryKind"] = "none";
  let expiryDaysLeft: number | null = null;
  let expiryLabel = "";
  if (lc.state === "draining") {
    expiryKind = "draining";
    expiryLabel = lc.badge_text || (zh ? "下线中" : "Draining");
  } else if (lc.state === "expired") {
    expiryKind = "expired";
    expiryLabel = zh ? "已过期" : "Expired";
  } else if (lc.state === "disabled" || n.enabled === false) {
    expiryKind = "paused";
    expiryLabel = zh ? "已暂停" : "Paused";
  } else if (lc.days_left != null && lc.days_left <= 15) {
    expiryKind = "expiring";
    expiryDaysLeft = lc.days_left;
    expiryLabel = `${lc.days_left}${zh ? "天到期" : "d left"}`;
  } else if (n.expire_at) {
    const pm = String(n.expire_at).match(/^(\d{4})-(\d{2})-(\d{2})$/);
    const expTs = pm
      ? new Date(Number(pm[1]), Number(pm[2]) - 1, Number(pm[3]), 23, 59, 59).getTime()
      : new Date(n.expire_at).getTime();
    if (Number.isFinite(expTs)) {
      const days = Math.ceil((expTs - nowMs) / 86400000);
      if (days <= 0) {
        expiryKind = "expired";
        expiryDaysLeft = days;
        expiryLabel = zh ? "已过期" : "Expired";
      } else if (days <= 15) {
        expiryKind = "expiring";
        expiryDaysLeft = days;
        expiryLabel = `${days}${zh ? "天到期" : "d left"}`;
      }
    }
  }

  const hy2Node = nodes.find(
    (x) =>
      (x.host === host || x.ip === host) &&
      (x.type === "hysteria2" || Boolean(x.name && x.name.includes("HY2"))),
  );
  const isDomestic = n.role === "relay" || n.role === "standalone" || n.country === "CN";
  const isOverseasExit = !isDomestic && n.source !== "external";
  const hasHy2 =
    isOverseasExit ||
    Boolean(host && nodes.filter((x) => (x.host || x.ip) === host).length > 1) ||
    n.type === "hysteria2" ||
    Boolean(n.name && n.name.includes("HY2")) ||
    typeof n.hy2_enabled === "boolean";
  const isHy2Active = hy2Node
    ? hy2Node.enabled !== false
    : n.type === "hysteria2"
      ? n.enabled !== false
      : n.hy2_enabled === true;
  const isBondedRelay = Boolean(isDomestic && n.role === "relay" && n.landing?.host);
  const targetText = isBondedRelay
    ? nodes.find(
        (x) => (x.host === n.landing?.host || x.ip === n.landing?.host) && x.type !== "hysteria2",
      )?.name ||
      n.landing?.host ||
      ""
    : "";

  const qInfo: Partial<QuotaGuardItem> | null =
    (host && qMap[host]) ||
    (n.used_gb != null || n.total_gb != null
      ? {
          used_gb: n.used_gb,
          total_gb: n.total_gb,
          percent: n.percent,
          status: n.quota_status || "normal",
          control_supported: n.quota_control_managed === true,
          reset_day: n.reset_day ?? null,
        }
      : null);

  const rawMs = st.cn_ms != null ? st.cn_ms : st.ms != null ? st.ms : null;
  const parsedMs = rawMs != null ? Number(rawMs) : NaN;
  const ms = Number.isFinite(parsedMs) ? parsedMs : null;
  const isCongested = Boolean(
    canRemoteMutate &&
      isOverseasExit &&
      hasHy2 &&
      !isHy2Active &&
      (st.cn_ok === false || (ms != null && ms >= 220) || st.ok === false),
  );

  return {
    host,
    st,
    isBad,
    expiryKind,
    expiryDaysLeft,
    expiryLabel,
    hasHy2,
    isHy2Active,
    isDomestic,
    isBondedRelay,
    targetText,
    qInfo,
    ms,
    isCongested,
    isReverseJoin,
    isWindowsFrozen,
    canRemoteMutate,
  };
}

export function roleDisplayLabel(role?: string | null): string {
  switch (String(role || "").toLowerCase()) {
    case "relay":
      return "中转入口";
    case "exit":
      return "落地出口";
    case "standalone":
      return "直连节点";
    case "auto":
      return "自动路由";
    default:
      return "直连节点";
  }
}

export function extractStatusMap(raw: unknown): Record<string, NodeStatusEntry> {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const out: Record<string, NodeStatusEntry> = {};
  for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
    if (!k || k.startsWith("_")) continue;
    if (v && typeof v === "object" && !Array.isArray(v)) {
      const obj = v as Record<string, unknown>;
      if ("ok" in obj || "ms" in obj || "cn_ms" in obj || "cn_ok" in obj || "reason" in obj) {
        out[k] = obj as NodeStatusEntry;
      }
    }
  }
  return out;
}

export function formatLogEntries(payload: { logs?: unknown; lines?: unknown } | null | undefined): string {
  if (!payload) return "(暂无日志)";
  if (typeof payload.logs === "string") {
    return payload.logs.trim() ? payload.logs : "(暂无日志)";
  }
  if (Array.isArray(payload.logs)) {
    if (payload.logs.length === 0) return "(暂无日志)";
    const formatted = payload.logs
      .map((item) => {
        if (typeof item === "string") return item;
        if (!item || typeof item !== "object") return "";
        const e = item as LogEntry;
        const ts = e.ts || e.time || e.timestamp || "";
        const lvl = e.level ? `[${String(e.level).toUpperCase()}]` : "";
        const src = e.src && e.src !== "SYSTEM" ? `[${e.src}]` : "";
        const ev = e.event ? String(e.event) : "";
        const host = e.host ? `(${e.host})` : "";
        const msg = e.msg || e.message || e.raw || "";
        const sup = typeof e.suppressed === "number" && e.suppressed > 0 ? `(suppressed=${e.suppressed})` : "";
        const parts = [ts, lvl, src, ev, host, msg, sup].filter(Boolean);
        return parts.length > 0 ? parts.join(" ") : JSON.stringify(item);
      })
      .filter(Boolean);
    return formatted.length > 0 ? formatted.join("\n") : "(暂无日志)";
  }
  if (Array.isArray(payload.lines)) {
    const joined = payload.lines.map(String).filter(Boolean).join("\n");
    return joined || "(暂无日志)";
  }
  return "(暂无日志)";
}

function isHy2Entry(n: NodeRecord): boolean {
  return String(n.type || "").toLowerCase() === "hysteria2";
}

export function groupServers(
  nodes: ReadonlyArray<NodeRecord> = [],
  status: Record<string, NodeStatusEntry> = {},
  quota?: QuotaGuardSummary | null,
  localRtt: Record<string, number | null> = {},
): ServerView[] {
  const qMap: Record<string, QuotaGuardItem> = {};
  for (const g of quota?.guards || []) {
    if (g.ip) qMap[g.ip] = g;
    if (g.name) qMap[g.name] = g;
  }

  // Group protocol entries belonging to the same host so companion hysteria2 lines
  // fold cleanly into their primary server card instead of inflating server counts.
  const buckets = new Map<string, NodeRecord[]>();
  const order: string[] = [];
  for (const n of nodes) {
    const hostKey = (n.host || n.ip || "").trim();
    const key = hostKey ? `host:${hostKey}` : `name:${n.name}`;
    let arr = buckets.get(key);
    if (!arr) {
      arr = [];
      buckets.set(key, arr);
      order.push(key);
    }
    arr.push(n);
  }

  const views: ServerView[] = [];
  for (const key of order) {
    const group = buckets.get(key) || [];
    if (group.length === 0) continue;
    const primary = group.find((x) => !isHy2Entry(x)) || group[0];
    const companions = group.filter((x) => x !== primary);
    const hy2Node = group.find((x) => isHy2Entry(x)) || null;

    const host = (primary.host || primary.ip || "").trim();
    const derived = deriveNodeState(primary, nodes, status, qMap);
    const isp = primary.isp || hy2Node?.isp || null;
    const exitIp = (primary.exit_ip || hy2Node?.exit_ip || isp?.server || "").trim();
    const ipHealth = primary.iphealth || hy2Node?.iphealth || null;

    const protocols: string[] = [];
    if (!isHy2Entry(primary)) {
      protocols.push(String(primary.type || "vless").toUpperCase());
    }
    if (derived.isHy2Active || isHy2Entry(primary)) {
      protocols.push("HY2");
    }

    const rttCand =
      localRtt[primary.name] ??
      (host ? localRtt[host] : undefined) ??
      derived.ms ??
      (hy2Node ? status[hy2Node.name]?.ms ?? null : null);
    const latencyMs = typeof rttCand === "number" && Number.isFinite(rttCand) ? rttCand : null;

    const quotaInfo = derived.qInfo || (primary.name && qMap[primary.name]) || null;

    const hy2St = hy2Node ? status[hy2Node.name] : undefined;
    const hy2Bad = Boolean(
      hy2Node &&
        hy2Node.enabled !== false &&
        ((hy2Node.health && hy2Node.health !== "ok" && hy2Node.health !== "unknown") ||
          hy2St?.ok === false),
    );
    const healthy = !derived.isBad && !hy2Bad;
    const unhealthyReason = derived.isBad
      ? primary.health_detail || primary.health || status[primary.name]?.reason || "连接异常"
      : hy2Bad
        ? `${hy2Node?.name || "HY2"} ${hy2Node?.health_detail || hy2St?.reason || hy2Node?.health || "异常"}`
        : "";

    views.push({
      key: primary.name,
      primary,
      companions,
      hy2Node,
      host,
      exitIp,
      isp,
      ipHealth,
      protocols,
      roleLabel: roleDisplayLabel(primary.role),
      derived,
      latencyMs,
      quota: quotaInfo,
      healthy,
      unhealthyReason,
    });
  }

  return views;
}
