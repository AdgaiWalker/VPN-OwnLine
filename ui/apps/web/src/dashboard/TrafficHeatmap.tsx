import { useEffect, useMemo, useRef, useState } from "preact/hooks";

interface DailyPoint {
  date?: unknown;
  gb?: unknown;
  bytes?: unknown;
  baseline?: unknown;
  source?: unknown;
}

interface HeatCell {
  date: string;
  gb: number;
  level: number;
  future: boolean;
  estimate: boolean;
  coverage: "observed" | "partial" | "missing";
}

const WEEKS = 52;
const CELL = 11;
const GAP = 3;
const STEP = CELL + GAP;
const WIDTH = WEEKS * STEP - GAP;
const HEIGHT = 7 * STEP - GAP;

function isoLocal(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function addDays(base: Date, delta: number): Date {
  return new Date(base.getFullYear(), base.getMonth(), base.getDate() + delta);
}

function startOfToday(asOf: unknown): Date {
  if (typeof asOf === "string" && /^\d{4}-\d{2}-\d{2}$/.test(asOf)) {
    const [year, month, day] = asOf.split("-").map(Number);
    return new Date(year, month - 1, day);
  }
  const now = new Date();
  return new Date(now.getFullYear(), now.getMonth(), now.getDate());
}

function formatDateLabel(iso: string): string {
  const [, m, d] = iso.split("-");
  return `${Number(m)}月${Number(d)}日`;
}

function pointGB(item: DailyPoint): number | null {
  if (typeof item.gb === "number" && Number.isFinite(item.gb) && item.gb >= 0) return item.gb;
  if (typeof item.bytes === "number" && Number.isFinite(item.bytes) && item.bytes >= 0) return item.bytes / 1e9;
  return null;
}

export function TrafficHeatmap({ daily, asOf }: { daily?: unknown; asOf?: unknown }) {
  const [hover, setHover] = useState<HeatCell | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const userScrolled = useRef(false);

  const model = useMemo(() => {
    const today = startOfToday(asOf);
    const todayKey = isoLocal(today);
    const byDate = new Map<string, number>();
    const baselineDates = new Set<string>();
    const estimates = new Set<string>();
    const raw = Array.isArray(daily) ? (daily as DailyPoint[]) : [];
    const undated: number[] = [];
    for (const item of raw) {
      if (!item || typeof item !== "object") continue;
      const gb = pointGB(item);
      if (gb == null) continue;
      if (typeof item.date === "string" && /^\d{4}-\d{2}-\d{2}$/.test(item.date)) {
        byDate.set(item.date, gb);
        if (item.baseline === true) baselineDates.add(item.date);
        if (item.source === "local_tx" || item.source === "sysstat") estimates.add(item.date);
      } else {
        undated.push(gb);
      }
    }
    // Legacy payloads may only carry a tail series without dates; map them backwards from today.
    if (undated.length > 0) {
      for (let i = 0; i < undated.length; i++) {
        const key = isoLocal(addDays(today, i - (undated.length - 1)));
        if (!byDate.has(key)) byDate.set(key, undated[i]);
      }
    }

    const mondayOffset = (today.getDay() + 6) % 7; // Monday = 0
    const start = addDays(today, -(mondayOffset + (WEEKS - 1) * 7));
    const startKey = isoLocal(start);
    let maxGB = 0;
    for (const [key, gb] of byDate) {
      if (key < startKey || key > todayKey) continue;
      if (gb > maxGB) maxGB = gb;
    }

    const weeks: HeatCell[][] = [];
    const monthLabels: Array<{ week: number; label: string }> = [];
    let lastMonth = -1;
    let lastLabelWeek = -10;
    for (let w = 0; w < WEEKS; w++) {
      const week: HeatCell[] = [];
      for (let d = 0; d < 7; d++) {
        const date = addDays(start, w * 7 + d);
        const key = isoLocal(date);
        const future = date.getTime() > today.getTime();
        const gb = future ? 0 : (byDate.get(key) ?? 0);
        const level = !future && gb > 0 && maxGB > 0 ? Math.min(4, Math.max(1, Math.ceil((gb / maxGB) * 4))) : 0;
        week.push({ date: key, gb, level, future, estimate: estimates.has(key), coverage: !byDate.has(key) ? "missing" : baselineDates.has(key) ? "partial" : "observed" });
      }
      weeks.push(week);
      const firstReal = week.find((c) => !c.future) ?? week[0];
      const month = Number(firstReal.date.slice(5, 7));
      if (month !== lastMonth) {
        if (monthLabels.length === 1 && monthLabels[0].week === 0 && w - lastLabelWeek < 3) {
          monthLabels[0] = { week: w, label: `${month}月` };
          lastLabelWeek = w;
        } else if (w - lastLabelWeek >= (w >= WEEKS - 2 ? 4 : 3)) {
          monthLabels.push({ week: w, label: `${month}月` });
          lastLabelWeek = w;
        }
        lastMonth = month;
      }
    }

    // Batch intensity and missing-data layers separately.
    const missing: string[] = [];
    const pending: string[] = [];
    const levelBuckets: string[][] = [[], [], [], [], []];
    for (let w = 0; w < weeks.length; w++) {
      for (let d = 0; d < 7; d++) {
        const cell = weeks[w][d];
        if (cell.future) continue;
        const x = w * STEP;
        const y = d * STEP;
        const shape = `M${x} ${y}h${CELL}v${CELL}h-${CELL}z`;
        if (cell.coverage === "missing") missing.push(shape);
        else if (cell.coverage === "partial" && !cell.estimate && cell.gb <= 0) pending.push(shape);
        else levelBuckets[cell.level].push(shape);
      }
    }
    const levelPaths = levelBuckets
      .map((d, level) => ({ level, d: d.join("") }))
      .filter((entry) => entry.d.length > 0);

    let recordedDays = 0;
    let totalGB = 0;
    for (const [key, v] of byDate) {
      if (key < startKey || key > todayKey) continue;
      if (baselineDates.has(key)) continue;
      recordedDays += 1;
      if (v > 0) totalGB += v;
    }
    const hasHistory = recordedDays > 0;
    const average = hasHistory ? totalGB / recordedDays : 0;
    const estimateCount = [...estimates].filter((day) => day >= startKey && day <= todayKey).length;
    const todayCell = weeks[WEEKS - 1][mondayOffset];
    const cursorOf = (date: string) => {
      for (let w = 0; w < weeks.length; w++) {
        for (let d = 0; d < 7; d++) {
          if (weeks[w][d].date === date) return { x: w * STEP, y: d * STEP };
        }
      }
      return { x: 0, y: 0 };
    };
    return { weeks, monthLabels, levelPaths, cursorOf, hasHistory, average, recordedDays, missing: missing.join(""), pending: pending.join(""), estimateCount, todayCell };
  }, [daily, asOf]);

  // Keep the newest weeks in view (first paint, phone rotation, window resize)
  // until the user scrolls the grid themselves.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const stick = () => {
      if (!userScrolled.current && el.scrollWidth > el.clientWidth) el.scrollLeft = el.scrollWidth;
    };
    stick();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(stick);
    ro.observe(el);
    return () => ro.disconnect();
  }, [daily]);

  const markUserScroll = () => {
    userScrolled.current = true;
  };

  function cellValue(cell: HeatCell) {
    if (cell.coverage === "missing") return "无记录";
    if (cell.coverage === "partial" && !cell.estimate && cell.gb <= 0) return "已记录起始读数";
    const amount = cell.gb > 0 && cell.gb < 0.01 ? "<0.01" : cell.gb.toFixed(2);
    return `${cell.estimate ? "约 " : ""}${amount} GB${cell.coverage === "partial" ? "（部分时段）" : ""}`;
  }
  const detail = hover
    ? `${formatDateLabel(hover.date)} · ${cellValue(hover)}`
    : model.todayCell.estimate
      ? `今日${cellValue(model.todayCell)}`
      : model.hasHistory
        ? `日均 ${model.average.toFixed(1)} GB`
        : model.todayCell.coverage === "partial"
          ? (model.todayCell.gb > 0 ? `今日 ${cellValue(model.todayCell)}` : "已记录起始读数")
          : "等待首次采样";
  const note = model.estimateCount > 0
    ? `含 ${model.estimateCount} 天本机出站估算，云账单优先`
    : model.hasHistory ? `已记录 ${model.recordedDays} 天` : "每日用量从首次采样开始记录，账期累计无法还原往日明细。";

  return (
    <div class="heat">
      <div class="heat-head">
        <div class="heat-title">
          <h3>每日消耗</h3>
          <span class="small muted">近 52 周 · UTC</span>
        </div>
        <span class={`heat-detail small mono num${hover ? " is-active" : ""}`}>{detail}</span>
      </div>

      <div class="heat-body">
        <div class="heat-weekdays" aria-hidden="true">
          <span>一</span>
          <span />
          <span>三</span>
          <span />
          <span>五</span>
          <span />
          <span />
        </div>
        <div class="heat-scroll" ref={scrollRef} onPointerDown={markUserScroll} onWheel={markUserScroll} onTouchStart={markUserScroll}>
          <div class="heat-canvas">
            <svg
            class="heat-svg"
            viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
            width={WIDTH}
            height={HEIGHT}
            role="img"
            aria-label={`近 52 周每日流量消耗热力图，${model.hasHistory ? `日均 ${model.average.toFixed(1)} GB` : "历史数据积累中"}`}
            onMouseMove={(e) => {
              const rect = (e.currentTarget as SVGSVGElement).getBoundingClientRect();
              if (!rect.width) return;
              const x = ((e.clientX - rect.left) / rect.width) * WIDTH;
              const y = ((e.clientY - rect.top) / rect.height) * HEIGHT;
              const week = Math.floor(x / STEP);
              const day = Math.floor(y / STEP);
              if (week < 0 || week >= WEEKS || day < 0 || day > 6) return;
              const cell = model.weeks[week]?.[day];
              if (!cell || cell.future) { setHover(null); return; }
              setHover(cell);
            }}
            onMouseLeave={() => setHover(null)}
          >
            {model.missing && <path class="heat-missing" d={model.missing} />}
            {model.pending && <path class="heat-pending" d={model.pending} />}
            {model.levelPaths.map((d) => (
              <path key={d.level} d={d.d} class={`heat-level heat-level-${d.level}`} />
            ))}
            {model.monthLabels.map((ml) => (
              <text
                key={`${ml.week}-${ml.label}`}
                class="heat-month"
                x={ml.week * STEP}
                y={-5}
                textAnchor={ml.week >= WEEKS - 2 ? "end" : "start"}
              >
                {ml.label}
              </text>
            ))}
            {hover && !model.weeks.flat().some((c) => c.date === hover.date && c.future) && (
              <rect
                class="heat-cursor"
                x={model.cursorOf(hover.date).x - 1}
                y={model.cursorOf(hover.date).y - 1}
                width={CELL + 2}
                height={CELL + 2}
                rx={4}
              />
            )}
          </svg>
          </div>
        </div>
      </div>

      <div class="heat-foot">
        <span class="small muted">{note}</span>
        <span class="heat-legend small muted" aria-hidden="true">
          <i class="heat-cell unobserved" />无记录　少
          <i class="heat-cell level-0" />
          <i class="heat-cell level-1" />
          <i class="heat-cell level-2" />
          <i class="heat-cell level-3" />
          <i class="heat-cell level-4" />
          多
        </span>
      </div>
    </div>
  );
}
