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
}

const WEEKS = 52;
const DAY_MS = 86400000;

function isoLocal(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function addDays(base: Date, delta: number): Date {
  return new Date(base.getTime() + delta * DAY_MS);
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

export function TrafficHeatmap({ daily, fallbackAverage }: { daily?: unknown; fallbackAverage: number }) {
  const [hover, setHover] = useState<{ date: string; gb: number } | null>(null);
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
        week.push({ date: key, gb, level, future });
      }
      weeks.push(week);
      const firstReal = week.find((c) => !c.future) ?? week[0];
      const month = Number(firstReal.date.slice(5, 7));
      if (month !== lastMonth) {
        monthLabels.push({ week: w, label: `${month}月` });
        lastMonth = month;
      }
    }

    let recordedDays = 0;
    let totalGB = 0;
    for (const [key, v] of byDate) {
      if (key < startKey || key > todayKey) continue;
      if (baselineDates.has(key)) continue;
      recordedDays += 1;
      if (v > 0) totalGB += v;
    }
    const hasHistory = recordedDays > 0 && totalGB > 0;
    const average = hasHistory ? totalGB / Math.max(1, recordedDays) : fallbackAverage;
    return { weeks, monthLabels, hasHistory, average, recordedDays };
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
    ? `${formatDateLabel(hover.date)} · ${hover.gb.toFixed(1)} GB`
    : model.hasHistory
      ? `日均 ${model.average.toFixed(1)} GB`
      : `周期日均 ${fallbackAverage.toFixed(1)} GB`;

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
            <div class="heat-grid" role="img" aria-label={`近 52 周每日流量消耗热力图，${model.hasHistory ? `日均 ${model.average.toFixed(1)} GB` : "历史数据积累中"}`}>
              {model.weeks.map((week, wi) => (
                <div class="heat-week" key={wi}>
                  {model.monthLabels
                    .filter((ml) => ml.week === wi)
                    .map((ml) => (
                      <span class={`heat-month${ml.week >= WEEKS - 2 ? " is-tail" : ""}`} key={ml.label} aria-hidden="true">
                        {ml.label}
                      </span>
                    ))}
                  {week.map((cell) => (
                    <span
                      key={cell.date}
                      class={`heat-cell level-${cell.level}${cell.future ? " is-future" : ""}${hover?.date === cell.date ? " is-active" : ""}`}
                      title={cell.future ? undefined : `${cell.date} · ${cell.gb.toFixed(1)} GB`}
                      onMouseEnter={cell.future ? undefined : () => setHover({ date: cell.date, gb: cell.gb })}
                      onMouseLeave={cell.future ? undefined : () => setHover(null)}
                    />
                  ))}
                </div>
              ))}
            </div>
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
