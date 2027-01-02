import type { BillingHostEntry, BillingMode, MeterKind } from "./api";

export const CURRENCY_OPTIONS = ["USD", "CNY", "EUR", "HKD", "JPY", "GBP"];

export function formatMoney(currency: string | undefined, amount: number): string {
  const cur = (currency || "USD").toUpperCase();
  const sign = amount < 0 ? "-" : "";
  const abs = Math.abs(amount).toFixed(2);
  if (cur === "USD") return `${sign}$${abs}`;
  if (cur === "CNY" || cur === "RMB") return `${sign}¥${abs}`;
  if (cur === "EUR") return `${sign}€${abs}`;
  return `${sign}${cur} ${abs}`;
}

export function parseOptionalNumber(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const num = Number(trimmed);
  return Number.isFinite(num) ? num : Number.NaN;
}

export function billingRoleLabel(role: string): string {
  if (role === "relay") return "中转";
  if (role === "standalone") return "直连";
  return "出口";
}

export function billingModeLabel(mode: string): string {
  if (mode === "package") return "月包";
  if (mode === "prepaid") return "余额按量";
  return "不限";
}

export function resolveMeterKind(h: BillingHostEntry): MeterKind {
  if (h.meter_kind === "provider_meter" || h.meter_kind === "nic_meter" || h.meter_kind === "unmetered") {
    return h.meter_kind;
  }
  if (h.data_source === "cloud_api" && !h.rule_configured) return "provider_meter";
  if (h.rule_configured || h.agent_registered || h.data_source === "agent" || h.data_source === "local_nic") {
    return "nic_meter";
  }
  return "unmetered";
}

export function resolveHostDirectional(h: BillingHostEntry): boolean {
  if (typeof h.has_directional === "boolean") return h.has_directional;
  if (typeof h.status.has_directional === "boolean") return h.status.has_directional;
  return resolveMeterKind(h) === "nic_meter";
}

export function billingHostTone(h: BillingHostEntry): "" | "warn" | "bad" {
  if (h.manual_paused || h.quota_paused || h.status.state === "tripped") return "bad";
  if (resolveMeterKind(h) === "unmetered") return "";
  if (h.status.state === "warning") return "warn";
  return "";
}

// Before a custom rule exists, mirror the provider package (e.g. a 512 GB cloud quota)
// in the form so the defaults never contradict the status strip above it.
export function inferFormMode(entry: BillingHostEntry | null | undefined): BillingMode {
  if (entry?.rule_configured) return entry.rule?.mode || "unlimited";
  if (entry?.status?.mode === "package" && Number(entry.status.limit_gb ?? 0) > 0) return "package";
  return entry?.rule?.mode || "unlimited";
}

export function inferFormLimit(entry: BillingHostEntry | null | undefined): string {
  if (entry?.rule?.package_limit_gb) return String(entry.rule.package_limit_gb);
  if (!entry?.rule_configured && Number(entry?.status?.limit_gb ?? 0) > 0) return String(Number(entry!.status.limit_gb));
  return "";
}
