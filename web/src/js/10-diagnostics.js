  function redactLog(value) {
    return String(value || "")
      .replace(/-----BEGIN [^-\r\n]*PRIVATE KEY-----[\s\S]*?(?:-----END [^-\r\n]*PRIVATE KEY-----|$)/g, "[私钥已隐藏]")
      .replace(/\b(?:vless|vmess|ss|ssr|trojan|hysteria2):\/\/[^\s"']+/gi, "[代理链接已隐藏]")
      .replace(/(\/s\/)[^/\s?#"'()]+/gi, "$1[已隐藏]")
      .replace(/\bBearer\s+[^\s,;"']+/gi, "Bearer [已隐藏]")
      .replace(/((?:secret[_-]?(?:id|key)?|access[_-]?(?:key|token)|password|passwd|pwd|passphrase|private[_-]?key|sub[_-]?(?:url|token)|token|authorization|credential)\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;()]+)/gi, "$1[已隐藏]");
  }
  function fetchLogs() {
    if (!document.getElementById("log-list")) return;
    if (location.protocol === "file:") { STATE.logStatus = "ready"; return renderLogs(); }
    if (!Array.isArray(STATE.allLogs) || !STATE.allLogs.length) { STATE.logStatus = "loading"; renderLogs(); }
    fetch(safeUrl("/api/logs?limit=30"), { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("request failed"); return r.json(); })
      .then((d) => {
        if (!Array.isArray(d.logs)) throw new Error("invalid log response");
        STATE.allLogs = d.logs.map((l) => ({ ts: l.ts, level: l.level, source: l.src || l.source, message: redactLog(l.msg || l.message || "") }));
        STATE.logStatus = "ready"; renderLogs();
      }).catch(() => { STATE.logStatus = "unavailable"; renderLogs(); });
  }
  function appendLog(source, msg, level) {
    STATE.allLogs.unshift({ ts: new Date().toISOString(), level: level || "INFO", source: source || "SYS", message: redactLog(msg || "") });
    renderLogs();
  }
  function renderLogs() {
    const box = document.getElementById("log-list"); if (!box) return;
    const sp = typeof OwnlineScrollPin !== "undefined" ? OwnlineScrollPin : null;
    sp?.attach?.(box);
    const zh = typeof isZh === "function" ? isZh() : true;
    const commit = (html, usePin) => {
      if (box.dataset && box.dataset.logSig === html) return;
      const write = () => { box.innerHTML = html; if (box.dataset) box.dataset.logSig = html; };
      if (usePin && sp?.preserve) sp.preserve(box, write); else write();
    };
    if (STATE.logStatus === "loading") return commit(`<div class='small muted logs-empty-state'>${zh ? "正在加载日志..." : "Loading logs…"}</div>`, false);
    if (STATE.logStatus === "unavailable") return commit(`<div class='small muted logs-empty-state'>${zh ? "日志暂不可用" : "Logs unavailable"}</div>`, false);
    const items = Array.isArray(STATE.allLogs) ? STATE.allLogs.slice(0, 30) : [];
    if (!items.length) return commit(`<div class='small muted logs-empty-state'>${zh ? "暂无运行日志记录" : "No recent log entries"}</div>`, false);
    const pad = (n) => String(n).padStart(2, "0");
    const html = items.map((it) => {
      let timeStr = it.ts || "";
      try { const d = new Date(it.ts); if (!isNaN(d.getTime())) timeStr = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`; } catch (_) {}
      const [dotCls, tagCls, tagText] = (it.level === "ERROR" || it.level === "BAD") ? ["log-dot-bad", "log-tag-err", zh ? "错误" : "ERR"]
        : (it.level === "WARN" || it.level === "WARNING") ? ["log-dot-warn", "log-tag-warn", zh ? "告警" : "WARN"] : ["log-dot-ok", "log-tag-info", zh ? "信息" : "INFO"];
      return `<div class='log-row'><span class='log-time'>${timeStr}</span> <span class='log-msg'><span class='log-dot ${dotCls}'></span> ${esc(it.message)}</span><span class='log-tag-col'><span class='log-tag ${tagCls}'>${tagText}</span></span></div>`;
    }).join("");
    commit(html, true);
  }
  function initLogFilters() {
    const logBox = document.getElementById("log-list"), secLogs = document.getElementById("section-logs"), btn = document.getElementById("btn-copy-diag");
    if (logBox && typeof OwnlineScrollPin !== "undefined") OwnlineScrollPin?.attach?.(logBox);
    secLogs?.addEventListener?.("toggle", () => { if (secLogs.open) fetchLogs(); });
    if (btn) btn.onclick = () => window.ownlineCopyDiag(btn);
  }
