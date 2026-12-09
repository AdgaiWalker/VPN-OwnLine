import React, { useState } from "react";

export interface QrConnectCardProps {
  nodeName: string;
  endpoint: string;
  subscriptionUrl: string;
  qrImageSrc?: string;
  protocolSummary?: string;
  connected?: boolean;
  onToggleConnect?: () => void;
  onCopyUrl?: () => void;
}

export function QrConnectCard({
  nodeName,
  endpoint,
  subscriptionUrl,
  qrImageSrc,
  protocolSummary = "VLESS Reality (443/TCP) + Hysteria2 (443/UDP)",
  connected = false,
  onToggleConnect,
  onCopyUrl,
}: QrConnectCardProps) {
  const [copied, setCopied] = useState(false);

  async function handleCopy() {
    if (!subscriptionUrl) return;
    try {
      if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(subscriptionUrl);
      }
      setCopied(true);
      onCopyUrl?.();
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  return (
    <section className="ownline-qr-card" aria-label="节点连接与扫码接入">
      <div className="ownline-qr-meta">
        <div className="ownline-qr-header">
          <h3>{nodeName}</h3>
          <span className="ownline-status-pill" data-state={connected ? "ok" : "idle"} role="status">
            {connected ? "本机已连接" : "就绪待连接"}
          </span>
        </div>
        <p className="ownline-muted">服务器地址：{endpoint}</p>
        <p className="ownline-muted">协议栈：{protocolSummary}</p>

        <div className="ownline-qr-actions">
          {onToggleConnect && (
            <button type="button" className="ownline-btn-primary" onClick={onToggleConnect}>
              {connected ? "断开本机连接" : "一键连接本机"}
            </button>
          )}
          <button
            type="button"
            className="ownline-btn-secondary"
            onClick={handleCopy}
            disabled={!subscriptionUrl}
          >
            {copied ? "已复制订阅链接" : "复制订阅链接"}
          </button>
        </div>

        <label className="ownline-sr-only" htmlFor="ownline-sub-url">
          客户端订阅地址
        </label>
        <input
          id="ownline-sub-url"
          className="ownline-readonly-input"
          type="text"
          readOnly
          value={subscriptionUrl}
          placeholder="等待服务端下发专属订阅链接 (/s/<token>)"
          onFocus={(e) => e.currentTarget.select()}
        />

        <p className="ownline-muted" aria-live="polite">
          手机端支持 Shadowrocket / Clash / sing-box 扫码导入，链接仅在当前会话展示。
        </p>
      </div>

      <div className="ownline-qr-visual">
        {qrImageSrc ? (
          <img
            src={qrImageSrc}
            width={160}
            height={160}
            alt={`节点 ${nodeName} 订阅二维码`}
          />
        ) : (
          <div className="ownline-qr-placeholder" role="status">
            <p className="ownline-muted">
              真实订阅二维码由已部署服务端下发，当前可使用左侧「复制订阅链接」导入客户端。
            </p>
          </div>
        )}
      </div>
    </section>
  );
}
