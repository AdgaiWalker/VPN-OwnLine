  function healthText(h) { return { port: "端口关闭", tls: "服务停止", proxy: "代理未就绪", isp_leak: "住宅出口泄漏", role_mismatch: "机房不符", landing: "落地不可达", blocked: "疑似被墙阻断", timeout: "检测超时", unknown: "未验证" }[h] || "状态未知"; }
  function paintStatus() {
    var total = NODES.length, badCount = 0, okCount = 0, zh = typeof isZh === "function" ? isZh() : true;
    var fail = zh ? { port: "端口关闭 · 阻断", tls: "服务未响应", isp_leak: "住宅出口泄漏 · 仍为机房 IP", proxy: "代理出网失败" } : { port: "Port Blocked", tls: "No Response", isp_leak: "ISP Egress Leak", proxy: "Proxy Egress Failed" };
    var setCls = (el, c) => { if (el && el.className !== c) el.className = c; };
    var setTxt = (el, t) => { if (el && (el.dataset?.sig || el.textContent !== t)) { el.textContent = t; if (el.dataset) delete el.dataset.sig; } };
    var setHtml = (el, h) => { if (el && (el.dataset ? el.dataset.sig !== h : el.innerHTML !== h)) { el.innerHTML = h; if (el.dataset) el.dataset.sig = h; } };
    NODES.forEach((n, i) => {
      var d = document.getElementById("d" + i), s = document.getElementById("s" + i), st = STATUS[n.name];
      if (st?.ok === false) { badCount++; setCls(d, "dot bad"); return setTxt(s, fail[st.reason] || (zh ? "连接失败" : "Connection Failed")); }
      if (st?.cn_ok === false) { badCount++; setCls(d, "dot bad"); return setTxt(s, zh ? "国内直连不通 · 疑似被墙" : "Blocked in China"); }
      if (st?.ok === true || (!STATUS._unavailable && n.health === "ok")) {
        okCount++; setCls(d, "dot ok");
        var rawMs = st ? (st.cn_ms ?? st.ms ?? st.cn_latency ?? st.latency ?? null) : null, msNum = rawMs != null ? (Math.round(Number(rawMs)) || 0) : null;
        var cls = msNum != null ? (msNum <= 200 ? "fast" : (msNum <= 350 ? "medium" : "slow")) : "fast", pingHtml = `<span class="ping-pill fast">${zh ? "正常" : "OK"}</span>`;
        if (msNum != null) {
          var isSelf = Boolean(st?.self_probe), lbl = msNum + (isSelf ? (zh ? "ms (探针本机)" : "ms (local probe)") : "ms");
          var tip = isSelf ? (zh ? "当前节点为系统国内探测基准锚点" : "Active domestic vantage anchor for latency measurement") : (st?.vantage ? (zh ? `经 [${st.vantage}] 观测基准机房测得骨干物理延迟` : `Probed via [${st.vantage}] backbone`) : "");
          if (typeof LOCAL_DEVICE_PING !== "undefined" && LOCAL_DEVICE_PING?.ms > 220) tip += (tip ? "\n" : "") + (zh ? `当前本机网络/WiFi延迟偏高 (${LOCAL_DEVICE_PING.ms}ms)，节点骨干正常。` : `Local network latency high (${LOCAL_DEVICE_PING.ms}ms), node backbone normal.`);
          pingHtml = `<span class="ping-pill ${cls}"${tip ? ` title="${esc(tip)}"` : ""}>${lbl}</span>`;
        }
        var exitIp = st?.exit_ip || n.exit_ip, exitNotice = (n.role !== "relay" && exitIp && exitIp !== n.host && exitIp !== n.ip) ? ((zh ? " · 出口 " : " · Egress ") + esc(exitIp)) : "";
        return setHtml(s, pingHtml + exitNotice);
      }
      var h = STATUS._unavailable ? "unknown" : n.health;
      if (h && h !== "unknown") { badCount++; setCls(d, "dot bad"); return setTxt(s, healthText(h)); }
      setCls(d, "dot"); setTxt(s, n.source === "external" ? (zh ? "外部节点（未验证）" : "External Node (Unverified)") : (zh ? "未验证" : "Unverified"));
    });
    var pill = document.getElementById("status-pill"), pillText = document.getElementById("status-text");
    if (pill && pillText) {
      var [pCls, pTxt] = total === 0 ? ["pill-preview", zh ? "未连接节点" : "No Nodes Connected"] : STATUS._unavailable ? ["pill-preview warn", zh ? "探活数据不可用 · 可手动测速" : "Probe data unavailable · Run Speedtest"] : badCount > 0 ? ["pill-preview warn", zh ? `${badCount} 个节点异常` : `${badCount} ${badCount > 1 ? "Nodes Degraded" : "Node Degraded"}`] : okCount === total ? ["pill-preview ok", zh ? "运行正常" : "All Nodes Operational"] : ["pill-preview", zh ? `${total - okCount} 个节点待验证` : `${total - okCount} Nodes Unverified`];
      setCls(pill, pCls); if (pillText.textContent !== pTxt) pillText.textContent = pTxt;
    }
    if (typeof updateContextualAwakening === "function") updateContextualAwakening(NODES, STATUS);
    if (typeof window !== "undefined" && typeof window.ownlineSyncSceneState === "function") window.ownlineSyncSceneState();
  }
  function deriveNodeState(n, nodes, status, qMap, zh) {
    var host = n.host || n.ip, list = nodes || [], st = (status && status[n.name]) || {}, cap = n.capability || null, lc = n.lifecycle || {}, expBadge = "";
    var isBad = (n.health && n.health !== "ok" && n.health !== "unknown") || st.ok === false || st.cn_ok === false;
    var isReverseJoin = n.source === "reverse_join" || cap?.mode === "reverse_join", isWindowsFrozen = n.os === "windows" || n.ssh_user === "Administrator" || cap?.mode === "windows_frozen";
    var canRemoteMutate = cap ? (cap.controllable === true) : (n.source !== "external" && !isReverseJoin && !isWindowsFrozen && !n.cleanup_pending);
    if (lc.state === "draining") expBadge = `<span class="tag warn">${esc(lc.badge_text || (zh ? "下线中" : "Draining"))}</span>`;
    else if (lc.state === "expired") expBadge = `<span class="tag bad">${zh ? "已过期" : "Expired"}</span>`;
    else if (lc.state === "disabled" || n.enabled === false) expBadge = `<span class="tag">${zh ? "已暂停" : "Paused"}</span>`;
    else if (lc.days_left != null && lc.days_left <= 15) expBadge = `<span class="tag warn">${lc.days_left}${zh ? "天到期" : "d left"}</span>`;
    else if (n.expire_at) { var days = Math.ceil((new Date(n.expire_at).getTime() - Date.now()) / 86400000); expBadge = days <= 0 ? `<span class="tag bad">${zh ? "已过期" : "Expired"}</span>` : (days <= 15 ? `<span class="tag warn">${days}${zh ? "天到期" : "d left"}</span>` : ""); }
    var hy2Node = list.find((x) => (x.host === host || x.ip === host) && (x.type === "hysteria2" || (x.name && x.name.includes("HY2"))));
    var isDomestic = n.role === "relay" || n.role === "standalone" || n.country === "CN", isOverseasExit = !isDomestic && n.source !== "external";
    var hasHy2 = isOverseasExit || Boolean(host && list.filter((x) => (x.host || x.ip) === host).length > 1) || n.type === "hysteria2" || (n.name && n.name.includes("HY2")) || typeof n.hy2_enabled === "boolean";
    var isHy2Active = hy2Node ? (hy2Node.enabled !== false) : (n.type === "hysteria2" ? (n.enabled !== false) : (n.hy2_enabled === true));
    var isBondedRelay = Boolean(isDomestic && n.role === "relay" && n.landing?.host);
    var targetText = isBondedRelay ? (list.find((x) => (x.host === n.landing.host || x.ip === n.landing.host) && x.type !== "hysteria2")?.name || n.landing.host) : "";
    var qInfo = qMap?.[host] || ((n.used_gb != null || n.total_gb != null) ? { used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: n.quota_status || "normal", control_supported: n.quota_control_managed === true, reset_day: n.reset_day || null } : null);
    if (qInfo && !qInfo.reset_day && n.reset_day) qInfo.reset_day = n.reset_day;
    var ms = st.cn_ms != null ? Number(st.cn_ms) : (st.ms != null ? Number(st.ms) : null);
    var isCongested = Boolean(canRemoteMutate && isOverseasExit && hasHy2 && !isHy2Active && (st.cn_ok === false || (ms != null && ms >= 220) || st.ok === false));
    return { host, st, isBad, expBadge, hasHy2, isHy2Active, isDomestic, isBondedRelay, targetText, qInfo, ms, isCongested, isReverseJoin, isWindowsFrozen, canRemoteMutate };
  }
  if (typeof window !== "undefined") window.deriveNodeState = deriveNodeState;
  function renderNodes(nodes?: any[], status?: Record<string, any>, quota?: any) {
    var box = document.getElementById("nodes"); if (!box) return;
    var zh = typeof isZh === "function" ? isZh() : true;
    if (!nodes?.length) {
      var eSig = "__empty_" + (zh ? "zh" : "en"); if (box.dataset?.planKeys === eSig) return;
      if (box.dataset) box.dataset.planKeys = eSig;
      box.innerHTML = `<div class="small muted nodes-empty-state">${zh ? "暂未连接任何节点。" : "No nodes connected yet."}<button type="button" class="btn tiny nodes-empty-btn" onclick="switchScene('setup')">${zh ? "+ 添加节点" : "+ Add Node"}</button></div>`;
      return;
    }
    var qData = quota || (typeof STATE !== "undefined" ? STATE?.quota : null), qMap = {};
    if (Array.isArray(qData?.guards)) qData.guards.forEach((g) => { if (g.ip) qMap[g.ip] = g; });
    var fmtReset = (q, n) => { var d = q?.reset_day || n.reset_day; if (!d) return ""; var num = Number(d), ord = !Number.isFinite(num) ? String(d) : (num + ((num % 100 >= 11 && num % 100 <= 13) ? "th" : ({ 1: "st", 2: "nd", 3: "rd" }[num % 10] || "th"))); return " · " + (zh ? `每月 ${d} 号重置` : `Resets on ${ord}`); };
    var hostCount = {}, exitHosts = {}, renderedHosts = {}, htmlParts = [], rowPlans = [];
    nodes.forEach((n) => { var h = n.host || n.ip; if (h) hostCount[h] = (hostCount[h] || 0) + 1; if (h && !(n.role === "relay" || n.role === "standalone" || n.country === "CN") && n.source !== "external" && n.type !== "hysteria2") exitHosts[h] = true; });
    var exitHostCount = Object.keys(exitHosts).length, hasUnboundDom = nodes.some((x) => (x.role === "relay" || x.role === "standalone" || x.country === "CN") && !x.landing?.host);
    var deriveFn = typeof deriveNodeState === "function" ? deriveNodeState : ((typeof window !== "undefined" && window.deriveNodeState) || null);
    var localDerive = (n) => {
      if (typeof deriveFn === "function") return deriveFn(n, nodes, status, qMap, zh);
      var host = n.host || n.ip, st = (status && status[n.name]) || {}, cap = n.capability || null, lc = n.lifecycle || {}, expBadge = "";
      var isBad = (n.health && n.health !== "ok" && n.health !== "unknown") || st.ok === false || st.cn_ok === false;
      var isRJ = n.source === "reverse_join" || cap?.mode === "reverse_join", isWin = n.os === "windows" || n.ssh_user === "Administrator" || cap?.mode === "windows_frozen", canMut = cap ? (cap.controllable === true) : (n.source !== "external" && !isRJ && !isWin && !n.cleanup_pending);
      if (lc.state === "draining") expBadge = `<span class="tag warn">${esc(lc.badge_text || (zh ? "下线中" : "Draining"))}</span>`;
      else if (lc.state === "expired") expBadge = `<span class="tag bad">${zh ? "已过期" : "Expired"}</span>`;
      else if (lc.state === "disabled" || n.enabled === false) expBadge = `<span class="tag">${zh ? "已暂停" : "Paused"}</span>`;
      else if (lc.days_left != null && lc.days_left <= 15) expBadge = `<span class="tag warn">${lc.days_left}${zh ? "天到期" : "d left"}</span>`;
      else if (n.expire_at) { var d = Math.ceil((new Date(n.expire_at).getTime() - Date.now()) / 86400000); expBadge = d <= 0 ? `<span class="tag bad">${zh ? "已过期" : "Expired"}</span>` : (d <= 15 ? `<span class="tag warn">${d}${zh ? "天到期" : "d left"}</span>` : ""); }
      var isDom = n.role === "relay" || n.role === "standalone" || n.country === "CN", isBonded = Boolean(isDom && n.role === "relay" && n.landing?.host);
      var targetText = isBonded ? (nodes.find((x) => (x.host === n.landing.host || x.ip === n.landing.host) && x.type !== "hysteria2")?.name || n.landing.host) : "";
      var qInfo = qMap[host] || ((n.used_gb != null || n.total_gb != null) ? { used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: n.quota_status || "normal", control_supported: n.quota_control_managed === true, reset_day: n.reset_day || null } : null);
      if (qInfo && !qInfo.reset_day && n.reset_day) qInfo.reset_day = n.reset_day;
      return { host, st, isBad, expBadge, isDomestic: isDom, isBondedRelay: isBonded, targetText, qInfo, isReverseJoin: isRJ, isWindowsFrozen: isWin, canRemoteMutate: canMut };
    };
    nodes.forEach((n, i) => {
      var m = localDerive(n), host = m.host;
      if (host && hostCount[host] > 1 && renderedHosts[host]) { htmlParts.push(`<span id="d${i}" hidden></span><span id="s${i}" hidden></span>`); rowPlans.push({ key: "__shadow_" + i, idx: i, shadow: true }); return; }
      if (host && hostCount[host] > 1) renderedHosts[host] = true;
      var st = m.st, isBad = m.isBad, isDom = m.isDomestic, isBonded = m.isBondedRelay, canMut = m.canRemoteMutate, relayPill = "", detailLine = "", checking = `<span id="s${i}">${zh ? "检测中..." : "Checking…"}</span>`;
      if (isBonded) {
        if (canMut && exitHostCount > 1) relayPill = `<button type="button" class="btn tiny" onclick="event.stopPropagation();window.ownlineOpenRelayDialogByIndex(${i})" title="${zh ? "切换计费流量所走的海外出口服务器" : "Switch paid overseas egress server"}">${zh ? "更换落地 · " : "Egress · "}${esc(m.targetText)}</button>`;
        detailLine = `<div class="relay-pipeline"><span class="pipeline-hop">${zh ? "入口 " : "Entry "}<b>${esc(host)}</b></span><span class="pipeline-arrow"><svg class="ico ico-inline" width="10" height="10"><use href="#i-arrow-right"/></svg><span class="sr-only">${zh ? "专线跳板" : "Relay Hop"}</span></span><span class="pipeline-hop">${zh ? "落地 " : "Egress "}<b>${esc(m.targetText)}</b></span><span class="relay-tail">${n.port || 443} · ${checking}</span></div>`;
      } else if (isDom) {
        if (canMut && exitHostCount === 1) {
          var pk = host || n.name, pm = typeof window !== "undefined" ? (window.__ownlineAutoPairedRelays = window.__ownlineAutoPairedRelays || {}) : null;
          if (pk && pm && !pm[pk] && (typeof location === "undefined" || location.protocol !== "file:") && typeof setTimeout === "function") { pm[pk] = true; setTimeout(() => { var fn = typeof autoPairRelay === "function" ? autoPairRelay : (typeof window !== "undefined" ? window.ownlineAutoPairRelay : null); fn?.({ silent: true }); }, 60); }
        } else if (canMut && exitHostCount > 1) relayPill = `<button class="btn tiny primary" type="button" onclick="event.stopPropagation();window.ownlineOpenRelayDialogByIndex(${i})">${zh ? "选择落地出口服务器" : "Select Egress Server"}</button>`;
        detailLine = `${esc(host)} · ${n.port || 443} · ${checking} · ${exitHostCount === 1 ? (zh ? "正在自动建立专线中转" : "Auto-pairing relay") : (zh ? "待接入海外出口服务器" : "Awaiting overseas egress server")}`;
      } else detailLine = `${esc(host)} · ${n.port || 443} · ${checking}`;
      var ispPill = "", ispCompactPill = "", ispHost = "";
      if (n.isp) {
        ispHost = `${esc(n.isp.server)}:${n.isp.server_port || ""}`;
        var ispClick = canMut ? ` class="tag ok tag-clickable" onclick="event.stopPropagation();window.ownlineMountIsp(${i})"` : ' class="tag"', ispTip = canMut ? (zh ? "已挂载静态住宅 IP 出口（点击修改或解绑）" : "Mounted static residential IP egress (click to edit/unmount)") : (zh ? "已挂载静态住宅 IP 出口" : "Mounted static residential IP egress");
        ispCompactPill = `<span${ispClick} title="${ispTip}"><svg class="ico ico-lead" width="12" height="12"><use href="#i-home"/></svg>${zh ? "住宅 IP" : "Residential IP"}</span>`;
        ispPill = `<span${ispClick}${canMut ? ` title="${ispTip}"` : ""}><svg class="ico ico-lead" width="13" height="13"><use href="#i-home"/></svg>${zh ? `住宅 IP · ${ispHost}` : `Residential Egress: ${ispHost}`}</span>`;
      } else if (!isDom && n.role !== "relay" && canMut) ispPill = `<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineMountIsp(${i})" title="${zh ? "挂载第三方付费静态住宅 IP 出口" : "Mount paid static residential IP egress"}"><svg class="ico ico-lead" width="12" height="12"><use href="#i-plus"/></svg>${zh ? "绑定住宅 IP" : "Mount ISP"}</button>`;
      var qInfo = m.qInfo, quotaRow = "";
      if (qInfo?.total_gb != null && Number(qInfo.total_gb) > 0) {
        var usedN = Number(qInfo.used_gb || 0), totalN = Number(qInfo.total_gb || 0), pctN = qInfo.percent != null ? Number(qInfo.percent) : Math.round((usedN / totalN) * 100);
        var tripped = pctN >= 85 || qInfo.status === "tripped", warnQ = pctN >= 75 && pctN < 85;
        var noteBadge = tripped ? `<span class="tag bad tag-inline">${zh ? "已触发保护" : "Protection Tripped"}</span>` : (qInfo.control_supported === false ? `<span class="tag tag-inline">${zh ? "仅告警" : "Alert Only"}</span>` : "");
        var barHtml = pctN >= 75 ? `<div class="node-quota-bar"><i class="node-quota-fill${tripped ? " is-tripped" : (warnQ ? " is-warn" : "")}" style="--pct:${Math.max(0, Math.min(1, pctN / 100))}"></i></div>` : "";
        quotaRow = `<div class="node-quota-row">${barHtml}<span class="node-quota-text"><strong>${Math.round(usedN * 10) / 10}</strong> / ${Math.round(totalN)} GB <span class="muted">(${Math.round(pctN)}%)</span>${fmtReset(qInfo, n)}</span>${noteBadge}</div>`;
      } else if (qInfo?.used_gb != null) quotaRow = `<div class="node-quota-row"><span class="node-quota-text">${zh ? "本月已统计：<strong>" : "Monthly Usage: <strong>"}${Math.round(Number(qInfo.used_gb) * 10) / 10} GB</strong>${fmtReset(qInfo, n)} <span class="muted">${zh ? "（未配置流量包上限）" : "(No traffic limit set)"}</span></span></div>`;
      var advHtml = "";
      if (isBad) {
        var advTitle = "", advReason = "", advCls = "adv error", advBtns = [];
        if (st?.cn_ok === false) {
          advCls = "adv error warn"; advTitle = zh ? "国内直连不通 · 疑似被墙" : "Blocked in China"; advReason = zh ? "国内网络握手受阻，系统已优先启用抗丢包加速通道；若持续阻断可接入国内专线跳板。" : "Handshake from China blocked. Add a domestic relay VPS if blockage persists.";
          if (canMut && !isDom && hasUnboundDom) advBtns.push(`<button type="button" class="adv-btn primary" onclick="window.ownlineBindDomesticRelayFor('${esc(host)}')"><svg class="ico" width="11" height="11"><use href="#i-plus"/></svg>${zh ? "绑定专线跳板" : "Bind Relay"}</button>`);
        } else if (st?.reason === "port") { advTitle = zh ? "服务未响应 · 端口阻断" : "Port Blocked"; advReason = zh ? `${n.port || 443} 端口未放行或服务未启动` : `Port ${n.port || 443} unreachable`; advBtns.push(`<button type="button" class="adv-btn" onclick="window.ownlineEditNodeByIndex(${i})">${zh ? "修改端口" : "Edit Port"}</button>`); }
        else if (st?.reason === "tls") { advTitle = zh ? "安全握手失败 · 证书异常" : "TLS Handshake Failed"; advReason = zh ? "端口已通但握手失败" : "TCP reachable, TLS handshake failed"; if (canMut) advBtns.push(`<button type="button" class="adv-btn" onclick="window.ownlineRotateKeyByIndex(${i})">${zh ? "重置密钥" : "Reset Key"}</button>`); }
        else {
          var rMap = zh ? { proxy: "", port: "节点端口未响应", tls: "安全握手失败", landing: "国内中转无法连接海外落地节点", role_mismatch: "出口仍为国内地址", blocked: "网络探测受阻" } : { proxy: "", port: "Node port unreachable", tls: "TLS handshake failed", landing: "Unable to reach landing egress node", role_mismatch: "Egress IP resolves to domestic network", blocked: "Probe traffic blocked" };
          advTitle = n.advice?.text || (zh ? "连接异常" : "Connection Error"); if (advTitle === "机器活着但代理不通") advTitle = "代理转发异常 · 入口可达";
          advReason = n.advice?.reason || rMap[String(st?.reason || "")] || ""; if (/^自测[：:]/.test(advReason)) advReason = "";
        }
        if (n.source !== "external") advBtns.push(`<button type="button" class="adv-btn" onclick="window.ownlineRecheckNode('${esc(n.name)}', this)"><svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>${zh ? "重新检测" : "Recheck"}</button>`);
        advHtml = `<div class="${advCls}"><div class="adv-text"><div class="adv-title"><svg class="ico" width="13" height="13"><use href="#i-alert"/></svg> ${esc(advTitle)}</div>${advReason ? `<span>${esc(advReason)}</span>` : ""}</div>${advBtns.length ? `<div class="adv-actions">${advBtns.join("")}</div>` : ""}</div>`;
      }
      var statusBadges = (n.isp ? ispCompactPill : "") + (isBonded ? `<span class="tag ${isBad ? "" : "ok"}">${zh ? "专线加速" : "Relay"}</span>` : "");
      var ispDrawerBtn = canMut ? (!n.isp ? ispPill : `<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineMountIsp(${i})"><svg class="ico ico-lead" width="12" height="12"><use href="#i-home"/></svg>${zh ? `住宅 IP · ${ispHost}` : `Residential Egress: ${ispHost}`}</button>`) : (n.isp ? ispPill : "");
      var drawerActions = relayPill + ispDrawerBtn + (n.cleanup_pending ? `<button class="btn tiny btn-danger-outline" type="button" onclick="event.stopPropagation();window.ownlineDelNode(${i})">${zh ? "彻底删除" : "Delete Permanently"}</button>` : "");
      var capBadge = n.source === "external" ? `<span class="tag">${zh ? "外部" : "External"}</span>` : (m.isReverseJoin ? `<span class="tag">${zh ? "免密接入 · 本机运维" : "Reverse Join · Local Ops"}</span>` : (m.isWindowsFrozen ? `<span class="tag">${zh ? "Windows · 已冻结" : "Windows · Frozen"}</span>` : ""));
      var nodeKey = String(host || n.name || i), nmetaInner = `<b>${esc(n.name)}${capBadge}${m.expBadge}${statusBadges}</b><small>${detailLine}</small>${quotaRow}${advHtml}`;
      var drawerInner = (drawerActions ? `<div class="drawer-group">${drawerActions}</div>` : "") + `<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineNodeMenu(${i})">${zh ? "更多选项…" : "More…"}</button>`;
      rowPlans.push({ key: nodeKey, idx: i, shadow: false, nmetaInner, drawerInner });
      htmlParts.push(`<div class="node" id="node-row-${i}" data-node-key="${esc(nodeKey)}"><div class="node-main" style="anchor-name:--node-anchor-${i}" onclick="window.ownlineToggleNodeDrawer(${i})"><span class="dot" id="d${i}"></span><div class="nmeta">${nmetaInner}</div><button class="more" type="button" popovertarget="node-drawer-${i}" aria-expanded="false" aria-controls="node-drawer-${i}" aria-label="${zh ? "展开操作" : "Toggle drawer"}" onclick="event.stopPropagation();if(!(typeof HTMLElement!=='undefined'&&Object.hasOwn(HTMLElement.prototype,'popover'))){window.ownlineToggleNodeDrawer(${i});}"><svg class="ico node-chevron" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="6 9 12 15 18 9"/></svg></button></div><div class="node-drawer" id="node-drawer-${i}" popover="auto" style="position-anchor:--node-anchor-${i}">${drawerInner}</div></div>`);
    });
    var canReconcile = Boolean(box.dataset && box.children && typeof box.querySelector === "function"), planSig = rowPlans.map((p) => `${p.key}#${p.idx}`).join("|");
    if (canReconcile && box.dataset.planKeys === planSig && box.children.length > 0) {
      rowPlans.forEach((p) => {
        if (p.shadow) return;
        var rowEl = box.querySelector("#node-row-" + p.idx), nmetaEl = rowEl?.querySelector(".nmeta"), dEl = rowEl?.querySelector("#node-drawer-" + p.idx);
        if (nmetaEl && rowEl.dataset?.metaSig !== p.nmetaInner) {
          var hadFocus = Boolean(typeof document !== "undefined" && document.activeElement && nmetaEl.contains?.(document.activeElement) && document.activeElement.classList?.contains("adv-btn"));
          nmetaEl.innerHTML = p.nmetaInner; if (rowEl.dataset) rowEl.dataset.metaSig = p.nmetaInner;
          if (hadFocus) nmetaEl.querySelector(".adv-btn")?.focus?.({ preventScroll: true });
        }
        if (dEl && dEl.dataset?.drawerSig !== p.drawerInner) { dEl.innerHTML = p.drawerInner; if (dEl.dataset) dEl.dataset.drawerSig = p.drawerInner; }
      });
      return paintStatus();
    }
    var prevOpenKey = "", prevFocusKey = "";
    if (canReconcile) {
      var openD = box.querySelector(".node-drawer.is-popover-open");
      if (!openD) try { openD = box.querySelector(".node-drawer:popover-open"); } catch (_) {}
      prevOpenKey = openD?.closest?.(".node")?.dataset?.nodeKey || "";
      if (typeof document !== "undefined" && document.activeElement?.closest) { var fRow = document.activeElement.closest(".node"); if (fRow && box.contains?.(fRow)) prevFocusKey = fRow.dataset?.nodeKey || ""; }
    }
    box.innerHTML = htmlParts.join("");
    if (canReconcile) { box.dataset.planKeys = planSig; rowPlans.forEach((p) => { if (p.shadow) return; var r = box.querySelector("#node-row-" + p.idx), d = r?.querySelector("#node-drawer-" + p.idx); if (r?.dataset) r.dataset.metaSig = p.nmetaInner; if (d?.dataset) d.dataset.drawerSig = p.drawerInner; }); }
    if (typeof bindNodePopovers === "function") bindNodePopovers(box);
    if (canReconcile && (prevOpenKey || prevFocusKey)) rowPlans.forEach((p) => { if (p.shadow) return; if (prevOpenKey && p.key === prevOpenKey) toggleNodeDrawer(p.idx); if (prevFocusKey && p.key === prevFocusKey) box.querySelector(`#node-row-${p.idx} .more`)?.focus?.({ preventScroll: true }); });
    paintStatus();
  }
  const _zh = () => typeof isZh === "function" ? isZh() : true, _byId = (id) => document.getElementById(id);
  const _postJson = (url, body) => jsonRequest(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const _errDlg = (title: string, err?: any, ok?: string) => dialog({ title, message: err?.message || String(err || "未知错误"), cancelText: null, confirmText: ok || "确定" });
  const _nodeUx = (m: string, a?: any, b?: any) => { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker[m](a, b); };
  const _postAction = (url: string, body: any, errTitle: string, okToast?: string, okBtn?: string, fb?: string) => _postJson(url, body).then((d) => { if (!d.ok) return _errDlg(errTitle, d.error || fb, okBtn); if (okToast && typeof toast === "function") toast(okToast); refreshState(); }).catch((e) => _errDlg(errTitle, e, okBtn));
  const notifyInlineOrDialog = (title, message) => typeof dialog === "function" ? dialog({ title, message, cancelText: null, confirmText: "确定" }) : (typeof alert === "function" && alert(message || title), Promise.resolve());
  function nodeMenu(i) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var n = NODES[i], st = STATUS[n.name], zh = typeof isZh === "function" ? isZh() : true, cap = n.capability || null, isRJ = n.source === "reverse_join" || cap?.mode === "reverse_join", isWin = n.os === "windows" || n.ssh_user === "Administrator" || cap?.mode === "windows_frozen", canMut = cap ? (cap.controllable === true) : (n.source !== "external" && !isRJ && !isWin && !n.cleanup_pending);
    var items: { label: string; id: string; danger?: boolean }[] = [{ label: zh ? "设置到期提醒" : "Set Expiration Notice", id: "lifecycle" }];
    if (canMut) items.push({ label: zh ? "重置密钥（断开所有设备）" : "Reset Key (Disconnect All Devices)", id: "rotate" });
    items.push({ label: n.cleanup_pending ? (zh ? "彻底删除节点" : "Delete Permanently") : (zh ? "删除节点" : "Delete Node"), id: "del", danger: true });
    var ms = st?.cn_ms ?? st?.ms ?? null, summary = n.source === "external" ? (zh ? "外部订阅节点" : "External Subscription Node") : isRJ ? (zh ? "免密反向接入（仅观测与订阅，本机运维）" : "Reverse Join (Observe-Only, Local Ops)") : isWin ? (zh ? "Windows 节点（受控分支已冻结）" : "Windows Node (Remote Control Frozen)") : st?.ok === false ? ((zh ? "服务异常 · " : "Offline · ") + ((zh ? { port: "端口阻断", proxy: "代理转发不通", tls: "安全握手失败", landing: "无法连接落地", role_mismatch: "出口仍为国内" } : { port: "Port Blocked", proxy: "Proxy Egress Failed", tls: "TLS Failed", landing: "Landing Unreachable", role_mismatch: "Domestic Egress" })[String(st.reason || "")] || (zh ? "连接不通" : "Unreachable"))) : st?.cn_ok === false ? (zh ? "国内直连不通" : "Unreachable from China") : st?.ok ? (ms != null ? (zh ? `在线 · 延迟 ${ms}ms` : `Online · ${ms}ms`) : (zh ? "在线" : "Online")) : (zh ? "未验证" : "Unverified");
    choose(n.name, `${n.host || n.ip}${zh ? " · 端口 " : " · Port "}${n.port || 443}\n${summary}`, items).then((k: any) => { var act = items[k]?.id; if (act === "lifecycle") setNodeLifecycle(i); else if (act === "rotate") rotateKey(i); else if (act === "del") delNode(i); });
  }
  function drillRelaySwitch(i) {
    var n = NODES[i]; if (!n || n.role !== "relay") return;
    var cur = n.landing_policy?.active_target || n.landing?.host || "", cands = (NODES || []).filter((x) => { var h = x.host || x.ip; return h && h !== cur && x.role !== "relay" && x.role !== "standalone" && x.type !== "hysteria2"; });
    if (!cands.length) return _errDlg("暂无备选落地节点", "请先添加至少两台海外出口服务器后再切换中转落地。");
    var next = cands[0], nextHost = next.host || next.ip, nextName = `${next.name || nextHost} (${nextHost})`;
    dialog({ title: "切换中继落地出口", message: `将节点 "${n.name}" 的出口落地切换至：${nextName}？\n\n切换时将同步更新远端转发配置并验证真实出网。`, confirmText: "切换出口", cancelText: "取消" }).then((y) => { if (y) _postAction("/api/relay/switch", { name: n.name, target: nextHost }, "切换失败", "中继出口已切换至 " + nextName); });
  }
  function setNodeLifecycle(i) {
    var n = NODES[i], zh = _zh(), lc = n.lifecycle || {};
    formSheet(`${zh ? '设置到期提醒 · "' : 'Expiration Notice · "'}${n.name}"`, [{ label: zh ? "到期日期（如 2026-12-31）" : "Expiration Date (YYYY-MM-DD)", value: lc.expire_at || n.expire_at || "", ph: zh ? "年-月-日（留空为长期有效）" : "YYYY-MM-DD (leave empty for none)" }], zh ? "保存" : "Save").then((v) => { if (!v) return; var exp = v[0].trim(); _postAction("/api/editnode", { name: n.name, expire_at: exp, lifecycle: { expire_at: exp, state: lc.state || "active" } }, zh ? "更新失败" : "Update Failed", zh ? "到期提醒已更新" : "Expiration notice updated", zh ? "确定" : "OK"); });
  }
  function toggleNode(i) { var n = NODES[i], on = n.enabled === false; _postAction("/api/editnode", { name: n.name, enabled: on }, "操作失败", on ? "节点已恢复" : "节点已暂停"); }
  function isValidProxyHost(host) {
    var s = String(host || "").trim();
    if (!s || s.length > 253 || /[\s\x00-\x1f\x7f\\/@]/.test(s) || s.includes("://")) return false;
    var ipv4 = s.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
    return ipv4 ? [1, 2, 3, 4].every((k) => Number(ipv4[k]) >= 0 && Number(ipv4[k]) <= 255) : (/^\[[0-9a-fA-F:]+\]$/.test(s) || (s.includes(":") && /^[0-9a-fA-F:]+$/.test(s)) || /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/.test(s));
  }
  function parseWebshareProxy(raw) {
    if (!raw || !String(raw).trim()) return null;
    var t = String(raw).trim(), curlUser = "", curlPass = "", validHost = (h) => { var s = String(h || "").trim(); return Boolean(s && s.length <= 253 && !/[\s\x00-\x1f\x7f\\/@]/.test(s) && !s.includes("://") && /^[A-Za-z0-9.\-:\[\]]+$/.test(s)); };
    if ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'"))) t = t.slice(1, -1).trim();
    if (t.includes("curl")) {
      var mUser = t.match(/(?:--proxy-user|-U)(?:=|\s+)(?:"([^"]+)"|'([^']+)'|([^\s"']+))/);
      if (mUser) { var rc = String(mUser[1] ?? mUser[2] ?? mUser[3] ?? "").trim(), ci = rc.indexOf(":"); if (ci >= 0) { curlUser = rc.slice(0, ci).trim(); curlPass = rc.slice(ci + 1).trim(); } else if (rc) curlUser = rc; }
      var mCurl = t.match(/(?:--proxy|-x)(?:=|\s+)["']?([^"'\s]+)["']?/i); if (mCurl) t = mCurl[1].trim();
    }
    t = t.replace(/\/+$/, ""); var parts = t.split(":");
    if (parts.length >= 4 && /^\d+$/.test(parts[1])) { var p4 = parseInt(parts[1], 10), h4 = parts[0].trim(); if (p4 > 0 && p4 < 65536 && validHost(h4)) return { type: "socks", server: h4, server_port: p4, username: parts[2].trim(), password: parts.slice(3).join(":").trim() }; }
    if (parts.length === 2 && /^\d+$/.test(parts[1]) && !t.includes("//") && !t.includes("@")) { var p2 = parseInt(parts[1], 10), h2 = parts[0].trim(); if (p2 > 0 && p2 < 65536 && validHost(h2)) return { type: "socks", server: h2, server_port: p2, username: curlUser, password: curlPass }; }
    var m = t.match(/^(?:(socks5?|https?):\/\/)?(?:([^:@\s]+)(?::([^@\s]+))?@)?([a-zA-Z0-9.-]+):(\d+)$/i);
    if (m) { var pNum = parseInt(m[5], 10), hm = m[4].trim(); if (pNum > 0 && pNum < 65536 && validHost(hm)) return { type: m[1] && m[1].toLowerCase().includes("http") ? "http" : "socks", server: hm, server_port: pNum, username: m[2] ? decodeURIComponent(m[2]) : curlUser, password: m[3] ? decodeURIComponent(m[3]) : (m[2] ? "" : curlPass) }; }
    return null;
  }
  function mountIsp(i) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var n = NODES[i]; if (!n) return;
    var zh = _zh(), cur = n.isp || null, curDesc = cur ? `<div class="isp-active-card"><div class="isp-active-head"><b>${zh ? "当前住宅出口：" : "Active Residential Egress:"}</b><span class="isp-proto-tag">${esc(cur.type || "socks").toUpperCase()}</span></div><code class="isp-active-uri">${esc(`${cur.type || "socks"}://${cur.username ? cur.username + "@" : ""}${cur.server}:${cur.server_port}`)}</code></div>` : "";
    var content = `<div class="isp-sheet-head"><h2 class="isp-sheet-title">${zh ? `住宅 IP 出口 · "${esc(n.name)}"` : `Residential IP · "${esc(n.name)}"`}</h2><div class="isp-badge-row"><span class="isp-adapt-badge">已深度适配 Webshare</span><span class="small muted">${zh ? "自动识别协议并验证链式出网" : "Auto-detects protocol & verifies chained egress"}</span></div><div class="isp-rule-callout"><b>防泄漏与分流建议：</b>Clash/Mihomo 订阅已内置防 DNS 泄漏与分流规则，保持<b>「规则模式」</b>（Rule）即可锁定 AI 走住宅 IP、国内应用直连；Shadowrocket 请额外导入托管防泄漏规则配置并启用「配置」路由。<br><b>Webshare 选配：</b>推荐约 $13/年（1 IP · 50 次换 IP · 250 GB/月），服务商选 <code>AS20012</code>，用 <a href="https://ippure.com/" target="_blank" rel="noopener noreferrer">ippure.com</a> 测纯净度低于 5%。</div></div>${curDesc}<div class="isp-field-block"><div class="isp-field-head"><label for="isp-smart-input">${zh ? "静态住宅代理串" : "Proxy Connection String"}</label><a href="https://www.webshare.io" target="_blank" rel="noopener noreferrer" class="isp-ext-link">${zh ? "前往 Webshare（选择「Static Residential」静态住宅）" : "Get Webshare (choose Static Residential)"}</a></div><textarea id="isp-smart-input" class="isp-smart-textarea" rows="3" placeholder="ip:port:user:pass&#10;socks5://user:pass@ip:port 或 curl 命令"></textarea><div id="isp-parse-chip" class="isp-parse-chip" hidden></div></div><div id="isp-err" class="small isp-err-msg" hidden></div><div class="sheetbtns sheetbtns-row"><button type="button" class="sbtn cancel">${zh ? "取消" : "Cancel"}</button>${cur ? `<button type="button" class="sbtn danger" id="isp-unbind-btn">${zh ? "解绑（恢复机房直连）" : "Unmount"}</button>` : ""}<button type="button" class="sbtn ok" id="isp-save-btn">${zh ? "保存" : "Save"}</button></div>`;
    new Promise((resolve) => {
      var close = mountSheet(content, resolve, "#isp-smart-input"), active = document.querySelector("dialog.sheet[open]"); if (!active) return;
      var q = (s) => active.querySelector(s), smart = q("#isp-smart-input"), chip = q("#isp-parse-chip"), errDiv = q("#isp-err"), showErr = (m) => { if (errDiv) { errDiv.textContent = m; errDiv.hidden = false; } };
      q(".sbtn.cancel")?.addEventListener("click", () => close(null)); q("#isp-unbind-btn")?.addEventListener("click", () => close("unbind"));
      var onInput = () => {
        var raw = (smart?.value || "").trim(); if (!raw) { if (chip) chip.hidden = true; return; }
        var p = parseWebshareProxy(raw);
        if (p) { if (chip) { chip.className = "isp-parse-chip is-ok"; chip.innerHTML = `<b>${zh ? "已识别住宅代理：" : "Parsed proxy: "}</b>${esc(p.server)}:${p.server_port} (${p.type === "http" ? "HTTP" : "SOCKS5"}${p.username ? (zh ? "，账号: " : ", user: ") + esc(p.username) : (zh ? "，IP 授权" : ", IP auth")})`; chip.hidden = false; } if (errDiv) errDiv.hidden = true; }
        else if (chip) { chip.className = "isp-parse-chip is-warn"; chip.textContent = zh ? "请粘贴 ip:port:user:pass、socks5://user:pass@ip:port 或 curl 命令。" : "Paste ip:port:user:pass, socks5://user:pass@ip:port, or curl command."; chip.hidden = false; }
      };
      if (smart) { smart.addEventListener("input", onInput); smart.addEventListener("paste", () => setTimeout(onInput, 20)); }
      q("#isp-save-btn")?.addEventListener("click", () => {
        var val = (smart?.value || "").trim(); if (!val) return showErr(zh ? "请粘贴静态住宅代理连接串" : "Please paste a residential proxy connection string");
        var p = parseWebshareProxy(val); if (!p?.server || !p.server_port) return showErr(zh ? "格式无法识别，请使用 ip:port:user:pass 或 socks5://user:pass@ip:port" : "Unrecognized format; use ip:port:user:pass or socks5://user:pass@ip:port");
        if (!isValidProxyHost(p.server)) return showErr(zh ? "服务器地址格式无效，请输入合法的 IP 地址或域名" : "Invalid proxy server address");
        var pNum = parseInt(String(p.server_port), 10); if (isNaN(pNum) || pNum < 1 || pNum > 65535) return showErr(zh ? "端口必须是 1 到 65535 之间的整数" : "Port must be between 1 and 65535");
        close({ isp: { type: p.type === "http" ? "http" : "socks", server: p.server, server_port: pNum, ...(p.username ? { username: p.username } : {}), ...(p.password ? { password: p.password } : {}) } });
      });
    }).then((res: any) => {
      if (!res) return;
      if (location.protocol === "file:") { if (res === "unbind") delete n.isp; else n.isp = res.isp; renderNodes(NODES, STATUS); if (typeof toast === "function") toast(res === "unbind" ? "已恢复机房原生直连（演示模式）" : "静态住宅 IP 出口已生效（演示模式）"); return; }
      var okText = zh ? "确定" : "OK";
      if (res === "unbind") return dialog({ title: zh ? "确认解绑住宅 IP？" : "Unmount Residential IP?", message: zh ? "解绑后将恢复为服务器机房直连出网。" : "Traffic will revert to direct server datacenter egress.", confirmText: zh ? "确认解绑" : "Unmount", danger: true }).then((y) => { if (y) _postAction("/api/editnode", { name: n.name, isp: null }, zh ? "解绑失败" : "Unmount Failed", zh ? "已恢复机房直连出网" : "Restored direct datacenter egress", okText); });
      _postAction("/api/editnode", { name: n.name, isp: res.url || res.isp }, zh ? "挂载失败" : "Mount Failed", zh ? "静态住宅 IP 出口已生效" : "Static residential IP active", okText, "请检查代理连接串格式或住宅代理连通性。");
    });
  }
  function editNode(i) { var n = NODES[i]; formSheet(`修改端口 · "${n.name}"`, [{ label: "服务端口", value: n.port, type: "number" }], "保存").then((v) => { if (v?.[0] && String(v[0]) !== String(n.port)) _postAction("/api/editnode", { name: n.name, port: v[0] }, "修改失败", `端口已更新为 ${v[0]}，订阅已同步`); }); }
  function rotateKey(i) {
    var n = NODES[i];
    dialog({ title: `重置 "${n.name}" 连接密钥？`, message: "所有已连接设备将立刻断开，客户端必须重新拉取订阅后才能连接。", confirmText: "重置密钥", danger: true }).then((y) => {
      if (!y) return;
      _postJson("/api/editnode", { name: n.name, newkey: true }).then((d) => !d.ok ? _errDlg("重置失败", d.error) : dialog({ title: "密钥已重置", message: "旧密钥已作废。请在手机/电脑客户端刷新订阅以恢复连接。", cancelText: null, confirmText: "确定" }).then(refreshState)).catch((e) => _errDlg("重置失败", e));
    });
  }
  function delNode(i) {
    var n = NODES[i], isPending = n.cleanup_pending === true, title = (isPending ? '彻底删除节点 "' : '删除节点 "') + n.name + '"？', msg = isPending ? "该节点已被移出订阅。确认后将从系统底账中彻底删除该节点记录。" : "该节点将从订阅中彻底移除，并从底账中清除对应记录。";
    if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.setRedline("node_delete");
    return dialog({ title, message: msg, confirmText: "确认删除", danger: true }).then((yes) => {
      if (!yes) { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.finishEpisode("cancelled", { redline: "node_delete" }); return; }
      var postRm = (b) => jsonRequest("/api/removenode", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(b) });
      var done = () => { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.finishEpisode("completed", { redline: "node_delete" }); return dialog({ title: "删除完成", message: `已彻底删除节点 "${n.name}" 记录。`, cancelText: null, confirmText: "确定" }).then(() => refreshState()); };
      return postRm(isPending ? { name: n.name, cleanup_confirmed: true } : { name: n.name }).then((d) => {
        if (!d.ok) return dialog({ title: "删除失败", message: d.error || "未知错误", cancelText: null, confirmText: "确定" });
        if (d.cleanup_pending === true && !isPending) return postRm({ name: n.name, cleanup_confirmed: true }).then((d2) => !d2.ok ? dialog({ title: "删除失败", message: d2.error || "未知错误", cancelText: null, confirmText: "确定" }) : done());
        return done();
      }).catch((e) => dialog({ title: "删除失败", message: String(e), cancelText: null, confirmText: "确定" }));
    });
  }
  function rotate() {
    _nodeUx("setRedline", "sub_rotate");
    dialog({ title: "确认撤销旧订阅链接？", message: "撤销后原订阅立即失效，所有手机与电脑客户端必须重新导入新订阅。", confirmText: "撤销并生成新链接", danger: true }).then((yes) => {
      if (!yes) return _nodeUx("finishEpisode", "cancelled", { redline: "sub_rotate" });
      jsonRequest("/api/rotate", { method: "POST" }).then((d) => { if (!d.ok) return _errDlg("操作失败", d.error); _nodeUx("finishEpisode", "completed", { redline: "sub_rotate" }); dialog({ title: "订阅链接已更新", message: "新的订阅地址：\n" + d.url, cancelText: null, confirmText: "确定" }).then(refreshState); }).catch((e) => _errDlg("操作失败", e));
    });
  }
  function health() {
    var box = _byId("health"), secLogs = _byId("section-logs"); if (!box) return;
    if (secLogs && !secLogs.open) secLogs.open = true;
    box.innerHTML = '<div class="small muted health-loading">正在诊断系统与节点健康状态...</div>';
    var rows = [], add = (ok, txt, adv = "") => rows.push({ ok, txt, adv });
    var tasks = [
      jsonRequest("/api/nodes").then((j) => add(true, `管理接口正常（已加载 ${Array.isArray(j) ? j.length : 0} 个节点）`)).catch(() => add(false, "管理接口不可达", "后端进程未响应或网络中断")),
      jsonRequest("/api/status.json").then((s) => NODES.forEach((n) => {
        var st = s[n.name], ok = Boolean(st?.ok && st.cn_ok !== false && (n.health === "ok" || !n.health)), msNote = st?.ms != null ? `${st.ms}ms${st.self_probe ? " · 探针本机" : ""}` : "";
        add(ok, n.name + (ok ? ` 在线 ${msNote}` : (st?.cn_ok === false ? " 国内直连阻断（疑似被封锁）" : " 无法连接")), ok ? "" : (st?.cn_ok === false ? "海外可达但国内直连受阻，建议绑定中转专线或更换端口" : (n.health_detail || "服务器进程未运行或防火墙阻断，请登录服务器排查")));
      })).catch(() => add(false, "探活数据不可用", "后台定时探活任务尚未生成数据")),
      jsonRequest("/usage.json").then((u) => { var bad = null, cnt = 0; for (var k in u) { if (k.charAt(0) === "_") continue; cnt++; if (u[k]?.error) bad = k; } add(!bad, cnt ? `腾讯云流量采集（${cnt} 台实例）` : "未关联腾讯云实例", bad ? `${bad} 采集失败` : "未配置云 API 凭据（使用网卡流量统计）"); }).catch(() => add(false, "腾讯云流量快照不可用", "未配置腾讯云 API 凭据或尚未同步")),
    ];
    var sub = _byId("suburl").textContent.trim();
    if (sub && sub !== "订阅链接暂不可用") tasks.push(fetch(safeUrl(sub), { cache: "no-store" }).then((r) => add(r.ok, `订阅分发正常（HTTP ${r.status}）`)).catch(() => add(false, "订阅拉取失败", "订阅令牌已撤销或管理端离线")));
    Promise.all(tasks).then(() => { var bad = rows.filter((r) => !r.ok).length; box.innerHTML = `<p class="small health-summary ${bad ? "is-bad" : "is-ok"}">${bad ? `检测到 ${bad} 项异常` : "全部服务运行正常"}</p>` + rows.map((r) => `<div class="hitem ${r.ok ? "ok" : "bad"}"><b><svg class="ico ico-lead-md" width="14" height="14"><use href="${r.ok ? "#i-check" : "#i-x"}"/></svg>${esc(r.txt)}</b>${r.ok ? "" : `<i>${esc(r.adv)}</i>`}</div>`).join(""); });
  }
  function loadSyslog(srv) {
    var box = _byId("syslog-box"); if (!box) return;
    box.style.display = "block"; box.textContent = `正在读取 ${srv} 日志...`;
    jsonRequest(`/api/syslogs?service=${encodeURIComponent(srv)}&lines=60`).then((d) => { if (!d.ok) { box.textContent = "读取失败：" + (d.error || "未知错误"); return; } box.textContent = d.lines?.length ? d.lines.join("\n") : "（暂无日志输出）"; box.scrollTop = box.scrollHeight; }).catch((e) => { box.textContent = "请求失败：" + String(e); });
  }
  function copyDiagInfo(btn) {
    var orig = btn ? btn.textContent : "", fin = (ok) => { if (!btn) return; btn.textContent = ok ? "已复制诊断" : "复制失败"; btn.disabled = false; setTimeout(() => { btn.textContent = orig; }, ok ? 1600 : 1800); };
    if (btn) { btn.textContent = "正在生成..."; btn.disabled = true; }
    Promise.all([jsonRequest("/api/nodes").catch(() => []), jsonRequest("/api/status.json").catch(() => ({})), jsonRequest("/api/logs?limit=30").catch(() => ({ logs: [] }))]).then(([ns, st, lgRes]) => {
      var lines = [`=== Evergreen · OwnLine 诊断快照 (${new Date().toISOString()}) ===`, "[节点状态]:"];
      (ns || []).forEach((n) => {
        var s = st[n.name] || {}, pTxt = "未测", cnTxt = "未测";
        if (n.type === "hysteria2") { var par = ns.find((x) => (x.host === n.host || x.ip === n.host) && x.type !== "hysteria2"), ps = par ? st[par.name] : null; pTxt = ps?.ok ? `${ps.ms}ms(宿主同端口)` : "免探活(UDP通道)"; cnTxt = "客户端实测"; }
        else { if (s.ok) pTxt = s.ms + "ms" + (s.self_probe ? "(本机)" : ""); else if (s.ok === false) pTxt = "异常:" + (s.reason || "连接失败"); if (s.cn_ok) cnTxt = s.cn_ms + "ms"; else if (s.cn_ok === false) cnTxt = "阻断"; }
        lines.push(`  - ${n.name} (${n.type || "vless"}): health=${n.health || "-"}, exit_ip=${n.exit_ip || "-"}, 主控探活=${pTxt}, 国内探活=${cnTxt}`);
      });
      lines.push("", "[近期日志]:"); (lgRes?.logs || []).forEach((l) => lines.push(`  [${l.ts}] [${l.level}] [${l.src || l.source}] ${redactLog(l.msg || l.message)}`));
      var text = lines.join("\n") + "\n";
      if (typeof copySetupText === "function") copySetupText(text).then(fin);
      else if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) navigator.clipboard.writeText(text).then(() => fin(true)).catch(() => fin(false)); else fin(false);
    }).catch(() => { if (btn) { btn.textContent = orig; btn.disabled = false; } });
  }
  function openRelayDialog(name, host) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var dlg = _byId("relay-dialog"), list = _byId("relay-targets-list"), title = _byId("relay-dialog-title"); if (!dlg || !list) return;
    if (title) title.textContent = `将【${name}】设为加速中转`;
    var seen = {}, exits = (NODES || []).filter((x) => { var h = x.host || x.ip; if (!h || seen[h] || x.role === "relay" || x.role === "standalone" || x.country === "CN" || h === host || x.type === "hysteria2") return false; seen[h] = true; return true; });
    if (!exits.length) list.innerHTML = '<div class="small muted relay-empty-msg">当前暂无可用的海外出口服务器</div>';
    else {
      list.innerHTML = exits.map((ex) => { var h = ex.host || ex.ip, st = STATUS[ex.name]; return `<button type="button" class="btn relay-target-btn" data-relay-name="${esc(name)}" data-target-host="${esc(h)}"><div><div class="relay-target-name">${esc(ex.name)}</div><div class="small muted relay-target-sub">${esc(h)} · ${esc(st?.ms != null ? `延迟 ${st.ms}ms` : "待测速")}</div></div><span class="tag ok tag-compact">建立专线</span></button>`; }).join("");
      list.querySelectorAll(".relay-target-btn").forEach((b) => b.addEventListener("click", () => submitRelayBind(b.getAttribute("data-relay-name") || "", b.getAttribute("data-target-host") || "")));
    }
    dlg.showModal();
  }
  function submitRelayBind(name, targetHost) {
    var dlg = _byId("relay-dialog"); if (dlg) (typeof window !== "undefined" && window.ownlineCloseDialog ? window.ownlineCloseDialog(dlg) : dlg.close());
    if (typeof window !== "undefined") window.isRelayMutating = true;
    _postJson("/api/relay/bind", { name, target: targetHost }).then((r) => { if (r?.ok) { if (typeof toast === "function") toast("已更新中转落地出口"); refreshState(); } else notifyInlineOrDialog("绑定中转失败", r?.error || "未知错误"); }).catch((e) => notifyInlineOrDialog("绑定请求失败", e.message)).finally(() => { if (typeof window !== "undefined") window.isRelayMutating = false; });
  }
  function unbindRelay(name) {
    var ask = typeof dialog === "function" ? dialog({ title: "解除中转加速？", message: `将【${name}】恢复为独立服务器，不再经由该节点转发。`, confirmText: "确认解除", danger: true }) : Promise.resolve(typeof confirm === "function" ? confirm(`确定要解除【${name}】的中转关系，将其恢复为独立服务器吗？`) : true);
    ask.then((y) => { if (!y) return; if (typeof window !== "undefined") window.isRelayMutating = true; _postJson("/api/relay/unbind", { name }).then((r) => { if (r?.ok) refreshState(); else notifyInlineOrDialog("解除中转失败", r?.error || "未知错误"); }).catch((e) => notifyInlineOrDialog("请求失败", e.message)).finally(() => { if (typeof window !== "undefined") window.isRelayMutating = false; }); });
  }
  var _autoHealedHy2Hosts = {}, _autoPairedRelayHosts = {}, isTogglingHy2 = false;
  if (typeof window !== "undefined") window.isTogglingHy2 = false;
  function toggleHy2(name: string, host: string, enable: boolean, opts?: Record<string, any>) {
    if (isTogglingHy2) return;
    var silent = Boolean(opts?.silent), zh = typeof isZh === "function" ? isZh() : true, actText = enable ? (zh ? "开启" : "Enable") : (zh ? "关闭" : "Disable"), shouldRefreshState = false;
    isTogglingHy2 = true; if (typeof window !== "undefined") window.isTogglingHy2 = true;
    if (!silent && document.body) document.body.style.cursor = "wait";
    var showMsg = (title, msg) => { if (silent) return; if (typeof dialog === "function") dialog({ title, message: msg, cancelText: null, confirmText: "确定" }); else if (typeof alert === "function") alert(msg); };
    jsonRequest("/api/hy2/toggle", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name, host, enabled: enable }) }).then((res) => { if (!res?.ok) showMsg(actText + (zh ? " HY2 失败" : " HY2 Failed"), res?.error || "未知错误"); shouldRefreshState = true; }).catch((err) => {
      var errMsg = err?.message ? String(err.message) : String(err || "");
      if (!(!err || err.name === "TypeError" || /Failed to fetch|NetworkError|network|abort/i.test(errMsg))) { showMsg(zh ? "请求失败" : "Request Failed", (zh ? "请求失败：" : "Request failed: ") + errMsg); shouldRefreshState = true; return; }
      return new Promise<void>((res) => setTimeout(() => jsonRequest("/api/nodes").then((nodes) => {
        var match = (n) => (host && (n.host === host || n.ip === host)) || (name && (n.name === name || n.name === name + "-HY2")), target = (nodes || []).find(match), hy2Target = (nodes || []).find((n) => n.type === "hysteria2" && match(n));
        var actual = hy2Target ? (hy2Target.enabled !== false) : (target ? (target.hy2_enabled === true) : false);
        if (actual !== enable) showMsg(zh ? "操作未确认" : "Unconfirmed", actText + (zh ? " HY2 失败：网络连接瞬断且未确认生效" : " HY2 failed: Network interrupted and unconfirmed"));
        shouldRefreshState = true; res();
      }).catch(() => { showMsg(zh ? "网络中断" : "Network Interrupted", actText + (zh ? " HY2 失败：网络连接中断，请刷新页面查看" : " HY2 failed: Network interrupted, please refresh")); shouldRefreshState = true; res(); }), 1200));
    }).finally(() => { isTogglingHy2 = false; if (typeof window !== "undefined") window.isTogglingHy2 = false; if (!silent && document.body) document.body.style.cursor = "default"; if (shouldRefreshState) refreshState(); });
  }
  var dismissedAwakening = (typeof window !== "undefined" && window.dismissedAwakening) ? window.dismissedAwakening : {};
  try { var sd = typeof window !== "undefined" && window.localStorage ? JSON.parse(window.localStorage.getItem("ownline_dismissed_awakening") || "{}") : null; if (sd && typeof sd === "object") Object.keys(sd).forEach((k) => { dismissedAwakening[k] = Boolean(sd[k]); }); } catch (_) {}
  if (typeof window !== "undefined") window.dismissedAwakening = dismissedAwakening;
  function updateContextualAwakening(nodes, status) {
    var c = typeof document !== "undefined" ? document.getElementById?.("contextual-awakening") : null; if (!c) return;
    var hide = () => { if (!c.hidden) c.hidden = true; if (c.style && c.style.display !== "none") c.style.display = "none"; if (c.dataset?.sig) c.dataset.sig = ""; if (c.innerHTML) c.innerHTML = ""; };
    if (!nodes?.length) return hide();
    var zh = typeof isZh === "function" ? isZh() : true, cand = null, maxScore = -1, dis = (typeof window !== "undefined" && window.dismissedAwakening) || (typeof dismissedAwakening !== "undefined" ? dismissedAwakening : {});
    var hasDomRelay = nodes.some((x) => x && (x.role === "relay" || x.country === "CN")), hasIsp = nodes.some((x) => x && x.enabled !== false && Boolean(x.isp || x.isp_proxy));
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i]; if (n.enabled === false) continue;
      var host = n.host || n.ip, isDom = n.role === "relay" || n.role === "standalone" || n.country === "CN"; if (isDom || n.source === "external") continue;
      var cap = n.capability || null, isRJ = n.source === "reverse_join" || cap?.mode === "reverse_join", isWin = n.os === "windows" || n.ssh_user === "Administrator" || cap?.mode === "windows_frozen", canMut = cap ? (cap.controllable === true) : (!isRJ && !isWin && !n.cleanup_pending);
      var hy2N = nodes.find((x) => (x.host === host || x.ip === host) && (x.type === "hysteria2" || (x.name && x.name.includes("HY2")))), hasHy2 = !isDom || (host && nodes.filter((x) => (x.host || x.ip) === host).length > 1) || n.type === "hysteria2" || (n.name && n.name.includes("HY2")) || typeof n.hy2_enabled === "boolean", isHy2Active = hy2N ? (hy2N.enabled !== false) : (n.type === "hysteria2" ? (n.enabled !== false) : (n.hy2_enabled === true));
      var st = (status && status[n.name]) || {}, ms = st.cn_ms != null ? Number(st.cn_ms) : (st.ms != null ? Number(st.ms) : null), isBlk = st.cn_ok === false, isHi = ms != null && ms >= 220, isDeg = st.ok === false;
      var hMap = typeof window !== "undefined" ? (window.__ownlineAutoHealedHy2 = window.__ownlineAutoHealedHy2 || {}) : {};
      if (canMut && hasHy2 && !isHy2Active && (isBlk || isHi || isDeg)) { var hk = host || n.name; if (hk && !hMap[hk] && (typeof location === "undefined" || location.protocol !== "file:")) { hMap[hk] = true; var fn = typeof toggleHy2 === "function" ? toggleHy2 : (typeof window !== "undefined" ? window.ownlineToggleHy2 : null); fn?.(n.name, host, true, { silent: true }); } }
      if (dis[n.name] || dis[host]) continue;
      if (!hasIsp && canMut && !Boolean(n.isp || n.isp_proxy) && (n.iphealth?.hosting || n.iphealth?.proxy)) { if (1500 > maxScore) { maxScore = 1500; cand = { kind: "isp", idx: i, node: n, ms }; } continue; }
      if (!hasDomRelay && (isBlk || isHi || isDeg)) { var sc = isBlk ? 900 : (isDeg ? 700 : (ms || 250)); if (sc > maxScore) { maxScore = sc; cand = { kind: "relay", idx: i, node: n, ms }; } }
    }
    if (!cand) return hide();
    var cn = cand.node, [msg, btnTxt, oc] = cand.kind === "isp"
      ? [zh ? `<b>${esc(cn.name)}</b> 当前为机房出口，如需固定 AI 住宅环境可按需挂载` : `<b>${esc(cn.name)}</b> uses datacenter IP; mount residential IP if needed`, zh ? "挂载住宅 IP" : "Mount ISP", `window.ownlineMountIsp(${Number(cand.idx)})`]
      : [zh ? `<b>${esc(cn.name)}</b> ${cand.ms != null ? `直连延迟偏高（${Math.round(cand.ms)}ms）` : "跨境直连波动"}，可按需接入国内轻量机作中转专线` : `<b>${esc(cn.name)}</b>: ${cand.ms != null ? `High direct latency (${Math.round(cand.ms)}ms)` : "Unstable direct route"}; add a domestic relay if needed`, zh ? "添加中转专线" : "Add Relay", "if(window.switchScene)window.switchScene('setup')"];
    var html = `<div class="awakening-capsule" role="region" aria-label="${zh ? "可选网络优化" : "Optional optimization"}"><div class="awakening-content"><span class="awakening-icon"><svg class="ico" width="14" height="14"><use href="#i-zap"/></svg></span><div class="awakening-text">${msg}</div></div><div class="awakening-actions"><button type="button" class="awakening-btn" onclick="${oc}">${btnTxt}</button><button type="button" class="awakening-dismiss" aria-label="${zh ? "忽略" : "Dismiss"}" onclick="window.ownlineDismissAwakening('${esc(cn.name)}')" title="${zh ? "忽略" : "Dismiss"}"><svg class="ico" width="14" height="14"><use href="#i-x"/></svg></button></div></div>`;
    if (!c.dataset || c.dataset.sig !== html) { c.innerHTML = html; if (c.dataset) c.dataset.sig = html; }
    if (c.hidden) c.hidden = false; if (c.style && c.style.display !== "block") c.style.display = "block";
  }
  function awakenHy2(name, host) { toggleHy2(name, host, true); }
  function dismissAwakening(name) {
    if (typeof window !== "undefined" && window.dismissedAwakening) window.dismissedAwakening[name] = true; dismissedAwakening[name] = true;
    try { if (typeof window !== "undefined" && window.localStorage) window.localStorage.setItem("ownline_dismissed_awakening", JSON.stringify(window.dismissedAwakening || dismissedAwakening || {})); } catch (_) {}
    var c = typeof document !== "undefined" ? _byId("contextual-awakening") : null; if (c) { c.hidden = true; if (c.style) c.style.display = "none"; }
  }
  function setProbeVantage(name) {
    var zh = _zh();
    _postJson("/api/probe/vantage", { name }).then((r) => { if (r?.ok) { var m = zh ? `已将【${name}】设为国内探测基准锚点` : `Set ${name} as domestic probe vantage`; if (typeof toast === "function") toast(m); else notifyInlineOrDialog(zh ? "已更新探测基准" : "Probe Vantage Updated", m); refreshState(); refreshPing(); } else notifyInlineOrDialog(zh ? "设置基准失败" : "Update Failed", r?.error || "未知错误"); }).catch((e) => notifyInlineOrDialog(zh ? "请求失败" : "Request Failed", e.message));
  }
  function scrollToIssue() {
    if (typeof NODES !== "undefined" && Array.isArray(NODES) && !NODES.length) { if (typeof window !== "undefined") (window.ownlineStartGuidedSetup || (() => window.switchScene?.("setup")))(); return; }
    var opsWs = _byId("ops-workspace"); if (opsWs?.hidden && typeof window !== "undefined") window.ownlineOpenOpsWorkspace?.(false);
    var card = document.querySelector(".adv.error, .node .dot.bad, .adv.error.warn")?.closest(".node");
    if (card) { card.scrollIntoView({ behavior: "smooth", block: "center" }); card.classList.remove("is-issue-focus"); void card.offsetWidth; card.classList.add("is-issue-focus"); setTimeout(() => card.classList.remove("is-issue-focus"), 1800); return; }
    _byId("nodes-section")?.scrollIntoView({ behavior: "smooth", block: "start" });
  }
  function bindDomesticRelayFor() {
    var zh = _zh(), isDom = (x) => x.role === "relay" || x.role === "standalone" || x.country === "CN", dom = (NODES || []).find((x) => isDom(x) && !x.landing?.host) || (NODES || []).find(isDom);
    if (dom) return openRelayDialog(dom.name, dom.host || dom.ip);
    _errDlg(zh ? "暂无可用国内中转跳板" : "No Domestic Relay Available", zh ? "当前尚未接入国内独立服务器。请先接入一台国内机器（如腾讯云国内轻量），即可秒级开启专线加速。" : "No domestic server connected yet. Connect a domestic VPS first to enable relay acceleration.", zh ? "确定" : "OK");
  }
  function recheckNode(name, btn) {
    var zh = _zh(); if (!(NODES || []).find((x) => x.name === name)) return;
    var orig = btn ? btn.innerHTML : "", advSpan = btn?.closest?.(".adv")?.querySelector(".adv-text span"), reset = () => { if (btn) { btn.disabled = false; btn.classList.remove("refreshing"); btn.innerHTML = orig || `<svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>${zh ? "重新检测" : "Recheck"}`; } };
    if (btn) { btn.disabled = true; btn.classList.add("refreshing"); btn.innerHTML = `<svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>${zh ? "检测中..." : "Checking..."}`; }
    if (advSpan) advSpan.textContent = zh ? "正在测试端口、握手与真实出网..." : "Testing port, handshake, and egress...";
    _postJson("/api/verify", { name }).then((d) => { var r = d.result || {}; if (r.health !== "ok") { reset(); if (advSpan) advSpan.textContent = r.detail || (zh ? "仍未通过出网校验，请检查服务与端口。" : "Still failing egress check."); } if (typeof refreshState === "function") refreshState(); }).catch((e) => { reset(); if (advSpan) advSpan.textContent = (zh ? "检测请求异常：" : "Check failed: ") + String(e?.message || e); });
  }
  function refreshPing(btn?: any) {
    btn?.classList.add("refreshing"); var zh = _zh(), done = () => btn?.classList.remove("refreshing");
    if (location.protocol === "file:") return setTimeout(() => { ([["香港 · HK01", 20, 12], ["日本 · JP01", 55, 15], ["新加坡 · SG01", 70, 20], ["美西 · US01", 135, 25]] as [string, number, number][]).forEach(([k, b, r]) => { if (STATUS[k]) STATUS[k].cn_ms = Math.floor(b + Math.random() * r); }); paintStatus(); done(); }, 500);
    (NODES || []).forEach((_, i) => { var s = _byId("s" + i), ex = s?.querySelector(".ping-pill"); if (ex) { ex.className = "ping-pill probing"; ex.textContent = zh ? "测速中..." : "Testing..."; } else if (s) s.innerHTML = `<span class="ping-pill probing">${zh ? "测速中..." : "Testing..."}</span>`; });
    (typeof ownlineProbeLocalPing === "function" ? ownlineProbeLocalPing : (typeof window !== "undefined" ? window.ownlineProbeLocalPing : null))?.(true);
    _postJson("/api/ping", { ts: Date.now() }).then((r) => { if (r?.status) STATUS = r.status; paintStatus(); done(); }).catch(() => jsonRequest("/api/status.json?_t=" + Date.now()).then((st) => { STATUS = st || {}; paintStatus(); done(); }).catch(done));
  }
  var _lastClosedPopover = { idx: -1, ts: 0 }, _fallbackPopoverDismissBound = false, _quotaPopoverBound = false;
  const supportsNativePopover = () => typeof HTMLElement !== "undefined" && Object.hasOwn(HTMLElement.prototype, "popover");
  const syncNodePopoverRowState = (i, open) => { var r = _byId("node-row-" + i); r?.classList.toggle("active", Boolean(open)); r?.querySelector(".more")?.setAttribute("aria-expanded", String(Boolean(open))); };
  function closeAllNodePopovers() {
    if (typeof document === "undefined" || typeof document.querySelectorAll !== "function") return;
    document.querySelectorAll(".node-drawer").forEach((d) => {
      var idx = parseInt((d.id || "").replace("node-drawer-", ""), 10);
      if (supportsNativePopover() && typeof d.hidePopover === "function") try { if (d.matches(":popover-open")) d.hidePopover(); } catch (_) {}
      d.classList.remove("is-popover-open"); if (!isNaN(idx)) syncNodePopoverRowState(idx, false);
    });
  }
  function bindNodePopovers(root) {
    if (typeof root?.querySelectorAll !== "function") return;
    root.querySelectorAll(".node-drawer[popover]").forEach((d) => {
      if (d.dataset.popoverBound) return; d.dataset.popoverBound = "1";
      var idx = parseInt((d.id || "").replace("node-drawer-", ""), 10);
      d.addEventListener("beforetoggle", (e) => { if (e?.newState === "closed" && !isNaN(idx)) _lastClosedPopover = { idx, ts: Date.now() }; });
      d.addEventListener("toggle", (e) => { var open = e?.newState === "open"; if (!isNaN(idx)) { syncNodePopoverRowState(idx, open); if (!open) _lastClosedPopover = { idx, ts: Date.now() }; } });
    });
  }
  function ensureFallbackPopoverDismiss() {
    if (_fallbackPopoverDismissBound || typeof document === "undefined" || typeof document.addEventListener !== "function") return;
    _fallbackPopoverDismissBound = true;
    document.addEventListener("click", (e) => { if (!supportsNativePopover() && !e?.target?.closest?.(".node-drawer, .node-main")) closeAllNodePopovers(); });
    document.addEventListener("keydown", (e) => { if (!supportsNativePopover() && e?.key === "Escape") closeAllNodePopovers(); });
  }
  function toggleNodeDrawer(i) {
    var d = _byId("node-drawer-" + i); if (!d) return;
    if (supportsNativePopover() && typeof d.showPopover === "function") {
      var isOpen = false; try { isOpen = d.matches(":popover-open"); } catch (_) {}
      if (isOpen) return d.hidePopover();
      if (_lastClosedPopover.idx === i && (Date.now() - _lastClosedPopover.ts) < 260) { _lastClosedPopover = { idx: -1, ts: 0 }; return; }
      return d.showPopover();
    }
    ensureFallbackPopoverDismiss(); var was = d.classList.contains("is-popover-open"); closeAllNodePopovers();
    if (!was) { d.classList.add("is-popover-open"); syncNodePopoverRowState(i, true); }
  }
  const syncQuotaToggleState = (open) => _byId("quota-strip-toggle")?.setAttribute?.("aria-expanded", String(Boolean(open)));
  function closeQuotaDetailsPopover() {
    var p = _byId("quota-details-panel"); if (!p) return;
    if (supportsNativePopover() && typeof p.hidePopover === "function") { if (p.matches?.(":popover-open")) try { p.hidePopover(); } catch (_) {} } else p.classList?.remove("is-popover-open");
    syncQuotaToggleState(false);
  }
  function initQuotaPopover() {
    if (_quotaPopoverBound) return; _quotaPopoverBound = true;
    var p = _byId("quota-details-panel"); if (!p) return;
    if (supportsNativePopover()) return p.addEventListener("toggle", (e) => syncQuotaToggleState(e?.newState === "open"));
    document.addEventListener("click", (e) => { if (p.classList?.contains("is-popover-open") && !e?.target?.closest?.("#quota-details-panel, #quota-strip-toggle")) closeQuotaDetailsPopover(); });
    document.addEventListener("keydown", (e) => { if (e?.key === "Escape" && p.classList?.contains("is-popover-open")) closeQuotaDetailsPopover(); });
  }
  function toggleQuotaDetails(btn) {
    initQuotaPopover(); var p = _byId("quota-details-panel"), tb = btn || _byId("quota-strip-toggle"), nextOpen = false; if (!p) return;
    if (supportsNativePopover() && typeof p.showPopover === "function") { var open = Boolean(p.matches?.(":popover-open")); nextOpen = !open; try { if (open) p.hidePopover?.(); else p.showPopover(); } catch (_) {} }
    else if (p.classList) { nextOpen = !p.classList.contains("is-popover-open"); p.classList.toggle("is-popover-open", nextOpen); }
    tb?.setAttribute?.("aria-expanded", String(nextOpen));
  }
  function toggleQuota() { closeQuotaDetailsPopover(); var qs = _byId("quota-section"), s = _byId("quota-settings"); if (!qs) return; qs.open = true; if (s) { s.hidden = false; if (s.style) s.style.display = "block"; } qs.scrollIntoView({ behavior: "smooth", block: "nearest" }); }
  function openQrModal() {
    if (typeof NODES !== "undefined" && Array.isArray(NODES) && !NODES.length && typeof window !== "undefined" && typeof window.ownlineTriggerActionSetup === "function") return window.ownlineTriggerActionSetup("qr");
    var dlg = _byId("qr-dialog"), img = _byId("qr-code-img"), sub = BASE_SUB_URL, ut = _byId("qr-sub-url-text");
    if (ut) { ut.textContent = sub || ""; ut.hidden = true; }
    if (img) { var ts = Date.now(); if (sub && location.protocol !== "file:") { img.src = `/api/qr?url=${encodeURIComponent(sub)}&t=${ts}`; img.onerror = () => { img.src = `/qr?url=${encodeURIComponent(sub)}&t=${ts}`; img.onerror = () => { img.src = `qr-sub.png?t=${ts}`; }; }; } else img.src = `qr-sub.png?t=${ts}`; }
    if (dlg) { if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); } else dlg.setAttribute("open", ""); }
  }
  function copyQrSubUrl() {
    var sub = BASE_SUB_URL; if (!sub) return;
    var zh = typeof isZh === "function" ? isZh() : true, lbl = document.getElementById("copy-qr-label"), urlText = document.getElementById("qr-sub-url-text");
    var showResult = (ok) => { if (!ok && urlText) urlText.hidden = false; if (lbl) { var o = lbl.dataset.origLabel || lbl.textContent; lbl.dataset.origLabel = o; lbl.textContent = ok ? (zh ? "已复制订阅链接" : "Copied!") : (zh ? "复制失败，请手动复制" : "Copy failed, copy manually"); setTimeout(() => { lbl.textContent = o; }, 2200); } };
    if (typeof copySetupText === "function") copySetupText(sub).then(showResult);
    else if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) navigator.clipboard.writeText(sub).then(() => showResult(true)).catch(() => showResult(false)); else showResult(false);
  }
  function autoFixOffer(host) {
    var box = _byId("other-check-result"); if (!box) return;
    box.hidden = false; box.style.display = "block"; box.innerHTML = '<div class="autofix-row"><span>忘记密码？可通过腾讯云 API 重置实例 root 密码：</span><button class="btn tiny autofix-btn" type="button" id="btn-auto-fix">通过 API 重置密码</button></div>';
    if (_byId("btn-auto-fix")) _byId("btn-auto-fix").onclick = () => autoFixPrompt(host);
  }
  function autoFixPrompt(host) {
    if (!host) return; _nodeUx("setRedline", "password_reset");
    choose("重置服务器 root 密码？", `将通过云厂商 API 把 "${host}" 的 root 密码重置为高强度随机密码并重启实例（约需 60–90 秒）。\n\n重启后新密码会自动填入上方凭据框。`, [{ label: "确认重置并重启", danger: true }]).then((k) => { if (k === 0) autoFix(host); else _nodeUx("finishEpisode", "cancelled", { redline: "password_reset" }); });
  }
  function autoFix(host) {
    if (!host) return;
    var note = _byId("other-connect-status"); if (note) note.textContent = `正在调用云厂商 API 重置 "${host}" 密码并重启实例...`;
    _postJson("/api/resetpw", { ip: host, confirm: true }).then((d) => {
      if (!d.ok) { _errDlg("重置密码失败", d.error || "请确认已配置有效的腾讯云 API 凭据，或前往云控制台手动重置。"); if (note) note.textContent = "自动重置失败：" + (d.error || "未知原因"); return; }
      _nodeUx("finishEpisode", "completed", { redline: "password_reset" });
      if (d.password && _byId("other-credential")) _byId("other-credential").value = d.password;
      _errDlg("已触发密码重置", `已为 "${host}" 生成新的 root 密码，实例正在重启（约需 60–90 秒）。\n\n新密码已自动填入凭据框，请等待实例重启完成后再次点击测试连接。`);
      if (note) note.textContent = "密码已重置，请等待实例重启完成后再测试连接。";
    }).catch((e) => _errDlg("网络请求失败", e));
  }
  async function toggleWarp(i) {
    var nodes = (typeof STATE !== "undefined" && STATE.nodes) ? STATE.nodes : (typeof NODES !== "undefined" ? NODES : []), n = nodes[i]; if (!n) return;
    var en = !n.warp_enabled, zh = _zh();
    try {
      var d = await (await fetch(typeof safeUrl === "function" ? safeUrl("/api/node/warp/toggle") : "/api/node/warp/toggle", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: n.name, enabled: en }) })).json();
      if (d?.ok) { n.warp_enabled = en; renderNodes(); if (typeof refreshState === "function") refreshState(); } else _errDlg(zh ? "WARP 出口切换失败" : "WARP Detour Error", (zh ? "切换 WARP 失败：" : "Failed to toggle WARP: ") + (d?.error || (zh ? "未知错误" : "Unknown error")), zh ? "确定" : "OK");
    } catch (e) { _errDlg(zh ? "网络连接异常" : "Network Error", e, zh ? "确定" : "OK"); }
  }
  async function autoPairRelay(opts) {
    var silent = Boolean(opts?.silent), zh = _zh();
    try {
      var d = await (await fetch(typeof safeUrl === "function" ? safeUrl("/api/relay/auto-pair") : "/api/relay/auto-pair", { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" })).json();
      if (d?.ok) { if (typeof refreshState === "function") refreshState(); } else if (!silent) _errDlg(zh ? "专线自动配对失败" : "Auto-Pair Failed", d?.error || d?.reason || (zh ? "请手动指定中转落地目标。" : "Please configure relay manually."), zh ? "确定" : "OK");
    } catch (e) { if (!silent) _errDlg(zh ? "网络连接异常" : "Network Error", e, zh ? "确定" : "OK"); }
  }
  var NodeController = { deriveNodeState, paintStatus, renderNodes, toggleDrawer: toggleNodeDrawer, openMenu: nodeMenu, mountIsp, parseWebshareProxy, delNode, rotateKey, editNode, toggleHy2, toggleWarp, autoPairRelay, refreshPing, setProbeVantage, openRelayDialog, unbindRelay };
  if (typeof window !== "undefined") {
    window.ownlineMountIsp = mountIsp;
    window.ownlineScrollToIssue = scrollToIssue;
    window.ownlineCopyQrSubUrl = copyQrSubUrl;
    window.ownlineToggleNodeDrawer = toggleNodeDrawer;
    window.ownlineToggleQuota = toggleQuota;
    Object.assign(window, {
      NodeController, paintStatus, ownlineAwakenHy2: awakenHy2, ownlineDismissAwakening: dismissAwakening, updateContextualAwakening, ownlineDelNode: delNode, ownlineSetProbeVantage: setProbeVantage, ownlineSetProbeVantageByIndex: (idx) => { var n = NODES[idx]; if (n) setProbeVantage(n.name); }, ownlineNodeMenu: nodeMenu, ownlineRelaySwitch: drillRelaySwitch, ownlineHealth: health, ownlineRotate: rotate, ownlineCopyDiag: copyDiagInfo, ownlineLoadSyslog: loadSyslog, ownlineOpenRelayDialog: openRelayDialog, ownlineOpenRelayDialogByIndex: (idx) => { var n = NODES[idx]; if (n) openRelayDialog(n.name, n.host || n.ip); }, ownlineSubmitRelayBind: submitRelayBind, ownlineUnbindRelay: unbindRelay, ownlineUnbindRelayByIndex: (idx) => { var n = NODES[idx]; if (n) unbindRelay(n.name); }, ownlineToggleHy2: toggleHy2, ownlineToggleHy2ByIndex: (idx, en) => { var n = NODES[idx]; if (n) toggleHy2(n.name, n.host || n.ip, en); }, ownlineEditNodeByIndex: (idx) => { if (typeof editNode === "function") editNode(idx); }, ownlineRotateKeyByIndex: (idx) => { if (typeof rotateKey === "function") rotateKey(idx); }, ownlineBindDomesticRelayFor: bindDomesticRelayFor, ownlineRecheckNode: recheckNode, ownlineRefreshPing: refreshPing, ownlineCloseAllNodePopovers: closeAllNodePopovers, ownlineInitQuotaPopover: initQuotaPopover, ownlineToggleQuotaDetails: toggleQuotaDetails, ownlineOpenQrModal: openQrModal, ownlineToggleWarp: toggleWarp, ownlineAutoPairRelay: autoPairRelay,
    });
  }
