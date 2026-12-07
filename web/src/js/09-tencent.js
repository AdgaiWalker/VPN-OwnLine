  function initTencentPanel() {
    const $ = (id) => document.getElementById(id);
    const btn = $("btn-tc-read"), sidInp = $("tc-sid"), skeyInp = $("tc-skey"), status = $("tc-read-status");
    const credFields = $("tc-credential-fields"), tcGuide = $("tc-missing-guide");
    const setInvalid = (inp, inv) => {
      if (!inp || !inp.setAttribute) return;
      inp.setAttribute("aria-invalid", inv ? "true" : "false");
      if (inv) inp.setAttribute("aria-describedby", "tc-read-status tc-missing-guide");
      else if (inp.removeAttribute) inp.removeAttribute("aria-describedby");
    };
    const showGuide = (on) => { if (tcGuide) tcGuide.hidden = !on; if (!on) { setInvalid(sidInp, false); setInvalid(skeyInp, false); } };
    [sidInp, skeyInp].forEach((inp) => {
      if (inp && inp.addEventListener) inp.addEventListener("input", () => { showGuide(false); if (status && status.className === "small text-bad") status.textContent = ""; });
    });
    try { if (sessionStorage.getItem("ownline-tencent-credentials-collapsed") === "1") credFields.open = false; } catch (_) {}
    const keepOpen = () => { credFields.open = true; try { sessionStorage.removeItem("ownline-tencent-credentials-collapsed"); } catch (_) {} };
    if (!btn) return;

    btn.onclick = () => {
      const sid = (sidInp ? sidInp.value : "").trim(), skey = (skeyInp ? skeyInp.value : "").trim();
      const ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
      showGuide(false);
      if ((!sid || !skey) && !STATE.tencentConfigured) {
        keepOpen(); showGuide(true);
        if (ux) ux.recordTrigger("tc_subaccount_guide", "setup_server");
        const missing = !sid ? sidInp : skeyInp;
        setInvalid(missing, true);
        if (status) { status.className = "small text-bad"; status.textContent = "请填写 SecretId 与 SecretKey"; }
        if (missing && missing.focus) missing.focus();
        return;
      }
      btn.disabled = true;
      if (typeof STATE !== "undefined" && STATE) STATE.tcLookupBusy = true;
      if (status) { status.className = "small muted"; status.textContent = "正在读取轻量云实例列表..."; }
      STATE.tcServers = []; STATE.tcPickedIndex = -1;
      ["tc-srv-section", "tc-active-panel"].forEach((id) => { const el = $(id); if (el) { el.hidden = true; el.style.display = "none"; } });

      fetch(typeof safeUrl === "function" ? safeUrl("/api/tencent/instances") : "/api/tencent/instances", {
        method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": STATE.csrfToken },
        body: JSON.stringify({ secret_id: sid, secret_key: skey }),
      }).then((r) => { if (!r.ok) throw new Error("request failed"); return r.json(); }).then((d) => {
        if (typeof STATE !== "undefined" && STATE) STATE.tcLookupBusy = false;
        btn.disabled = false;
        if (d.error) {
          keepOpen(); showGuide(true);
          if (ux) { ux.setInfra("tc_api_error"); ux.recordTrigger("tc_subaccount_guide", "setup_server"); }
          if (status) { status.className = "small text-bad"; status.textContent = d.error; }
          return;
        }
        [sidInp, skeyInp].forEach((inp) => {
          if (!inp) return;
          inp.value = ""; inp.classList.remove("has-val");
          if (typeof OwnlineInputPin !== "undefined" && OwnlineInputPin) OwnlineInputPin.clearDirty(inp);
        });
        const srvs = d.instances || d.servers || [], hasInc = Boolean(d.incomplete_regions && d.incomplete_regions.length);
        if (hasInc) keepOpen();
        else { credFields.open = false; try { sessionStorage.setItem("ownline-tencent-credentials-collapsed", "1"); } catch (_) {} }
        STATE.tcServers = srvs;
        if (srvs.length) {
          renderTcServerList();
          if (srvs.length === 1 && !hasInc) {
            pickTcServer(0);
            if (status) status.textContent = "已定位唯一轻量云实例，请输入 SSH 密码或粘贴私钥测试连接。";
          } else if (status) {
            status.textContent = `已发现 ${srvs.length} 台轻量云实例，请选择目标主机。${hasInc ? " 部分地域读取未完成。" : ""}`;
          }
        } else if (status) {
          status.textContent = hasInc ? "部分地域读取未完成，未能确认实例列表。" : "未查询到可用的轻量云实例。";
        }
      }).catch(() => {
        if (typeof STATE !== "undefined" && STATE) STATE.tcLookupBusy = false;
        keepOpen(); btn.disabled = false; STATE.tcServers = [];
        ["tc-srv-section", "tc-active-panel"].forEach((id) => { const el = $(id); if (el) { el.hidden = true; el.style.display = "none"; } });
        if (status) { status.className = "small text-bad"; status.textContent = "读取实例失败，请检查网络连接与 API 凭据权限。"; }
      });
    };

    if (STATE.tencentConfigured && (!STATE.tcServers || !STATE.tcServers.length)) {
      setTimeout(() => { if (btn && !btn.disabled && btn.click) btn.click(); }, 300);
    }
  }

  function renderTcServerList() {
    const box = document.getElementById("tc-srvlist"), sec = document.getElementById("tc-srv-section");
    if (!box || !sec) return;
    if (!STATE.tcServers.length) { sec.hidden = true; sec.style.display = "none"; return; }
    sec.hidden = false; sec.style.display = "block";
    box.innerHTML = STATE.tcServers.map((s, i) => {
      const run = s.state === "RUNNING" || s.status === "RUNNING";
      const st = run ? " · <span class='text-ok'>运行中</span>" : ` · <span class='text-warn'>${esc(s.state || s.status || "未知")}</span>`;
      return `<button class='srvrow${STATE.tcPickedIndex === i ? " sel" : ""}' data-i='${i}' type='button'><span><b>${esc(s.name || s.ip || s.public_ip)}</b><small>${esc(s.ip || s.public_ip || "无公网 IP")} · ${esc(s.region_name || s.region || "未知地域")}${s.bundle ? " · " + esc(s.bundle) : ""}${st}</small></span><i class='chk'></i></button>`;
    }).join("");
    box.querySelectorAll(".srvrow").forEach((r) => { r.onclick = () => pickTcServer(parseInt(r.getAttribute("data-i"), 10)); });
  }

  function pickTcServer(idx) {
    const $ = (id) => document.getElementById(id), slot = $("tc-connection-slot"), fields = $("ssh-connection-fields");
    const clearCreds = () => ["other-credential", "other-passphrase"].forEach((id) => { if ($(id)) $(id).value = ""; });
    if (STATE.tcPickedIndex !== idx && fields && fields.parentElement === slot) {
      clearOtherSecret(); clearCreds();
      ["other-check-result", "node-install-confirm-box"].forEach((id) => { if ($(id)) { $(id).hidden = true; $(id).style.display = "none"; } });
      if ($("other-connection-slot")) $("other-connection-slot").appendChild(fields);
    }
    STATE.tcPickedIndex = idx;
    document.querySelectorAll("#tc-srvlist .srvrow").forEach((r) => r.classList.toggle("sel", parseInt(r.getAttribute("data-i"), 10) === idx));
    const panel = $("tc-active-panel"), warnBox = $("tc-warn"), report = $("tc-report"), s = STATE.tcServers[idx];
    if (panel) { panel.hidden = false; panel.style.display = "block"; }
    if (s && warnBox) {
      const isCn = ["北京", "广州", "上海", "南京", "成都", "深圳", "Beijing", "Guangzhou", "Shanghai", "Nanjing", "Chengdu", "Shenzhen"].some((c) => (s.region || "").includes(c));
      warnBox.hidden = !isCn; warnBox.style.display = isCn ? "block" : "none";
      if (isCn) warnBox.textContent = "该实例位于中国大陆境内，系统将自动识别为国内中转入口。";
      else warnBox.innerHTML = "";
    }
    const targetIp = s && (s.ip || s.public_ip);
    if (!targetIp) {
      if (report) { report.hidden = false; report.style.display = "block"; report.textContent = "该实例没有可用的公网 IP，请检查实例网络详情。"; }
      return;
    }
    clearOtherSecret(); clearCreds();
    if (slot && fields) slot.appendChild(fields);
    const address = $("other-ip");
    if (address) { address.value = targetIp; address.dispatchEvent(new Event("input", { bubbles: true })); }
    if (report) { report.hidden = true; report.style.display = "none"; }
    const cred = $("other-credential"), focusEl = (cred && !cred.disabled) ? cred : address;
    if (focusEl && focusEl.focus) focusEl.focus();
  }
