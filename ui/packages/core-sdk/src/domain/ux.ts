export function createImeGuard(now: () => number = () => Date.now(), windowMs = 500) {
  const lastEnd = new WeakMap<object, number>();
  let fallbackTs = -1;
  const setTs = (t: object | null | undefined, ts: number) => { if (t) lastEnd.set(t, ts); fallbackTs = ts; };
  const isEnter = (e: { key?: string; code?: string; keyCode?: number; which?: number }) =>
    e.key === "Enter" || e.code === "Enter" || e.code === "NumpadEnter" || e.keyCode === 13 || e.which === 13;
  return {
    WINDOW_MS: windowMs,
    markCompositionEnd: (target?: object | null) => { const ts = now(); setTs(target, ts); return ts; },
    shouldBlockKeydown: (e: { target?: EventTarget | { tagName?: string; isContentEditable?: boolean } | null; key?: string; code?: string; keyCode?: number; which?: number; isComposing?: boolean }) => {
      if (!e) return false;
      const t = (e.target as { tagName?: string; isContentEditable?: boolean } | null) || null;
      if (t?.tagName && !/^(INPUT|TEXTAREA)$/i.test(t.tagName) && !t.isContentEditable) return false;
      const ent = isEnter(e);
      if (e.isComposing || e.keyCode === 229) {
        if (ent || (!e.key && !e.code && e.keyCode === 229)) { setTs(t, -1); return true; }
        return false;
      }
      if (!ent) return false;
      const last = t && lastEnd.has(t) ? lastEnd.get(t)! : fallbackTs;
      if (last >= 0) {
        const dt = now() - last;
        setTs(t, -1);
        if (dt >= 0 && dt < windowMs) return true;
      }
      return false;
    },
  };
}

export function createScrollPin(now: () => number = () => Date.now(), opts: { edgeTolerancePx?: number; cooldownMs?: number } = {}) {
  const edge = opts.edgeTolerancePx ?? 40;
  const cooldown = opts.cooldownMs ?? 150;
  const lastScroll = new WeakMap<object, number>();
  const isInCooldown = (el: object | null | undefined) => {
    if (!el || !lastScroll.has(el)) return false;
    const dt = now() - lastScroll.get(el)!;
    return dt >= 0 && dt < cooldown;
  };
  const isNearBottom = (el: { scrollHeight: number; scrollTop: number; clientHeight: number } | null) =>
    !el || el.scrollHeight <= 0 || el.clientHeight <= 0 || el.scrollHeight - el.scrollTop - el.clientHeight <= edge;
  return {
    EDGE_TOLERANCE_PX: edge,
    COOLDOWN_MS: cooldown,
    markUserScroll: (el: object | null | undefined) => { if (!el) return -1; const ts = now(); lastScroll.set(el, ts); return ts; },
    isInCooldown,
    isNearBottom,
    preserve: (el: { scrollHeight: number; scrollTop: number; clientHeight: number } | null, renderFn: () => void, o: { followBottom?: boolean } = {}) => {
      if (!el) { renderFn(); return; }
      const prev = Number(el.scrollTop) || 0;
      const locked = isInCooldown(el);
      const near = isNearBottom(el);
      renderFn();
      if (o.followBottom && !locked && near) { el.scrollTop = el.scrollHeight; return; }
      if (locked || prev > 0) {
        const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
        el.scrollTop = el.scrollHeight > 0 && el.clientHeight > 0 ? Math.min(prev, maxTop) : prev;
      }
    },
  };
}
