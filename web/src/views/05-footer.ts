export const html: string = `  <footer class="site-footer">
    <div class="footer-brand"><span class="footer-brand-name">Evergreen</span><span class="footer-brand-sub">OwnLine</span><span id="footer-version-tag" class="footer-version-tag">v1.0.3</span></div>
  </footer>
</div>

<dialog id="settings-dialog" class="sheet apple-action-sheet" aria-labelledby="settings-title" closedby="any">
  <div class="sheet-inner sheet-inner-md">
    <div class="apple-sheet-grabber"></div>
    <div class="apple-sheet-header">
      <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-settings"/></svg><h2 class="apple-sheet-title" id="settings-title" data-i18n="settings_title">Preferences</h2></div>
      <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('settings-dialog') : document.getElementById('settings-dialog').close()" aria-label="Close"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
    </div>
    <div class="settings-section-block">
      <div class="settings-version-head"><span class="settings-section-lbl" id="settings-lbl-version" data-i18n="settings_version_lbl">System Version</span><span class="tag version-mono-tag" id="current-version-tag">v1.0.3</span></div>
      <div id="update-info-card" class="update-info-card">
        <div class="update-info-copy"><div id="update-status-title" class="update-status-title" data-i18n="update_status_latest">已是最新版本</div><div id="update-status-desc" class="small muted update-status-desc"></div></div>
        <button class="btn tiny" id="btn-check-update" type="button" onclick="window.ownlineCheckUpdate(true)"><span id="btn-check-update-text" data-i18n="btn_check_update">检查更新</span></button>
      </div>
      <div id="update-action-box" class="update-action-box" hidden>
        <div class="update-action-head"><span class="update-available-title" id="update-available-title" data-i18n="update_found_title">发现新版本</span><span class="tag ok version-mono-tag" id="update-target-version">--</span></div>
        <div id="update-changelog" class="small muted update-changelog"></div>
        <div class="update-action-foot"><button class="btn tiny primary" id="btn-perform-upgrade" type="button" onclick="window.ownlinePerformUpgrade()"><span id="btn-perform-upgrade-text" data-i18n="btn_upgrade_now">立即更新</span></button></div>
      </div>
      <div id="update-progress-box" class="update-progress-box" hidden>
        <div class="update-progress-title" id="update-progress-title" data-i18n="update_progress_title">正在平滑更新...</div>
        <div class="small muted update-progress-desc" id="update-progress-desc" data-i18n="update_progress_desc">正在更新核心并热重启，数据完全保留。</div>
      </div>
    </div>
    <details id="domain-settings-box" class="domain-settings-box">
      <summary class="domain-settings-summary">
        <span data-i18n="domain_settings_title">自定义域名（可选）</span>
        <span class="domain-summary-right"><span id="current-domain-tag" class="small muted domain-mono-tag"></span><svg class="ico quiet-toggle-chevron" width="13" height="13" aria-hidden="true"><use href="#i-chevron-down"/></svg></span>
      </summary>
      <form id="custom-domain-form" class="custom-domain-form" onsubmit="window.ownlineChangeDomain(event)" novalidate>
        <input id="custom-domain-input" type="text" placeholder="vpn.example.com" autocomplete="off" autocapitalize="none" spellcheck="false" required aria-label="自定义域名">
        <div class="custom-domain-actions"><button class="btn tiny" id="btn-save-domain" type="submit" data-i18n="domain_save_btn">绑定域名</button><span id="custom-domain-status" class="small muted" role="status"></span></div>
      </form>
    </details>
  </div>
</dialog>

<dialog id="account-dialog" class="sheet apple-action-sheet" aria-labelledby="account-dialog-title" closedby="any">
  <div class="sheet-inner">
    <div class="apple-sheet-grabber"></div>
    <div class="apple-sheet-header">
      <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-lock"/></svg><h2 class="apple-sheet-title" id="account-dialog-title" data-i18n="account_dialog_title">Account & Security</h2></div>
      <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('account-dialog') : document.getElementById('account-dialog').close()" aria-label="Close"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
    </div>
    <div class="account-card-header">
      <div class="account-avatar-large" id="account-modal-avatar">A</div>
      <div class="account-info-group"><div class="account-name-row"><strong class="account-username-text" id="settings-display-username">admin</strong><span class="account-role-badge" id="account-role-badge" data-i18n="account_role_admin">System Admin</span></div></div>
    </div>
    <form id="settings-cred-form" onsubmit="window.ownlineSaveCredentials(event)" autocomplete="off" novalidate>
      <input type="text" hidden tabindex="-1" aria-hidden="true"><input type="password" hidden tabindex="-1" aria-hidden="true">
      <div class="field">
        <label for="settings-curr-pass"><span id="account-lbl-curr-pass" data-i18n="account_curr_pass">Current Password</span></label>
        <div class="password-input-wrap">
          <input id="settings-curr-pass" type="password" autocomplete="current-password" required placeholder="••••••••••••" data-lpignore="true" data-1p-ignore="true">
          <button type="button" class="pwd-eye-btn" onclick="window.togglePasswordVisibility('settings-curr-pass', this)" aria-label="Toggle Password Visibility" tabindex="-1"><svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg><svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg></button>
        </div>
      </div>
      <details class="account-collapse" id="account-user-details">
        <summary class="account-collapse-summary"><svg class="ico details-arrow" width="12" height="12" aria-hidden="true"><use href="#i-chevron-down"/></svg><span id="account-lbl-opt-user" data-i18n="account_opt_user">Change Login Username</span></summary>
        <div class="field account-user-field">
          <label for="settings-username" id="account-lbl-new-user" data-i18n="account_new_user">New Username</label>
          <input id="settings-username" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" data-lpignore="true" data-1p-ignore="true" readonly onfocus="this.removeAttribute('readonly')" placeholder="Leave empty to keep current">
        </div>
      </details>
      <div class="field">
        <label for="settings-new-pass" class="label-split"><span id="account-lbl-new-pass" data-i18n="account_new_pass">New Password</span><span class="small muted" id="account-hint-new-pass" data-i18n="account_hint_new_pass">(at least 12 characters)</span></label>
        <div class="password-input-wrap">
          <input id="settings-new-pass" type="password" autocomplete="new-password" minlength="12" placeholder="Leave empty to keep current" data-lpignore="true" data-1p-ignore="true" oninput="window.updatePasswordStrength(this.value)">
          <button type="button" class="pwd-eye-btn" onclick="window.togglePasswordVisibility('settings-new-pass', this)" aria-label="Toggle Password Visibility" tabindex="-1"><svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg><svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg></button>
        </div>
        <div id="pwd-strength-wrap" class="pwd-strength-wrap" hidden>
          <div class="pwd-strength-bar"><div class="pwd-strength-seg" id="pwd-seg-1"></div><div class="pwd-strength-seg" id="pwd-seg-2"></div><div class="pwd-strength-seg" id="pwd-seg-3"></div><div class="pwd-strength-seg" id="pwd-seg-4"></div></div>
          <div class="pwd-strength-meta"><span class="small muted pwd-strength-text" id="pwd-strength-text">Password Strength</span></div>
        </div>
      </div>
      <div class="field">
        <label for="settings-confirm-pass" id="account-lbl-confirm-pass" data-i18n="account_confirm_pass">Confirm New Password</label>
        <div class="password-input-wrap">
          <input id="settings-confirm-pass" type="password" autocomplete="new-password" minlength="12" placeholder="Re-enter new password" data-lpignore="true" data-1p-ignore="true" oninput="window.checkPasswordMatch()">
          <button type="button" class="pwd-eye-btn" onclick="window.togglePasswordVisibility('settings-confirm-pass', this)" aria-label="Toggle Password Visibility" tabindex="-1"><svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg><svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg></button>
        </div>
        <div id="pwd-match-text" class="small pwd-match-text" hidden></div>
      </div>
      <p id="settings-status" class="settings-status-line" role="status"></p>
      <div class="dialog-footer-actions">
        <button class="btn sub tiny" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('account-dialog') : document.getElementById('account-dialog').close()" id="settings-btn-cancel" data-i18n="account_btn_cancel">Cancel</button>
        <button class="btn tiny primary" type="submit" id="settings-btn-save" data-i18n="account_btn_save">Save Changes</button>
      </div>
    </form>
    <div id="account-success-card" class="dialog-success-card" hidden>
      <div class="success-icon-circle"><svg class="ico text-ok" width="28" height="28" aria-hidden="true"><use href="#i-check"/></svg></div>
      <h3 class="dialog-success-title" id="account-success-title" data-i18n="account_success_title">Credentials Updated</h3>
      <p class="muted small dialog-success-desc" id="account-success-desc">新账号：<strong id="account-success-user" class="mono-strong">admin</strong><br><span id="account-success-subdesc" data-i18n="account_success_subdesc">新凭据已生效，请重新登录。</span></p>
      <button class="btn primary btn-block" type="button" onclick="window.location.reload()" id="account-btn-relogin" data-i18n="account_btn_relogin">立即使用新凭据登录</button>
    </div>
  </div>
</dialog>

<dialog id="backup-dialog" class="sheet apple-action-sheet" aria-labelledby="backup-dialog-title" closedby="any">
  <div class="sheet-inner sheet-inner-md">
    <div class="apple-sheet-grabber"></div>
    <div class="apple-sheet-header">
      <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-hard-drive"/></svg><h2 class="apple-sheet-title" id="backup-dialog-title" data-i18n="backup_dialog_title">备份加密口令</h2></div>
      <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('backup-dialog') : document.getElementById('backup-dialog').close()" aria-label="关闭"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
    </div>
    <form method="dialog" id="backup-password-form" novalidate>
      <p class="small muted" data-i18n="backup_dialog_desc">仅本机加密，遗失不可找回。</p>
      <div class="field"><label for="backup-password" data-i18n="backup_pwd_lbl">备份口令</label><input id="backup-password" type="password" autocomplete="new-password" minlength="10" required></div>
      <div id="backup-confirm-wrap" class="field"><label for="backup-confirm" data-i18n="backup_confirm_lbl">确认备份口令</label><input id="backup-confirm" type="password" autocomplete="new-password"></div>
      <p id="backup-error" class="small text-bad backup-error-line" role="status"></p>
      <div class="dialog-footer-actions"><button class="btn" type="button" id="backup-cancel" data-i18n="backup_cancel">取消</button><button class="btn primary" type="submit" data-i18n="backup_submit">继续</button></div>
    </form>
  </div>
</dialog>

<dialog id="feedback-dialog" class="sheet apple-action-sheet" aria-labelledby="feedback-dialog-title" closedby="any">
  <div class="sheet-inner">
    <div class="apple-sheet-grabber"></div>
    <div class="apple-sheet-header">
      <div class="sheet-title-with-ico"><svg class="ico sheet-title-ico" width="17" height="17" aria-hidden="true"><use href="#i-feedback"/></svg><h2 class="apple-sheet-title" id="feedback-dialog-title" data-i18n="feedback_dialog_title">反馈与建议</h2></div>
      <button class="apple-sheet-close" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('feedback-dialog') : document.getElementById('feedback-dialog').close()" aria-label="Close"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-x"/></svg></button>
    </div>
    <form id="feedback-form" onsubmit="window.ownlineSubmitFeedback(event)" novalidate>
      <div class="field">
        <label for="feedback-message" id="feedback-lbl-msg" class="label-split"><span data-i18n="feedback_msg_lbl">描述（选填）</span><span class="small muted" id="feedback-char-count" hidden>0/2000</span></label>
        <textarea id="feedback-message" class="feedback-textarea" rows="3" maxlength="2000" placeholder="描述问题或建议（选填）" oninput="window.updateFeedbackCharCount(this.value)"></textarea>
      </div>
      <div class="field">
        <label for="feedback-contact" id="feedback-lbl-contact" data-i18n="feedback_contact_lbl">联系方式（选填）</label>
        <input id="feedback-contact" type="text" maxlength="128" placeholder="微信 / 邮箱 / Telegram">
      </div>
      <div class="feedback-capsule-card">
        <button type="button" id="feedback-diag-toggle" class="feedback-diag-trigger" aria-expanded="false" aria-controls="feedback-diag-details" onclick="window.toggleFeedbackDiagDetails()">
          <span class="feedback-diag-left"><span class="capsule-dot-live"></span><span id="feedback-diag-glance" class="feedback-diag-glance">现场指纹已就绪 · 自动附带诊断</span></span>
          <svg class="ico details-arrow" id="feedback-diag-arrow" width="12" height="12" aria-hidden="true"><use href="#i-chevron-down"/></svg>
        </button>
        <div id="feedback-diag-details" class="feedback-diag-details" hidden></div>
      </div>
      <div id="feedback-status" class="feedback-status-line" role="status" hidden></div>
      <div class="feedback-action-stack">
        <button class="btn primary feedback-submit-pill" type="submit" id="btn-submit-feedback"><svg class="ico" width="15" height="15" aria-hidden="true"><use href="#i-feedback"/></svg><span id="btn-submit-feedback-text" data-i18n="feedback_btn_submit">一键发送给 AI 诊断库</span></button>
        <details id="feedback-fallback-actions" class="hub-secondary-disclosure">
          <summary data-i18n="feedback_fallback_summary">手动联系作者 / 离线发送</summary>
          <div class="feedback-fallback-body">
            <div class="feedback-fallback-row">
              <button class="btn tiny flex-fill" type="button" id="btn-copy-feedback" onclick="window.ownlineCopyFeedbackAndDiag(this)"><svg class="ico" width="13" height="13" aria-hidden="true"><use href="#i-copy"/></svg><span id="btn-copy-feedback-text" data-i18n="feedback_btn_copy">复制排障报告</span></button>
              <button class="btn tiny flex-fill" type="button" id="btn-email-feedback" onclick="window.openMailToAuthor()"><svg class="ico" width="13" height="13" aria-hidden="true"><use href="#i-mail"/></svg><span data-i18n="feedback_btn_email">发邮件给作者</span></button>
            </div>
            <div class="feedback-email-foot"><span data-i18n="author_email_lbl">作者支持邮箱：</span><a href="mailto:praxiswalker@gmail.com" onclick="event.preventDefault();window.openMailToAuthor()">praxiswalker@gmail.com</a></div>
          </div>
        </details>
      </div>
    </form>
    <div id="feedback-success-card" class="dialog-success-card" hidden>
      <div class="success-icon-circle"><svg class="ico text-ok" width="28" height="28" aria-hidden="true"><use href="#i-check"/></svg></div>
      <h3 class="dialog-success-title" id="feedback-success-title" data-i18n="feedback_success_title">感谢你帮大家踩坑</h3>
      <p class="muted small dialog-success-desc" id="feedback-success-desc" data-i18n="feedback_success_desc">现场指纹已送达，后续可在偏好设置中一键检查更新。</p>
      <div class="feedback-fallback-row">
        <button class="btn tiny flex-fill" type="button" onclick="window.ownlineCopyFeedbackAndDiag(this)" data-i18n="feedback_btn_recopy">再复制一份报告</button>
        <button class="btn tiny flex-fill" type="button" onclick="window.openMailToAuthor()" data-i18n="feedback_btn_email">发邮件给作者</button>
      </div>
      <button class="btn primary tiny btn-block feedback-done-btn" type="button" onclick="window.ownlineCloseDialog ? window.ownlineCloseDialog('feedback-dialog') : document.getElementById('feedback-dialog').close()" data-i18n="feedback_btn_close">完成</button>
    </div>
  </div>
</dialog>
`;
