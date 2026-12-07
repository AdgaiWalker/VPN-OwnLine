  const _el = (id) => document.getElementById(id);
  const _show = (el, on, disp = "block") => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? disp : "none"; } };
  const _ux = () => (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) ? OwnlineUxTracker : null;

  function setOtherCheckBusy(busy) {
    ["other-ip", "other-credential", "other-passphrase"].forEach((id) => { const el = document.getElementById(id); if (el) el.disabled = busy; });
    const btn = document.getElementById("other-connect"), cancelBtn = document.getElementById("other-cancel-check");
    if (btn) btn.disabled = busy || !STATE.nodeCheckAvailable;
    if (cancelBtn) cancelBtn.hidden = !busy;
  }

  function safeUrl(path) {
    if (!path || typeof path !== "string") return path;
    const trimmed = path.trim();
    if (/^(?:javascript|data|vbscript):/i.test(trimmed)) return "";
    if (/^https?:\/\//i.test(trimmed)) return trimmed;
    if (typeof window !== "undefined" && window.location && window.location.origin && window.location.origin !== "null") {
      return (trimmed.charAt(0) === "/" ? window.location.origin : window.location.origin + "/") + trimmed;
    }
    return trimmed;
  }

  var resolveOtherFingerprint = null;

  function confirmOtherFingerprint(fingerprint) {
    const _el = (id) => document.getElementById(id), _show = (el, on) => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? "block" : "none"; } };
    const box = _el("other-fingerprint-box"), valEl = _el("other-fingerprint-value");
    const trustBtn = _el("other-trust-host"), rejectBtn = _el("other-reject-host");
    if (!box || !valEl || !trustBtn || !rejectBtn) {
      return Promise.resolve(typeof window !== "undefined" && typeof window.confirm === "function" ? window.confirm("首次连接此服务器，请确认目标 IP 无误后锁定服务器指纹：\n\n" + fingerprint) : false);
    }
    valEl.textContent = fingerprint;
    _show(box, true);
    trustBtn.focus();
    return new Promise((resolve) => {
      const done = (accepted) => {
        resolveOtherFingerprint = null;
        _show(box, false);
        valEl.textContent = "";
        trustBtn.onclick = rejectBtn.onclick = null;
        resolve(accepted);
      };
      resolveOtherFingerprint = done;
      trustBtn.onclick = () => done(true);
      rejectBtn.onclick = () => done(false);
    });
  }

  function clearOtherSecret() {
    const _el = (id) => document.getElementById(id), _show = (el, on) => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? "block" : "none"; } };
    otherPrivateKey = "";
    if (resolveOtherFingerprint) resolveOtherFingerprint(false);
    if (otherCheckController) {
      otherCheckController.abort();
      if (_el("other-connect-status")) _el("other-connect-status").textContent = "已取消连接检查。";
    }
    otherCheckController = null;
    setOtherCheckBusy(false);
    if (_el("other-key-status")) _el("other-key-status").textContent = "";
    if (_el("other-passphrase")) _el("other-passphrase").value = "";
    if (_el("other-passphrase-wrap")) _el("other-passphrase-wrap").hidden = true;
    _show(_el("node-install-confirm-box"), false);
    pendingNodeInstall = null;
  }

  function esc(s) {
    return !s ? "" : String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");
  }

  function setupInputHighlights() {
    document.querySelectorAll("input, textarea").forEach((inp) => {
      const check = () => inp.classList.toggle("has-val", Boolean(inp.value && inp.value.trim()));
      inp.addEventListener("input", check);
      inp.addEventListener("change", check);
      check();
    });
  }

  var dashboardScrollY = 0;

  function switchScene(sceneName) {
    const _el = (id) => document.getElementById(id), _show = (el, on) => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? "block" : "none"; } };
    const vDash = _el("view-dashboard"), vSetup = _el("view-setup"), secLogs = _el("section-logs");
    if (!vDash || !vSetup) return;
    const applySwitch = () => {
      if (sceneName === "setup") {
        dashboardScrollY = window.scrollY || 0;
        _show(vDash, false); _show(vSetup, true); _show(secLogs, false);
        window.scrollTo({ top: 0, behavior: "auto" });
        if (_el("setup-title")) _el("setup-title").focus({ preventScroll: true });
      } else {
        clearOtherSecret();
        if (typeof resetSecretToggles === "function") resetSecretToggles(document);
        ["tc-sid", "tc-skey", "other-credential", "other-passphrase"].forEach((id) => {
          const inp = _el(id); if (inp) { inp.value = ""; inp.classList.remove("has-val"); }
        });
        _show(vSetup, false); _show(vDash, true);
        if (secLogs) { secLogs.hidden = false; secLogs.style.display = ""; }
        refreshState(); fetchLogs();
        if (_el("btn-enter-setup")) _el("btn-enter-setup").focus({ preventScroll: true });
        window.scrollTo({ top: dashboardScrollY, behavior: "auto" });
      }
    };
    const reduce = typeof window !== "undefined" && window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (typeof document.startViewTransition === "function" && !reduce) {
      try { document.startViewTransition({ update: applySwitch, types: [sceneName === "setup" ? "forward" : "backward"] }); }
      catch (_) { document.startViewTransition(applySwitch); }
    } else applySwitch();
  }

  function initSceneRouter() {
    window.switchScene = switchScene;
    const triggerActionSetup = (intentOrLead) => {
      const zh = typeof isZh === "function" ? isZh() : true;
      const map = {
        connect: zh ? "尚未接入服务器，填入服务器地址与密码即可连上。" : "No server connected yet. Enter your server IP and password to connect.",
        copy: zh ? "尚未生成连接链接，先接入一台服务器即可自动生成。" : "Connect a server first to generate your subscription link.",
        qr: zh ? "尚未生成连接二维码，先接入一台服务器即可扫码连接。" : "Connect a server first to generate your QR code.",
      };
      if (_ux()) { _ux().startEpisode("setup_server", { default_attempt: "ssh_direct" }); _ux().recordTrigger("zero_node_redirect", "setup_server"); }
      switchScene("setup");
      const lead = _el("setup-contextual-lead"), ipEl = _el("other-ip");
      if (lead) { lead.textContent = map[intentOrLead] || intentOrLead || map.connect; lead.hidden = false; }
      if (ipEl && typeof ipEl.focus === "function") setTimeout(() => ipEl.focus({ preventScroll: true }), 40);
    };
    window.ownlineStartGuidedSetup = window.ownlineTriggerActionSetup = triggerActionSetup;
    if (_el("btn-enter-setup")) _el("btn-enter-setup").onclick = () => {
      const lead = _el("setup-contextual-lead"); if (lead) { lead.textContent = ""; lead.hidden = true; }
      if (_ux()) _ux().startEpisode("setup_server", { default_attempt: "ssh_direct" });
      switchScene("setup");
    };
    if (_el("btn-cancel-setup")) _el("btn-cancel-setup").onclick = () => {
      if (_ux()) _ux().finishEpisode("cancelled");
      switchScene("dashboard");
    };
  }

  function initCloudParallelSwitch() {
    const tabTc = _el("tab-tc"), tabOther = _el("tab-other"), tabRev = _el("tab-btn-reverse-join"), tabSsh = _el("tab-btn-ssh-direct");
    const panelTc = _el("panel-tc"), panelOther = _el("panel-other"), boxRev = _el("box-reverse-join"), boxSsh = _el("box-ssh-direct");
    const setTab = (active) => [tabRev, tabSsh, tabTc].forEach((t) => {
      if (!t) return;
      const on = t === active;
      t.classList.toggle("active", on);
      t.setAttribute("aria-pressed", String(on));
    });
    if (tabRev) tabRev.onclick = () => {
      if (_ux()) _ux().noteModeSwitch();
      setTab(tabRev); _show(panelTc, false); _show(panelOther, true); _show(boxRev, true); _show(boxSsh, false);
    };
    if (tabSsh) tabSsh.onclick = () => {
      if (_ux()) _ux().noteModeSwitch();
      const fields = _el("ssh-connection-fields"), slot = _el("other-connection-slot");
      if (fields && slot && fields.parentElement !== slot) {
        clearOtherSecret();
        ["other-credential", "other-passphrase"].forEach((id) => { if (_el(id)) _el(id).value = ""; });
        slot.appendChild(fields);
      }
      STATE.cloudMode = "other";
      setTab(tabSsh); _show(panelTc, false); _show(panelOther, true); _show(boxSsh, true); _show(boxRev, false);
    };
    if (tabTc) tabTc.onclick = () => {
      if (_ux()) _ux().noteModeSwitch();
      STATE.cloudMode = "tc";
      setTab(tabTc); _show(panelTc, true); _show(panelOther, false);
    };
    if (tabOther) tabOther.onclick = () => { if (tabSsh) tabSsh.click(); };
  }

  function initReverseJoin() {
    const btnGen = _el("btn-gen-reverse-join"), cmdBox = _el("reverse-join-cmd-box"), cmdText = _el("reverse-join-cmd-text");
    const btnCopy = _el("btn-copy-reverse-join"), copyStatus = _el("reverse-join-copy-status"), errBox = _el("reverse-join-error");
    if (btnGen) btnGen.onclick = async () => {
      btnGen.disabled = true; _show(errBox, false); if (errBox) errBox.textContent = "";
      const zh = typeof isZh === "function" ? isZh() : true, orig = btnGen.textContent;
      btnGen.textContent = zh ? "正在生成..." : "Generating...";
      try {
        const res = await fetch(typeof safeUrl === "function" ? safeUrl("/api/node/join-token") : "/api/node/join-token", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ role: "auto" }) });
        const data = await res.json();
        if (data && data.ok && data.command) {
          if (cmdText) cmdText.textContent = data.command;
          _show(cmdBox, true);
          if (copyStatus) copyStatus.textContent = "";
        } else if (errBox) {
          errBox.textContent = (zh ? "生成接入命令失败：" : "Failed to generate command: ") + (data && data.error ? data.error : (zh ? "未知错误" : "Unknown error"));
          _show(errBox, true);
        }
      } catch (_) {
        if (errBox) { errBox.textContent = zh ? "请求生成命令失败，请检查网络或登录状态。" : "Request failed, please check connection."; _show(errBox, true); }
      } finally { btnGen.disabled = false; btnGen.textContent = orig; }
    };
    if (btnCopy && cmdText) btnCopy.onclick = async () => {
      const text = cmdText.textContent || ""; if (!text) return;
      const zh = typeof isZh === "function" ? isZh() : true;
      const ok = typeof copySetupText === "function" ? await copySetupText(text) : false;
      if (copyStatus) {
        copyStatus.textContent = ok ? (zh ? "已复制到剪贴板！" : "Copied to clipboard!") : (zh ? "复制失败，请手动选中复制。" : "Copy failed, please copy manually.");
        if (ok) setTimeout(() => { if (copyStatus) copyStatus.textContent = ""; }, 3000);
      }
    };
  }

  function setupAiPrompt() {
    const bind = (btnId, preId, kind) => {
      const btn = _el(btnId), pre = _el(preId);
      if (!btn || !pre) return;
      btn.onclick = async () => {
        const raw = pre.textContent || "";
        const text = kind
          ? (typeof compileOwnlineAiBrief === "function" ? compileOwnlineAiBrief(kind, { surface: "dashboard", basePrompt: raw }) : raw)
          : (typeof sanitizeAiPromptText === "function" ? sanitizeAiPromptText(raw) : raw);
        const zh = typeof isZh === "function" ? isZh() : true, orig = btn.textContent;
        const copied = await copySetupText(text);
        if (copied && _ux()) _ux().recordTrigger("ai_prompt_copied", "setup_server");
        btn.textContent = copied ? (zh ? "已复制" : "Copied") : (zh ? "复制失败" : "Copy failed");
        setTimeout(() => { btn.textContent = orig; }, 2500);
      };
    };
    bind("btn-copy-ai-prompt", "ai-prompt-text", "tc_subaccount");
    bind("btn-copy-ssh-ai-prompt", "ai-ssh-prompt-text", "");
    bind("btn-copy-user-ai-prompt", "user-ai-cloud-prompt", "cloud_general");
  }

  function initInstallCopy() {
    document.querySelectorAll(".install-guide").forEach((guide) => {
      const btn = guide.querySelector(".copy-install-command"), status = guide.querySelector(".copy-install-status"), code = guide.querySelector("code");
      btn.onclick = () => {
        if (!navigator.clipboard || !navigator.clipboard.writeText) { status.textContent = "无法自动复制，请手动选择复制。"; return; }
        navigator.clipboard.writeText(code.textContent).then(() => { status.textContent = "已复制"; }).catch(() => { status.textContent = "复制失败，请手动选择复制。"; });
      };
    });
  }

  function initOtherConnection() {
    const _el = (id) => document.getElementById(id), _show = (el, on) => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? "block" : "none"; } };
    const _ux = () => (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) ? OwnlineUxTracker : null;
    const ipInput = _el("other-ip"), input = _el("other-credential"), passInput = _el("other-passphrase"), passWrap = _el("other-passphrase-wrap");
    const button = _el("other-connect"), keyStatus = _el("other-key-status"), note = _el("other-connect-status");
    const resultBox = _el("other-check-result"), confirmBox = _el("node-install-confirm-box"), btnSubmit = _el("btn-submit-addnode"), submitStatus = _el("addnode-submit-status");
    if (!ipInput || !input || !button) return;

    const fieldError = (id, msg) => {
      const f = _el(id);
      if (f) f.setAttribute("aria-invalid", "true");
      if (note && note.style) note.style.color = "var(--bad, #dc2626)";
      if (note) note.textContent = msg;
      if (f && typeof f.focus === "function") f.focus();
    };
    ["other-ip", "other-credential", "other-passphrase"].forEach((id) => { const f = _el(id); if (f) f.addEventListener("input", () => f.removeAttribute("aria-invalid")); });

    const hideMissingGuide = () => { const mg = _el("setup-missing-guide"); if (mg) { mg.hidden = true; mg.innerHTML = ""; } };
    function renderMissingGuide(kind) {
      const mg = _el("setup-missing-guide"); if (!mg) return;
      const zh = typeof isZh === "function" ? isZh() : true;
      const cfg = {
        missing_ip: [
          zh ? "还没有服务器，或没找到公网 IP？" : "Missing a server or public IP?",
          zh ? "可查看推荐服务器，或复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi）带你选购并查找公网 IPv4。" : "View recommended servers or copy a prompt for your AI to locate your public IPv4.",
          "我准备搭建个人加密网络工具 OwnLine，需要准备一台海外云服务器（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请帮我对比购买渠道，或一步步指引我在云控制台实例详情页找到公网 IPv4 地址。",
          `<button type="button" class="quiet-inline-link" id="btn-missing-open-guide">${zh ? "查看服务器推荐 →" : "Server Guide →"}</button><button type="button" class="quiet-inline-link" id="btn-missing-switch-tc">${zh ? "从腾讯云读取 →" : "Tencent Cloud →"}</button>`,
        ],
        missing_pwd: [
          zh ? "缺少登录密码？" : "Missing server password?",
          zh ? "在云控制台实例页面点击「重置密码」即可设置新密码；也可复制提示词让你的 AI 一步步带你操作。" : "Reset the password in your cloud console, or copy this prompt for your AI.",
          "我有一台云服务器，需要获取或重置它的 SSH 登录密码以便接入 OwnLine。请一步步指导我在云控制台找到「重置实例密码」并重启生效（请勿让我在聊天窗口发送新密码明文）。", "",
        ],
        firewall: [
          zh ? "端口未连通 · 需要放行云防火墙" : "Port unreachable · Open cloud firewall",
          zh ? "建议在云后台安全组 / 防火墙放行 22、80/TCP、8443/TCP 与 443(TCP/UDP)。可复制提示词发给你的 AI 代为指导。" : "Allow ports 22, 80/TCP, 8443/TCP, and 443(TCP/UDP) in your cloud firewall.",
          "我的云服务器无法通过 SSH 连通，或者尚未放行必要端口。请指导我在云厂商控制台的「防火墙 / 安全组」中添加入站放行规则：22/TCP、80/TCP、8443/TCP、443/TCP、443/UDP。", "",
        ],
        auth: [
          zh ? "密码未通过验证" : "Authentication failed",
          zh ? "如果忘记了初始密码，可以在云后台重置，或复制提示词发给你的 AI 带你完成重置。" : "Reset your root/ubuntu password in the cloud console, or ask your AI for step-by-step help.",
          "我的云服务器 SSH 登录提示密码错误。请指导我在云控制台重置实例密码（Ubuntu / Debian），并提醒我如果是 Ubuntu 镜像默认用户名可能是 ubuntu（请勿索要我的密码明文）。", "",
        ],
      }[kind];
      if (!cfg) return;
      const [title, desc, promptText, extraHtml] = cfg;
      if (_ux()) {
        const trigMap = { missing_ip: "missing_host_guide", missing_pwd: "missing_pwd_guide", firewall: "firewall_guide", auth: "auth_guide" };
        if (trigMap[kind]) _ux().recordTrigger(trigMap[kind], "setup_server");
        if (kind === "firewall") _ux().setInfra("ssh_timeout");
        else if (kind === "auth") _ux().setInfra("ssh_auth_failed");
      }
      mg.innerHTML = `<b>${esc(title)}</b><span>${esc(desc)}</span><div class="missing-item-actions"><button type="button" class="btn tiny" id="btn-missing-copy-ai">${zh ? "复制提示词发给我的 AI" : "Copy Prompt for My AI"}</button>${extraHtml}</div>`;
      mg.hidden = false;
      const copyBtn = _el("btn-missing-copy-ai");
      if (copyBtn) copyBtn.onclick = async () => {
        const portSpec = typeof parseSSHAddressSpec === "function" && ipInput ? parseSSHAddressSpec(ipInput.value).port : 22;
        const compiled = typeof compileOwnlineAiBrief === "function" ? compileOwnlineAiBrief(kind, { surface: "dashboard", basePrompt: promptText, sshPort: portSpec }) : promptText;
        const ok = typeof copySetupText === "function" ? await copySetupText(compiled) : false;
        if (ok && _ux()) _ux().recordTrigger("ai_prompt_copied", "setup_server");
        copyBtn.textContent = ok ? (zh ? "已复制" : "Copied") : (zh ? "复制失败" : "Copy failed");
      };
      if (_el("btn-missing-open-guide")) _el("btn-missing-open-guide").onclick = () => {
        if (_el("setup-onboarding-drawer")) _el("setup-onboarding-drawer").hidden = false;
        const g = _el("panel-onboarding-guide");
        if (g) { g.open = true; if (typeof g.scrollIntoView === "function") g.scrollIntoView({ behavior: "smooth", block: "nearest" }); }
      };
      if (_el("btn-missing-switch-tc")) _el("btn-missing-switch-tc").onclick = () => { if (_el("tab-tc")) _el("tab-tc").click(); };
    }

    const invalidateCheck = () => {
      hideMissingGuide(); _show(resultBox, false); _show(confirmBox, false); pendingNodeInstall = null;
      if (note && note.style) note.style.color = "";
      if (note && !otherCheckController && STATE.nodeCheckAvailable) note.textContent = "";
    };
    ["other-ip", "other-passphrase"].forEach((id) => { if (_el(id)) _el(id).addEventListener("input", invalidateCheck); });
    if (_el("other-cancel-check")) _el("other-cancel-check").onclick = () => {
      const c = otherCheckController; otherCheckController = null; if (c) c.abort();
      setOtherCheckBusy(false);
      const zh = typeof isZh === "function" ? isZh() : true;
      if (note && note.style) note.style.color = "";
      if (note) note.textContent = zh ? "已取消连接检查。" : "Connection check cancelled.";
    };
    bindSSHKeyPaste(input, (key) => {
      otherPrivateKey = key; input.removeAttribute("aria-invalid");
      if (keyStatus) keyStatus.textContent = key ? "已粘贴 SSH 私钥" : "";
      if (passWrap) {
        const needPass = Boolean(key && typeof isSSHPrivateKeyEncrypted === "function" && isSSHPrivateKeyEncrypted(key));
        passWrap.hidden = !needPass;
        if (needPass && _ux()) _ux().recordTrigger("encrypted_key_passphrase", "setup_server");
        if (!needPass && passInput) passInput.value = "";
      }
      invalidateCheck();
    });

    button.onclick = async () => {
      if (otherCheckController || !STATE.nodeCheckAvailable) return;
      const zh = typeof isZh === "function" ? isZh() : true;
      ["other-ip", "other-credential", "other-passphrase"].forEach((id) => { if (_el(id)) _el(id).removeAttribute("aria-invalid"); });
      const rawHost = String(ipInput.value || "").trim(), passphrase = passInput ? passInput.value : "", password = input.value;
      if (!rawHost) { fieldError("other-ip", zh ? "请填写服务器公网 IP。" : "Enter the server public IP."); renderMissingGuide("missing_ip"); return; }
      const spec = typeof parseSSHAddressSpec === "function" ? parseSSHAddressSpec(rawHost) : { host: rawHost, username: "root", port: 22, explicitUser: false, explicitPort: false, validPort: true, normalized: rawHost };
      if (!spec.validPort) { fieldError("other-ip", zh ? "SSH 端口须为 1–65535 的整数。" : "SSH port must be an integer from 1 to 65535."); return; }
      if (!spec.host) { fieldError("other-ip", zh ? "请填写有效的服务器公网 IP 或域名。" : "Enter a valid public IPv4 or hostname."); renderMissingGuide("missing_ip"); return; }
      ipInput.value = spec.normalized || spec.host;
      const host = spec.host;
      if (!password && !otherPrivateKey) { fieldError("other-credential", zh ? "请输入服务器密码，或粘贴完整的 SSH 私钥。" : "Enter the server password or paste the complete SSH private key."); renderMissingGuide("missing_pwd"); return; }
      if (!otherPrivateKey && hasSSHPrivateKeyHeader(password)) { fieldError("other-credential", zh ? "请粘贴完整的 SSH 私钥。" : "Paste the complete SSH private key."); return; }
      hideMissingGuide();
      const body = { host, username: spec.username, ssh_port: spec.port, auto_user: !spec.explicitUser, password, private_key: otherPrivateKey, passphrase: otherPrivateKey ? passphrase : "" };
      otherCheckController = new AbortController();
      const controller = otherCheckController;
      setOtherCheckBusy(true); _show(resultBox, false);
      if (note && note.style) note.style.color = "";
      if (note) note.textContent = "正在只读检测服务器连接...";
      const requestCheck = async () => {
        if (_ux()) _ux().beginNetWait();
        try {
          const r = await fetch(typeof safeUrl === "function" ? safeUrl("/api/node/check") : "/api/node/check", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal: controller.signal });
          return r.json();
        } finally { if (_ux()) _ux().endNetWait(); }
      };
      try {
        if (_ux()) _ux().startEpisode("setup_server", { default_attempt: STATE.cloudMode === "tc" ? "tencent_api" : "ssh_direct" });
        let data = await requestCheck();
        if (controller.signal.aborted) return;
        if (data.code === "HOST_KEY_CONFIRMATION" && /^SHA256:[A-Za-z0-9+/]{43}$/.test(data.fingerprint || "")) {
          const vSetup = _el("view-setup");
          if (vSetup && vSetup.style.display !== "block") return;
          if (note) note.textContent = zh ? "首次连接，请确认并锁定服务器指纹。" : "First connection: confirm and pin host fingerprint.";
          const trusted = await confirmOtherFingerprint(data.fingerprint);
          if (controller.signal.aborted || !trusted) {
            if (_ux()) _ux().finishEpisode("cancelled", { redline: "ssh_fingerprint", infra_code: "host_key_untrusted" });
            if (note) note.textContent = zh ? "未确认服务器指纹，已停止连接。" : "Host fingerprint not confirmed; connection stopped.";
            return;
          }
          if (note) note.textContent = zh ? "正在只读检测服务器连接..." : "Checking server connection...";
          body.fingerprint = data.fingerprint;
          data = await requestCheck();
          if (controller.signal.aborted) return;
        }
        if (!data.ok || !data.result) {
          let msg = data.message || "连接检测未完成，请稍后重试。";
          if (data.code === "INVALID_KEY" && otherPrivateKey && passWrap) {
            passWrap.hidden = false;
            if (_ux()) { _ux().setInfra("invalid_key"); _ux().recordTrigger("encrypted_key_passphrase", "setup_server"); }
            if (passInput && typeof passInput.focus === "function") passInput.focus();
          } else if (/permission denied|auth|password/i.test(msg)) {
            msg = "认证失败：SSH 密码或密钥不正确。"; renderMissingGuide("auth");
            if (typeof autoFixOffer === "function") autoFixOffer(host);
          } else if (/timed out|connection timed out|timeout|port 22/i.test(msg)) {
            msg = "连接超时：SSH 端口不可达，请检查云防火墙或安全组。"; renderMissingGuide("firewall");
          } else if (/no route to host|network unreachable/i.test(msg)) {
            msg = "网络不可达：请检查公网 IP 或确认实例已开机。"; renderMissingGuide("firewall");
          }
          if (note && note.style) note.style.color = "var(--bad, #dc2626)";
          if (note) note.textContent = msg;
          return;
        }
        if (_ux()) _ux().finishEpisode("direct_hit");
        const item = data.result, hasPriv = !!(item.root || item.sudo_nopasswd);
        const privLabel = item.root ? "root" : (item.sudo_nopasswd ? `sudo 提权 (${item.username || spec.username})` : "无提权权限");
        const serviceNote = item.existing_singbox ? "检测到已有 sing-box 服务，未作改动。" : (!hasPriv || item.singbox_service === "unknown") ? "未能确认服务状态，尚未安装。" : "未检测到已有 sing-box，尚未安装。";
        if (resultBox) {
          resultBox.textContent = `连接检测通过 · ${item.os || "未知系统"} ${item.version || ""} · ${item.architecture || "未知架构"} · ${privLabel}。${serviceNote} ${item.message || ""}`;
          _show(resultBox, true);
        }
        if (note && note.style) note.style.color = "";
        if (note) note.textContent = "只读检测已完成。";
        input.value = ""; if (passInput) passInput.value = ""; if (passWrap) passWrap.hidden = true;
        otherPrivateKey = ""; if (keyStatus) keyStatus.textContent = "";
        if (typeof resetSecretToggles === "function") resetSecretToggles(document);
        if (confirmBox && item.ready_for_install === true && /^[a-f0-9]{64}$/.test(data.check_ticket || "")) {
          pendingNodeInstall = { ticket: data.check_ticket, host };
          _show(confirmBox, true);
        }
      } catch (error) {
        if (error.name !== "AbortError") {
          if (note && note.style) note.style.color = "var(--bad, #dc2626)";
          if (note) note.textContent = "连接检测未完成，请检查网络后重试。";
        }
      } finally {
        body.password = body.private_key = body.passphrase = "";
        if (otherCheckController === controller) { otherCheckController = null; setOtherCheckBusy(false); }
      }
    };

    if (btnSubmit) btnSubmit.onclick = async () => {
      if (!pendingNodeInstall) { if (submitStatus) submitStatus.textContent = "请先通过服务器连接检测。"; return; }
      btnSubmit.disabled = true;
      if (submitStatus) submitStatus.textContent = "正在启动安装任务...";
      try {
        const res = await fetch(typeof safeUrl === "function" ? safeUrl("/api/addnode") : "/api/addnode", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ check_ticket: pendingNodeInstall.ticket, port: 443, name: "节点-" + (pendingNodeInstall.host || "new"), role: "auto" }),
        });
        const resData = await res.json();
        if (!resData.ok || !resData.job) {
          if (submitStatus) submitStatus.textContent = "安装任务被拒绝：" + (resData.error || "未知错误");
          btnSubmit.disabled = false;
          return;
        }
        pendingNodeInstall = null;
        try { localStorage.setItem("sb_job", resData.job); } catch (_) {}
        _show(confirmBox, false); _show(resultBox, false); btnSubmit.disabled = false;
        if (submitStatus) submitStatus.textContent = "";
        switchScene("dashboard");
        initInstallProgress();
      } catch (_) {
        if (submitStatus) submitStatus.textContent = "启动安装时发生网络错误。";
        btnSubmit.disabled = false;
      }
    };
  }

  function initInstallProgress() {
    const _el = (id) => document.getElementById(id), _show = (el, on) => { if (el) { el.hidden = !on; if (el.style) el.style.display = on ? "block" : "none"; } };
    let id = "";
    try { id = localStorage.getItem("sb_job") || ""; } catch (_) {}
    if (!/^[a-f0-9]{12}$/.test(id)) return;
    const box = _el("install-task"), title = _el("install-task-title"), message = _el("install-task-message");
    const refresh = _el("install-task-refresh"), dismiss = _el("install-task-dismiss");
    let timer = null, stopped = false, loading = false;
    const cleanupVis = () => { if (typeof document !== "undefined" && typeof document.removeEventListener === "function") document.removeEventListener("visibilitychange", onVis); };
    const onVis = () => { if (!stopped && typeof document !== "undefined" && document.visibilityState === "visible") { if (timer) clearTimeout(timer); update(); } };
    if (typeof document !== "undefined" && typeof document.addEventListener === "function") document.addEventListener("visibilitychange", onVis);
    _show(box, true);
    if (typeof window !== "undefined" && typeof window.ownlineSyncSceneState === "function") window.ownlineSyncSceneState();
    async function update() {
      if (stopped || loading) return;
      loading = true; refresh.disabled = true; dismiss.disabled = true;
      const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), 12000);
      try {
        const rawJobUrl = "/api/node/job?id=" + encodeURIComponent(id);
        const response = await fetch(typeof safeUrl === "function" ? safeUrl(rawJobUrl) : rawJobUrl, { cache: "no-store", signal: controller.signal });
        if (!response.ok) throw new Error("unknown");
        const job = await response.json();
        if (!job.ok) throw new Error("unknown");
        if (job.state === "queued" || job.state === "running") {
          const labels = ["准备环境", "连接目标服务器", "正在下载并安装", "启动节点服务", "校验端口连通性"];
          const step = Number.isInteger(job.step) && job.step >= 0 && job.step <= 4 ? job.step : 0;
          title.textContent = "正在安装节点"; message.textContent = labels[step] + "。离开此页面不会中断后台任务。";
          timer = setTimeout(update, (typeof document !== "undefined" && document.visibilityState === "hidden") ? 15000 : 5000);
        } else if (job.state === "done") {
          cleanupVis();
          title.textContent = job.health === "ok" ? "安装与验收已完成" : "安装任务已结束";
          const baseMsg = job.health === "ok" ? "节点已通过连通性校验，可在主面板导入订阅。" : "节点尚未确认连通，请检查服务器防火墙与运行状态。";
          if (job.health === "ok" && job.delivery && job.delivery.kind === "standalone" && job.delivery.dashboard_url) {
            const d = job.delivery;
            const sr = (d.deep_links && d.deep_links.shadowrocket) ? `<a href="${esc(d.deep_links.shadowrocket)}" class="btn tiny primary">一键导入小火箭</a>` : "";
            const cl = (d.deep_links && d.deep_links.clash) ? `<a href="${esc(d.deep_links.clash)}" class="btn tiny primary">一键导入 Clash</a>` : "";
            message.textContent = `${baseMsg} (专属后台: ${d.dashboard_url})`;
            message.innerHTML = `${baseMsg}<div class="delivery-inline-card"><div><strong>专属后台：</strong><a href="${esc(d.dashboard_url)}" target="_blank" rel="noopener">${esc(d.dashboard_url)}</a></div><div><strong>初始账号：</strong><code>${esc(d.username || "admin")}</code> ｜ <strong>初始密码：</strong><code>${esc(d.temp_password || "已预设")}</code></div>${(sr || cl) ? `<div class="delivery-inline-actions">${sr}${cl}</div>` : ""}</div>`;
          } else message.textContent = baseMsg;
          dismiss.disabled = false;
          if (typeof refreshState === "function") refreshState();
        } else if (job.state === "error") {
          cleanupVis(); title.textContent = "安装未完成";
          const d = job.error || "";
          message.textContent = /timeout|timed out|fetch|curl|download/i.test(d) ? "下载核心依赖超时，请检查目标服务器外网网络连通性。"
            : /lock|dpkg|apt/i.test(d) ? "目标服务器软件包管理器被后台占用，请稍后再试。"
            : /port|443|bind/i.test(d) ? "端口冲突：目标服务器 443 端口可能已被占用。"
            : d ? ("安装未完成：" + d) : "请先检查目标服务器状态后再重试。";
          dismiss.disabled = false;
        } else throw new Error("unknown");
      } catch (_) {
        title.textContent = "安装状态未知";
        message.textContent = "后台任务可能仍在运行，关闭提示不会停止后台任务。";
        dismiss.disabled = false;
      } finally { clearTimeout(timeout); loading = false; refresh.disabled = false; }
    }
    refresh.onclick = () => { if (timer) clearTimeout(timer); update(); };
    dismiss.onclick = () => {
      stopped = true; cleanupVis(); if (timer) clearTimeout(timer);
      try { if (localStorage.getItem("sb_job") === id) localStorage.removeItem("sb_job"); } catch (_) {}
      _show(box, false);
      if (typeof window !== "undefined" && typeof window.ownlineSyncSceneState === "function") window.ownlineSyncSceneState();
    };
    update();
  }
