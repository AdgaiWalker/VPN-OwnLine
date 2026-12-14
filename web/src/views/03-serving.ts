export const html: string = `  <section class="panel-card" id="card-serving">
    <div id="install-task" class="check-result-box install-task-banner" hidden role="status">
      <strong id="install-task-title">安装任务</strong>
      <p class="small muted install-task-msg" id="install-task-message"></p>
      <div class="install-task-actions">
        <button class="btn tiny" id="install-task-refresh" type="button">刷新进度</button>
        <button class="btn tiny" id="install-task-dismiss" type="button" disabled>关闭</button>
      </div>
    </div>
    <!-- State A: Main Dashboard -->
    <div id="view-dashboard">
      <div class="hero-stage-card" id="hero-focus-stage">
        <div class="hero-stage-top">
          <div class="sub-header">
            <span class="stage-eyebrow" id="stage-eyebrow" hidden></span>
            <h1 class="sr-only" id="serving-node-title" data-i18n="main_title">连接本机</h1>
            <span class="sub-status" id="serving-node-ip" hidden></span>
          </div>
          <div id="client-unready-box" class="unready-pill-box">
            <div class="apple-hero-bar">
              <button id="btn-onboarding-setup" class="btn primary apple-hero-connect" type="button" hidden onclick="if(window.ownlineTriggerActionSetup)window.ownlineTriggerActionSetup('connect');else if(window.switchScene)window.switchScene('setup')"><svg class="ico apple-hero-icon" width="15" height="15" aria-hidden="true"><use href="#i-zap"/></svg><span class="apple-hero-title" data-i18n="connect_device">连接本机</span></button>
              <div class="hero-quiet-actions" id="unready-quiet-actions" hidden>
                <button class="btn apple-hero-copy" type="button" id="btn-onboarding-copy" onclick="if(window.ownlineTriggerActionSetup)window.ownlineTriggerActionSetup('copy')"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-copy"/></svg><span data-i18n="copy_link">复制链接</span></button>
                <button class="btn apple-hero-qr" type="button" id="btn-onboarding-qr" onclick="if(window.ownlineTriggerActionSetup)window.ownlineTriggerActionSetup('qr')"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-qr"/></svg><span data-i18n="scan_qr">扫码连接</span></button>
              </div>
            </div>
            <div class="unready-copy" id="unready-copy-wrap">
              <div id="unready-title" class="unready-title" data-i18n="connecting_svc">正在连接服务...</div>
              <div class="small muted" id="unready-note"></div>
            </div>
            <button id="btn-retry-state" class="btn tiny" type="button" hidden onclick="window.ownlineRetryState && window.ownlineRetryState()">重试连接</button>
          </div>
          <div id="client-ready-box" hidden>
            <div class="apple-hero-bar">
              <button id="btn-hero-connect" class="btn primary apple-hero-connect" type="button" onclick="window.ownlineConnectPrimary ? window.ownlineConnectPrimary() : window.ownlineOpenClientHub()"><svg class="ico apple-hero-icon" width="15" height="15" aria-hidden="true"><use href="#i-zap"/></svg><span class="apple-hero-title" data-i18n="connect_device">连接本机</span><span id="client-device-badge" class="apple-device-pill">检测中...</span></button>
              <div class="hero-quiet-actions">
                <button class="btn apple-hero-copy" type="button" id="btn-copy-sub" aria-label="复制链接"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-copy"/></svg><span data-i18n="copy_link">复制链接</span></button>
                <button class="btn apple-hero-qr" type="button" id="btn-hero-qr" onclick="window.ownlineOpenQrModal()" aria-label="扫码连接"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-qr"/></svg><span data-i18n="scan_qr">扫码连接</span></button>
              </div>
            </div>
            <div id="copy-note" class="small copy-fallback-note" role="status" hidden></div>
            <p id="import-note" class="small muted import-status-note" role="status"></p>
          </div>
          <div id="stage-attention-bar" class="stage-attention-bar" hidden>
            <button type="button" id="btn-stage-attention" class="quiet-inline-link" onclick="window.ownlineOpenOpsWorkspace && window.ownlineOpenOpsWorkspace(true)"><span id="stage-attention-text">有一项状态需要处理 · 点此查看</span></button>
          </div>
        </div>
      </div>
`;
