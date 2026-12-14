export const html: string = `<div class="page">
  <header class="topbar">
    <a class="brand" href="#" aria-label="OwnLine" onclick="event.preventDefault();if(window.ownlineCloseOpsWorkspace)window.ownlineCloseOpsWorkspace();if(window.switchScene)window.switchScene('dashboard');">
      <div class="evergreen-icon">
        <svg width="16" height="16" viewBox="0 0 32 32" fill="none" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
          <path d="M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z" stroke="#ffffff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>
        </svg>
      </div>
      <div class="brand-text-wrap"><span class="brand-title">OwnLine</span><span class="brand-pill">Evergreen</span></div>
    </a>
    <div class="topbar-actions">
      <button class="pill-preview" id="status-pill" type="button" onclick="window.ownlineScrollToIssue()" title="查看运行状态"><span id="status-dot"></span> <span id="status-text">Checking…</span></button>
      <button class="topbar-icon-btn" id="btn-footer-settings" type="button" onclick="window.openSettingsDialog()" aria-label="偏好设置" title="偏好设置"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-settings"/></svg><span class="sr-only" data-i18n="footer_settings">Preferences</span><span id="settings-update-dot" class="settings-update-dot" hidden></span></button>
      <button class="topbar-icon-btn" id="btn-footer-feedback" type="button" onclick="window.openFeedbackDialog()" aria-label="快捷反馈" title="快捷反馈"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-feedback"/></svg><span class="sr-only" data-i18n="footer_feedback">Feedback</span></button>
      <a class="topbar-icon-btn" id="btn-topbar-github" href="https://github.com/AdgaiWalker/VPN-OwnLine" target="_blank" rel="noopener noreferrer" aria-label="GitHub 仓库" title="GitHub 仓库"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-github"/></svg></a>
      <button class="user-pill-btn" id="btn-open-account" type="button" onclick="window.openAccountDialog()" aria-label="账户与安全" title="账户与安全">
        <svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-user"/></svg>
        <span class="user-avatar-badge" id="topbar-user-avatar">A</span>
        <span class="user-pill-name" id="topbar-user-name">admin</span>
      </button>
    </div>
  </header>
  <div id="wx-tip" class="wx-tip-banner" hidden>
    <div class="wx-tip-head"><svg class="ico text-warn" width="16" height="16" aria-hidden="true"><use href="#i-alert"/></svg><span>微信或应用内浏览器</span></div>
    请点击右上角 <b>···</b> 并选择 <b>在浏览器中打开</b> 以便正常导入。
  </div>
`;
