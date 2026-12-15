export type CloudProviderId = "oracle" | "tencent" | "aliyun" | "generic";

export interface ErrorSpec {
  title: string;
  cause: string;
  uncertain: boolean;
  steps: string[];
  cloud_hints: Record<CloudProviderId, string>;
}

export interface ErrorCatalog {
  schema_version: number;
  updated_at: string;
  errors: Record<string, ErrorSpec>;
}

export interface ParsedServerInput {
  host: string;
  port: number;
  username: string;
  auth_type: "password" | "private_key" | "";
  has_secret: boolean;
}

export interface PortProbeResult {
  port: number;
  proto: "tcp" | "udp";
  status: "open" | "blocked" | "uncertain";
  error_code?: string;
  latency_ms: number;
}

export interface InstallProgress {
  stage: string;
  percent: number;
  message: string;
  done: boolean;
}

export interface NodeRecord {
  name: string;
  host: string;
  ip?: string;
  port: number;
  role: "exit" | "relay" | "standalone";
  type: "vless" | "hysteria2";
  country?: string;
  source?: string;
  os?: string;
  ssh_user?: string;
  health?: string;
  enabled: boolean;
  hy2_enabled?: boolean;
  warp_enabled?: boolean;
  cleanup_pending?: boolean;
  expire_at?: string;
  used_gb?: number | null;
  total_gb?: number | null;
  percent?: number | null;
  quota_status?: string;
  quota_control_managed?: boolean;
  reset_day?: number | string | null;
  landing?: { host?: string };
  capability?: { mode?: string; controllable?: boolean } | null;
  lifecycle?: { state?: string; badge_text?: string; days_left?: number; expire_at?: string };
  isp?: { type?: string; server: string; server_port?: number; username?: string } | null;
}

export interface StatusSnapshot {
  ok?: boolean;
  generated_at?: string;
  updated_at?: string;
  service_active?: boolean;
  nodes?: NodeRecord[];
  [key: string]: unknown;
}

export interface QuotaGuardItem {
  ip: string;
  name: string;
  used_gb?: number | null;
  total_gb?: number | null;
  percent?: number | null;
  status: string;
  stale?: boolean;
  source?: string;
  control_supported?: boolean;
  paused?: boolean;
  reset_day?: number | string | null;
}

export interface QuotaGuardSummary {
  ok?: boolean;
  watermarks?: {
    warning: number;
    tripped: number;
  };
  usage_fresh?: boolean;
  guards?: QuotaGuardItem[];
  [key: string]: unknown;
}

export interface SettingsSummary {
  ok?: boolean;
  domain?: string;
  sub_token?: string;
  sub_url?: string;
  version?: string;
  quota_threshold?: number;
  tencent_configured?: boolean;
  tencent_discovery?: boolean;
  backup_restore_supported?: boolean;
  node_check_supported?: boolean;
  probe_vantage?: string | null;
  [key: string]: unknown;
}

export interface TrafficSummary {
  ok?: boolean;
  [key: string]: unknown;
}

export interface BootstrapPayload {
  ok: boolean;
  user?: string | { ok?: boolean; username?: string };
  password_required?: boolean;
  settings?: SettingsSummary;
  nodes: NodeRecord[];
  quota: QuotaGuardSummary;
  status: StatusSnapshot;
  traffic?: TrafficSummary;
}

export interface OwnlineEvent {
  type: string;
  payload: Record<string, unknown>;
}

export interface Transport {
  readonly mode: "wails" | "http";
  getBootstrap(): Promise<BootstrapPayload>;
  getNodes(): Promise<NodeRecord[]>;
  getStatus(): Promise<StatusSnapshot>;
  getQuotaGuard(): Promise<QuotaGuardSummary>;
  probePorts(host: string, sshPort?: number): Promise<PortProbeResult[]>;
  parsePaste(raw: string): Promise<ParsedServerInput>;
  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void;
}
