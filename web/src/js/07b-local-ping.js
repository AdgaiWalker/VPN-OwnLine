  // 07b-local-ping.js - Client-Side Real-Time Network Probing
  var LOCAL_DEVICE_PING = { ms: null, probing: false, lastProbeTime: 0, status: "ok" };

  function probeDeviceLocalLatency() {
    LOCAL_DEVICE_PING.probing = true;
    updateHeaderLocalPingUI();
    var nowMs = function () { return (typeof performance !== "undefined" && performance.now) ? performance.now() : Date.now(); };
    var finish = function (ms, status) {
      LOCAL_DEVICE_PING.ms = ms; LOCAL_DEVICE_PING.probing = false; LOCAL_DEVICE_PING.status = status;
      LOCAL_DEVICE_PING.lastProbeTime = Date.now();
      updateHeaderLocalPingUI();
      if (typeof paintStatus === "function") paintStatus();
      return ms;
    };
    var attempt = function () {
      var t0 = nowMs(), ctrl = typeof AbortController !== "undefined" ? new AbortController() : null;
      var timer = ctrl ? setTimeout(function () { try { ctrl.abort(); } catch (e) {} }, 3000) : null;
      var url = "/api/ping?_t=" + Date.now() + "_" + Math.random().toString(36).slice(2, 6);
      return fetch(url, { method: "GET", cache: "no-store", signal: ctrl ? ctrl.signal : undefined })
        .then(function () { if (timer) clearTimeout(timer); return Math.max(1, Math.round(nowMs() - t0)); })
        .catch(function () { if (timer) clearTimeout(timer); return null; });
    };
    return attempt().then(function (r1) {
      if (r1 === null) return finish(null, "bad");
      return new Promise(function (resolve) {
        setTimeout(function () {
          attempt().then(function (r2) { var best = r2 !== null ? Math.min(r1, r2) : r1; resolve(finish(best, best <= 80 ? "fast" : (best <= 220 ? "medium" : "slow"))); });
        }, 60);
      });
    });
  }

  function updateHeaderLocalPingUI() {
    var pill = document.getElementById("header-local-ping");
    if (!pill) return;
    var zh = typeof isZh === "function" ? isZh() : true;
    var ico = '<svg class="ico ico-lead-xs" width="11" height="11"><use href="#i-smartphone"/></svg>';
    var setPill = function (cls, html, title) {
      pill.hidden = false; pill.style.display = "inline-flex";
      pill.className = "ping-pill local-ping " + cls; pill.innerHTML = ico + html; pill.title = title;
    };
    if (LOCAL_DEVICE_PING.probing) return setPill("probing", zh ? "本机: 测速中..." : "Local: Probing...", zh ? "正在测量当前设备到控制台网关的往返物理延迟..." : "Measuring RTT from this device to gateway...");
    if (LOCAL_DEVICE_PING.ms != null) {
      var ms = LOCAL_DEVICE_PING.ms, cls = ms <= 80 ? "fast" : (ms <= 220 ? "medium" : "slow");
      var q = ms <= 80 ? (zh ? "局域网及接入网络质量优秀" : "Local network quality is excellent") : (ms <= 220 ? (zh ? "当前网络存在轻微波动或中等延迟" : "Moderate network latency detected") : (zh ? "当前本地网络/WiFi延迟偏高，可能影响连接流畅度" : "High local network latency detected"));
      return setPill(cls, (zh ? "本机 " : "Local ") + ms + "ms", (zh ? "当前设备直连管理网关真实往返延迟: " : "Real device RTT to gateway: ") + ms + "ms\n" + q);
    }
    if (LOCAL_DEVICE_PING.status === "bad") setPill("slow", zh ? "本机网络异常" : "Local Network Error", zh ? "无法连接到网关，请检查当前网络状态" : "Unable to reach gateway, please check network connection");
  }

  function initLocalPing() {
    var start = function () { setTimeout(probeDeviceLocalLatency, 800); };
    if (typeof document !== "undefined" && document.visibilityState === "hidden" && typeof document.addEventListener === "function") {
      var onVis = function () { if (document.visibilityState === "visible") { document.removeEventListener("visibilitychange", onVis); start(); } };
      document.addEventListener("visibilitychange", onVis);
    } else start();
  }

  if (typeof window !== "undefined") {
    Object.assign(window, { LOCAL_DEVICE_PING: LOCAL_DEVICE_PING, ownlineProbeLocalPing: probeDeviceLocalLatency, updateHeaderLocalPingUI: updateHeaderLocalPingUI, initLocalPing: initLocalPing });
  }
