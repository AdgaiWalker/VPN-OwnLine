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

export interface NodeIpHealth {
  asn?: string;
  city?: string;
  country?: string;
  org?: string;
  hosting?: boolean;
  mobile?: boolean;
  proxy?: boolean;
  status?: string;
}

export interface NodeRecord {
  name: string;
  display_name?: string;
  host: string;
  ip?: string;
  exit_ip?: string;
  exit_country?: string;
  group_id?: string;
  local?: boolean;
  port: number;
  role: "exit" | "relay" | "standalone" | "auto";
  type: "vless" | "hysteria2";
  country?: string;
  source?: string;
  os?: string;
  ssh_user?: string;
  health?: string;
  health_detail?: string;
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
  capability?: { managed?: boolean; local?: boolean; mode?: string; controllable?: boolean } | null;
  lifecycle?: { state?: string; badge_text?: string; days_left?: number; expire_at?: string };
  isp?: { type?: string; server: string; server_port?: number; username?: string; udp?: boolean; ai_only?: boolean } | null;
  remote_apply?: {
    applied_at?: string;
    config_sha256?: string;
    egress_ip?: string;
    egress_verified?: boolean;
    pending_apply?: boolean;
    pending_reason?: string;
    desired_mode?: string;
    applied_mode?: string;
  } | null;
  iphealth?: NodeIpHealth | null;
}

export interface LogEntry {
  ts?: string;
  time?: string;
  timestamp?: string;
  level?: string;
  src?: string;
  event?: string;
  host?: string;
  suppressed?: number;
  msg?: string;
  message?: string;
  raw?: string;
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
  pending?: "stop" | "start" | "";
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

export interface BootstrapPayload {
  ok: boolean;
  user?: string | { ok?: boolean; username?: string };
  password_required?: boolean;
  settings?: SettingsSummary;
  nodes: NodeRecord[];
  quota: QuotaGuardSummary;
  status: StatusSnapshot;
  traffic?: Record<string, unknown>;
}

export interface OwnlineEvent {
  type: string;
  payload: Record<string, unknown>;
}

export interface Transport {
  readonly mode: "http";
  getBootstrap(): Promise<BootstrapPayload>;
  getNodes(): Promise<NodeRecord[]>;
  getStatus(): Promise<StatusSnapshot>;
  getQuotaGuard(): Promise<QuotaGuardSummary>;
  probePorts(host: string, sshPort?: number): Promise<PortProbeResult[]>;
  parsePaste(raw: string): Promise<ParsedServerInput>;
  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void;
}
