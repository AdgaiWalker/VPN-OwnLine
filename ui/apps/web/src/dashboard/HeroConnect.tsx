import { useState } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import { copyText } from "./api";
import {
  activeModal,
  dismissInstallJob,
  enabledNodes,
  installTask,
  loadError,
  loading,
  notify,
  refreshBootstrap,
  scene,
  settings,
  subUrl,
} from "./state";

function detectDeviceLabel(): string {
  if (typeof navigator === "undefined") return "本机";
  const ua = navigator.userAgent || "";
  if (/iPhone|iPad|iPod/i.test(ua)) return "iOS";
  if (/Android/i.test(ua)) return "Android";
  if (/Macintosh|Mac OS/i.test(ua)) return "macOS";
  if (/Windows/i.test(ua)) return "Windows";
  if (/Linux/i.test(ua)) return "Linux";
  return "本机";
}

export function HeroConnect() {
  const [copyFeedback, setCopyFeedback] = useState("");
  const task = installTask.value;
  const ready = enabledNodes.value.length > 0 && Boolean(subUrl.value);
  const deviceLabel = detectDeviceLabel();

  async function handleCopySub() {
    const url = subUrl.value;
    if (!url) {
      notify("订阅链接尚未就绪");
      return;
    }
    const ok = await copyText(url);
    setCopyFeedback(ok ? "订阅链接已复制，可直接粘贴到客户端。" : `请手动复制：${url}`);
    if (ok) notify("订阅链接已复制");
  }

  return (
    <>
      {task && (
        <div id="install-task" class={`banner ${task.failed ? "bad" : ""}`} role="status">
          <div class="banner-row">
            <strong id="install-task-title">{task.title}</strong>
            <div class="node-actions">
              <button class="btn tiny" id="install-task-refresh" type="button" onClick={() => void refreshBootstrap()}>
                刷新进度
              </button>
              <button
                class="btn tiny"
                id="install-task-dismiss"
                type="button"
                disabled={!task.done}
                onClick={dismissInstallJob}
              >
                关闭
              </button>
            </div>
          </div>
          <div class="small muted" id="install-task-message">
            {task.message}
          </div>
        </div>
      )}

      <section class="hero-stage" id="hero-focus-stage" aria-labelledby="serving-node-title">
        <div class="hero-head">
          <div>
            <h1 class="hero-title" id="serving-node-title">
              {ready ? "专线已就绪，随时连接" : loading.value ? "正在连接控制面..." : "开始接入你的第一台服务器"}
            </h1>
            <div class="small muted" id="serving-node-ip">
              {settings.value.domain
                ? `控制台域名：${settings.value.domain}`
                : ready
                  ? `当前可用节点 ${enabledNodes.value.length} 个`
                  : loadError.value || "接入 VPS 后即可自动生成订阅链接与二维码。"}
            </div>
          </div>
        </div>

        {ready ? (
          <div id="client-ready-box">
            <div class="hero-bar">
              <button
                id="btn-hero-connect"
                class="btn primary hero-primary"
                type="button"
                onClick={() => {
                  activeModal.value = { kind: "client-hub" };
                }}
              >
                <Icon name="zap" size={16} />
                <span>连接本机</span>
                <span id="client-device-badge" class="device-pill">
                  {deviceLabel}
                </span>
              </button>
              <button class="btn" type="button" id="btn-copy-sub" onClick={() => void handleCopySub()}>
                <Icon name="copy" size={15} />
                <span>复制链接</span>
              </button>
              <button
                class="btn"
                type="button"
                id="btn-hero-qr"
                onClick={() => {
                  activeModal.value = { kind: "qr" };
                }}
              >
                <Icon name="qr" size={15} />
                <span>扫码连接</span>
              </button>
            </div>
            {copyFeedback && (
              <div id="copy-note" class="small text-ok" role="status" style="margin-top:10px">
                {copyFeedback}
              </div>
            )}
          </div>
        ) : (
          <div id="client-unready-box">
            <div class="hero-bar">
              <button
                id="btn-onboarding-setup"
                class="btn primary hero-primary"
                type="button"
                onClick={() => {
                  scene.value = "setup";
                }}
              >
                <Icon name="plus" size={16} />
                <span>添加服务器</span>
              </button>
              {loadError.value && (
                <button
                  id="btn-retry-state"
                  class="btn"
                  type="button"
                  onClick={() => void refreshBootstrap()}
                >
                  <Icon name="refresh" size={15} />
                  <span>重试连接</span>
                </button>
              )}
            </div>
          </div>
        )}
      </section>
    </>
  );
}
