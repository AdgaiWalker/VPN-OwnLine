export interface UxEpisodeRecord {
  episode: string;
  surface: string;
  platform: string;
  default_attempt: string;
  triggers: string[];
  frictions: string[];
  infra_code: string;
  redline: string;
  outcome: string;
  ui_ms: number;
  net_ms: number;
  hesitation_ms: number;
  cls_milli: number;
}

export interface UxTrackerOptions {
  now?: () => number;
  surface?: string;
  platform?: string;
  onEmit?: (record: UxEpisodeRecord) => void;
}

export function createUxTracker(opts: UxTrackerOptions = {}) {
  const now = opts.now || (() => (typeof performance !== "undefined" ? performance.now() : Date.now()));
  let boot = now();
  let firstAction = 0;
  let cls = 0;
  let opsOpens = 0;
  let sawPrimary = false;
  let active: {
    episode: string;
    surface: string;
    platform: string;
    default_attempt: string;
    triggers: string[];
    frictions: string[];
    infra_code: string;
    redline: string;
    startedAt: number;
    hesitationMs: number;
    clsStart: number;
    netMs: number;
    netStart: number;
    modeSwitches: number;
  } | null = null;
  const ring: UxEpisodeRecord[] = [];

  const pushUnique = (arr: string[], val: string) => {
    if (val && !arr.includes(val) && arr.length < 8) arr.push(val);
  };

  const hasSignal = (e: typeof active): boolean =>
    Boolean(
      e &&
        (e.triggers.length ||
          e.frictions.length ||
          e.infra_code !== "none" ||
          e.redline !== "none" ||
          e.default_attempt !== "none"),
    );

  function startEpisode(
    episode: string,
    epOpts: { surface?: string; platform?: string; default_attempt?: string; redline?: string } = {},
  ) {
    if (!firstAction) firstAction = Math.max(1, Math.round(now() - boot));
    if (episode === "connect_device") sawPrimary = true;
    if (active && active.episode === episode) {
      if (epOpts.default_attempt && active.default_attempt === "none") {
        active.default_attempt = epOpts.default_attempt;
      }
      if (epOpts.redline) active.redline = epOpts.redline;
      return active;
    }
    if (active && hasSignal(active)) finishEpisode("abandoned");
    const hes = !ring.length && firstAction > 0 ? firstAction : 0;
    active = {
      episode,
      surface: epOpts.surface || opts.surface || "dashboard",
      platform: epOpts.platform || opts.platform || "unknown",
      default_attempt: epOpts.default_attempt || "none",
      triggers: [],
      frictions: hes > 3000 && hes <= 30000 ? ["hesitation_3s"] : [],
      infra_code: "none",
      redline: epOpts.redline || "none",
      startedAt: now(),
      hesitationMs: hes <= 30000 ? hes : 0,
      clsStart: cls,
      netMs: 0,
      netStart: 0,
      modeSwitches: 0,
    };
    return active;
  }

  const ensure = (fallback = "ops_workspace") => active || startEpisode(fallback);

  function finishEpisode(
    outcome = "completed",
    finOpts: { episode?: string; infra_code?: string; redline?: string } = {},
  ): UxEpisodeRecord | null {
    if (!active) {
      if (!finOpts.episode) return null;
      startEpisode(finOpts.episode, finOpts);
    }
    const e = active!;
    active = null;
    if (e.netStart) {
      e.netMs += Math.max(0, now() - e.netStart);
      e.netStart = 0;
    }
    let out = outcome || "completed";
    if (out === "direct_hit" && e.triggers.length > 0) out = "recovered";
    const clean: UxEpisodeRecord = {
      episode: e.episode,
      surface: e.surface,
      platform: e.platform,
      default_attempt: e.default_attempt,
      triggers: e.triggers.slice(0, 8),
      frictions: e.frictions.slice(0, 8),
      infra_code: finOpts.infra_code || e.infra_code || "none",
      redline: finOpts.redline || e.redline || "none",
      outcome: out,
      ui_ms: Math.min(3600000, Math.max(0, Math.round(Math.max(0, now() - e.startedAt) - e.netMs))),
      net_ms: Math.min(600000, Math.max(0, Math.round(e.netMs))),
      hesitation_ms: Math.min(600000, Math.max(0, Math.round(e.hesitationMs || 0))),
      cls_milli: Math.min(10000, Math.round(Math.max(0, cls - (e.clsStart || 0)) * 1000)),
    };
    ring.push(clean);
    if (ring.length > 20) ring.shift();
    opts.onEmit?.(clean);
    return clean;
  }

  return {
    startEpisode,
    recordTrigger: (trigger: string, fallback = "setup_server") =>
      pushUnique(ensure(fallback).triggers, trigger),
    recordFriction: (friction: string, fallback = "ops_workspace") =>
      pushUnique(ensure(fallback).frictions, friction),
    noteModeSwitch: () => {
      const e = ensure("setup_server");
      e.modeSwitches += 1;
      if (e.modeSwitches >= 3) pushUnique(e.frictions, "mode_thrash");
    },
    setInfra: (code: string) => {
      if (active && code) active.infra_code = code;
    },
    setRedline: (redline: string) => {
      ensure("redline_confirm").redline = redline || "none";
    },
    beginNetWait: () => {
      if (active && !active.netStart) active.netStart = now();
    },
    endNetWait: (code?: string) => {
      if (!active) return;
      if (active.netStart) {
        active.netMs += Math.max(0, now() - active.netStart);
        active.netStart = 0;
      }
      if (code) active.infra_code = code;
    },
    markOpsOpened: () => {
      const dt = now() - boot;
      opsOpens += 1;
      const e = startEpisode("ops_workspace");
      if (!sawPrimary && dt >= 0 && dt <= 3000) pushUnique(e.frictions, "fast_pierce_ops");
      if (opsOpens >= 2) pushUnique(e.frictions, "repeat_manual_toggle");
    },
    addLayoutShift: (val: number) => {
      if (Number.isFinite(val) && val > 0) cls += val;
    },
    flushIfSignalled: () => (active && hasSignal(active) ? finishEpisode("abandoned") : null),
    finishEpisode,
    getSnapshot: () => ring.slice(-20),
    reset: () => {
      boot = now();
      firstAction = 0;
      cls = 0;
      opsOpens = 0;
      sawPrimary = false;
      active = null;
      ring.length = 0;
    },
  };
}

