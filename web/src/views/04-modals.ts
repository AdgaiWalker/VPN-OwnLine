export const html: string = `      <dialog id="client-hub-dialog" class="sheet apple-action-sheet" aria-labelledby="hub-device-title" closedby="any">
        <div class="sheet-inner apple-sheet-box">
          <div class="apple-sheet-grabber"></div>
          <div class="apple-sheet-header">
            <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-smartphone"/></svg><h2 class="apple-sheet-title" id="hub-device-title">选择客户端</h2></div>
            <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('client-hub-dialog') : document.getElementById('client-hub-dialog').close()" aria-label="关闭"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
          </div>
          <div class="apple-client-list">
            <div class="apple-client-item" id="client-item-sr">
              <a class="btn action-btn apple-client-row" id="btn-sr" href="#">
                <span class="card-icon-box apple-client-icon-wrap"><img src="assets/icons/shadowrocket.png" alt="Shadowrocket" width="28" height="28"></span>
                <div class="apple-client-meta"><b class="card-label apple-client-name">Shadowrocket (小火箭)</b></div>
                <span class="apple-client-action-pill primary" id="pill-sr" data-i18n="btn_open">打开</span>
              </a>
              <div class="client-assist-card" id="assist-sr" hidden>
                <div class="assist-status-bar"><svg class="ico ping-icon" width="13" height="13" aria-hidden="true"><use href="#i-refresh"/></svg><span data-i18n="launching_client">正在唤起客户端...</span></div>
                <div class="assist-guidance">
                  <span class="assist-prompt" data-i18n="sr_rules_prompt">第二步：导入防泄漏规则</span>
                  <div class="assist-btn-group"><a class="btn tiny assist-action-btn" id="btn-sr-config" href="#" data-i18n="sr_import_rules">导入防泄漏规则</a></div>
                </div>
                <div class="assist-guidance">
                  <span class="assist-prompt" data-i18n="not_installed">未安装客户端？</span>
                  <div class="assist-btn-group">
                    <a class="btn tiny assist-action-btn" id="download-sr" href="https://apps.apple.com/app/shadowrocket/id932747118" target="_blank" rel="noopener noreferrer" hidden>App Store</a>
                    <button class="btn tiny assist-action-btn" type="button" onclick="window.ownlineToggleAppleId()" data-i18n="need_us_apple_id">需要美区 Apple ID？</button>
                  </div>
                </div>
                <div id="apple-store-help" class="apple-id-callout" hidden>
                  <p class="small muted apple-id-text"><span data-i18n="free_acc_prefix">共享账号：</span><a href="https://idapp.app/" target="_blank" rel="noopener noreferrer">idapp.app</a><span data-i18n="free_acc_suffix">（仅在 App Store 登录，下载后立即退出）。</span></p>
                  <details class="apple-id-fallback">
                    <summary class="small muted" data-i18n="ios_official_fallback_summary">备选：自建美区账号</summary>
                    <p class="small muted apple-id-fallback-desc" data-i18n="ios_official_fallback_desc">也可自行注册美区 Apple ID 并在 App Store 购买。</p>
                  </details>
                </div>
              </div>
            </div>
            <div class="apple-client-item" id="client-item-clash">
              <a class="btn action-btn apple-client-row" id="btn-clash" href="#">
                <span class="card-icon-box apple-client-icon-wrap"><img src="assets/icons/clash.png" alt="Clash" width="28" height="28"></span>
                <div class="apple-client-meta"><b class="card-label apple-client-name">Clash</b></div>
                <span class="apple-client-action-pill" id="pill-clash" data-i18n="btn_open">打开</span>
              </a>
              <div class="client-assist-card" id="assist-clash" hidden>
                <div class="assist-status-bar"><svg class="ico ping-icon" width="13" height="13" aria-hidden="true"><use href="#i-refresh"/></svg><span data-i18n="launching_client">正在唤起客户端...</span></div>
                <div class="assist-guidance">
                  <span class="assist-prompt" data-i18n="not_installed">未安装客户端？</span>
                  <div class="assist-btn-group">
                    <a class="btn tiny assist-action-btn" id="download-clash" href="https://github.com/clash-verge-rev/clash-verge-rev/releases" target="_blank" rel="noopener noreferrer" hidden data-i18n="btn_download">前往下载</a>
                    <button class="btn tiny assist-action-btn" type="button" id="btn-copy-clash" data-i18n="copy_link">复制链接</button>
                  </div>
                  <p id="clash-ios-help" class="small muted clash-ios-help" hidden data-i18n="clash_ios_help">Clash: 请选择适用的 iOS 下载渠道。</p>
                </div>
              </div>
            </div>
            <div class="apple-client-item" id="client-item-flclash">
              <a class="btn action-btn apple-client-row" id="btn-flclash" href="#">
                <span class="card-icon-box apple-client-icon-wrap"><img src="assets/icons/flclash.svg" alt="FL Clash" width="28" height="28"></span>
                <div class="apple-client-meta"><b class="card-label apple-client-name">FL Clash</b></div>
                <span class="apple-client-action-pill" id="pill-flclash" data-i18n="btn_open">打开</span>
              </a>
              <div class="client-assist-card" id="assist-flclash" hidden>
                <div class="assist-status-bar"><svg class="ico ping-icon" width="13" height="13" aria-hidden="true"><use href="#i-refresh"/></svg><span data-i18n="launching_client">正在唤起客户端...</span></div>
                <div class="assist-guidance">
                  <span class="assist-prompt" data-i18n="not_installed">未安装客户端？</span>
                  <div class="assist-btn-group"><a class="btn tiny assist-action-btn" id="download-flclash" href="https://github.com/chen08209/FlClash/releases" target="_blank" rel="noopener noreferrer" hidden data-i18n="btn_download">前往下载</a></div>
                </div>
              </div>
            </div>
          </div>
          <div class="apple-sheet-footer">
            <details class="inner apple-disclosure hub-manual-details" id="download-help">
              <summary class="small muted hub-manual-summary" data-i18n="manual_copy_toggle">手动复制链接与撤销</summary>
              <div class="client-help-content">
                <code id="suburl" class="suburl-code" title="点击复制" data-i18n="sub_empty">订阅链接暂不可用</code>
                <div class="hub-manual-actions">
                  <button class="btn tiny flex-fill" type="button" id="btn-copy-sub-manual" data-i18n="sub_copy_btn">复制订阅链接</button>
                  <button class="btn tiny btn-danger-text" type="button" id="btn-rotate" onclick="window.ownlineRotate()" data-i18n="rotate_btn">撤销旧订阅</button>
                </div>
              </div>
            </details>
          </div>
        </div>
      </dialog>

      <dialog id="qr-dialog" class="sheet apple-action-sheet" aria-labelledby="qr-dialog-title" closedby="any">
        <div class="sheet-inner qr-modal-box">
          <div class="apple-sheet-grabber"></div>
          <div class="apple-sheet-header qr-sheet-header">
            <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-qr"/></svg><h2 class="apple-sheet-title" id="qr-dialog-title" data-i18n="scan_qr_title">扫码导入订阅</h2></div>
            <button class="apple-sheet-close qr-close-abs" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('qr-dialog') : document.getElementById('qr-dialog').close()" aria-label="关闭"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
          </div>
          <div class="qr-img-wrap"><img id="qr-code-img" src="qr-sub.png" width="170" height="170" alt="订阅二维码"></div>
          <div class="qr-tip-row"><svg class="ico text-warn" width="13" height="13" aria-hidden="true"><use href="#i-alert"/></svg><span class="small muted" data-i18n="scan_qr_tip">请用小火箭 / Clash 扫码，勿用微信</span></div>
          <div class="qr-copy-stack">
            <button class="btn tiny qr-copy-btn" type="button" id="btn-copy-qr-url" onclick="window.ownlineCopyQrSubUrl(this)"><svg class="ico" width="13" height="13" aria-hidden="true"><use href="#i-copy"/></svg><span id="copy-qr-label">复制订阅链接</span></button>
            <div id="qr-sub-url-text" hidden class="qr-sub-url-text"></div>
          </div>
        </div>
      </dialog>

      <dialog id="relay-dialog" class="sheet apple-action-sheet" aria-labelledby="relay-dialog-title" closedby="any">
        <div class="sheet-inner sheet-inner-narrow">
          <div class="apple-sheet-grabber"></div>
          <div class="apple-sheet-header">
            <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-globe"/></svg><h2 class="apple-sheet-title" id="relay-dialog-title" data-i18n="relay_dialog_title">更换落地出口计费流向</h2></div>
            <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('relay-dialog') : document.getElementById('relay-dialog').close()" aria-label="关闭"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
          </div>
          <div id="relay-targets-list" class="relay-targets-list"></div>
        </div>
      </dialog>

      <section id="ops-workspace" class="ops-workspace" aria-label="线路、账单与维护">
        <div id="quota-hero-banner" class="quota-hero-card">
          <button type="button" class="quota-strip-trigger" id="quota-strip-toggle" aria-expanded="false" aria-controls="quota-details-panel" popovertarget="quota-details-panel" onclick="if(!(typeof HTMLElement!=='undefined'&&Object.hasOwn(HTMLElement.prototype,'popover'))){window.ownlineToggleQuotaDetails(this);}">
            <span class="quota-strip-left"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-activity"/></svg><span class="quota-strip-label" data-i18n="quota_hero_title">本月出海总流量</span><span id="quota-hero-status" class="tag quota-status-tag ok" data-i18n="quota_status_ok">充足</span></span>
            <span class="bar quota-strip-bar" aria-hidden="true"><i id="quota-hero-fill" style="--pct:0"></i><span id="quota-time-tick" class="quota-bar-tick quota-tick-time" hidden title="周期时间进度"></span><span id="quota-breaker-tick" class="quota-bar-tick quota-tick-breaker" hidden title="保护熔断线"></span></span>
            <span class="quota-strip-usage"><b id="quota-hero-used">0</b> / <span id="quota-hero-total" class="muted">0 GB</span> <span id="quota-hero-percent" class="muted">(0%)</span></span>
            <svg class="ico quota-strip-chevron" width="14" height="14" aria-hidden="true"><use href="#i-chevron-down"/></svg>
          </button>
          <div id="quota-inline-runway" class="quota-inline-runway" hidden></div>
          <div id="quota-hero-nodes-safe" class="quota-strip-alert" hidden data-i18n="quota_safe_lbl"></div>

          <div id="quota-details-panel" class="quota-details-panel" popover="auto">
            <div class="quota-runway-bar">
              <div class="quota-runway-head"><button type="button" class="quiet-inline-link" data-i18n="quota_rules_link" onclick="window.ownlineToggleQuota()">熔断阈值与账单核对</button></div>
              <div class="quota-runway-metrics">
                <div class="quota-runway-item"><span class="quota-runway-lbl" data-i18n="quota_safe_rem_lbl">安全可用</span><b id="quota-hero-rem" class="quota-runway-val">-- GB</b><span id="quota-runway-sub" class="quota-runway-sub"></span></div>
                <div class="quota-runway-item"><span class="quota-runway-lbl" data-i18n="quota_avg7_lbl">近 7 日日均</span><b id="quota-avg-7d" class="quota-runway-val">--</b></div>
                <div class="quota-runway-item"><span class="quota-runway-lbl" id="quota-cycle-lbl">周期重置</span><b id="quota-cycle-rem" class="quota-runway-val">--</b><span id="quota-cycle-pct" class="quota-runway-sub"></span></div>
              </div>
            </div>
            <div id="traffic-breakdown-row" class="quota-chart-card">
              <div class="quota-chart-head">
                <span class="quota-chart-title" data-i18n="quota_trend_14d">近 14 日消耗趋势</span>
                <span class="quota-chart-meta"><span id="quota-chart-budget" class="quota-chart-budget" hidden></span><span id="quota-chart-readout" class="quota-chart-readout">--</span></span>
              </div>
              <div id="quota-chart-wrap" class="quota-chart-wrap"><svg id="quota-chart-svg" class="quota-chart-svg" viewBox="0 0 560 72" preserveAspectRatio="xMidYMid meet" role="img" aria-label="14-day daily traffic trend"></svg></div>
              <div id="quota-chart-cold" class="quota-chart-cold" hidden></div>
              <div id="quota-chart-axis" class="quota-chart-axis"><span id="quota-axis-start"></span><span id="quota-axis-mid"></span><span id="quota-axis-end"></span></div>
            </div>
            <div id="quota-topology-list" class="quota-topology-list" hidden></div>
            <div id="quota-stale-note" class="quota-stale-note" hidden></div>
          </div>
        </div>

        <section class="inner" id="nodes-section">
          <div id="nodes-summary" class="nodes-header">
            <span class="nodes-header-left">
              <svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-server"/></svg>
              <span data-i18n="nodes_title">已接入服务器</span>
              <span class="small muted nodes-count-badge" id="nodes-count-badge"></span>
              <span class="ping-pill local-ping" id="header-local-ping" hidden title="当前设备到管理控制台的真实往返延迟"><svg class="ico ico-lead-xs" width="11" height="11" aria-hidden="true"><use href="#i-smartphone"/></svg><span>本机: --</span></span>
            </span>
            <div class="nodes-header-actions">
              <button class="icon-btn-round action-pill-btn" type="button" id="btn-enter-setup" aria-label="添加节点" title="添加节点" onclick="event.preventDefault();event.stopPropagation();if(window.switchScene)window.switchScene('setup')"><svg class="ico" width="14" height="14"><use href="#i-plus"/></svg><span class="action-btn-label" data-i18n="btn_add_node_short">添加节点</span></button>
              <button class="btn-ping action-pill-btn" type="button" id="btn-ping-action" onclick="event.preventDefault();window.ownlineRefreshPing(this)" aria-label="测速" title="测速"><svg class="ico ping-icon" width="13" height="13" aria-hidden="true"><use href="#i-refresh"/></svg><span class="action-btn-label" data-i18n="btn_speedtest">测速</span></button>
            </div>
          </div>
          <div id="contextual-awakening" class="awakening-container" hidden></div>
          <div id="nodes"><div class="small muted nodes-loading-placeholder" data-i18n="nodes_loading">正在加载节点列表...</div></div>
        </section>

        <div class="maintenance-band">
        <details class="inner apple-disclosure maintenance-row" id="backup-section" name="maintenance-accordion">
          <summary class="maintenance-summary"><span class="maintenance-label"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-hard-drive"/></svg><span data-i18n="nodes_backup_toggle">备份与恢复配置</span></span><svg class="ico quiet-toggle-chevron" width="14" height="14" aria-hidden="true"><use href="#i-chevron-down"/></svg></summary>
          <div id="backup-drawer" class="backup-drawer">
            <div class="backup-btn-group">
              <button class="btn tiny" type="button" id="backup-export"><svg class="ico" width="13" height="13" aria-hidden="true"><use href="#i-download"/></svg><span data-i18n="nodes_export_backup">备份节点</span></button>
              <button class="btn tiny" type="button" id="backup-restore"><svg class="ico" width="13" height="13" aria-hidden="true"><use href="#i-upload"/></svg><span data-i18n="nodes_restore_backup">恢复配置</span></button>
              <input id="backup-file" type="file" accept=".json,application/json" hidden>
            </div>
            <span class="small muted" id="backup-note" role="status"></span>
          </div>
        </details>
        <details class="inner apple-disclosure maintenance-row" id="quota-section" name="maintenance-accordion">
          <summary class="maintenance-summary"><span class="maintenance-label"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-shield"/></svg><span data-i18n="quota_section_title">流量熔断保护设置</span></span><svg class="ico quiet-toggle-chevron" width="14" height="14" aria-hidden="true"><use href="#i-chevron-down"/></svg></summary>
          <div id="quota-list-container" hidden><h2 class="quota-heading" hidden data-i18n="quota_heading">服务器流量</h2><div class="small muted" data-i18n="quota_loading">正在加载流量统计...</div></div>
          <div class="quota-ops-grid">
            <div class="inner quota-ops-card" id="quota-settings" hidden>
              <form id="quota-form" class="quota-inline-form" novalidate>
                <label for="quota-threshold" class="quota-ops-label" data-i18n="quota_threshold_lbl">超额熔断阈值 (1–100%)</label>
                <input id="quota-threshold" class="quota-threshold-input" type="number" min="1" max="100" step="1" required>
                <button class="btn tiny" type="submit" data-i18n="quota_save_btn">保存</button><span class="small muted" id="quota-note" role="status"></span>
              </form>
            </div>
            <div class="inner quota-ops-card" id="billing-reconcile-card" hidden>
              <div class="quota-ops-title" data-i18n="billing_reconcile_title">账单流量核对</div>
              <form id="billing-reconcile-form" class="quota-inline-form" novalidate>
                <input id="billing-official-gb" class="billing-gb-input" type="number" min="0" step="0.01" required placeholder="云后台已用 GB" aria-label="云后台已用流量 GB">
                <input id="billing-reset-day" class="billing-day-input" type="number" min="1" max="31" step="1" placeholder="重置日(选填)" aria-label="账单重置日 1-31">
                <button class="btn tiny" id="btn-billing-reconcile" type="submit" data-i18n="billing_reconcile_btn">核对账单</button>
              </form>
              <div id="billing-reconcile-result" class="small muted billing-reconcile-result" role="status"></div>
            </div>
          </div>
        </details>
        <details class="inner apple-disclosure maintenance-row" id="section-logs" name="maintenance-accordion">
          <summary class="maintenance-summary"><span class="maintenance-label"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-terminal"/></svg><span data-i18n="logs_heading">运行与诊断日志</span></span><svg class="ico quiet-toggle-chevron" width="14" height="14" aria-hidden="true"><use href="#i-chevron-down"/></svg></summary>
          <div class="maintenance-log-body">
            <div class="log-section-head log-head-end">
              <div class="log-head-actions">
                <button class="btn tiny" type="button" onclick="window.ownlineHealth()" data-i18n="logs_health_btn">健康检查</button>
                <button class="btn tiny" type="button" id="btn-copy-diag" onclick="window.ownlineCopyDiag(this)" data-i18n="logs_copy_diag_btn">复制诊断</button>
              </div>
            </div>
            <div id="health" aria-live="polite"></div>
            <div id="log-list" class="logbox"><div class="small muted" data-i18n="logs_loading">正在加载日志流...</div></div>
          </div>
        </details>
        </div>
      </section>
    </div>

    <!-- State B: Guided Server Setup -->
    <div id="view-setup" hidden>
      <div class="setup-stage-card">
      <div class="setup-stage-header">
        <div><h2 id="setup-title" tabindex="-1" class="setup-stage-title"><svg class="ico" width="20" height="20" aria-hidden="true"><use href="#i-server"/></svg><span data-i18n="setup_title">接入服务器</span></h2></div>
        <button class="quiet-inline-link" type="button" id="btn-cancel-setup" aria-label="返回" title="返回"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-arrow-left"/></svg><span data-i18n="btn_back_connect">返回连接</span></button>
      </div>
      <p id="setup-contextual-lead" class="small muted" hidden></p>
      <div class="seg setup-seg" role="group" aria-label="连接方式">
        <button class="segbtn active" type="button" id="tab-btn-ssh-direct" aria-pressed="true"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-terminal"/></svg><span data-i18n="tab_ssh_direct">直接填写</span></button>
        <button class="segbtn" type="button" id="tab-tc" aria-pressed="false"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-cloud"/></svg><span data-i18n="tab_tc">腾讯云 API</span></button>
        <button class="segbtn" type="button" id="tab-btn-reverse-join" aria-pressed="false"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-zap"/></svg><span data-i18n="tab_reverse_join">终端接入</span></button>
      </div>

      <div id="panel-tc" hidden>
        <div class="field-group tc-field-group">
          <pre id="ai-prompt-text" hidden>我刚准备好一台腾讯云服务器，正在接入个人加密网络工具 OwnLine。请你一步步带我（或在我的授权下协助我）在腾讯云控制台完成以下准备：
1. 打开「腾讯云控制台 -> 访问管理 CAM -> 用户 -> 用户列表 -> 新建用户 -> 自定义创建」，勾选「编程访问」，仅授予最小只读权限策略：QcloudLHReadOnlyAccess（轻量应用服务器只读）与 QcloudCVMReadOnlyAccess（云服务器只读）；
2. 指引我将生成的 SecretId 与 SecretKey 粘贴回本地 OwnLine 页面自动读取服务器实例；
3. 提醒并带我在服务器防火墙放行端口：22（SSH）、80/TCP（自动申请 HTTPS 证书必需）、8443/TCP、443/TCP 与 443/UDP；
4. 安全原则：请勿要求我在对话窗口发送 SecretId、SecretKey 或服务器密码明文。</pre>
          <details class="inner" id="tc-credential-fields" open>
          <summary id="tc-cred-summary" data-i18n="tc_cred_title">腾讯云只读子账号密钥</summary>
          <div class="tc-cred-grid">
            <div class="field tc-cred-col"><label for="tc-sid">SecretId</label><input id="tc-sid" type="text" placeholder="子账号 SecretId" autocomplete="off" spellcheck="false" disabled /></div>
            <div class="field tc-cred-col"><label for="tc-skey">SecretKey</label><input id="tc-skey" type="password" placeholder="子账号 SecretKey" autocomplete="off" spellcheck="false" disabled /></div>
          </div>
          </details>
          <div class="tc-read-bar">
            <button class="btn primary" id="btn-tc-read" type="button" disabled data-i18n="tc_btn_read">读取实例列表</button>
            <button class="btn" id="btn-tc-ai-prompt" type="button"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-copy"/></svg><span data-i18n="tc_copy_ai_prompt">复制 AI 提示词</span></button>
            <span class="small muted" id="tc-read-status"></span>
          </div>
          <div id="tc-missing-guide" class="missing-item-guide" hidden role="status">
            <b>缺少腾讯云只读子账号密钥</b>
            <span data-i18n="tc_need_assist">复制提示词发给你的 AI，一步步创建只读子账号并取回密钥。</span>
            <div class="missing-item-actions"><button class="btn tiny" type="button" id="btn-copy-ai-prompt" data-i18n="tc_copy_ai_prompt">复制提示词发给我的 AI</button></div>
          </div>
          <div id="panel-tc-cam-ref" hidden><!-- {{PANEL_TC_CAM_GUIDE}} --></div>
        </div>
        <div id="tc-static-guides" hidden>
          <details class="inner" id="tc-guide-box" name="setup-tc-help">
            <summary data-i18n="tc_guide_summary">选购与端口要求</summary>
            <div class="small muted guide-body">
              <p>1. 操作系统选择空白 Ubuntu 22.04+ 或 Debian 12+。</p>
              <p>2. 防火墙放行 SSH（22）、80/TCP（证书必需）、8443/TCP 及 443（TCP 与 UDP）。</p>
            </div>
          </details>
          <details class="inner install-guide" id="tc-install-guide" name="setup-tc-help"><summary data-i18n="tc_cloud_install">高级：通过云终端脚本安装</summary><p class="small muted" data-i18n="tc_run_as_root">以 root 权限在 Ubuntu 22.04 或 Debian 12 运行：</p><code class="install-cmd-code">curl -fsSL https://raw.githubusercontent.com/AdgaiWalker/VPN-OwnLine/main/deploy/bootstrap.sh | sudo bash</code><div class="install-cmd-actions"><button class="btn tiny copy-install-command" type="button" data-i18n="btn_copy_install_cmd">复制安装命令</button> <span class="small muted copy-install-status" role="status"></span></div></details>
        </div>
        <div id="tc-srv-section" class="tc-srv-section" hidden>
          <div id="tc-srvlist"></div>
          <div id="tc-warn" class="small text-warn tc-warn-note" hidden></div>
        </div>
        <div id="tc-active-panel" class="tc-active-panel" hidden>
          <div id="tc-connection-slot"></div>
          <div id="tc-report" class="check-result-box" hidden></div>
        </div>
      </div>

      <div id="panel-other">
        <div id="box-reverse-join" style="display:none">
          <div class="reverse-join-bar"><button class="btn primary" type="button" id="btn-gen-reverse-join" data-i18n="btn_gen_join_cmd">生成接入命令</button></div>
          <div id="reverse-join-error" class="small text-bad reverse-join-err" hidden role="alert"></div>
          <div id="reverse-join-cmd-box" class="reverse-join-card" hidden>
            <div class="reverse-join-card-head"><span class="small reverse-join-lbl" data-i18n="lbl_run_on_vps">目标 VPS 终端执行命令（需 root 权限）：</span><span class="small muted" id="reverse-join-countdown" data-i18n="lbl_token_ttl">15 分钟内有效</span></div>
            <pre id="reverse-join-cmd-text" class="reverse-join-pre"></pre>
            <div class="reverse-join-actions"><button class="btn tiny primary" type="button" id="btn-copy-reverse-join" data-i18n="btn_copy_cmd">复制命令</button><span class="small muted" id="reverse-join-copy-status" role="status"></span></div>
          </div>
        </div>

        <div id="box-ssh-direct" style="display:block">
        <div id="other-connection-slot"><div id="ssh-connection-fields">
        <div class="field"><label for="other-ip" data-i18n="lbl_pub_ip">服务器公网 IP</label><input id="other-ip" type="text" placeholder="203.0.113.10" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" aria-describedby="other-connect-status"></div>
        <div class="field">
          <label for="other-credential" data-i18n="lbl_root_pwd">服务器密码或 SSH 私钥</label>
          <div class="password-input-wrap">
            <input id="other-credential" type="password" placeholder="密码或完整 SSH 私钥" autocomplete="off" spellcheck="false" aria-describedby="other-key-status other-connect-status">
            <button type="button" class="pwd-eye-btn" data-toggle-secret="other-credential" aria-label="显示密码" aria-pressed="false"><svg class="ico" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg></button>
          </div>
          <span class="small muted" id="other-key-status" role="status"></span>
        </div>
        <div class="field" id="other-passphrase-wrap" hidden><label for="other-passphrase" data-i18n="lbl_ssh_passphrase">私钥密码</label><input id="other-passphrase" type="password" autocomplete="off"></div>
        <div class="other-actions"><button class="btn primary" id="other-connect" type="button" aria-describedby="other-connect-status" data-i18n="btn_test_conn">连接并检测</button><button class="quiet-inline-link" id="other-cancel-check" type="button" hidden data-i18n="btn_cancel_check">取消检查</button><span class="small muted" id="other-connect-status" role="status"></span></div>
        <div id="setup-missing-guide" class="missing-item-guide" hidden role="status"></div>
        <div id="other-fingerprint-box" class="check-result-box fp-confirm-box" role="region" aria-label="服务器指纹确认" hidden>
          <div class="fp-confirm-title" data-i18n="fp_title">首次连接 · 锁定服务器指纹</div>
          <p class="small muted fp-confirm-desc" data-i18n="fp_desc">核对 IP 无误后锁定主机指纹，后续连接自动防篡改校验。</p>
          <code id="other-fingerprint-value" class="fp-confirm-code"></code>
          <div class="fp-confirm-actions"><button class="btn primary tiny" id="other-trust-host" type="button" data-i18n="fp_trust">信任并锁定，继续检查</button><button class="btn tiny" id="other-reject-host" type="button" data-i18n="fp_reject">取消</button></div>
        </div>
        <div class="check-result-box" id="other-check-result" role="status" hidden></div>
        <div id="node-install-confirm-box" class="install-confirm-card" hidden>
          <div class="install-confirm-row">
            <span class="install-confirm-title" data-i18n="install_ready_title">就绪，可开始安装</span>
            <div class="install-confirm-actions"><button class="btn primary" id="btn-submit-addnode" type="button"><span data-i18n="btn_start_install">开始安装节点</span></button><span class="small muted" id="addnode-submit-status" role="status"></span></div>
          </div>
        </div>
        </div></div>

        <div class="ai-delegate-strip" id="ai-delegate-strip" hidden>
          <pre id="user-ai-cloud-prompt" hidden>我已经准备好一台云服务器，正在接入个人加密网络工具 OwnLine。请你一步步指导我（若支持浏览器协助，也可在我的授权下操作）：
1. 如需通过腾讯云子账号自动读取实例：带我在「腾讯云控制台 -> 访问管理 CAM -> 用户 -> 新建自定义用户」开启编程访问，仅勾选只读策略 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我自己填回本地页面；
2. 带我在云控制台「防火墙 / 安全组」放行必开端口：SSH（默认 22）、80/TCP（自动签发 HTTPS 证书必需）、8443/TCP、443/TCP 与 443/UDP；
3. 如果我找不到公网 IPv4 地址或忘记了登录密码，带我在实例页面查看公网 IP，或重置 Ubuntu / Debian 登录密码；
4. 安全原则：请勿让我在聊天窗口直接发送密码、私钥或 SecretKey 明文。</pre>
          <div class="ai-delegate-actions"><button class="btn" type="button" id="btn-copy-user-ai-prompt"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-copy"/></svg><span data-i18n="btn_copy_user_ai_prompt">复制 AI 提示词</span></button></div>
        </div>

        <div id="setup-reference-drawer" hidden>
          <details class="inner" id="ssh-agent-assist-details" name="setup-ssh-help">
            <summary class="small muted" data-i18n="ssh_agent_assist_summary">本地编程 Agent 全自动装配（可选）</summary>
            <pre id="ai-ssh-prompt-text" hidden>你是一个在「Evergreen · OwnLine」代码仓库根目录下工作的本地运维智能体，拥有终端执行与完整代码读取权限（操作规程见 skills/ownline-local/SKILL.md，选型清单见 web/src/data/onboarding.json）。
我的目标是从 0 搭起或新增一台 Linux 云服务器接入本项目的节点池。
目标说明：
[仅填写目标服务器公网 IP、地区与用途，切勿在对话中粘贴密码、私钥或云 API 密钥]

请你全权接管并自主执行全流程，不要要求我在对话中发送明文凭据：
1. 本机引擎与本机收密：
   - 运行 \`ownline doctor --json\`（随独立安装包附带，或在仓库 \`go/\` 目录使用 \`go run -mod=vendor ./cmd/ownline\`），通过 \`ownline vault request --slot ssh --json\` 唤起本机 \`127.0.0.1\` 安全收密页面（或无图形环境回退隐身输入）采集 SSH 凭据，再通过 \`ownline check --vault-handle\` 探测 22 端口连通性及系统发行版（确认 Ubuntu 22.04+ 或 Debian 12+）；
2. 自动扫雷与系统加固：
   - 完成 SSH 登入与环境就绪：放行内部防火墙（22、80、443、8443 端口）、确保 root 权限畅通；
   - 若遇云厂商安全组拦截，直接明确指出在云后台应放行的具体端口规则；
3. 一键纳管并出网验真：
   - 调用仓库现有控制面或 \`ownline apply\` 完成装配、可选家宽与中转配对，并执行 topology-verify 出网验真，结束后调用 \`ownline vault clear --json\` 清理内存句柄；
   - 确认无误后向我汇报：“新节点已自动装配完毕并上线，刷新管理控制台即可直接在小火箭/Clash 中使用！”
4. 安全守则：严禁索取、回显或提交任何服务器密码或私钥明文至对话或 Git 仓库。</pre>
            <p class="small muted agent-assist-row"><span data-i18n="ssh_need_assist">借助本地 Agent 全自动装配？</span> <button class="btn tiny" type="button" id="btn-copy-ssh-ai-prompt" data-i18n="ssh_copy_ai_prompt">复制 Agent 任务书</button></p>
          </details>
        </div>
        </div>
        <div id="setup-onboarding-drawer" hidden><!-- {{PANEL_ONBOARDING_GUIDE}} --></div>
      </div>
      </div>
    </div>
  </section>
`;
