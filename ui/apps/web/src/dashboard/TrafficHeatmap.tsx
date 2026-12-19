import { useEffect, useMemo, useRef, useState } from "preact/hooks";

interface DailyPoint {
  date?: unknown;
  gb?: unknown;
  bytes?: unknown;
  baseline?: unknown;
}

interface HeatCell {
  date: string;
  gb: number;
  level: number;
  future: boolean;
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

function startOfToday(): Date {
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

export function TrafficHeatmap({ daily, fallbackAverage }: { daily?: unknown; fallbackAverage?: number }) {
  const [hover, setHover] = useState<HeatCell | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const autoScrolled = useRef(false);

  const model = useMemo(() => {
    const today = startOfToday();
    const todayKey = isoLocal(today);
    const byDate = new Map<string, number>();
    const baselineDates = new Set<string>();
    const raw = Array.isArray(daily) ? (daily as DailyPoint[]) : [];
    const undated: number[] = [];
    for (const item of raw) {
      if (!item || typeof item !== "object") continue;
      const gb = pointGB(item);
      if (gb == null) continue;
      if (typeof item.date === "string" && /^\d{4}-\d{2}-\d{2}$/.test(item.date)) {
        byDate.set(item.date, gb);
        if (item.baseline === true) baselineDates.add(item.date);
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
    for (const gb of byDate.values()) {
      if (gb > maxGB) maxGB = gb;
    }

    const weeks: HeatCell[][] = [];
    const monthLabels: Array<{ week: number; label: string }> = [];
    let lastMonth = -1;
    for (let w = 0; w < WEEKS; w++) {
      const week: HeatCell[] = [];
      for (let d = 0; d < 7; d++) {
        const date = addDays(start, w * 7 + d);
        const key = isoLocal(date);
        const future = date.getTime() > today.getTime();
        const gb = future ? 0 : (byDate.get(key) ?? 0);
        const level = !future && gb > 0 && maxGB > 0 ? Math.min(4, Math.max(1, Math.ceil((gb / maxGB) * 4))) : 0;
        week.push({ date: key, gb, level, future, coverage: !byDate.has(key) ? "missing" : baselineDates.has(key) ? "partial" : "observed" });
      }
      weeks.push(week);
      const firstReal = week.find((c) => !c.future) ?? week[0];
      const month = Number(firstReal.date.slice(5, 7));
      if (month !== lastMonth) {
        monthLabels.push({ week: w, label: `${month}月` });
        lastMonth = month;
      }
    }

    // Batch every cell of the same intensity into a single SVG path so the grid
    // costs 5 DOM nodes instead of 364, keeping first paint fast on low-end devices.
    const levelBuckets: string[][] = [[], [], [], [], []];
    for (let w = 0; w < weeks.length; w++) {
      for (let d = 0; d < 7; d++) {
        const cell = weeks[w][d];
        if (cell.future) continue;
        const x = w * STEP;
        const y = d * STEP;
        levelBuckets[cell.level].push(`M${x} ${y}h${CELL}v${CELL}h-${CELL}z`);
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
    const average = hasHistory ? totalGB / recordedDays : (fallbackAverage ?? 0);
    const cursorOf = (date: string) => {
      for (let w = 0; w < weeks.length; w++) {
        for (let d = 0; d < 7; d++) {
          if (weeks[w][d].date === date) return { x: w * STEP, y: d * STEP };
        }
      }
      return { x: 0, y: 0 };
    };
    return { weeks, monthLabels, levelPaths, cursorOf, hasHistory, average, recordedDays };
  }, [daily, fallbackAverage]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el || autoScrolled.current) return;
    if (el.scrollWidth > el.clientWidth) {
      autoScrolled.current = true;
      el.scrollLeft = el.scrollWidth;
    }
  }, [daily]);

  const detail = hover
    ? `${formatDateLabel(hover.date)} · ${hover.coverage === "missing" ? "无采样" : hover.coverage === "partial" ? "采样不完整" : `${hover.gb.toFixed(1)} GB`}`
    : model.hasHistory
      ? `日均 ${model.average.toFixed(1)} GB`
       : fallbackAverage == null ? "积累采样中" : `周期日均 ${fallbackAverage.toFixed(1)} GB`;

  return (
    <div class="heat">
      <div class="heat-head">
        <div class="heat-title">
          <h3>每日消耗</h3>
          <span class="small muted">近 52 周</span>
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
        <div class="heat-scroll" ref={scrollRef}>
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
              if (!cell || cell.future) return;
              setHover(cell);
            }}
            onMouseLeave={() => setHover(null)}
          >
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
        <span class="small muted">{model.hasHistory ? `已记录 ${model.recordedDays} 天` : "每日消耗自今日起逐日累积"}</span>
        <span class="heat-legend small muted" aria-hidden="true">
          少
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
