import { BrandMark, Icon } from "@ownline/ui-kit";
import { activeModal, hasUpdate, healthSummary, opsOpen, scene, user } from "./state";

function isWeChatBrowser(): boolean {
  if (typeof navigator === "undefined") return false;
  return /MicroMessenger|WeChat/i.test(navigator.userAgent || "");
}

export function Topbar() {
  const hs = healthSummary.value;
  const u = typeof user.value === "string" && user.value ? user.value : "admin";
  const initial = u.slice(0, 1).toUpperCase();

  return (
    <>
      <header class="topbar">
        <a
          class="brand"
          href="#"
          aria-label="OwnLine"
          onClick={(e) => {
            e.preventDefault();
            scene.value = "dashboard";
            opsOpen.value = false;
          }}
        >
          <BrandMark />
          <span class="brand-title">OwnLine</span>
        </a>
        <div class="topbar-actions">
          <button
            class="pill-preview"
            id="status-pill"
            type="button"
            title="查看运行状态"
            onClick={() => {
              scene.value = "dashboard";
              opsOpen.value = true;
            }}
          >
            <span id="status-dot" class={`status-dot ${hs.level === "muted" ? "" : hs.level}`} />
            <span id="status-text">{hs.text}</span>
          </button>
          <div class="topbar-group" data-ux-single-stroke="true" role="group" aria-label="工具">
            <button
              class="topbar-icon-btn"
              id="btn-footer-settings"
              type="button"
              aria-label="偏好设置"
              title="偏好设置"
              onClick={() => {
                activeModal.value = { kind: "settings" };
              }}
            >
              <Icon name="settings" size={16} />
              {hasUpdate.value && <span id="settings-update-dot" class="update-dot" />}
            </button>
            <button
              class="topbar-icon-btn"
              id="btn-footer-feedback"
              type="button"
              aria-label="快捷反馈"
              title="快捷反馈"
              onClick={() => {
                activeModal.value = { kind: "feedback" };
              }}
            >
              <Icon name="message-square" size={16} />
            </button>
            <a
              class="topbar-icon-btn"
              id="btn-topbar-github"
              href="https://github.com/AdgaiWalker/VPN-OwnLine"
              target="_blank"
              rel="noopener noreferrer"
              aria-label="GitHub 仓库"
              title="GitHub 仓库"
            >
              <Icon name="external-link" size={16} />
            </a>
          </div>
          <button
            class="user-pill-btn"
            id="btn-open-account"
            type="button"
            aria-label="账户与安全"
            title="账户与安全"
            onClick={() => {
              activeModal.value = { kind: "account" };
            }}
          >
            <span class="user-avatar" id="topbar-user-avatar">
              {initial}
            </span>
            <span id="topbar-user-name">{u}</span>
          </button>
        </div>
      </header>
      {isWeChatBrowser() && (
        <div id="wx-tip" class="wx-tip" role="note">
          <Icon name="alert" size={16} className="text-warn" />
          <span>检测到微信或应用内浏览器，请点击右上角“在浏览器中打开”以便正常导入订阅。</span>
        </div>
      )}
    </>
  );
}
