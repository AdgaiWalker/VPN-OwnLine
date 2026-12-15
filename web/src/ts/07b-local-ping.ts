  var LOCAL_DEVICE_PING = { ms: null, probing: false, lastProbeTime: 0, status: "ok" };

  function probeDeviceLocalLatency(force?: boolean) {
    if (LOCAL_DEVICE_PING.probing) return Promise.resolve(LOCAL_DEVICE_PING.ms);
    if (!force && LOCAL_DEVICE_PING.lastProbeTime && (Date.now() - LOCAL_DEVICE_PING.lastProbeTime) < 15000) return Promise.resolve(LOCAL_DEVICE_PING.ms);
    LOCAL_DEVICE_PING.probing = true; updateHeaderLocalPingUI();
    var nowMs = () => (typeof performance !== "undefined" && performance.now) ? performance.now() : Date.now();
    var finish = (ms, status) => {
      Object.assign(LOCAL_DEVICE_PING, { ms, probing: false, status, lastProbeTime: Date.now() });
      updateHeaderLocalPingUI(); if (typeof paintStatus === "function") paintStatus();
      return ms;
    };
    var attempt = () => {
      var t0 = nowMs(), ctrl = typeof AbortController !== "undefined" ? new AbortController() : null;
      var timer = ctrl ? setTimeout(() => { try { ctrl.abort(); } catch (_) {} }, 3000) : null;
      return fetch("/api/ping?_t=" + Date.now() + "_" + Math.random().toString(36).slice(2, 6), { method: "GET", cache: "no-store", signal: ctrl?.signal })
        .then(() => { if (timer) clearTimeout(timer); return Math.max(1, Math.round(nowMs() - t0)); })
        .catch(() => { if (timer) clearTimeout(timer); return null; });
    };
    return attempt().then((r1) => r1 === null ? finish(null, "bad") : new Promise((res) => setTimeout(() => attempt().then((r2) => {
      var best = r2 !== null ? Math.min(r1, r2) : r1;
      res(finish(best, best <= 80 ? "fast" : (best <= 220 ? "medium" : "slow")));
    }), 60)));
  }

  function updateHeaderLocalPingUI() {
    var pill = document.getElementById("header-local-ping"); if (!pill) return;
    var zh = typeof isZh === "function" ? isZh() : true, ico = '<svg class="ico ico-lead-xs" width="11" height="11"><use href="#i-smartphone"/></svg>';
    var setPill = (cls, html, title) => { pill.hidden = false; pill.style.display = "inline-flex"; pill.className = "ping-pill local-ping " + cls; pill.innerHTML = ico + html; pill.title = title; };
    if (LOCAL_DEVICE_PING.probing) return setPill("probing", zh ? "本机: 测速中..." : "Local: Probing...", zh ? "正在测量当前设备到控制台网关的往返物理延迟..." : "Measuring RTT from this device to gateway...");
    if (LOCAL_DEVICE_PING.ms != null) {
      var ms = LOCAL_DEVICE_PING.ms, cls = ms <= 80 ? "fast" : (ms <= 220 ? "medium" : "slow");
      var q = ms <= 80 ? (zh ? "局域网及接入网络质量优秀" : "Local network quality is excellent") : (ms <= 220 ? (zh ? "当前网络存在轻微波动或中等延迟" : "Moderate network latency detected") : (zh ? "当前本地网络/WiFi延迟偏高，可能影响连接流畅度" : "High local network latency detected"));
      return setPill(cls, (zh ? "本机 " : "Local ") + ms + "ms", (zh ? "当前设备直连管理网关真实往返延迟: " : "Real device RTT to gateway: ") + ms + "ms\n" + q);
    }
    if (LOCAL_DEVICE_PING.status === "bad") setPill("slow", zh ? "本机网络异常" : "Local Network Error", zh ? "无法连接到网关，请检查当前网络状态" : "Unable to reach gateway, please check network connection");
  }

  function initLocalPing() {
    var start = () => setTimeout(probeDeviceLocalLatency, 800);
    if (typeof document !== "undefined" && document.visibilityState === "hidden" && typeof document.addEventListener === "function") {
      var onVis = () => { if (document.visibilityState === "visible") { document.removeEventListener("visibilitychange", onVis); start(); } };
      document.addEventListener("visibilitychange", onVis);
    } else start();
  }
  if (typeof window !== "undefined") Object.assign(window, { LOCAL_DEVICE_PING, ownlineProbeLocalPing: probeDeviceLocalLatency, updateHeaderLocalPingUI, initLocalPing });
