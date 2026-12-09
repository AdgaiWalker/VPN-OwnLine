import React from "react";
import { lookupError } from "@ownline/core-sdk";
import type { CloudProviderId } from "@ownline/core-sdk";

export interface CloudGuidePanelProps {
  provider: CloudProviderId;
  onProviderChange?: (provider: CloudProviderId) => void;
  blockedErrorCodes?: string[];
}

const PROVIDERS: Array<{ id: CloudProviderId; label: string; summary: string }> = [
  {
    id: "generic",
    label: "通用云服务器",
    summary: "在防火墙 / 安全组入站规则中放行 22/TCP、80/TCP、443/TCP、443/UDP、8443/TCP。",
  },
  {
    id: "oracle",
    label: "Oracle Cloud",
    summary: "前往 VCN -> 子网 -> 安全列表添加入站规则，同时确保系统内 iptables/ufw 未拦截。",
  },
  {
    id: "tencent",
    label: "腾讯云轻量",
    summary: "进入实例详情 -> 防火墙，一次性添加 TCP 22/80/443/8443 与 UDP 443 放行规则。",
  },
  {
    id: "aliyun",
    label: "阿里云",
    summary: "进入 ECS 安全组 -> 入方向 -> 手动添加 22/80/443/8443 TCP 及 443 UDP 规则。",
  },
];

const DEFAULT_PORT_CODES = [
  "ERR_PORT_22_BLOCKED",
  "ERR_PORT_80_BLOCKED",
  "ERR_PORT_443_TCP_BLOCKED",
  "ERR_PORT_443_UDP_BLOCKED",
  "ERR_PORT_8443_BLOCKED",
];

export function CloudGuidePanel({
  provider,
  onProviderChange,
  blockedErrorCodes,
}: CloudGuidePanelProps) {
  const activeMeta = PROVIDERS.find((p) => p.id === provider) || PROVIDERS[0];
  const codes = blockedErrorCodes && blockedErrorCodes.length > 0 ? blockedErrorCodes : DEFAULT_PORT_CODES;
  const resolvedHints = codes
    .map((code) => lookupError(code, provider))
    .filter((item): item is NonNullable<typeof item> => item !== null);

  return (
    <section className="ownline-cloud-guide" aria-label="云厂商防火墙放行指引">
      <div className="ownline-cloud-guide-head">
        <h3>防火墙与端口放行指引</h3>
        {onProviderChange && (
          <div className="ownline-tab-row" role="tablist" aria-label="选择云厂商">
            {PROVIDERS.map((p) => (
              <button
                key={p.id}
                type="button"
                role="tab"
                aria-selected={provider === p.id}
                className={provider === p.id ? "ownline-tab-active" : "ownline-tab"}
                onClick={() => onProviderChange(p.id)}
              >
                {p.label}
              </button>
            ))}
          </div>
        )}
      </div>

      <p className="ownline-muted">{activeMeta.summary}</p>

      <ul className="ownline-cloud-guide-list">
        {resolvedHints.map((item) => (
          <li key={item.code}>
            <strong>{item.spec.title}</strong>
            <span>{item.cloudHint}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
