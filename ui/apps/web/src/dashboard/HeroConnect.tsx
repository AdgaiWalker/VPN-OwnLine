import { useEffect } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import {
  activeModal,
  dismissInstallJob,
  enabledNodes,
  installTask,
  loadError,
  loading,
  refreshBootstrap,
  scene,
  settings,
  subUrl,
} from "./state";

const CLIENT_ICONS = ["/assets/icons/flclash.svg", "/assets/icons/clash.svg", "/assets/icons/shadowrocket.svg"];

export function HeroConnect() {
  const task = installTask.value;
  const ready = enabledNodes.value.length > 0 && Boolean(subUrl.value);
  const domain = settings.value.domain;

  // Warm the client icons once the subscription is ready so the connect sheet
  // never opens with empty icon slots on a cold cache.
  useEffect(() => {
    if (!ready || typeof Image === "undefined") return;
    for (const src of CLIENT_ICONS) {
      const img = new Image();
      img.decoding = "async";
      img.src = src;
    }
  }, [ready]);

  return (
    <>
      {task && (
        <div id="install-task" class={`banner ${task.failed ? "bad" : ""}`} role="status">
          <div class="banner-row">
            <strong id="install-task-title">{task.title}</strong>
            <div class="node-actions">
              <button class="btn tiny" id="install-task-refresh" type="button" onClick={() => void refreshBootstrap()}>
                <Icon name="refresh" size={14} />
                <span>刷新</span>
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
              {ready ? "订阅已就绪" : loading.value ? "正在连接控制面..." : "开始接入你的第一台服务器"}
            </h1>
            {(domain || loadError.value || (loading.value && !ready)) && (
              <div class="hero-meta" id="serving-node-ip" aria-hidden={loading.value && !ready ? "true" : undefined}>
                {loadError.value ? (
                  <span class="text-bad">{loadError.value}</span>
                ) : domain ? (
                  <>
                    <Icon name="globe" size={13} />
                    <span class="mono">{domain}</span>
                  </>
                ) : (
                  <span class="skel-text" style="width:122px;height:18px" />
                )}
              </div>
            )}
          </div>
        </div>

        {ready ? (
          <div id="client-ready-box" class="hero-actions">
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
            </button>
            <button
              id="btn-hero-qr"
              class="btn hero-secondary"
              type="button"
              aria-label="订阅链接与二维码" title="配对 iPhone 或复制订阅"
              onClick={() => {
                activeModal.value = { kind: "qr" };
              }}
            >
              <Icon name="qr" size={16} />
              <span>订阅</span>
            </button>
          </div>
        ) : loading.value ? (
          <div class="hero-actions" aria-hidden="true">
            <span class="skel-btn" />
          </div>
        ) : (
          <div id="client-unready-box" class="hero-actions">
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
                class="btn hero-secondary"
                type="button"
                onClick={() => void refreshBootstrap()}
              >
                <Icon name="refresh" size={15} />
                <span>重试</span>
              </button>
            )}
          </div>
        )}
      </section>
    </>
  );
}
