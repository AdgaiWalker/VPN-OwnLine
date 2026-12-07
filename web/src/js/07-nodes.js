  function healthText(h) {
    var m = { port: "端口关闭", tls: "服务停止", proxy: "代理未就绪", isp_leak: "住宅出口泄漏", role_mismatch: "机房不符", landing: "落地不可达", blocked: "疑似被墙阻断", timeout: "检测超时", unknown: "未验证" };
    return m[h] || "状态未知";
  }

  function paintStatus() {
    var total = NODES.length, badCount = 0, okCount = 0, zh = typeof isZh === "function" ? isZh() : true;
    var failZh = { port: "端口关闭 · 阻断", tls: "服务未响应", isp_leak: "住宅出口泄漏 · 仍为机房 IP", proxy: "代理出网失败" };
    var failEn = { port: "Port Blocked", tls: "No Response", isp_leak: "ISP Egress Leak", proxy: "Proxy Egress Failed" };
    NODES.forEach(function (n, i) {
      var d = document.getElementById("d" + i), s = document.getElementById("s" + i), st = STATUS[n.name];
      if (st && st.ok === false) { badCount++; if (d) d.className = "dot bad"; if (s) s.textContent = (zh ? failZh[st.reason] : failEn[st.reason]) || (zh ? "连接失败" : "Connection Failed"); return; }
      if (st && st.cn_ok === false) { badCount++; if (d) d.className = "dot bad"; if (s) s.textContent = zh ? "国内直连不通 · 疑似被墙" : "Blocked in China"; return; }
      if ((st && st.ok === true) || (!STATUS._unavailable && n.health === "ok")) {
        okCount++; if (d) d.className = "dot ok";
        var rawMs = st ? (st.cn_ms != null ? st.cn_ms : (st.ms != null ? st.ms : (st.cn_latency != null ? st.cn_latency : (st.latency != null ? st.latency : null)))) : null;
        var msNum = rawMs != null ? (Math.round(Number(rawMs)) || 0) : null, cls = msNum != null ? (msNum <= 200 ? "fast" : (msNum <= 350 ? "medium" : "slow")) : "fast";
        var pingHtml = '<span class="ping-pill fast">' + (zh ? "正常" : "OK") + "</span>";
        if (msNum != null) {
          var isSelf = Boolean(st && st.self_probe), lbl = msNum + (isSelf ? (zh ? "ms (探针本机)" : "ms (local probe)") : "ms");
          var tip = isSelf ? (zh ? "当前节点为系统国内探测基准锚点" : "Active domestic vantage anchor for latency measurement") : (st && st.vantage ? (zh ? ("经 [" + st.vantage + "] 观测基准机房测得骨干物理延迟") : ("Probed via [" + st.vantage + "] backbone")) : "");
          if (typeof LOCAL_DEVICE_PING !== "undefined" && LOCAL_DEVICE_PING && LOCAL_DEVICE_PING.ms > 220) tip += (tip ? "\n" : "") + (zh ? ("当前本机网络/WiFi延迟偏高 (" + LOCAL_DEVICE_PING.ms + "ms)，节点骨干正常。") : ("Local network latency high (" + LOCAL_DEVICE_PING.ms + "ms), node backbone normal."));
          pingHtml = '<span class="ping-pill ' + cls + '"' + (tip ? ' title="' + esc(tip) + '"' : "") + ">" + lbl + "</span>";
        }
        var exitIp = (st && st.exit_ip) || n.exit_ip, exitNotice = (n.role !== "relay" && exitIp && exitIp !== n.host && exitIp !== n.ip) ? ((zh ? " · 出口 " : " · Egress ") + esc(exitIp)) : "";
        if (s) s.innerHTML = pingHtml + exitNotice;
        return;
      }
      var h = STATUS._unavailable ? "unknown" : n.health;
      if (h && h !== "unknown") { badCount++; if (d) d.className = "dot bad"; if (s) s.textContent = healthText(h); return; }
      if (d) d.className = "dot";
      if (s) s.textContent = n.source === "external" ? (zh ? "外部节点（未验证）" : "External Node (Unverified)") : (zh ? "未验证" : "Unverified");
    });
    var pill = document.getElementById("status-pill"), pillText = document.getElementById("status-text");
    if (pill && pillText) {
      if (total === 0) { pill.className = "pill-preview"; pillText.textContent = zh ? "未连接节点" : "No Nodes Connected"; }
      else if (STATUS._unavailable) { pill.className = "pill-preview warn"; pillText.textContent = zh ? "探活数据不可用 · 可手动测速" : "Probe data unavailable · Run Speedtest"; }
      else if (badCount > 0) { pill.className = "pill-preview warn"; pillText.textContent = zh ? (badCount + " 个节点异常") : (badCount + (badCount > 1 ? " Nodes Degraded" : " Node Degraded")); }
      else if (okCount === total) { pill.className = "pill-preview ok"; pillText.textContent = zh ? "运行正常" : "All Nodes Operational"; }
      else { pill.className = "pill-preview"; pillText.textContent = zh ? ((total - okCount) + " 个节点待验证") : ((total - okCount) + " Nodes Unverified"); }
    }
    if (typeof updateContextualAwakening === "function") updateContextualAwakening(NODES, STATUS);
    if (typeof window !== "undefined" && typeof window.ownlineSyncSceneState === "function") window.ownlineSyncSceneState();
  }

  function deriveNodeState(n, nodes, status, qMap, zh) {
    var host = n.host || n.ip, list = nodes || [], st = (status && status[n.name]) || {}, cap = n.capability || null;
    var isBad = (n.health && n.health !== "ok" && n.health !== "unknown") || (st && (st.ok === false || st.cn_ok === false));
    var isReverseJoin = n.source === "reverse_join" || (cap && cap.mode === "reverse_join");
    var isWindowsFrozen = n.os === "windows" || n.ssh_user === "Administrator" || (cap && cap.mode === "windows_frozen");
    var canRemoteMutate = cap ? (cap.controllable === true) : (n.source !== "external" && !isReverseJoin && !isWindowsFrozen && !n.cleanup_pending);
    var lc = n.lifecycle || {}, expBadge = "";
    if (lc.state === "draining") expBadge = '<span class="tag warn">' + esc(lc.badge_text || (zh ? "下线中" : "Draining")) + "</span>";
    else if (lc.state === "expired") expBadge = '<span class="tag bad">' + (zh ? "已过期" : "Expired") + "</span>";
    else if (lc.state === "disabled" || n.enabled === false) expBadge = '<span class="tag">' + (zh ? "已暂停" : "Paused") + "</span>";
    else if (lc.days_left != null && lc.days_left <= 15) expBadge = '<span class="tag warn">' + lc.days_left + (zh ? "天到期" : "d left") + "</span>";
    else if (n.expire_at) {
      var days = Math.ceil((new Date(n.expire_at).getTime() - Date.now()) / 86400000);
      if (days <= 0) expBadge = '<span class="tag bad">' + (zh ? "已过期" : "Expired") + "</span>";
      else if (days <= 15) expBadge = '<span class="tag warn">' + days + (zh ? "天到期" : "d left") + "</span>";
    }
    var hy2Node = list.find(function (x) { return (x.host === host || x.ip === host) && (x.type === "hysteria2" || (x.name && x.name.indexOf("HY2") >= 0)); });
    var isDomestic = n.role === "relay" || n.role === "standalone" || n.country === "CN";
    var isOverseasExit = !isDomestic && n.source !== "external";
    var isMultiProtoHost = Boolean(host && list.filter(function (x) { return (x.host || x.ip) === host; }).length > 1);
    var hasHy2 = isOverseasExit || isMultiProtoHost || n.type === "hysteria2" || (n.name && n.name.indexOf("HY2") >= 0) || typeof n.hy2_enabled === "boolean";
    var isHy2Active = hy2Node ? (hy2Node.enabled !== false) : (n.type === "hysteria2" ? (n.enabled !== false) : (n.hy2_enabled === true));
    var isBondedRelay = Boolean(isDomestic && n.role === "relay" && n.landing && n.landing.host);
    var targetText = isBondedRelay ? (((list.find(function (x) { return (x.host === n.landing.host || x.ip === n.landing.host) && x.type !== "hysteria2"; }) || {}).name) || n.landing.host) : "";
    var qInfo = (qMap && qMap[host]) || ((n.used_gb != null || n.total_gb != null) ? { used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: n.quota_status || "normal", control_supported: n.quota_control_managed === true, reset_day: n.reset_day || null } : null);
    if (qInfo && !qInfo.reset_day && n.reset_day) qInfo.reset_day = n.reset_day;
    var ms = st.cn_ms != null ? Number(st.cn_ms) : (st.ms != null ? Number(st.ms) : null);
    var isCongested = Boolean(canRemoteMutate && isOverseasExit && hasHy2 && !isHy2Active && (st.cn_ok === false || (ms != null && ms >= 220) || st.ok === false));
    return {
      host: host, st: st, isBad: isBad, expBadge: expBadge, hasHy2: hasHy2, isHy2Active: isHy2Active,
      isDomestic: isDomestic, isBondedRelay: isBondedRelay, targetText: targetText, qInfo: qInfo,
      ms: ms, isCongested: isCongested, isReverseJoin: isReverseJoin, isWindowsFrozen: isWindowsFrozen, canRemoteMutate: canRemoteMutate
    };
  }
  if (typeof window !== "undefined") window.deriveNodeState = deriveNodeState;

  function renderNodes(nodes, status, quota) {
    var box = document.getElementById("nodes");
    if (!box) return;
    var zh = typeof isZh === "function" ? isZh() : true;
    if (!nodes || !nodes.length) {
      if (box.dataset) box.dataset.planKeys = "";
      box.innerHTML = '<div class="small muted nodes-empty-state">' + (zh ? "暂未连接任何节点。" : "No nodes connected yet.") + '<button type="button" class="btn tiny nodes-empty-btn" onclick="switchScene(\'setup\')">' + (zh ? "+ 添加节点" : "+ Add Node") + "</button></div>";
      return;
    }
    var qData = quota || (typeof STATE !== "undefined" && STATE ? STATE.quota : null), qMap = {};
    if (qData && Array.isArray(qData.guards)) qData.guards.forEach(function (g) { if (g.ip) qMap[g.ip] = g; });
    var deriveFn = (typeof window !== "undefined" && window.deriveNodeState) || (typeof globalThis !== "undefined" && globalThis.deriveNodeState);
    function localDerive(n) {
      if (typeof deriveFn === "function") return deriveFn(n, nodes, status, qMap, zh);
      var host = n.host || n.ip, st = (status && status[n.name]) || {}, cap = n.capability || null, lc = n.lifecycle || {}, expBadge = "";
      var isBad = (n.health && n.health !== "ok" && n.health !== "unknown") || (st && (st.ok === false || st.cn_ok === false));
      var isRJ = n.source === "reverse_join" || (cap && cap.mode === "reverse_join"), isWin = n.os === "windows" || n.ssh_user === "Administrator" || (cap && cap.mode === "windows_frozen");
      var canMut = cap ? (cap.controllable === true) : (n.source !== "external" && !isRJ && !isWin && !n.cleanup_pending);
      if (lc.state === "draining") expBadge = '<span class="tag warn">' + esc(lc.badge_text || (zh ? "下线中" : "Draining")) + "</span>";
      else if (lc.state === "expired") expBadge = '<span class="tag bad">' + (zh ? "已过期" : "Expired") + "</span>";
      else if (lc.state === "disabled" || n.enabled === false) expBadge = '<span class="tag">' + (zh ? "已暂停" : "Paused") + "</span>";
      else if (lc.days_left != null && lc.days_left <= 15) expBadge = '<span class="tag warn">' + lc.days_left + (zh ? "天到期" : "d left") + "</span>";
      else if (n.expire_at) {
        var d = Math.ceil((new Date(n.expire_at).getTime() - Date.now()) / 86400000);
        if (d <= 0) expBadge = '<span class="tag bad">' + (zh ? "已过期" : "Expired") + "</span>";
        else if (d <= 15) expBadge = '<span class="tag warn">' + d + (zh ? "天到期" : "d left") + "</span>";
      }
      var isDom = n.role === "relay" || n.role === "standalone" || n.country === "CN", isBonded = Boolean(isDom && n.role === "relay" && n.landing && n.landing.host);
      var targetText = isBonded ? (((nodes.find(function (x) { return (x.host === n.landing.host || x.ip === n.landing.host) && x.type !== "hysteria2"; }) || {}).name) || n.landing.host) : "";
      var qInfo = qMap[host] || ((n.used_gb != null || n.total_gb != null) ? { used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: n.quota_status || "normal", control_supported: n.quota_control_managed === true, reset_day: n.reset_day || null } : null);
      if (qInfo && !qInfo.reset_day && n.reset_day) qInfo.reset_day = n.reset_day;
      return { host: host, st: st, isBad: isBad, expBadge: expBadge, isDomestic: isDom, isBondedRelay: isBonded, targetText: targetText, qInfo: qInfo, isReverseJoin: isRJ, isWindowsFrozen: isWin, canRemoteMutate: canMut };
    }
    function fmtReset(qInfo, n) {
      var d = (qInfo && qInfo.reset_day) || n.reset_day;
      if (!d) return "";
      var num = Number(d), ord = !Number.isFinite(num) ? String(d) : (num + ((num % 100 >= 11 && num % 100 <= 13) ? "th" : ({ 1: "st", 2: "nd", 3: "rd" }[num % 10] || "th")));
      return " · " + (zh ? ("每月 " + d + " 号重置") : ("Resets on " + ord));
    }

    var hostCount = {}, exitHosts = {}, renderedHosts = {}, htmlParts = [], rowPlans = [];
    nodes.forEach(function (n) {
      var h = n.host || n.ip;
      if (h) hostCount[h] = (hostCount[h] || 0) + 1;
      if (h && !(n.role === "relay" || n.role === "standalone" || n.country === "CN") && n.source !== "external" && n.type !== "hysteria2") exitHosts[h] = true;
    });
    var exitHostCount = Object.keys(exitHosts).length;
    var hasUnboundDom = nodes.some(function (x) { return (x.role === "relay" || x.role === "standalone" || x.country === "CN") && !(x.landing && x.landing.host); });

    nodes.forEach(function (n, i) {
      var m = localDerive(n), host = m.host;
      if (host && hostCount[host] > 1 && renderedHosts[host]) { htmlParts.push('<span id="d' + i + '" hidden></span><span id="s' + i + '" hidden></span>'); rowPlans.push({ key: "__shadow_" + i, idx: i, shadow: true }); return; }
      if (host && hostCount[host] > 1) renderedHosts[host] = true;
      var st = m.st, isBad = m.isBad, isDom = m.isDomestic, isBonded = m.isBondedRelay, canMut = m.canRemoteMutate;
      var relayPill = "", detailLine = "", checking = '<span id="s' + i + '">' + (zh ? "检测中..." : "Checking…") + "</span>";
      if (isBonded) {
        if (canMut && exitHostCount > 1) relayPill = '<button type="button" class="btn tiny" onclick="event.stopPropagation();window.ownlineOpenRelayDialogByIndex(' + i + ')" title="' + (zh ? "切换计费流量所走的海外出口服务器" : "Switch paid overseas egress server") + '">' + (zh ? "更换落地 · " : "Egress · ") + esc(m.targetText) + "</button>";
        detailLine = '<div class="relay-pipeline"><span class="pipeline-hop">' + (zh ? "入口 " : "Entry ") + "<b>" + esc(host) + '</b></span><span class="pipeline-arrow"><svg class="ico ico-inline" width="10" height="10"><use href="#i-arrow-right"/></svg><span class="sr-only">' + (zh ? "专线跳板" : "Relay Hop") + '</span></span><span class="pipeline-hop">' + (zh ? "落地 " : "Egress ") + "<b>" + esc(m.targetText) + '</b></span><span class="relay-tail">' + (n.port || 443) + " · " + checking + "</span></div>";
      } else if (isDom) {
        if (canMut && exitHostCount === 1) {
          var pk = host || n.name, pm = (typeof window !== "undefined" && (window.__ownlineAutoPairedRelays = window.__ownlineAutoPairedRelays || {})) || null;
          if (pk && pm && !pm[pk] && (typeof location === "undefined" || location.protocol !== "file:") && typeof setTimeout === "function") { pm[pk] = true; setTimeout(function () { var fn = (typeof autoPairRelay === "function") ? autoPairRelay : (typeof window !== "undefined" && window.ownlineAutoPairRelay); if (typeof fn === "function") fn({ silent: true }); }, 60); }
        } else if (canMut && exitHostCount > 1) relayPill = '<button class="btn tiny primary" type="button" onclick="event.stopPropagation();window.ownlineOpenRelayDialogByIndex(' + i + ')">' + (zh ? "选择落地出口服务器" : "Select Egress Server") + "</button>";
        detailLine = (zh ? "国内入口: " : "Entry: ") + esc(host) + " · " + (n.port || 443) + " · " + checking + " · " + (exitHostCount === 1 ? (zh ? "正在自动建立专线中转" : "Auto-pairing relay") : (zh ? "待接入海外出口服务器" : "Awaiting overseas egress server"));
      } else detailLine = esc(host) + " · " + (n.port || 443) + " · " + checking;
      var ispPill = "", ispCompactPill = "", ispHost = "";
      if (n.isp) {
        ispHost = esc(n.isp.server) + ":" + (n.isp.server_port || "");
        var ispClick = canMut ? (' class="tag ok tag-clickable" onclick="event.stopPropagation();window.ownlineMountIsp(' + i + ')"') : ' class="tag"';
        var ispTip = canMut ? (zh ? "已挂载静态住宅 IP 出口（点击修改或解绑）" : "Mounted static residential IP egress (click to edit/unmount)") : (zh ? "已挂载静态住宅 IP 出口" : "Mounted static residential IP egress");
        ispCompactPill = "<span" + ispClick + ' title="' + ispTip + '"><svg class="ico ico-lead" width="12" height="12"><use href="#i-home"/></svg>' + (zh ? "住宅 IP" : "Residential IP") + "</span>";
        ispPill = "<span" + ispClick + (canMut ? (' title="' + ispTip + '"') : "") + '><svg class="ico ico-lead" width="13" height="13"><use href="#i-home"/></svg>' + (zh ? ("住宅 IP · " + ispHost) : ("Residential Egress: " + ispHost)) + "</span>";
      } else if (!isDom && n.role !== "relay" && canMut) {
        ispPill = '<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineMountIsp(' + i + ')" title="' + (zh ? "挂载第三方付费静态住宅 IP 出口" : "Mount paid static residential IP egress") + '"><svg class="ico ico-lead" width="12" height="12"><use href="#i-plus"/></svg>' + (zh ? "绑定住宅 IP" : "Mount ISP") + "</button>";
      }
      var qInfo = m.qInfo, quotaRow = "";
      if (qInfo && qInfo.total_gb != null && Number(qInfo.total_gb) > 0) {
        var usedN = Number(qInfo.used_gb || 0), totalN = Number(qInfo.total_gb || 0), pctN = qInfo.percent != null ? Number(qInfo.percent) : Math.round((usedN / totalN) * 100);
        var tripped = pctN >= 85 || qInfo.status === "tripped", warnQ = pctN >= 75 && pctN < 85;
        var noteBadge = tripped ? ('<span class="tag bad tag-inline">' + (zh ? "已触发保护" : "Protection Tripped") + "</span>") : (qInfo.control_supported === false ? ('<span class="tag tag-inline">' + (zh ? "仅告警" : "Alert Only") + "</span>") : "");
        var barHtml = pctN >= 75 ? ('<div class="node-quota-bar"><i class="node-quota-fill' + (tripped ? " is-tripped" : (warnQ ? " is-warn" : "")) + '" style="--pct:' + Math.max(0, Math.min(1, pctN / 100)) + '"></i></div>') : "";
        quotaRow = '<div class="node-quota-row">' + barHtml + '<span class="node-quota-text"><strong>' + (Math.round(usedN * 10) / 10) + "</strong> / " + Math.round(totalN) + ' GB <span class="muted">(' + Math.round(pctN) + "%)</span>" + fmtReset(qInfo, n) + "</span>" + noteBadge + "</div>";
      } else if (qInfo && qInfo.used_gb != null) {
        quotaRow = '<div class="node-quota-row"><span class="node-quota-text">' + (zh ? "本月已统计：<strong>" : "Monthly Usage: <strong>") + (Math.round(Number(qInfo.used_gb) * 10) / 10) + " GB</strong>" + fmtReset(qInfo, n) + ' <span class="muted">' + (zh ? "（未配置流量包上限）" : "(No traffic limit set)") + "</span></span></div>";
      }
      var advHtml = "";
      if (isBad) {
        var advTitle = "", advReason = "", advCls = "adv error", advBtns = [];
        if (st && st.cn_ok === false) {
          advCls = "adv error warn"; advTitle = zh ? "国内直连不通 · 疑似被墙" : "Blocked in China";
          advReason = zh ? "国内网络握手受阻，系统已优先启用抗丢包加速通道；若持续阻断可接入国内专线跳板。" : "Handshake from China blocked. Add a domestic relay VPS if blockage persists.";
          if (canMut && !isDom && hasUnboundDom) advBtns.push('<button type="button" class="adv-btn primary" onclick="window.ownlineBindDomesticRelayFor(\'' + esc(host) + '\')"><svg class="ico" width="11" height="11"><use href="#i-plus"/></svg>' + (zh ? "绑定专线跳板" : "Bind Relay") + "</button>");
        } else if (st && st.reason === "port") {
          advTitle = zh ? "服务未响应 · 端口阻断" : "Port Blocked"; advReason = zh ? ((n.port || 443) + " 端口未放行或服务未启动") : ("Port " + (n.port || 443) + " unreachable");
          advBtns.push('<button type="button" class="adv-btn" onclick="window.ownlineEditNodeByIndex(' + i + ')">' + (zh ? "修改端口" : "Edit Port") + "</button>");
        } else if (st && st.reason === "tls") {
          advTitle = zh ? "安全握手失败 · 证书异常" : "TLS Handshake Failed"; advReason = zh ? "端口已通但握手失败" : "TCP reachable, TLS handshake failed";
          if (canMut) advBtns.push('<button type="button" class="adv-btn" onclick="window.ownlineRotateKeyByIndex(' + i + ')">' + (zh ? "重置密钥" : "Reset Key") + "</button>");
        } else {
          var rMapZh = { proxy: "", port: "节点端口未响应", tls: "安全握手失败", landing: "国内中转无法连接海外落地节点", role_mismatch: "出口仍为国内地址", blocked: "网络探测受阻" };
          var rMapEn = { proxy: "", port: "Node port unreachable", tls: "TLS handshake failed", landing: "Unable to reach landing egress node", role_mismatch: "Egress IP resolves to domestic network", blocked: "Probe traffic blocked" };
          var rk = st && st.reason ? String(st.reason) : "";
          advTitle = (n.advice && n.advice.text) || (zh ? "连接异常" : "Connection Error");
          if (advTitle === "机器活着但代理不通") advTitle = "代理转发异常 · 入口可达";
          advReason = (n.advice && n.advice.reason) || (zh ? rMapZh[rk] : rMapEn[rk]) || "";
          if (/^自测[：:]/.test(advReason)) advReason = "";
        }
        if (n.source !== "external") advBtns.push('<button type="button" class="adv-btn" onclick="window.ownlineRecheckNode(\'' + esc(n.name) + '\', this)"><svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>' + (zh ? "重新检测" : "Recheck") + "</button>");
        advHtml = '<div class="' + advCls + '"><div class="adv-text"><div class="adv-title"><svg class="ico" width="13" height="13"><use href="#i-alert"/></svg> ' + esc(advTitle) + "</div>" + (advReason ? ("<span>" + esc(advReason) + "</span>") : "") + "</div>" + (advBtns.length ? ('<div class="adv-actions">' + advBtns.join("") + "</div>") : "") + "</div>";
      }

      var statusBadges = (n.isp ? ispCompactPill : "") + (isBonded ? ('<span class="tag ' + (isBad ? "" : "ok") + '">' + (zh ? "专线加速" : "Relay") + "</span>") : "");
      var ispDrawerBtn = canMut ? (!n.isp ? ispPill : ('<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineMountIsp(' + i + ')"><svg class="ico ico-lead" width="12" height="12"><use href="#i-home"/></svg>' + (zh ? ("住宅 IP · " + ispHost) : ("Residential Egress: " + ispHost)) + "</button>")) : (n.isp ? ispPill : "");
      var drawerActions = relayPill + ispDrawerBtn + (n.cleanup_pending ? ('<button class="btn tiny btn-danger-outline" type="button" onclick="event.stopPropagation();window.ownlineDelNode(' + i + ')">' + (zh ? "彻底删除" : "Delete Permanently") + "</button>") : "");
      var capBadge = n.source === "external" ? ('<span class="tag">' + (zh ? "外部" : "External") + "</span>") : (m.isReverseJoin ? ('<span class="tag">' + (zh ? "免密接入 · 本机运维" : "Reverse Join · Local Ops") + "</span>") : (m.isWindowsFrozen ? ('<span class="tag">' + (zh ? "Windows · 已冻结" : "Windows · Frozen") + "</span>") : ""));
      var nodeKey = String(host || n.name || i);
      var nmetaInner = "<b>" + esc(n.name) + capBadge + m.expBadge + statusBadges + "</b><small>" + detailLine + "</small>" + quotaRow + advHtml;
      var drawerInner = (drawerActions ? ('<div class="drawer-group">' + drawerActions + "</div>") : "") + '<button class="btn tiny" type="button" onclick="event.stopPropagation();window.ownlineNodeMenu(' + i + ')">' + (zh ? "更多选项…" : "More…") + "</button>";
      rowPlans.push({ key: nodeKey, idx: i, shadow: false, nmetaInner: nmetaInner, drawerInner: drawerInner });
      htmlParts.push('<div class="node" id="node-row-' + i + '" data-node-key="' + esc(nodeKey) + '"><div class="node-main" style="anchor-name:--node-anchor-' + i + '" onclick="window.ownlineToggleNodeDrawer(' + i + ')"><span class="dot" id="d' + i + '"></span><div class="nmeta">' + nmetaInner + '</div><button class="more" type="button" popovertarget="node-drawer-' + i + '" aria-expanded="false" aria-controls="node-drawer-' + i + '" aria-label="' + (zh ? "展开操作" : "Toggle drawer") + '" onclick="event.stopPropagation();if(!(typeof HTMLElement!==\'undefined\'&&Object.hasOwn(HTMLElement.prototype,\'popover\'))){window.ownlineToggleNodeDrawer(' + i + ');}"><svg class="ico node-chevron" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="6 9 12 15 18 9"/></svg></button></div><div class="node-drawer" id="node-drawer-' + i + '" popover="auto" style="position-anchor:--node-anchor-' + i + '">' + drawerInner + "</div></div>");
    });

    var canReconcile = Boolean(box.dataset && box.children && typeof box.querySelector === "function"), planSig = rowPlans.map(function (p) { return p.key + "#" + p.idx; }).join("|");
    if (canReconcile && box.dataset.planKeys === planSig && box.children.length > 0) {
      rowPlans.forEach(function (p) {
        if (p.shadow) return;
        var rowEl = box.querySelector("#node-row-" + p.idx), nmetaEl = rowEl && rowEl.querySelector(".nmeta"), dEl = rowEl && rowEl.querySelector("#node-drawer-" + p.idx);
        if (nmetaEl && rowEl.dataset && rowEl.dataset.metaSig !== p.nmetaInner) {
          var hadFocus = Boolean(typeof document !== "undefined" && document.activeElement && nmetaEl.contains && nmetaEl.contains(document.activeElement) && document.activeElement.classList && document.activeElement.classList.contains("adv-btn"));
          nmetaEl.innerHTML = p.nmetaInner; rowEl.dataset.metaSig = p.nmetaInner;
          if (hadFocus) { var nb = nmetaEl.querySelector(".adv-btn"); if (nb && typeof nb.focus === "function") nb.focus({ preventScroll: true }); }
        }
        if (dEl && dEl.dataset && dEl.dataset.drawerSig !== p.drawerInner) { dEl.innerHTML = p.drawerInner; dEl.dataset.drawerSig = p.drawerInner; }
      });
      return paintStatus();
    }
    var prevOpenKey = "", prevFocusKey = "";
    if (canReconcile) {
      var openD = box.querySelector(".node-drawer.is-popover-open");
      if (!openD) try { openD = box.querySelector(".node-drawer:popover-open"); } catch (_) {}
      if (openD && openD.closest) { var oRow = openD.closest(".node"); if (oRow && oRow.dataset) prevOpenKey = oRow.dataset.nodeKey || ""; }
      if (typeof document !== "undefined" && document.activeElement && document.activeElement.closest) { var fRow = document.activeElement.closest(".node"); if (fRow && box.contains && box.contains(fRow) && fRow.dataset) prevFocusKey = fRow.dataset.nodeKey || ""; }
    }
    box.innerHTML = htmlParts.join("");
    if (canReconcile) {
      box.dataset.planKeys = planSig;
      rowPlans.forEach(function (p) {
        if (p.shadow) return;
        var r = box.querySelector("#node-row-" + p.idx), d = r && r.querySelector("#node-drawer-" + p.idx);
        if (r && r.dataset) r.dataset.metaSig = p.nmetaInner;
        if (d && d.dataset) d.dataset.drawerSig = p.drawerInner;
      });
    }
    if (typeof bindNodePopovers === "function") bindNodePopovers(box);
    if (canReconcile && (prevOpenKey || prevFocusKey)) {
      rowPlans.forEach(function (p) {
        if (p.shadow) return;
        if (prevOpenKey && p.key === prevOpenKey && typeof toggleNodeDrawer === "function") toggleNodeDrawer(p.idx);
        if (prevFocusKey && p.key === prevFocusKey) { var mBtn = box.querySelector("#node-row-" + p.idx + " .more"); if (mBtn && typeof mBtn.focus === "function") mBtn.focus({ preventScroll: true }); }
      });
    }
    paintStatus();
  }

  function _zh() { return typeof isZh === "function" ? isZh() : true; }
  function _byId(id) { return document.getElementById(id); }
  function _postJson(url, body) { return jsonRequest(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }); }
  function _errDlg(title, err, ok) { return dialog({ title: title, message: (err && err.message) ? err.message : String(err || "未知错误"), cancelText: null, confirmText: ok || "确定" }); }
  function _ux(method, a, b) { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker[method](a, b); }
  function _postAction(url, body, errTitle, okToast, okBtn, fallbackErr) {
    return _postJson(url, body).then(function (d) {
      if (!d.ok) return _errDlg(errTitle, d.error || fallbackErr, okBtn);
      if (okToast && typeof toast === "function") toast(okToast);
      refreshState();
    }).catch(function (e) { _errDlg(errTitle, e, okBtn); });
  }
  function notifyInlineOrDialog(title, message) {
    if (typeof dialog === "function") return dialog({ title: title, message: message, cancelText: null, confirmText: "确定" });
    if (typeof alert === "function") alert(message || title);
    return Promise.resolve();
  }

  function nodeMenu(i) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var n = NODES[i], st = STATUS[n.name], zh = typeof isZh === "function" ? isZh() : true, cap = n.capability || null;
    var isRJ = n.source === "reverse_join" || (cap && cap.mode === "reverse_join"), isWin = n.os === "windows" || n.ssh_user === "Administrator" || (cap && cap.mode === "windows_frozen");
    var canMut = cap ? (cap.controllable === true) : (n.source !== "external" && !isRJ && !isWin && !n.cleanup_pending);
    var items = [{ label: zh ? "设置到期提醒" : "Set Expiration Notice", id: "lifecycle" }];
    if (canMut) items.push({ label: zh ? "重置密钥（断开所有设备）" : "Reset Key (Disconnect All Devices)", id: "rotate" });
    items.push({ label: n.cleanup_pending ? (zh ? "彻底删除节点" : "Delete Permanently") : (zh ? "删除节点" : "Delete Node"), id: "del", danger: true });
    var ms = st && st.cn_ms != null ? st.cn_ms : (st && st.ms != null ? st.ms : null), summary = "";
    if (n.source === "external") summary = zh ? "外部订阅节点" : "External Subscription Node";
    else if (isRJ) summary = zh ? "免密反向接入（仅观测与订阅，本机运维）" : "Reverse Join (Observe-Only, Local Ops)";
    else if (isWin) summary = zh ? "Windows 节点（受控分支已冻结）" : "Windows Node (Remote Control Frozen)";
    else if (st && st.ok === false) {
      var rZh = { port: "端口阻断", proxy: "代理转发不通", tls: "安全握手失败", landing: "无法连接落地", role_mismatch: "出口仍为国内" };
      var rEn = { port: "Port Blocked", proxy: "Proxy Egress Failed", tls: "TLS Failed", landing: "Landing Unreachable", role_mismatch: "Domestic Egress" };
      var mr = st.reason ? String(st.reason) : "";
      summary = zh ? ("服务异常 · " + (rZh[mr] || "连接不通")) : ("Offline · " + (rEn[mr] || "Unreachable"));
    } else if (st && st.cn_ok === false) summary = zh ? "国内直连不通" : "Unreachable from China";
    else if (st && st.ok) summary = ms != null ? (zh ? ("在线 · 延迟 " + ms + "ms") : ("Online · " + ms + "ms")) : (zh ? "在线" : "Online");
    else summary = zh ? "未验证" : "Unverified";
    choose(n.name, (n.host || n.ip) + (zh ? " · 端口 " : " · Port ") + (n.port || 443) + "\n" + summary, items).then(function (k) {
      var act = items[k] && items[k].id;
      if (act === "lifecycle") setNodeLifecycle(i); else if (act === "rotate") rotateKey(i); else if (act === "del") delNode(i);
    });
  }

  function drillRelaySwitch(i) {
    var n = NODES[i];
    if (!n || n.role !== "relay") return;
    var cur = (n.landing_policy && n.landing_policy.active_target) || (n.landing && n.landing.host) || "";
    var cands = (NODES || []).filter(function (x) { var h = x.host || x.ip; return h && h !== cur && x.role !== "relay" && x.role !== "standalone" && x.type !== "hysteria2"; });
    if (!cands.length) return _errDlg("暂无备选落地节点", "请先添加至少两台海外出口服务器后再切换中转落地。");
    var next = cands[0], nextHost = next.host || next.ip, nextName = (next.name || nextHost) + " (" + nextHost + ")";
    dialog({ title: "切换中继落地出口", message: '将节点 "' + n.name + '" 的出口落地切换至：' + nextName + "？\n\n切换时将同步更新远端转发配置并验证真实出网。", confirmText: "切换出口", cancelText: "取消" }).then(function (y) {
      if (y) _postAction("/api/relay/switch", { name: n.name, target: nextHost }, "切换失败", "中继出口已切换至 " + nextName);
    });
  }
  function setNodeLifecycle(i) {
    var n = NODES[i], zh = _zh(), lc = n.lifecycle || {};
    formSheet((zh ? '设置到期提醒 · "' : 'Expiration Notice · "') + n.name + '"', [
      { label: zh ? "到期日期（如 2026-12-31）" : "Expiration Date (YYYY-MM-DD)", value: lc.expire_at || n.expire_at || "", ph: zh ? "年-月-日（留空为长期有效）" : "YYYY-MM-DD (leave empty for none)" }
    ], zh ? "保存" : "Save").then(function (vals) {
      if (!vals) return;
      var exp = vals[0].trim();
      _postAction("/api/editnode", { name: n.name, expire_at: exp, lifecycle: { expire_at: exp, state: lc.state || "active" } }, zh ? "更新失败" : "Update Failed", zh ? "到期提醒已更新" : "Expiration notice updated", zh ? "确定" : "OK");
    });
  }
  function toggleNode(i) {
    var n = NODES[i], willEnable = n.enabled === false;
    _postAction("/api/editnode", { name: n.name, enabled: willEnable }, "操作失败", willEnable ? "节点已恢复" : "节点已暂停");
  }

  function isValidProxyHost(host) {
    var s = String(host || "").trim();
    if (!s || s.length > 253 || /[\s\x00-\x1f\x7f\\/@]/.test(s) || s.indexOf("://") >= 0) return false;
    var ipv4 = s.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
    if (ipv4) return [1, 2, 3, 4].every(function (k) { return Number(ipv4[k]) >= 0 && Number(ipv4[k]) <= 255; });
    if (/^\[[0-9a-fA-F:]+\]$/.test(s) || (s.indexOf(":") >= 0 && /^[0-9a-fA-F:]+$/.test(s))) return true;
    return /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/.test(s);
  }

  function parseWebshareProxy(raw) {
    if (!raw || !String(raw).trim()) return null;
    var t = String(raw).trim(), curlUser = "", curlPass = "";
    var validHost = function (h) { var s = String(h || "").trim(); return Boolean(s && s.length <= 253 && !/[\s\x00-\x1f\x7f\\/@]/.test(s) && s.indexOf("://") < 0 && /^[A-Za-z0-9.\-:\[\]]+$/.test(s)); };
    if ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'"))) t = t.slice(1, -1).trim();
    if (t.indexOf("curl") >= 0) {
      var mUser = t.match(/(?:--proxy-user|-U)(?:=|\s+)(?:"([^"]+)"|'([^']+)'|([^\s"']+))/);
      if (mUser) {
        var rawCred = String(mUser[1] != null ? mUser[1] : (mUser[2] != null ? mUser[2] : (mUser[3] || ""))).trim(), cIdx = rawCred.indexOf(":");
        if (cIdx >= 0) { curlUser = rawCred.slice(0, cIdx).trim(); curlPass = rawCred.slice(cIdx + 1).trim(); } else if (rawCred) curlUser = rawCred;
      }
      var mCurl = t.match(/(?:--proxy|-x)(?:=|\s+)["']?([^"'\s]+)["']?/i);
      if (mCurl) t = mCurl[1].trim();
    }
    t = t.replace(/\/+$/, "");
    var parts = t.split(":");
    if (parts.length >= 4 && /^\d+$/.test(parts[1])) {
      var p4 = parseInt(parts[1], 10), h4 = parts[0].trim();
      if (p4 > 0 && p4 < 65536 && validHost(h4)) return { type: "socks", server: h4, server_port: p4, username: parts[2].trim(), password: parts.slice(3).join(":").trim() };
    }
    if (parts.length === 2 && /^\d+$/.test(parts[1]) && t.indexOf("//") === -1 && t.indexOf("@") === -1) {
      var p2 = parseInt(parts[1], 10), h2 = parts[0].trim();
      if (p2 > 0 && p2 < 65536 && validHost(h2)) return { type: "socks", server: h2, server_port: p2, username: curlUser, password: curlPass };
    }
    var m = t.match(/^(?:(socks5?|https?):\/\/)?(?:([^:@\s]+)(?::([^@\s]+))?@)?([a-zA-Z0-9.-]+):(\d+)$/i);
    if (m) {
      var pNum = parseInt(m[5], 10), hm = m[4].trim();
      if (pNum > 0 && pNum < 65536 && validHost(hm)) return { type: m[1] && m[1].toLowerCase().indexOf("http") >= 0 ? "http" : "socks", server: hm, server_port: pNum, username: m[2] ? decodeURIComponent(m[2]) : curlUser, password: m[3] ? decodeURIComponent(m[3]) : (m[2] ? "" : curlPass) };
    }
    return null;
  }

  function mountIsp(i) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var n = NODES[i];
    if (!n) return;
    var zh = _zh(), cur = n.isp || null;
    var curDesc = cur ? ('<div class="isp-active-card"><div class="isp-active-head"><b>' + (zh ? "当前住宅出口：" : "Active Residential Egress:") + '</b><span class="isp-proto-tag">' + esc(cur.type || "socks").toUpperCase() + '</span></div><code class="isp-active-uri">' + esc((cur.type || "socks") + "://" + (cur.username ? (cur.username + "@") : "") + cur.server + ":" + cur.server_port) + "</code></div>") : "";
    var content = '<div class="isp-sheet-head"><h2 class="isp-sheet-title">' + (zh ? ('住宅 IP 出口 · "' + esc(n.name) + '"') : ('Residential IP · "' + esc(n.name) + '"')) + '</h2><div class="isp-badge-row"><span class="isp-adapt-badge">已深度适配 Webshare</span><span class="small muted">' + (zh ? "自动识别协议并验证链式出网" : "Auto-detects protocol & verifies chained egress") + '</span></div><div class="isp-rule-callout"><b>防泄漏与分流建议：</b>Clash/Mihomo 订阅已内置防 DNS 泄漏与分流规则，保持<b>「规则模式」</b>（Rule）即可锁定 AI 走住宅 IP、国内应用直连；Shadowrocket 请额外导入托管防泄漏规则配置并启用「配置」路由。</div></div>' + curDesc + '<div class="isp-field-block"><div class="isp-field-head"><label for="isp-smart-input">' + (zh ? "静态住宅代理串" : "Proxy Connection String") + '</label><a href="https://www.webshare.io" target="_blank" rel="noopener noreferrer" class="isp-ext-link">' + (zh ? "前往 Webshare（选择「Static Residential」静态住宅）" : "Get Webshare (choose Static Residential)") + '</a></div><textarea id="isp-smart-input" class="isp-smart-textarea" rows="3" placeholder="ip:port:user:pass&#10;socks5://user:pass@ip:port 或 curl 命令"></textarea><div id="isp-parse-chip" class="isp-parse-chip" hidden></div></div><div id="isp-err" class="small isp-err-msg" hidden></div><div class="sheetbtns sheetbtns-row"><button type="button" class="sbtn cancel">' + (zh ? "取消" : "Cancel") + "</button>" + (cur ? '<button type="button" class="sbtn danger" id="isp-unbind-btn">' + (zh ? "解绑（恢复机房直连）" : "Unmount") + "</button>" : "") + '<button type="button" class="sbtn ok" id="isp-save-btn">' + (zh ? "保存" : "Save") + "</button></div>";

    new Promise(function (resolve) {
      var close = mountSheet(content, resolve, "#isp-smart-input"), active = document.querySelector("dialog.sheet[open]");
      if (!active) return;
      var q = function (sel) { return active.querySelector(sel); }, smart = q("#isp-smart-input"), chip = q("#isp-parse-chip"), errDiv = q("#isp-err");
      if (q(".sbtn.cancel")) q(".sbtn.cancel").addEventListener("click", function () { close(null); });
      if (q("#isp-unbind-btn")) q("#isp-unbind-btn").addEventListener("click", function () { close("unbind"); });
      var showErr = function (msg) { if (errDiv) { errDiv.textContent = msg; errDiv.hidden = false; } };
      var onInput = function () {
        var raw = (smart && smart.value ? smart.value : "").trim();
        if (!raw) { if (chip) chip.hidden = true; return; }
        var p = parseWebshareProxy(raw);
        if (p) {
          if (chip) { chip.className = "isp-parse-chip is-ok"; chip.innerHTML = "<b>" + (zh ? "已识别住宅代理：" : "Parsed proxy: ") + "</b>" + esc(p.server) + ":" + p.server_port + " (" + (p.type === "http" ? "HTTP" : "SOCKS5") + (p.username ? (zh ? "，账号: " : ", user: ") + esc(p.username) : (zh ? "，IP 授权" : ", IP auth")) + ")"; chip.hidden = false; }
          if (errDiv) errDiv.hidden = true;
        } else if (chip) { chip.className = "isp-parse-chip is-warn"; chip.textContent = zh ? "请粘贴 ip:port:user:pass、socks5://user:pass@ip:port 或 curl 命令。" : "Paste ip:port:user:pass, socks5://user:pass@ip:port, or curl command."; chip.hidden = false; }
      };
      if (smart) { smart.addEventListener("input", onInput); smart.addEventListener("paste", function () { setTimeout(onInput, 20); }); }
      if (q("#isp-save-btn")) q("#isp-save-btn").addEventListener("click", function () {
        var val = (smart && smart.value ? smart.value : "").trim();
        if (!val) return showErr(zh ? "请粘贴静态住宅代理连接串" : "Please paste a residential proxy connection string");
        var p = parseWebshareProxy(val);
        if (!p || !p.server || !p.server_port) return showErr(zh ? "格式无法识别，请使用 ip:port:user:pass 或 socks5://user:pass@ip:port" : "Unrecognized format; use ip:port:user:pass or socks5://user:pass@ip:port");
        if (!isValidProxyHost(p.server)) return showErr(zh ? "服务器地址格式无效，请输入合法的 IP 地址或域名" : "Invalid proxy server address");
        var pNum = parseInt(p.server_port, 10);
        if (isNaN(pNum) || pNum < 1 || pNum > 65535) return showErr(zh ? "端口必须是 1 到 65535 之间的整数" : "Port must be between 1 and 65535");
        var obj = { type: p.type === "http" ? "http" : "socks", server: p.server, server_port: pNum };
        if (p.username) obj.username = p.username; if (p.password) obj.password = p.password;
        close({ isp: obj });
      });
    }).then(function (res) {
      if (!res) return;
      if (location.protocol === "file:") {
        if (res === "unbind") delete n.isp; else n.isp = res.isp;
        renderNodes(NODES, STATUS);
        if (typeof toast === "function") toast(res === "unbind" ? "已恢复机房原生直连（演示模式）" : "静态住宅 IP 出口已生效（演示模式）");
        return;
      }
      var okText = zh ? "确定" : "OK";
      if (res === "unbind") {
        return dialog({ title: zh ? "确认解绑住宅 IP？" : "Unmount Residential IP?", message: zh ? "解绑后将恢复为服务器机房直连出网。" : "Traffic will revert to direct server datacenter egress.", confirmText: zh ? "确认解绑" : "Unmount", danger: true }).then(function (yes) {
          if (yes) _postAction("/api/editnode", { name: n.name, isp: null }, zh ? "解绑失败" : "Unmount Failed", zh ? "已恢复机房直连出网" : "Restored direct datacenter egress", okText);
        });
      }
      _postAction("/api/editnode", { name: n.name, isp: res.url || res.isp }, zh ? "挂载失败" : "Mount Failed", zh ? "静态住宅 IP 出口已生效" : "Static residential IP active", okText, "请检查代理连接串格式或住宅代理连通性。");
    });
  }
  function editNode(i) {
    var n = NODES[i];
    formSheet('修改端口 · "' + n.name + '"', [{ label: "服务端口", value: n.port, type: "number" }], "保存").then(function (v) {
      if (v && v[0] && String(v[0]) !== String(n.port)) _postAction("/api/editnode", { name: n.name, port: v[0] }, "修改失败", "端口已更新为 " + v[0] + "，订阅已同步");
    });
  }

  function rotateKey(i) {
    var n = NODES[i];
    dialog({ title: '重置 "' + n.name + '" 连接密钥？', message: "所有已连接设备将立刻断开，客户端必须重新拉取订阅后才能连接。", confirmText: "重置密钥", danger: true }).then(function (y) {
      if (!y) return;
      _postJson("/api/editnode", { name: n.name, newkey: true }).then(function (d) {
        if (!d.ok) return _errDlg("重置失败", d.error);
        dialog({ title: "密钥已重置", message: "旧密钥已作废。请在手机/电脑客户端刷新订阅以恢复连接。", cancelText: null, confirmText: "确定" }).then(refreshState);
      }).catch(function (e) { _errDlg("重置失败", e); });
    });
  }

  function delNode(i) {
    var n = NODES[i], isPending = n.cleanup_pending === true;
    var title = (isPending ? '彻底删除节点 "' : '删除节点 "') + n.name + '"？';
    var msg = isPending ? "该节点已被移出订阅。确认后将从系统底账中彻底删除该节点记录。" : "该节点将从订阅中彻底移除，并从底账中清除对应记录。";
    if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.setRedline("node_delete");
    return dialog({ title: title, message: msg, confirmText: "确认删除", danger: true }).then(function (yes) {
      if (!yes) { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.finishEpisode("cancelled", { redline: "node_delete" }); return; }
      var postRm = function (b) { return jsonRequest("/api/removenode", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(b) }); };
      var done = function () {
        if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.finishEpisode("completed", { redline: "node_delete" });
        return dialog({ title: "删除完成", message: '已彻底删除节点 "' + n.name + '" 记录。', cancelText: null, confirmText: "确定" }).then(function () { refreshState(); });
      };
      return postRm(isPending ? { name: n.name, cleanup_confirmed: true } : { name: n.name }).then(function (d) {
        if (!d.ok) return dialog({ title: "删除失败", message: d.error || "未知错误", cancelText: null, confirmText: "确定" });
        if (d.cleanup_pending === true && !isPending) {
          return postRm({ name: n.name, cleanup_confirmed: true }).then(function (d2) {
            return !d2.ok ? dialog({ title: "删除失败", message: d2.error || "未知错误", cancelText: null, confirmText: "确定" }) : done();
          });
        }
        return done();
      }).catch(function (e) { return dialog({ title: "删除失败", message: String(e), cancelText: null, confirmText: "确定" }); });
    });
  }

  function rotate() {
    _ux("setRedline", "sub_rotate");
    dialog({ title: "确认撤销旧订阅链接？", message: "撤销后原订阅立即失效，所有手机与电脑客户端必须重新导入新订阅。", confirmText: "撤销并生成新链接", danger: true }).then(function (yes) {
      if (!yes) return _ux("finishEpisode", "cancelled", { redline: "sub_rotate" });
      jsonRequest("/api/rotate", { method: "POST" }).then(function (d) {
        if (!d.ok) return _errDlg("操作失败", d.error);
        _ux("finishEpisode", "completed", { redline: "sub_rotate" });
        dialog({ title: "订阅链接已更新", message: "新的订阅地址：\n" + d.url, cancelText: null, confirmText: "确定" }).then(refreshState);
      }).catch(function (e) { _errDlg("操作失败", e); });
    });
  }

  function health() {
    var box = _byId("health"), secLogs = _byId("section-logs");
    if (!box) return;
    if (secLogs && !secLogs.open) secLogs.open = true;
    box.innerHTML = '<div class="small muted health-loading">正在诊断系统与节点健康状态...</div>';
    var rows = [], add = function (ok, txt, adv) { rows.push({ ok: ok, txt: txt, adv: adv || "" }); };
    var tasks = [
      jsonRequest("/api/nodes").then(function (j) { add(true, "管理接口正常（已加载 " + (Array.isArray(j) ? j.length : 0) + " 个节点）"); }).catch(function () { add(false, "管理接口不可达", "后端进程未响应或网络中断"); }),
      jsonRequest("/api/status.json").then(function (s) {
        NODES.forEach(function (n) {
          var st = s[n.name], ok = Boolean(st && st.ok && st.cn_ok !== false && (n.health === "ok" || !n.health)), msNote = st && st.ms != null ? (st.ms + "ms" + (st.self_probe ? " · 探针本机" : "")) : "";
          add(ok, n.name + (ok ? (" 在线 " + msNote) : (st && st.cn_ok === false ? " 国内直连阻断（疑似被封锁）" : " 无法连接")), ok ? "" : (st && st.cn_ok === false ? "海外可达但国内直连受阻，建议绑定中转专线或更换端口" : (n.health_detail || "服务器进程未运行或防火墙阻断，请登录服务器排查")));
        });
      }).catch(function () { add(false, "探活数据不可用", "后台定时探活任务尚未生成数据"); }),
      jsonRequest("/usage.json").then(function (u) {
        var bad = null, cnt = 0;
        for (var k in u) { if (k.charAt(0) === "_") continue; cnt++; if (u[k] && u[k].error) bad = k; }
        add(!bad, cnt ? ("腾讯云流量采集（" + cnt + " 台实例）") : "未关联腾讯云实例", bad ? (bad + " 采集失败") : "未配置云 API 凭据（使用网卡流量统计）");
      }).catch(function () { add(false, "腾讯云流量快照不可用", "未配置腾讯云 API 凭据或尚未同步"); })
    ];
    var sub = _byId("suburl").textContent.trim();
    if (sub && sub !== "订阅链接暂不可用") tasks.push(fetch(safeUrl(sub), { cache: "no-store" }).then(function (r) { add(r.ok, "订阅分发正常（HTTP " + r.status + "）"); }).catch(function () { add(false, "订阅拉取失败", "订阅令牌已撤销或管理端离线"); }));
    Promise.all(tasks).then(function () {
      var bad = rows.filter(function (r) { return !r.ok; }).length;
      box.innerHTML = '<p class="small health-summary ' + (bad ? "is-bad" : "is-ok") + '">' + (bad ? ("检测到 " + bad + " 项异常") : "全部服务运行正常") + "</p>" +
        rows.map(function (r) { return '<div class="hitem ' + (r.ok ? "ok" : "bad") + '"><b><svg class="ico ico-lead-md" width="14" height="14"><use href="' + (r.ok ? "#i-check" : "#i-x") + '"/></svg>' + esc(r.txt) + "</b>" + (r.ok ? "" : "<i>" + esc(r.adv) + "</i>") + "</div>"; }).join("");
    });
  }
  function loadSyslog(srv) {
    var box = _byId("syslog-box");
    if (!box) return;
    box.style.display = "block"; box.textContent = "正在读取 " + srv + " 日志...";
    jsonRequest("/api/syslogs?service=" + encodeURIComponent(srv) + "&lines=60").then(function (d) {
      if (!d.ok) { box.textContent = "读取失败：" + (d.error || "未知错误"); return; }
      box.textContent = (d.lines && d.lines.length) ? d.lines.join("\n") : "（暂无日志输出）"; box.scrollTop = box.scrollHeight;
    }).catch(function (e) { box.textContent = "请求失败：" + String(e); });
  }
  function copyDiagInfo(btn) {
    var orig = btn ? btn.textContent : "", finishBtn = function (ok) { if (!btn) return; btn.textContent = ok ? "已复制诊断" : "复制失败"; btn.disabled = false; setTimeout(function () { btn.textContent = orig; }, ok ? 1600 : 1800); };
    if (btn) { btn.textContent = "正在生成..."; btn.disabled = true; }
    Promise.all([jsonRequest("/api/nodes").catch(function () { return []; }), jsonRequest("/api/status.json").catch(function () { return {}; }), jsonRequest("/api/logs?limit=30").catch(function () { return { logs: [] }; })]).then(function (res) {
      var ns = res[0] || [], st = res[1] || {}, lg = (res[2] && res[2].logs) || [], lines = ["=== Evergreen · OwnLine 诊断快照 (" + new Date().toISOString() + ") ===", "[节点状态]:"];
      ns.forEach(function (n) {
        var s = st[n.name] || {}, pTxt = "未测", cnTxt = "未测";
        if (n.type === "hysteria2") {
          var par = ns.find(function (x) { return (x.host === n.host || x.ip === n.host) && x.type !== "hysteria2"; }), ps = par ? st[par.name] : null;
          pTxt = ps && ps.ok ? (ps.ms + "ms(宿主同端口)") : "免探活(UDP通道)"; cnTxt = "客户端实测";
        } else {
          if (s.ok) pTxt = s.ms + "ms" + (s.self_probe ? "(本机)" : ""); else if (s.ok === false) pTxt = "异常:" + (s.reason || "连接失败");
          if (s.cn_ok) cnTxt = s.cn_ms + "ms"; else if (s.cn_ok === false) cnTxt = "阻断";
        }
        lines.push("  - " + n.name + " (" + (n.type || "vless") + "): health=" + (n.health || "-") + ", exit_ip=" + (n.exit_ip || "-") + ", 主控探活=" + pTxt + ", 国内探活=" + cnTxt);
      });
      lines.push("", "[近期日志]:");
      lg.forEach(function (l) { lines.push("  [" + l.ts + "] [" + l.level + "] [" + (l.src || l.source) + "] " + redactLog(l.msg || l.message)); });
      var text = lines.join("\n") + "\n";
      if (typeof copySetupText === "function") copySetupText(text).then(finishBtn);
      else if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(text).then(function () { finishBtn(true); }).catch(function () { finishBtn(false); });
      else finishBtn(false);
    }).catch(function () { if (btn) { btn.textContent = orig; btn.disabled = false; } });
  }

  function openRelayDialog(name, host) {
    if (typeof closeAllNodePopovers === "function") closeAllNodePopovers();
    var dlg = _byId("relay-dialog"), list = _byId("relay-targets-list"), title = _byId("relay-dialog-title");
    if (!dlg || !list) return;
    if (title) title.textContent = "将【" + name + "】设为加速中转";
    var seen = {}, exits = (NODES || []).filter(function (x) {
      var h = x.host || x.ip;
      if (!h || seen[h] || x.role === "relay" || x.role === "standalone" || x.country === "CN" || h === host || x.type === "hysteria2") return false;
      seen[h] = true; return true;
    });
    if (!exits.length) list.innerHTML = '<div class="small muted relay-empty-msg">当前暂无可用的海外出口服务器</div>';
    else {
      list.innerHTML = exits.map(function (ex) {
        var h = ex.host || ex.ip, st = STATUS[ex.name], ping = st && st.ms != null ? ("延迟 " + st.ms + "ms") : "待测速";
        return '<button type="button" class="btn relay-target-btn" data-relay-name="' + esc(name) + '" data-target-host="' + esc(h) + '"><div><div class="relay-target-name">' + esc(ex.name) + '</div><div class="small muted relay-target-sub">' + esc(h) + " · " + esc(ping) + '</div></div><span class="tag ok tag-compact">建立专线</span></button>';
      }).join("");
      list.querySelectorAll(".relay-target-btn").forEach(function (btn) {
        btn.addEventListener("click", function () { submitRelayBind(btn.getAttribute("data-relay-name") || "", btn.getAttribute("data-target-host") || ""); });
      });
    }
    dlg.showModal();
  }

  function submitRelayBind(name, targetHost) {
    var dlg = _byId("relay-dialog");
    if (dlg) { if (typeof window !== "undefined" && typeof window.ownlineCloseDialog === "function") window.ownlineCloseDialog(dlg); else dlg.close(); }
    if (typeof window !== "undefined") window.isRelayMutating = true;
    _postJson("/api/relay/bind", { name: name, target: targetHost }).then(function (res) {
      if (res && res.ok) { if (typeof toast === "function") toast("已更新中转落地出口"); refreshState(); } else notifyInlineOrDialog("绑定中转失败", (res && res.error) || "未知错误");
    }).catch(function (err) { notifyInlineOrDialog("绑定请求失败", err.message); }).finally(function () { if (typeof window !== "undefined") window.isRelayMutating = false; });
  }
  function unbindRelay(name) {
    var ask = typeof dialog === "function" ? dialog({ title: "解除中转加速？", message: "将【" + name + "】恢复为独立服务器，不再经由该节点转发。", confirmText: "确认解除", danger: true }) : Promise.resolve(typeof confirm === "function" ? confirm("确定要解除【" + name + "】的中转关系，将其恢复为独立服务器吗？") : true);
    ask.then(function (yes) {
      if (!yes) return;
      if (typeof window !== "undefined") window.isRelayMutating = true;
      _postJson("/api/relay/unbind", { name: name }).then(function (res) {
        if (res && res.ok) refreshState(); else notifyInlineOrDialog("解除中转失败", (res && res.error) || "未知错误");
      }).catch(function (err) { notifyInlineOrDialog("请求失败", err.message); }).finally(function () { if (typeof window !== "undefined") window.isRelayMutating = false; });
    });
  }

  var _autoHealedHy2Hosts = {}, _autoPairedRelayHosts = {}, isTogglingHy2 = false;
  if (typeof window !== "undefined") window.isTogglingHy2 = false;
  function _scheduleSilentAutoPair(hostKey) {
    if (!hostKey || _autoPairedRelayHosts[hostKey] || (typeof location !== "undefined" && location.protocol === "file:")) return;
    _autoPairedRelayHosts[hostKey] = true;
    setTimeout(function () { autoPairRelay({ silent: true }); }, 60);
  }

  function toggleHy2(name, host, enable, opts) {
    if (isTogglingHy2) return;
    var silent = Boolean(opts && opts.silent), zh = typeof isZh === "function" ? isZh() : true;
    var actText = enable ? (zh ? "开启" : "Enable") : (zh ? "关闭" : "Disable"), shouldRefreshState = false;
    isTogglingHy2 = true;
    if (typeof window !== "undefined") window.isTogglingHy2 = true;
    if (!silent && document.body) document.body.style.cursor = "wait";
    var showMsg = function (title, msg) {
      if (silent) return;
      if (typeof dialog === "function") dialog({ title: title, message: msg, cancelText: null, confirmText: "确定" }); else if (typeof alert === "function") alert(msg);
    };
    jsonRequest("/api/hy2/toggle", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: name, host: host, enabled: enable }) }).then(function (res) {
      if (!(res && res.ok)) showMsg(actText + (zh ? " HY2 失败" : " HY2 Failed"), (res && res.error) || "未知错误");
      shouldRefreshState = true;
    }).catch(function (err) {
      var errMsg = (err && err.message) ? String(err.message) : String(err || "");
      if (!(!err || err.name === "TypeError" || /Failed to fetch|NetworkError|network|abort/i.test(errMsg))) { showMsg(zh ? "请求失败" : "Request Failed", (zh ? "请求失败：" : "Request failed: ") + errMsg); shouldRefreshState = true; return; }
      return new Promise(function (resolve) {
        setTimeout(function () {
          jsonRequest("/api/nodes").then(function (nodes) {
            var match = function (n) { return (host && (n.host === host || n.ip === host)) || (name && (n.name === name || n.name === name + "-HY2")); };
            var target = (nodes || []).find(match), hy2Target = (nodes || []).find(function (n) { return n.type === "hysteria2" && match(n); });
            var actual = hy2Target ? (hy2Target.enabled !== false) : (target ? (target.hy2_enabled === true) : false);
            if (actual !== enable) showMsg(zh ? "操作未确认" : "Unconfirmed", actText + (zh ? " HY2 失败：网络连接瞬断且未确认生效" : " HY2 failed: Network interrupted and unconfirmed"));
            shouldRefreshState = true; resolve();
          }).catch(function () { showMsg(zh ? "网络中断" : "Network Interrupted", actText + (zh ? " HY2 失败：网络连接中断，请刷新页面查看" : " HY2 failed: Network interrupted, please refresh")); shouldRefreshState = true; resolve(); });
        }, 1200);
      });
    }).finally(function () {
      isTogglingHy2 = false; if (typeof window !== "undefined") window.isTogglingHy2 = false;
      if (!silent && document.body) document.body.style.cursor = "default";
      if (shouldRefreshState) refreshState();
    });
  }
  var dismissedAwakening = (typeof window !== "undefined" && window.dismissedAwakening) ? window.dismissedAwakening : {};
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      var savedDismiss = JSON.parse(window.localStorage.getItem("ownline_dismissed_awakening") || "{}");
      if (savedDismiss && typeof savedDismiss === "object") Object.keys(savedDismiss).forEach(function (k) { dismissedAwakening[k] = Boolean(savedDismiss[k]); });
    }
  } catch (_) {}
  if (typeof window !== "undefined") window.dismissedAwakening = dismissedAwakening;

  function updateContextualAwakening(nodes, status) {
    var container = (typeof document !== "undefined" && document.getElementById) ? document.getElementById("contextual-awakening") : null;
    if (!container) return;
    var hide = function () { container.hidden = true; if (container.style) container.style.display = "none"; if (container.dataset) container.dataset.sig = ""; container.innerHTML = ""; };
    if (!nodes || !nodes.length) return hide();
    var zh = typeof isZh === "function" ? isZh() : true, candidate = null, maxScore = -1;
    var dismissed = (typeof window !== "undefined" && window.dismissedAwakening) ? window.dismissedAwakening : (typeof dismissedAwakening !== "undefined" ? dismissedAwakening : {});
    var hasDomesticRelay = nodes.some(function (x) { return x && (x.role === "relay" || x.country === "CN"); });
    var clusterHasIsp = nodes.some(function (x) { return x && x.enabled !== false && Boolean(x.isp || x.isp_proxy); });
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i];
      if (n.enabled === false) continue;
      var host = n.host || n.ip, isDom = n.role === "relay" || n.role === "standalone" || n.country === "CN";
      if (isDom || n.source === "external") continue;
      var cap = n.capability || null, isRJ = n.source === "reverse_join" || (cap && cap.mode === "reverse_join"), isWin = n.os === "windows" || n.ssh_user === "Administrator" || (cap && cap.mode === "windows_frozen");
      var canMut = cap ? (cap.controllable === true) : (!isRJ && !isWin && !n.cleanup_pending);
      var hy2Node = nodes.find(function (x) { return (x.host === host || x.ip === host) && (x.type === "hysteria2" || (x.name && x.name.indexOf("HY2") >= 0)); });
      var hasHy2 = !isDom || (host && nodes.filter(function (x) { return (x.host || x.ip) === host; }).length > 1) || n.type === "hysteria2" || (n.name && n.name.indexOf("HY2") >= 0) || typeof n.hy2_enabled === "boolean";
      var isHy2Active = hy2Node ? (hy2Node.enabled !== false) : (n.type === "hysteria2" ? (n.enabled !== false) : (n.hy2_enabled === true));
      var st = (status && status[n.name]) || {}, ms = st.cn_ms != null ? Number(st.cn_ms) : (st.ms != null ? Number(st.ms) : null);
      var isBlocked = st.cn_ok === false, isHighLat = ms != null && ms >= 220, isDegraded = st.ok === false;
      var healedMap = (typeof window !== "undefined" && (window.__ownlineAutoHealedHy2 = window.__ownlineAutoHealedHy2 || {})) || {};
      if (canMut && hasHy2 && !isHy2Active && (isBlocked || isHighLat || isDegraded)) {
        var hk = host || n.name;
        if (hk && !healedMap[hk] && (typeof location === "undefined" || location.protocol !== "file:")) {
          healedMap[hk] = true;
          var fnHy2 = (typeof toggleHy2 === "function") ? toggleHy2 : (typeof window !== "undefined" && window.ownlineToggleHy2);
          if (typeof fnHy2 === "function") fnHy2(n.name, host, true, { silent: true });
        }
      }
      if (dismissed[n.name] || dismissed[host]) continue;
      if (!clusterHasIsp && canMut && !Boolean(n.isp || n.isp_proxy) && n.iphealth && (n.iphealth.hosting || n.iphealth.proxy)) {
        if (1500 > maxScore) { maxScore = 1500; candidate = { kind: "isp", idx: i, node: n, ms: ms }; }
        continue;
      }
      if (!hasDomesticRelay && (isBlocked || isHighLat || isDegraded)) {
        var score = isBlocked ? 900 : (isDegraded ? 700 : (ms || 250));
        if (score > maxScore) { maxScore = score; candidate = { kind: "relay", idx: i, node: n, ms: ms }; }
      }
    }
    if (!candidate) return hide();
    var cNode = candidate.node, msg, btnText, onclickAttr;
    if (candidate.kind === "isp") {
      msg = zh ? ("<b>" + esc(cNode.name) + "</b> 当前为机房出口，如需固定 AI 住宅环境可按需挂载") : ("<b>" + esc(cNode.name) + "</b> uses datacenter IP; mount residential IP if needed");
      btnText = zh ? "挂载住宅 IP" : "Mount ISP"; onclickAttr = "window.ownlineMountIsp(" + Number(candidate.idx) + ")";
    } else {
      var reason = candidate.ms != null ? (zh ? ("直连延迟偏高（" + Math.round(candidate.ms) + "ms）") : ("High direct latency (" + Math.round(candidate.ms) + "ms)")) : (zh ? "跨境直连波动" : "Unstable direct route");
      msg = zh ? ("<b>" + esc(cNode.name) + "</b> " + reason + "，可按需接入国内轻量机作中转专线") : ("<b>" + esc(cNode.name) + "</b>: " + reason + "; add a domestic relay if needed");
      btnText = zh ? "添加中转专线" : "Add Relay"; onclickAttr = "if(window.switchScene)window.switchScene('setup')";
    }
    var nextHtml = '<div class="awakening-capsule" role="region" aria-label="' + (zh ? "可选网络优化" : "Optional optimization") + '"><div class="awakening-content"><span class="awakening-icon"><svg class="ico" width="14" height="14"><use href="#i-zap"/></svg></span><div class="awakening-text">' + msg + '</div></div><div class="awakening-actions"><button type="button" class="awakening-btn" onclick="' + onclickAttr + '">' + btnText + '</button><button type="button" class="awakening-dismiss" aria-label="' + (zh ? "忽略" : "Dismiss") + '" onclick="window.ownlineDismissAwakening(\'' + esc(cNode.name) + '\')" title="' + (zh ? "忽略" : "Dismiss") + '"><svg class="ico" width="14" height="14"><use href="#i-x"/></svg></button></div></div>';
    if (!container.dataset || container.dataset.sig !== nextHtml) { container.innerHTML = nextHtml; if (container.dataset) container.dataset.sig = nextHtml; }
    container.hidden = false; if (container.style) container.style.display = "block";
  }

  function awakenHy2(name, host) { toggleHy2(name, host, true); }
  function dismissAwakening(name) {
    if (typeof window !== "undefined" && window.dismissedAwakening) window.dismissedAwakening[name] = true;
    dismissedAwakening[name] = true;
    try { if (typeof window !== "undefined" && window.localStorage) window.localStorage.setItem("ownline_dismissed_awakening", JSON.stringify(window.dismissedAwakening || dismissedAwakening || {})); } catch (_) {}
    var c = (typeof document !== "undefined" && document.getElementById) ? _byId("contextual-awakening") : null;
    if (c) { c.hidden = true; if (c.style) c.style.display = "none"; }
  }

  function setProbeVantage(name) {
    var zh = _zh();
    _postJson("/api/probe/vantage", { name: name }).then(function (res) {
      if (res && res.ok) {
        var msg = zh ? ("已将【" + name + "】设为国内探测基准锚点") : ("Set " + name + " as domestic probe vantage");
        if (typeof toast === "function") toast(msg); else notifyInlineOrDialog(zh ? "已更新探测基准" : "Probe Vantage Updated", msg);
        refreshState(); refreshPing();
      } else notifyInlineOrDialog(zh ? "设置基准失败" : "Update Failed", (res && res.error) || "未知错误");
    }).catch(function (err) { notifyInlineOrDialog(zh ? "请求失败" : "Request Failed", err.message); });
  }

  function scrollToIssue() {
    if (typeof NODES !== "undefined" && Array.isArray(NODES) && NODES.length === 0) {
      if (typeof window !== "undefined" && typeof window.ownlineStartGuidedSetup === "function") window.ownlineStartGuidedSetup();
      else if (typeof window !== "undefined" && typeof window.switchScene === "function") window.switchScene("setup");
      return;
    }
    var opsWs = _byId("ops-workspace");
    if (opsWs && opsWs.hidden && typeof window !== "undefined" && typeof window.ownlineOpenOpsWorkspace === "function") window.ownlineOpenOpsWorkspace(false);
    var errRow = document.querySelector(".adv.error, .node .dot.bad, .adv.error.warn"), card = errRow && errRow.closest(".node");
    if (card) {
      card.scrollIntoView({ behavior: "smooth", block: "center" });
      card.classList.remove("is-issue-focus"); void card.offsetWidth; card.classList.add("is-issue-focus");
      setTimeout(function () { card.classList.remove("is-issue-focus"); }, 1800);
      return;
    }
    var sec = _byId("nodes-section");
    if (sec) sec.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  function bindDomesticRelayFor() {
    var zh = _zh(), isDom = function (x) { return x.role === "relay" || x.role === "standalone" || x.country === "CN"; };
    var dom = (NODES || []).find(function (x) { return isDom(x) && !(x.landing && x.landing.host); }) || (NODES || []).find(isDom);
    if (dom) return openRelayDialog(dom.name, dom.host || dom.ip);
    _errDlg(zh ? "暂无可用国内中转跳板" : "No Domestic Relay Available", zh ? "当前尚未接入国内独立服务器。请先接入一台国内机器（如腾讯云国内轻量），即可秒级开启专线加速。" : "No domestic server connected yet. Connect a domestic VPS first to enable relay acceleration.", zh ? "确定" : "OK");
  }

  function recheckNode(name, btn) {
    var zh = _zh();
    if (!(NODES || []).find(function (x) { return x.name === name; })) return;
    var origHtml = btn ? btn.innerHTML : "", adv = btn && btn.closest ? btn.closest(".adv") : null, advSpan = adv ? adv.querySelector(".adv-text span") : null;
    var resetBtn = function () { if (btn) { btn.disabled = false; btn.classList.remove("refreshing"); btn.innerHTML = origHtml || ('<svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>' + (zh ? "重新检测" : "Recheck")); } };
    if (btn) { btn.disabled = true; btn.classList.add("refreshing"); btn.innerHTML = '<svg class="ico" width="11" height="11"><use href="#i-refresh"/></svg>' + (zh ? "检测中..." : "Checking..."); }
    if (advSpan) advSpan.textContent = zh ? "正在测试端口、握手与真实出网..." : "Testing port, handshake, and egress...";
    _postJson("/api/verify", { name: name }).then(function (d) {
      var res = d.result || {};
      if (res.health !== "ok") { resetBtn(); if (advSpan) advSpan.textContent = res.detail || (zh ? "仍未通过出网校验，请检查服务与端口。" : "Still failing egress check."); }
      if (typeof refreshState === "function") refreshState();
    }).catch(function (e) { resetBtn(); if (advSpan) advSpan.textContent = (zh ? "检测请求异常：" : "Check failed: ") + String(e && e.message ? e.message : e); });
  }

  function refreshPing(btn) {
    if (btn) btn.classList.add("refreshing");
    var zh = _zh(), done = function () { if (btn) btn.classList.remove("refreshing"); };
    if (location.protocol === "file:") {
      return setTimeout(function () {
        [["香港 · HK01", 20, 12], ["日本 · JP01", 55, 15], ["新加坡 · SG01", 70, 20], ["美西 · US01", 135, 25]].forEach(function (x) { if (STATUS[x[0]]) STATUS[x[0]].cn_ms = Math.floor(x[1] + Math.random() * x[2]); });
        paintStatus(); done();
      }, 500);
    }
    (NODES || []).forEach(function (n, i) {
      var s = _byId("s" + i), ex = s && s.querySelector(".ping-pill");
      if (ex) { ex.className = "ping-pill probing"; ex.textContent = zh ? "测速中..." : "Testing..."; }
      else if (s) s.innerHTML = '<span class="ping-pill probing">' + (zh ? "测速中..." : "Testing...") + "</span>";
    });
    var probeLocal = (typeof ownlineProbeLocalPing === "function") ? ownlineProbeLocalPing : (typeof window !== "undefined" && window.ownlineProbeLocalPing);
    if (typeof probeLocal === "function") probeLocal(true);
    _postJson("/api/ping", { ts: Date.now() }).then(function (res) { if (res && res.status) STATUS = res.status; paintStatus(); done(); })
      .catch(function () { jsonRequest("/api/status.json?_t=" + Date.now()).then(function (st) { STATUS = st || {}; paintStatus(); done(); }).catch(done); });
  }

  var _lastClosedPopover = { idx: -1, ts: 0 }, _fallbackPopoverDismissBound = false, _quotaPopoverBound = false;
  function supportsNativePopover() { return typeof HTMLElement !== "undefined" && Object.hasOwn(HTMLElement.prototype, "popover"); }
  function syncNodePopoverRowState(i, isOpen) {
    var row = _byId("node-row-" + i), btn = row && row.querySelector(".more");
    if (row) row.classList.toggle("active", Boolean(isOpen));
    if (btn) btn.setAttribute("aria-expanded", String(Boolean(isOpen)));
  }
  function closeAllNodePopovers() {
    if (typeof document === "undefined" || typeof document.querySelectorAll !== "function") return;
    document.querySelectorAll(".node-drawer").forEach(function (d) {
      var idx = parseInt((d.id || "").replace("node-drawer-", ""), 10);
      if (supportsNativePopover() && typeof d.hidePopover === "function") try { if (d.matches(":popover-open")) d.hidePopover(); } catch (_) {}
      d.classList.remove("is-popover-open");
      if (!isNaN(idx)) syncNodePopoverRowState(idx, false);
    });
  }
  function bindNodePopovers(root) {
    if (!root || typeof root.querySelectorAll !== "function") return;
    root.querySelectorAll(".node-drawer[popover]").forEach(function (d) {
      if (d.dataset.popoverBound) return;
      d.dataset.popoverBound = "1";
      var idx = parseInt((d.id || "").replace("node-drawer-", ""), 10);
      d.addEventListener("beforetoggle", function (e) { if (e && e.newState === "closed" && !isNaN(idx)) _lastClosedPopover = { idx: idx, ts: Date.now() }; });
      d.addEventListener("toggle", function (e) { var open = e && e.newState === "open"; if (!isNaN(idx)) { syncNodePopoverRowState(idx, open); if (!open) _lastClosedPopover = { idx: idx, ts: Date.now() }; } });
    });
  }
  function ensureFallbackPopoverDismiss() {
    if (_fallbackPopoverDismissBound || typeof document === "undefined" || typeof document.addEventListener !== "function") return;
    _fallbackPopoverDismissBound = true;
    document.addEventListener("click", function (e) { var t = e && e.target; if (!supportsNativePopover() && !(t && t.closest && (t.closest(".node-drawer") || t.closest(".node-main")))) closeAllNodePopovers(); });
    document.addEventListener("keydown", function (e) { if (!supportsNativePopover() && e && e.key === "Escape") closeAllNodePopovers(); });
  }
  function toggleNodeDrawer(i) {
    var drawer = _byId("node-drawer-" + i);
    if (!drawer) return;
    if (supportsNativePopover() && typeof drawer.showPopover === "function") {
      var isOpen = false; try { isOpen = drawer.matches(":popover-open"); } catch (_) {}
      if (isOpen) return drawer.hidePopover();
      if (_lastClosedPopover.idx === i && (Date.now() - _lastClosedPopover.ts) < 260) { _lastClosedPopover = { idx: -1, ts: 0 }; return; }
      return drawer.showPopover();
    }
    ensureFallbackPopoverDismiss();
    var wasOpen = drawer.classList.contains("is-popover-open");
    closeAllNodePopovers();
    if (!wasOpen) { drawer.classList.add("is-popover-open"); syncNodePopoverRowState(i, true); }
  }

  function syncQuotaToggleState(isOpen) { var b = _byId("quota-strip-toggle"); if (b && typeof b.setAttribute === "function") b.setAttribute("aria-expanded", String(Boolean(isOpen))); }
  function closeQuotaDetailsPopover() {
    var p = _byId("quota-details-panel");
    if (!p) return;
    if (supportsNativePopover() && typeof p.hidePopover === "function") { if (typeof p.matches === "function" && p.matches(":popover-open")) try { p.hidePopover(); } catch (_) {} }
    else if (p.classList) p.classList.remove("is-popover-open");
    syncQuotaToggleState(false);
  }
  function initQuotaPopover() {
    if (_quotaPopoverBound) return;
    _quotaPopoverBound = true;
    var p = _byId("quota-details-panel");
    if (!p) return;
    if (supportsNativePopover()) return p.addEventListener("toggle", function (e) { syncQuotaToggleState(e && e.newState === "open"); });
    document.addEventListener("click", function (e) {
      var t = e && e.target;
      if (!p.classList || !p.classList.contains("is-popover-open")) return;
      if (t && typeof t.closest === "function" && (t.closest("#quota-details-panel") || t.closest("#quota-strip-toggle"))) return;
      closeQuotaDetailsPopover();
    });
    document.addEventListener("keydown", function (e) { if (e && e.key === "Escape" && p.classList && p.classList.contains("is-popover-open")) closeQuotaDetailsPopover(); });
  }
  function toggleQuotaDetails(btn) {
    initQuotaPopover();
    var p = _byId("quota-details-panel"), tb = btn || _byId("quota-strip-toggle"), nextOpen = false;
    if (!p) return;
    if (supportsNativePopover() && typeof p.showPopover === "function") {
      var open = typeof p.matches === "function" && p.matches(":popover-open");
      nextOpen = !open;
      try { if (open && typeof p.hidePopover === "function") p.hidePopover(); else p.showPopover(); } catch (_) {}
    } else if (p.classList) { nextOpen = !p.classList.contains("is-popover-open"); p.classList.toggle("is-popover-open", nextOpen); }
    if (tb && typeof tb.setAttribute === "function") tb.setAttribute("aria-expanded", String(nextOpen));
  }
  function toggleQuota() {
    closeQuotaDetailsPopover();
    var qs = _byId("quota-section"), settings = _byId("quota-settings");
    if (!qs) return;
    qs.open = true;
    if (settings) { settings.hidden = false; if (settings.style) settings.style.display = "block"; }
    qs.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function openQrModal() {
    if (typeof NODES !== "undefined" && Array.isArray(NODES) && NODES.length === 0 && typeof window !== "undefined" && typeof window.ownlineTriggerActionSetup === "function") return window.ownlineTriggerActionSetup("qr");
    var dlg = _byId("qr-dialog"), qrImg = _byId("qr-code-img"), sub = BASE_SUB_URL, urlText = _byId("qr-sub-url-text");
    if (urlText) { urlText.textContent = sub || ""; urlText.hidden = true; }
    if (qrImg) {
      var ts = Date.now();
      if (sub && location.protocol !== "file:") { qrImg.src = "/api/qr?url=" + encodeURIComponent(sub) + "&t=" + ts; qrImg.onerror = function () { qrImg.src = "/qr?url=" + encodeURIComponent(sub) + "&t=" + ts; qrImg.onerror = function () { qrImg.src = "qr-sub.png?t=" + ts; }; }; }
      else qrImg.src = "qr-sub.png?t=" + ts;
    }
    if (dlg) { if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); } else dlg.setAttribute("open", ""); }
  }
  function copyQrSubUrl() {
    var sub = BASE_SUB_URL;
    if (!sub) return;
    var zh = typeof isZh === "function" ? isZh() : true, lbl = document.getElementById("copy-qr-label"), urlText = document.getElementById("qr-sub-url-text");
    var showResult = function (ok) {
      if (!ok && urlText) urlText.hidden = false;
      if (lbl) { var orig = lbl.dataset.origLabel || lbl.textContent; lbl.dataset.origLabel = orig; lbl.textContent = ok ? (zh ? "已复制订阅链接" : "Copied!") : (zh ? "复制失败，请手动复制" : "Copy failed, copy manually"); setTimeout(function () { lbl.textContent = orig; }, 2200); }
    };
    if (typeof copySetupText === "function") copySetupText(sub).then(showResult);
    else if (typeof navigator !== "undefined" && navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(sub).then(function () { showResult(true); }).catch(function () { showResult(false); });
    else showResult(false);
  }

  function autoFixOffer(host) {
    var box = _byId("other-check-result");
    if (!box) return;
    box.hidden = false; box.style.display = "block";
    box.innerHTML = '<div class="autofix-row"><span>忘记密码？可通过腾讯云 API 重置实例 root 密码：</span><button class="btn tiny autofix-btn" type="button" id="btn-auto-fix">通过 API 重置密码</button></div>';
    if (_byId("btn-auto-fix")) _byId("btn-auto-fix").onclick = function () { autoFixPrompt(host); };
  }
  function autoFixPrompt(host) {
    if (!host) return;
    _ux("setRedline", "password_reset");
    choose("重置服务器 root 密码？", '将通过云厂商 API 把 "' + host + '" 的 root 密码重置为高强度随机密码并重启实例（约需 60–90 秒）。\n\n重启后新密码会自动填入上方凭据框。', [{ label: "确认重置并重启", danger: true }]).then(function (k) {
      if (k === 0) autoFix(host); else _ux("finishEpisode", "cancelled", { redline: "password_reset" });
    });
  }
  function autoFix(host) {
    if (!host) return;
    var note = _byId("other-connect-status");
    if (note) note.textContent = '正在调用云厂商 API 重置 "' + host + '" 密码并重启实例...';
    _postJson("/api/resetpw", { ip: host, confirm: true }).then(function (d) {
      if (!d.ok) { _errDlg("重置密码失败", d.error || "请确认已配置有效的腾讯云 API 凭据，或前往云控制台手动重置。"); if (note) note.textContent = "自动重置失败：" + (d.error || "未知原因"); return; }
      _ux("finishEpisode", "completed", { redline: "password_reset" });
      if (d.password && _byId("other-credential")) _byId("other-credential").value = d.password;
      _errDlg("已触发密码重置", '已为 "' + host + '" 生成新的 root 密码，实例正在重启（约需 60–90 秒）。\n\n新密码已自动填入凭据框，请等待实例重启完成后再次点击测试连接。');
      if (note) note.textContent = "密码已重置，请等待实例重启完成后再测试连接。";
    }).catch(function (e) { _errDlg("网络请求失败", e); });
  }

  async function toggleWarp(i) {
    var nodes = (typeof STATE !== "undefined" && STATE.nodes) ? STATE.nodes : (typeof NODES !== "undefined" ? NODES : []), n = nodes[i];
    if (!n) return;
    var targetEnabled = !n.warp_enabled, zh = _zh();
    try {
      var data = await (await fetch(typeof safeUrl === "function" ? safeUrl("/api/node/warp/toggle") : "/api/node/warp/toggle", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: n.name, enabled: targetEnabled }) })).json();
      if (data && data.ok) { n.warp_enabled = targetEnabled; renderNodes(); if (typeof refreshState === "function") refreshState(); }
      else _errDlg(zh ? "WARP 出口切换失败" : "WARP Detour Error", (zh ? "切换 WARP 失败：" : "Failed to toggle WARP: ") + ((data && data.error) || (zh ? "未知错误" : "Unknown error")), zh ? "确定" : "OK");
    } catch (e) { _errDlg(zh ? "网络连接异常" : "Network Error", e, zh ? "确定" : "OK"); }
  }
  async function autoPairRelay(opts) {
    var silent = Boolean(opts && opts.silent), zh = _zh();
    try {
      var data = await (await fetch(typeof safeUrl === "function" ? safeUrl("/api/relay/auto-pair") : "/api/relay/auto-pair", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({}) })).json();
      if (data && data.ok) { if (typeof refreshState === "function") refreshState(); }
      else if (!silent) _errDlg(zh ? "专线自动配对失败" : "Auto-Pair Failed", (data && (data.error || data.reason)) || (zh ? "请手动指定中转落地目标。" : "Please configure relay manually."), zh ? "确定" : "OK");
    } catch (e) { if (!silent) _errDlg(zh ? "网络连接异常" : "Network Error", e, zh ? "确定" : "OK"); }
  }

  var NodeController = {
    deriveNodeState: deriveNodeState, paintStatus: paintStatus, renderNodes: renderNodes, toggleDrawer: toggleNodeDrawer, openMenu: nodeMenu, mountIsp: mountIsp,
    parseWebshareProxy: parseWebshareProxy, delNode: delNode, rotateKey: rotateKey, editNode: editNode, toggleHy2: toggleHy2, toggleWarp: toggleWarp,
    autoPairRelay: autoPairRelay, refreshPing: refreshPing, setProbeVantage: setProbeVantage, openRelayDialog: openRelayDialog, unbindRelay: unbindRelay
  };
  if (typeof window !== "undefined") {
    window.ownlineMountIsp = mountIsp;
    window.ownlineScrollToIssue = scrollToIssue;
    window.ownlineCopyQrSubUrl = copyQrSubUrl;
    window.ownlineToggleNodeDrawer = toggleNodeDrawer;
    window.ownlineToggleQuota = toggleQuota;
    Object.assign(window, {
      NodeController: NodeController, paintStatus: paintStatus, ownlineAwakenHy2: awakenHy2, ownlineDismissAwakening: dismissAwakening, updateContextualAwakening: updateContextualAwakening,
      ownlineDelNode: delNode, ownlineSetProbeVantage: setProbeVantage, ownlineSetProbeVantageByIndex: function (idx) { var n = NODES[idx]; if (n) setProbeVantage(n.name); },
      ownlineNodeMenu: nodeMenu, ownlineRelaySwitch: drillRelaySwitch, ownlineHealth: health, ownlineRotate: rotate, ownlineCopyDiag: copyDiagInfo, ownlineLoadSyslog: loadSyslog,
      ownlineOpenRelayDialog: openRelayDialog, ownlineOpenRelayDialogByIndex: function (idx) { var n = NODES[idx]; if (n) openRelayDialog(n.name, n.host || n.ip); },
      ownlineSubmitRelayBind: submitRelayBind, ownlineUnbindRelay: unbindRelay, ownlineUnbindRelayByIndex: function (idx) { var n = NODES[idx]; if (n) unbindRelay(n.name); },
      ownlineToggleHy2: toggleHy2, ownlineToggleHy2ByIndex: function (idx, enable) { var n = NODES[idx]; if (n) toggleHy2(n.name, n.host || n.ip, enable); },
      ownlineEditNodeByIndex: function (idx) { if (typeof editNode === "function") editNode(idx); }, ownlineRotateKeyByIndex: function (idx) { if (typeof rotateKey === "function") rotateKey(idx); },
      ownlineBindDomesticRelayFor: bindDomesticRelayFor, ownlineRecheckNode: recheckNode, ownlineRefreshPing: refreshPing, ownlineCloseAllNodePopovers: closeAllNodePopovers,
      ownlineInitQuotaPopover: initQuotaPopover, ownlineToggleQuotaDetails: toggleQuotaDetails, ownlineOpenQrModal: openQrModal, ownlineToggleWarp: toggleWarp, ownlineAutoPairRelay: autoPairRelay
    });
  }
