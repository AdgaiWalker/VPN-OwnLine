import type { NodeRecord, QuotaGuardItem, QuotaGuardSummary } from "../types";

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

export interface DerivedNodeState {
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

const HEALTH_TEXT_ZH: Record<string, string> = {
  port: "端口关闭",
  tls: "服务停止",
  proxy: "代理未就绪",
  isp_leak: "住宅出口泄漏",
  role_mismatch: "机房不符",
  landing: "落地不可达",
  blocked: "疑似被墙阻断",
  timeout: "检测超时",
  unknown: "未验证",
};

export function healthText(health?: string): string {
  return (health && HEALTH_TEXT_ZH[health]) || "状态未知";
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

export function countServingNodes(nodes: ReadonlyArray<NodeRecord>): number {
  return (nodes || []).filter((n) => n && n.enabled !== false && n.role !== "relay").length;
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
  const canRemoteMutate = cap
    ? cap.controllable === true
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
