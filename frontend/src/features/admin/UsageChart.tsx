import { useState } from 'react';
import { formatUSD } from '../../lib/format';

export interface DayCost { day: string; cost: number }

const W = 720, H = 220, LEFT = 60, BOTTOM = 24, TOP = 12;

/** Rounds up to 1, 2 or 5 times a power of ten, for clean axis labels. */
export function niceMax(v: number): number {
  if (v <= 0) return 1;
  const base = 10 ** Math.floor(Math.log10(v));
  return ([1, 2, 5, 10].find((m) => m * base >= v * 0.999999) ?? 10) * base;
}

/** Fills missing days with zero, so gaps in use look like gaps. */
export function fillDays(costs: Map<string, number>, from: string, to: string): DayCost[] {
  const out: DayCost[] = [];
  for (let t = Date.parse(from); t <= Date.parse(to) && out.length < 366; t += 86_400_000) {
    const day = new Date(t).toISOString().slice(0, 10);
    out.push({ day, cost: costs.get(day) ?? 0 });
  }
  return out;
}

export function UsageChart({ days }: { days: DayCost[] }) {
  const [active, setActive] = useState<number | null>(null);
  const max = niceMax(Math.max(0, ...days.map((d) => d.cost)));
  const slot = (W - LEFT) / Math.max(days.length, 1);
  const bar = Math.min(24, Math.max(1, slot - 2));
  const plot = H - TOP - BOTTOM;
  const every = Math.ceil(days.length / 8);
  const shown = active === null ? undefined : days[active];
  return (
    <figure>
      <figcaption className="mb-2 flex justify-between text-sm">
        <span className="font-medium">Cost per day (USD)</span>
        <span aria-live="polite" className="text-muted tabular-nums">{shown ? `${shown.day}: ${formatUSD(shown.cost)}` : 'Point at a bar for its value'}</span>
      </figcaption>
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img" onMouseLeave={() => setActive(null)}
        aria-label="Bar chart of LLM cost per day. The table below has the same data.">
        {[0, 0.5, 1].map((f) => (
          <g key={f}>
            <line x1={LEFT} x2={W} y1={TOP + plot * (1 - f)} y2={TOP + plot * (1 - f)} stroke="var(--line)" />
            <text x={LEFT - 8} y={TOP + plot * (1 - f) + 4} textAnchor="end" fontSize="11" fill="var(--muted)">{formatUSD(max * f)}</text>
          </g>
        ))}
        {days.map((d, i) => {
          const h = (d.cost / max) * plot, x = LEFT + slot * i + (slot - bar) / 2, y = TOP + plot - h, r = Math.min(4, h, bar / 2);
          return (
            <g key={d.day} onMouseEnter={() => setActive(i)}>
              <rect x={LEFT + slot * i} y={TOP} width={slot} height={plot} fill="transparent" />
              {h > 0 && <path fill="var(--series)" opacity={active === null || active === i ? 1 : 0.5}
                d={`M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + bar - r}Q${x + bar},${y} ${x + bar},${y + r}V${y + h}Z`} />}
              {i % every === 0 && <text x={x + bar / 2} y={H - 6} textAnchor="middle" fontSize="11" fill="var(--muted)">{d.day.slice(5)}</text>}
            </g>
          );
        })}
      </svg>
    </figure>
  );
}
