  function updateUserInfo(user) {
    if (!user) return;
    STATE.currentUsername = user;
    const initial = (user.charAt(0) || "U").toUpperCase();
    [["topbar-user-name", user], ["topbar-user-avatar", initial], ["settings-display-username", user], ["account-modal-avatar", initial]].forEach(([id, txt]) => {
      const el = document.getElementById(id); if (el) el.textContent = txt;
    });
    const elNewUser = document.getElementById("settings-username");
    if (elNewUser) elNewUser.placeholder = isZh() ? `保持当前用户名 (${user})` : `Keep current (${user})`;
  }

  function fetchUserInfo() {
    fetch("/api/user", { cache: "no-store" }).then((r) => r.json()).then((res) => { if (res && res.username) updateUserInfo(res.username); }).catch(() => {});
  }
  window.fetchUserInfo = fetchUserInfo;

  function _openDlg(id) {
    const dlg = document.getElementById(id);
    if (!dlg) return null;
    if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); }
    else dlg.setAttribute("open", "");
    return dlg;
  }

  function openSettingsDialog() { _openDlg("settings-dialog"); }
  window.openSettingsDialog = openSettingsDialog;

  function openAccountDialog() {
    if (!document.getElementById("account-dialog")) return;
    const zh = isZh(), $ = (id) => document.getElementById(id);
    const cur = $("settings-curr-pass"), p1 = $("settings-new-pass"), p2 = $("settings-confirm-pass"), u = $("settings-username");
    [cur, p1, p2, u].forEach((el) => { if (el) el.value = ""; });
    if (u) {
      u.setAttribute("readonly", "readonly");
      u.placeholder = zh ? (STATE.currentUsername ? `保持当前用户名 (${STATE.currentUsername})` : "如不修改请留空") : (STATE.currentUsername ? `Keep current (${STATE.currentUsername})` : "Leave empty to keep current");
    }
    if ($("settings-status")) { $("settings-status").textContent = ""; $("settings-status").style.color = ""; }
    [["pwd-strength-wrap", true], ["pwd-match-text", true], ["settings-cred-form", false], ["account-success-card", true]].forEach(([id, hide]) => {
      const el = $(id); if (el) { el.hidden = hide; el.style.display = hide ? "none" : ""; }
    });
    if ($("settings-btn-save")) $("settings-btn-save").disabled = false;
    if ($("account-user-details")) $("account-user-details").removeAttribute("open");
    setTimeout(() => [cur, p1, p2, u].forEach((el) => { if (el && !el.matches(":focus")) el.value = ""; }), 60);
    fetchUserInfo();
    _openDlg("account-dialog");
  }
  window.openAccountDialog = openAccountDialog;

  function togglePasswordVisibility(id, btn) {
    const input = document.getElementById(id);
    if (!input) return;
    const isPass = input.type === "password";
    input.type = isPass ? "text" : "password";
    if (btn) {
      const open = btn.querySelector(".eye-open"), closed = btn.querySelector(".eye-closed");
      if (open) { open.hidden = isPass; open.style.display = isPass ? "none" : ""; }
      if (closed) { closed.hidden = !isPass; closed.style.display = isPass ? "" : "none"; }
    }
  }
  window.togglePasswordVisibility = togglePasswordVisibility;

  function updatePasswordStrength(val) {
    const wrap = document.getElementById("pwd-strength-wrap");
    if (!wrap) return;
    wrap.hidden = !val; wrap.style.display = val ? "" : "none";
    if (!val) return;
    let score = 0;
    if (val.length >= 12) score++;
    if (val.length >= 16) score++;
    if (/[a-z]/.test(val) && /[A-Z]/.test(val)) score++;
    if (/\d/.test(val)) score++;
    if (/[^a-zA-Z0-9]/.test(val)) score++;
    const level = score <= 1 ? 1 : score === 2 ? 2 : score <= 4 ? 3 : 4;
    const color = ["var(--red)", "var(--amber)", "#3b82f6", "var(--green)"][level - 1];
    for (let i = 1; i <= 4; i++) {
      const seg = document.getElementById("pwd-seg-" + i);
      if (seg) seg.style.backgroundColor = i <= level ? color : "var(--line)";
    }
    const txt = document.getElementById("pwd-strength-text");
    if (txt) {
      txt.textContent = (isZh() ? ["密码强度：弱", "密码强度：一般", "密码强度：良好", "密码强度：极佳"] : ["Strength: Weak", "Strength: Fair", "Strength: Good", "Strength: Strong"])[level - 1];
      txt.style.color = color;
    }
    window.checkPasswordMatch();
  }
  window.updatePasswordStrength = updatePasswordStrength;

  function checkPasswordMatch() {
    const p1 = document.getElementById("settings-new-pass"), p2 = document.getElementById("settings-confirm-pass"), matchEl = document.getElementById("pwd-match-text");
    if (!p1 || !p2 || !matchEl) return;
    matchEl.hidden = !p2.value; matchEl.style.display = p2.value ? "" : "none";
    if (!p2.value) return;
    const ok = p1.value === p2.value, zh = isZh();
    matchEl.style.color = ok ? "var(--green)" : "var(--red)";
    matchEl.textContent = ok ? (zh ? "✓ 两次输入的密码一致" : "✓ Passwords match") : (zh ? "✕ 两次输入的密码不一致" : "✕ Passwords do not match");
  }
  window.checkPasswordMatch = checkPasswordMatch;

  window.ownlineSaveCredentials = async function(event) {
    if (event && event.preventDefault) event.preventDefault();
    const zh = isZh(), $ = (id) => document.getElementById(id);
    const cur = ($("settings-curr-pass") || {}).value || "", user = (($("settings-username") || {}).value || "").trim();
    const p1 = ($("settings-new-pass") || {}).value || "", p2 = ($("settings-confirm-pass") || {}).value || "";
    const stEl = $("settings-status"), btnEl = $("settings-btn-save"), currentUsername = STATE.currentUsername || "admin";
    const err = (msg) => { if (stEl) { stEl.style.color = "var(--red)"; stEl.textContent = msg; } };
    if (!cur) return err(zh ? "请输入当前密码" : "Please enter current password");
    const isChangingUser = !!user && user !== currentUsername, isChangingPass = !!p1;
    if (!isChangingUser && !isChangingPass) return err(zh ? "未做任何修改（如需修改请提供新密码或新用户名）" : "No changes detected. Please provide a new username or new password.");
    if (isChangingUser && !/^[A-Za-z0-9_.-]{1,64}$/.test(user)) return err(zh ? "用户名仅支持字母、数字、点、减号或下划线（1-64位）" : "Username only supports letters, numbers, dot, hyphen, underscore (1-64 chars)");
    if (isChangingPass) {
      if (p1 !== p2) return err(zh ? "两次输入的新密码不一致" : "New passwords do not match");
      if (p1.length < 12) return err(zh ? "新密码长度至少需要 12 个字符" : "New password must be at least 12 characters");
      if (p1 === cur && !isChangingUser) return err(zh ? "新密码不能与原密码相同" : "New password cannot be identical to current password");
    }
    if (btnEl) btnEl.disabled = true;
    if (stEl) { stEl.style.color = "var(--ink-muted)"; stEl.textContent = zh ? "正在保存更改…" : "Saving changes…"; }
    try {
      const payload = { current: cur };
      if (isChangingUser) payload.username = user;
      if (isChangingPass) { payload.new = p1; payload.confirm = p2; }
      const res = await fetch("/api/password/change", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload), cache: "no-store" });
      const data = await res.json();
      if (!res.ok || !data.ok) return err(data.error || (zh ? "保存失败，请检查输入" : "Failed to update credentials"));
      const updatedUser = data.username || (isChangingUser ? user : currentUsername);
      updateUserInfo(updatedUser);
      if ($("account-success-user")) $("account-success-user").textContent = updatedUser;
      if ($("settings-cred-form")) { $("settings-cred-form").hidden = true; $("settings-cred-form").style.display = "none"; }
      if ($("account-success-card")) { $("account-success-card").hidden = false; $("account-success-card").style.display = ""; }
      setTimeout(() => window.location.reload(), 2200);
    } catch (_) {
      err(zh ? "网络错误或无法确认结果，请尝试使用新凭据登录" : "Error updating credentials. Please try logging in with new credentials.");
    } finally { if (btnEl) btnEl.disabled = false; }
  };

  var STATE = { cloudMode: "other", otherAuthMode: "password", tcServers: [], tcPickedIndex: -1, csrfToken: "", token: null, logLevel: "ALL", allLogs: [], logStatus: "loading" };
  var NODES = [], STATUS = {}, BASE_SUB_URL = "", otherPrivateKey = "", otherCheckController = null, pendingNodeInstall = null;
