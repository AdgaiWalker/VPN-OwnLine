  function updateUserInfo(user) {
    if (!user) return;
    STATE.currentUsername = user; const init = (user.charAt(0) || "U").toUpperCase();
    [["topbar-user-name", user], ["topbar-user-avatar", init], ["settings-display-username", user], ["account-modal-avatar", init]].forEach(([id, t]) => { const e = document.getElementById(id); if (e) e.textContent = t; });
    const elU = document.getElementById("settings-username"); if (elU) elU.placeholder = isZh() ? `保持当前用户名 (${user})` : `Keep current (${user})`;
  }
  function fetchUserInfo() { fetch("/api/user", { cache: "no-store" }).then((r) => r.json()).then((res) => { if (res?.username) updateUserInfo(res.username); }).catch(() => {}); }
  function _openDlg(id) { const d = document.getElementById(id); if (!d) return null; if (typeof d.showModal === "function") { if (!d.open) d.showModal(); } else d.setAttribute("open", ""); return d; }
  function openSettingsDialog() { _openDlg("settings-dialog"); }
  function openAccountDialog() {
    if (!document.getElementById("account-dialog")) return;
    const zh = isZh(), byId = (id) => document.getElementById(id), fields = ["settings-curr-pass", "settings-new-pass", "settings-confirm-pass", "settings-username"].map(byId);
    fields.forEach((el) => { if (el) el.value = ""; });
    if (fields[3]) { fields[3].setAttribute("readonly", "readonly"); fields[3].placeholder = zh ? (STATE.currentUsername ? `保持当前用户名 (${STATE.currentUsername})` : "如不修改请留空") : (STATE.currentUsername ? `Keep current (${STATE.currentUsername})` : "Leave empty to keep current"); }
    const st = byId("settings-status"); if (st) { st.textContent = ""; st.style.color = ""; }
    ([["pwd-strength-wrap", true], ["pwd-match-text", true], ["settings-cred-form", false], ["account-success-card", true]] as [string, boolean][]).forEach(([id, h]) => { const el = byId(id); if (el) { el.hidden = h; el.style.display = h ? "none" : ""; } });
    if (byId("settings-btn-save")) byId("settings-btn-save").disabled = false;
    byId("account-user-details")?.removeAttribute("open");
    fetchUserInfo(); _openDlg("account-dialog");
  }
  function togglePasswordVisibility(id, btn) {
    const inp = document.getElementById(id); if (!inp) return;
    const isP = inp.type === "password"; inp.type = isP ? "text" : "password";
    if (btn) { const o = btn.querySelector(".eye-open"), c = btn.querySelector(".eye-closed"); if (o) { o.hidden = isP; o.style.display = isP ? "none" : ""; } if (c) { c.hidden = !isP; c.style.display = isP ? "" : "none"; } }
  }
  function updatePasswordStrength(val) {
    const wrap = document.getElementById("pwd-strength-wrap"); if (!wrap) return;
    wrap.hidden = !val; wrap.style.display = val ? "" : "none"; if (!val) return;
    const pwRes = typeof validatePasswordStrength === "function" ? validatePasswordStrength(val) : null;
    const sc = Number(val.length >= 12) + Number(val.length >= 16) + Number(/[a-z]/.test(val) && /[A-Z]/.test(val)) + Number(/\d/.test(val)) + Number(/[^a-zA-Z0-9]/.test(val));
    const lv = pwRes && !pwRes.ok ? 1 : (sc <= 1 ? 1 : sc === 2 ? 2 : sc <= 4 ? 3 : 4), col = ["var(--red)", "var(--amber)", "#3b82f6", "var(--green)"][lv - 1];
    for (let i = 1; i <= 4; i++) { const seg = document.getElementById("pwd-seg-" + i); if (seg) seg.style.backgroundColor = i <= lv ? col : "var(--line)"; }
    const txt = document.getElementById("pwd-strength-text");
    if (txt) {
      txt.textContent = pwRes && !pwRes.ok && isZh()
        ? `密码强度：弱（${pwRes.message}）`
        : (isZh() ? ["密码强度：弱", "密码强度：一般", "密码强度：良好", "密码强度：极佳"] : ["Strength: Weak", "Strength: Fair", "Strength: Good", "Strength: Strong"])[lv - 1];
      txt.style.color = col;
    }
    window.checkPasswordMatch();
  }
  function checkPasswordMatch() {
    const p1 = document.getElementById("settings-new-pass"), p2 = document.getElementById("settings-confirm-pass"), el = document.getElementById("pwd-match-text");
    if (!p1 || !p2 || !el) return;
    el.hidden = !p2.value; el.style.display = p2.value ? "" : "none"; if (!p2.value) return;
    const ok = p1.value === p2.value, zh = isZh(); el.style.color = ok ? "var(--green)" : "var(--red)";
    el.textContent = ok ? (zh ? "✓ 两次输入的密码一致" : "✓ Passwords match") : (zh ? "✕ 两次输入的密码不一致" : "✕ Passwords do not match");
  }
  window.ownlineSaveCredentials = async function (event) {
    event?.preventDefault?.();
    const zh = isZh(), byId = (id) => document.getElementById(id), cur = byId("settings-curr-pass")?.value || "", user = (byId("settings-username")?.value || "").trim(), p1 = byId("settings-new-pass")?.value || "", p2 = byId("settings-confirm-pass")?.value || "";
    const stEl = byId("settings-status"), btnEl = byId("settings-btn-save"), curUser = STATE.currentUsername || "admin", err = (m) => { if (stEl) { stEl.style.color = "var(--red)"; stEl.textContent = m; } };
    if (!cur) return err(zh ? "请输入当前密码" : "Please enter current password");
    const chgUser = !!user && user !== curUser, chgPass = !!p1;
    if (!chgUser && !chgPass) return err(zh ? "未做任何修改（如需修改请提供新密码或新用户名）" : "No changes detected. Please provide a new username or new password.");
    if (chgUser && !/^[A-Za-z0-9_.-]{1,64}$/.test(user)) return err(zh ? "用户名仅支持字母、数字、点、减号或下划线（1-64位）" : "Username only supports letters, numbers, dot, hyphen, underscore (1-64 chars)");
    if (chgPass) {
      if (p1 !== p2) return err(zh ? "两次输入的新密码不一致" : "New passwords do not match");
      if (p1.length < 12) return err(zh ? "新密码长度至少需要 12 个字符" : "New password must be at least 12 characters");
      const pwRes = typeof validatePasswordStrength === "function" ? validatePasswordStrength(p1) : null;
      if (pwRes && !pwRes.ok) return err(zh ? pwRes.message : "Password is too weak or too common");
      if (p1 === cur && !chgUser) return err(zh ? "新密码不能与原密码相同" : "New password cannot be identical to current password");
    }
    if (btnEl) btnEl.disabled = true; if (stEl) { stEl.style.color = "var(--ink-muted)"; stEl.textContent = zh ? "正在保存更改…" : "Saving changes…"; }
    try {
      const res = await fetch("/api/password/change", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ current: cur, ...(chgUser ? { username: user } : {}), ...(chgPass ? { new: p1, confirm: p2 } : {}) }), cache: "no-store" });
      const rawTxt = await res.text(); let data: any = {}; try { data = rawTxt ? JSON.parse(rawTxt) : {}; } catch (_) {}
      if (!res.ok || !data.ok) return err(data.error || (zh ? `保存失败（HTTP ${res.status}），请检查输入` : `Failed to update credentials (HTTP ${res.status})`));
      const nextU = data.username || (chgUser ? user : curUser); updateUserInfo(nextU);
      if (byId("account-success-user")) byId("account-success-user").textContent = nextU;
      ([["settings-cred-form", true], ["account-success-card", false]] as [string, boolean][]).forEach(([id, h]) => { const el = byId(id); if (el) { el.hidden = h; el.style.display = h ? "none" : ""; } });
      setTimeout(() => window.location.reload(), 2200);
    } catch (_) { err(zh ? "网络错误或无法确认结果，请尝试使用新凭据登录" : "Error updating credentials. Please try logging in with new credentials."); }
    finally { if (btnEl) btnEl.disabled = false; }
  };
  Object.assign(window, { fetchUserInfo, openSettingsDialog, openAccountDialog, togglePasswordVisibility, updatePasswordStrength, checkPasswordMatch });
  var STATE: Record<string, any> = { cloudMode: "other", otherAuthMode: "password", tcServers: [], tcPickedIndex: -1, csrfToken: "", token: null, logLevel: "ALL", allLogs: [], logStatus: "loading" };
  var NODES: any[] = [], STATUS: Record<string, any> = {}, BASE_SUB_URL = "", otherPrivateKey = "", otherCheckController: any = null, pendingNodeInstall: any = null;
