import React from "react";
import type { PortProbeResult } from "@ownline/core-sdk";

export function PortStatusList({ items }: { items: PortProbeResult[] }) {
  return (
    <ul className="ownline-port-list" aria-label="端口可达性检查">
      {items.map((item) => (
        <li key={`${item.port}-${item.proto}`} data-status={item.status}>
          <span>{item.port}/{item.proto.toUpperCase()}</span>
          <span>{item.status === "open" ? "已连通" : item.status === "blocked" ? "疑似拦截" : "待复核"}</span>
        </li>
      ))}
    </ul>
  );
}