export function createInputPin() {
  const dirty = new WeakSet<object>();
  const isDirty = (el: object | null | undefined) => Boolean(el && dirty.has(el));
  const markDirty = (el: object | null | undefined) => {
    if (el) dirty.add(el);
  };
  const clearDirty = (el: object | null | undefined) => {
    if (el) dirty.delete(el);
  };
  const canSystemWrite = (el: object | null | undefined, activeEl?: object | null) =>
    Boolean(el) && activeEl !== el && !isDirty(el);
  const writeIfClean = (
    el: { value: string } | null | undefined,
    value: string,
    activeEl?: object | null,
  ): boolean => {
    if (!el || !canSystemWrite(el, activeEl)) return false;
    el.value = value;
    return true;
  };
  return { markDirty, clearDirty, isDirty, canSystemWrite, writeIfClean };
}

export function createImeGuard(now: () => number = () => Date.now(), windowMs = 500) {
  const lastEnd = new WeakMap<object, number>();
  let fallbackTs = -1;

  const isEnter = (e: { key?: string; code?: string; keyCode?: number; which?: number }) =>
    Boolean(
      e.key === "Enter" ||
        e.code === "Enter" ||
        e.code === "NumpadEnter" ||
        e.keyCode === 13 ||
        e.which === 13,
    );

  const setTs = (target: object | null | undefined, ts: number) => {
    if (target) {
      if (ts < 0) lastEnd.delete(target);
      else lastEnd.set(target, ts);
    }
    fallbackTs = ts;
  };

  const getTs = (target: object | null | undefined): number => {
    if (target && lastEnd.has(target)) return lastEnd.get(target)!;
    return fallbackTs;
  };

  return {
    WINDOW_MS: windowMs,
    markCompositionEnd: (target?: object | null) => {
      const ts = now();
      setTs(target ?? null, ts);
      return ts;
    },
    shouldBlockKeydown: (e: {
      target?: EventTarget | { tagName?: string; isContentEditable?: boolean } | null;
      key?: string;
      code?: string;
      keyCode?: number;
      which?: number;
      isComposing?: boolean;
    }): boolean => {
      if (!e) return false;
      const t = (e.target as { tagName?: string; isContentEditable?: boolean } | null) || null;
      if (t?.tagName && !/^(INPUT|TEXTAREA)$/i.test(t.tagName) && !t.isContentEditable) {
        return false;
      }
      const ent = isEnter(e);
      if (e.isComposing || e.keyCode === 229) {
        if (ent || (!e.key && !e.code && e.keyCode === 229)) {
          setTs(t, -1);
          return true;
        }
        return false;
      }
      if (!ent) return false;
      const last = getTs(t);
      if (last >= 0) {
        const dt = now() - last;
        setTs(t, -1);
        if (dt >= 0 && dt < windowMs) return true;
      }
      return false;
    },
  };
}

export function createScrollPin(
  now: () => number = () => Date.now(),
  opts: { edgeTolerancePx?: number; cooldownMs?: number } = {},
) {
  const edgeTolerancePx = opts.edgeTolerancePx ?? 40;
  const cooldownMs = opts.cooldownMs ?? 150;
  const lastScroll = new WeakMap<object, number>();

  const isInCooldown = (el: object | null | undefined): boolean => {
    if (!el || !lastScroll.has(el)) return false;
    const dt = now() - lastScroll.get(el)!;
    return dt >= 0 && dt < cooldownMs;
  };

  const isNearBottom = (el: { scrollHeight: number; scrollTop: number; clientHeight: number } | null) => {
    if (!el || el.scrollHeight <= 0 || el.clientHeight <= 0) return true;
    return el.scrollHeight - el.scrollTop - el.clientHeight <= edgeTolerancePx;
  };

  return {
    EDGE_TOLERANCE_PX: edgeTolerancePx,
    COOLDOWN_MS: cooldownMs,
    markUserScroll: (el: object | null | undefined) => {
      if (!el) return -1;
      const ts = now();
      lastScroll.set(el, ts);
      return ts;
    },
    isInCooldown,
    isNearBottom,
    preserve: (
      el: { scrollHeight: number; scrollTop: number; clientHeight: number } | null,
      renderFn: () => void,
      preserveOpts: { followBottom?: boolean } = {},
    ) => {
      if (!el) {
        renderFn();
        return;
      }
      const prev = Number(el.scrollTop) || 0;
      const locked = isInCooldown(el);
      const near = isNearBottom(el);
      renderFn();
      if (preserveOpts.followBottom && !locked && near) {
        el.scrollTop = el.scrollHeight;
        return;
      }
      if (locked || prev > 0) {
        const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
        el.scrollTop = el.scrollHeight > 0 && el.clientHeight > 0 ? Math.min(prev, maxTop) : prev;
      }
    },
  };
}
