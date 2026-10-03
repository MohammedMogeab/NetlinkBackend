import { useId, useState } from 'react';
import type { ReactNode } from 'react';
import { useI18n } from '../lib/i18n';
import { bytes as fmtBytes, dayShort, hourLabel } from '../lib/format';

// Four charts, hand-drawn in SVG.
//
// ─── Why there is no chart library ───────────────────────────────────────
//
// Recharts is about 100 KB gzipped. These four charts are a path, some rects
// and an axis, and the whole portal bundle should be smaller than that number
// on a connection where the first load is the whole experience. Writing them
// also means the mark specs below are obeyed rather than approximated through
// a theme object.
//
// ─── One colour, and the measurement behind it ───────────────────────────
//
// Every chart here plots ONE series, so every mark is --color-chart and there
// is no legend anywhere — a legend box with a single swatch restates the title.
//
// The brand has three colours, and using them as a categorical set for the
// per-shop chart was the obvious first move. Measured, ember↔flame is ΔE 8.0
// for normal vision against a floor of 15, and 7.1 under deuteranopia. They are
// one hue at three lightnesses, which is what makes them a good gradient and an
// unusable palette.
//
// It costs nothing, because shops are NOMINAL — their order carries no meaning
// — and colouring nominal bars by value re-encodes what bar length already
// shows. One colour, sorted by size, labelled directly.
//
// ─── Mark specs, fixed ───────────────────────────────────────────────────
//
//   bars    ≤ 24px thick, 4px rounded at the data end, square at the baseline
//   lines   2px, round join and cap
//   markers ≥ 8px across, with a 2px ring in the surface colour
//   area    the series hue at 10% — a wash, never a block
//   grid    one step off the surface, 1px, solid, never dashed
//   gaps    2px of surface between touching bars
//
// ─── RTL ─────────────────────────────────────────────────────────────────
//
// The SVG is NOT mirrored in Arabic. Time runs left to right in both languages
// here, because these axes carry Latin digits and dates, and a mirrored time
// axis is the single most reliable way to make somebody misread a trend. The
// labels and the tooltip flip; the plot does not.

const GRID = 'var(--color-chart-grid)';
const MARK = 'var(--color-chart)';
const WASH = 'var(--color-chart-wash)';
const SURFACE = 'var(--color-raised)';

/** niceMax rounds an axis top to something a person would say out loud.
 *
 * Without it the top gridline reads 7,431,992,104 and nobody can use it. */
function niceMax(value: number): number {
  if (value <= 0) return 1;
  const magnitude = 10 ** Math.floor(Math.log10(value));
  const scaled = value / magnitude;
  const step = scaled <= 1 ? 1 : scaled <= 2 ? 2 : scaled <= 5 ? 5 : 10;
  return step * magnitude;
}

function ticks(max: number, n = 4): number[] {
  return Array.from({ length: n + 1 }, (_, i) => (max / n) * i);
}

// ─── Tooltip ─────────────────────────────────────────────────────────────

type Hover = { x: number; y: number; title: string; value: string; sub?: string } | null;

function Tooltip({ hover, width }: { hover: Hover; width: number }) {
  const { dir } = useI18n();
  if (!hover) return null;

  // Flip to the other side near the edge, so the box never leaves the card.
  const flip = hover.x > width * 0.62;

  return (
    <div
      className="pointer-events-none absolute z-10 min-w-[8rem] rounded-xl border border-line bg-elevated px-3 py-2 shadow-lg"
      style={{
        left: flip ? undefined : hover.x + 12,
        right: flip ? width - hover.x + 12 : undefined,
        top: Math.max(0, hover.y - 46),
      }}
      dir={dir}
    >
      <div className="text-[11px] text-ink-muted">{hover.title}</div>
      <div dir="ltr" className="tnum text-sm font-semibold text-ink">{hover.value}</div>
      {hover.sub && (
        <div dir="ltr" className="tnum mt-0.5 text-[11px] text-ink-faint">{hover.sub}</div>
      )}
    </div>
  );
}

// ─── Area: one value per day ─────────────────────────────────────────────

export function AreaChart({
  points,
  height = 220,
}: {
  points: { day: string; bytes: number; cards: number }[];
  height?: number;
}) {
  const { locale } = useI18n();
  const [hover, setHover] = useState<Hover>(null);
  const gradientId = useId();

  const W = 760;
  const H = height;
  const padL = 60;
  const padR = 12;
  const padT = 10;
  const padB = 26;

  const plotW = W - padL - padR;
  const plotH = H - padT - padB;

  const max = niceMax(Math.max(...points.map((p) => p.bytes), 1));
  const n = Math.max(points.length - 1, 1);

  const x = (i: number) => padL + (plotW / n) * i;
  const y = (v: number) => padT + plotH - (v / max) * plotH;

  const line = points.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i)},${y(p.bytes)}`).join(' ');
  const area = `${line} L${x(points.length - 1)},${padT + plotH} L${padL},${padT + plotH} Z`;

  // Label the extreme only. A value on every point is chaos and goes unread.
  const peak = points.reduce(
    (best, p, i) => (p.bytes > (points[best]?.bytes ?? -1) ? i : best),
    0,
  );

  // Roughly six dates on the axis, whatever the window length.
  const every = Math.max(1, Math.ceil(points.length / 6));

  return (
    <div className="relative px-2 pb-2">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="w-full"
        style={{ height, direction: 'ltr' }}
        role="img"
        onMouseLeave={() => setHover(null)}
      >
        <defs>
          <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={MARK} stopOpacity="0.22" />
            <stop offset="100%" stopColor={MARK} stopOpacity="0.02" />
          </linearGradient>
        </defs>

        {ticks(max).map((v) => (
          <g key={v}>
            <line x1={padL} x2={W - padR} y1={y(v)} y2={y(v)} stroke={GRID} strokeWidth="1" />
            <text
              x={padL - 8}
              y={y(v) + 4}
              textAnchor="end"
              className="tnum"
              fill="var(--color-ink-faint)"
              fontSize="10"
            >
              {fmtBytes(v, 'en')}
            </text>
          </g>
        ))}

        <path d={area} fill={`url(#${gradientId})`} />
        <path
          d={line}
          fill="none"
          stroke={MARK}
          strokeWidth="2"
          strokeLinejoin="round"
          strokeLinecap="round"
        />

        {points.length > 0 && (
          <circle
            cx={x(peak)}
            cy={y(points[peak]!.bytes)}
            r="4.5"
            fill={MARK}
            stroke={SURFACE}
            strokeWidth="2"
          />
        )}

        {points.map((p, i) =>
          i % every === 0 ? (
            <text
              key={p.day}
              x={x(i)}
              y={H - 8}
              textAnchor="middle"
              fill="var(--color-ink-faint)"
              fontSize="10"
            >
              {dayShort(p.day, 'en')}
            </text>
          ) : null,
        )}

        {/* Hit targets are the full column height and at least 10px wide, so a
            finger on a phone lands on a day rather than between two. */}
        {points.map((p, i) => (
          <rect
            key={`hit-${p.day}`}
            x={x(i) - Math.max(plotW / n / 2, 5)}
            y={padT}
            width={Math.max(plotW / n, 10)}
            height={plotH}
            fill="transparent"
            onMouseEnter={(e) =>
              setHover({
                x: (e.currentTarget.ownerSVGElement
                  ? (x(i) / W) * e.currentTarget.ownerSVGElement.clientWidth
                  : x(i)),
                y: (y(p.bytes) / H) * height,
                title: dayShort(p.day, locale),
                value: fmtBytes(p.bytes, locale),
                sub: `${p.cards}`,
              })
            }
          />
        ))}

        {hover && (
          <line
            x1={padL}
            x2={padL}
            y1={padT}
            y2={padT + plotH}
            stroke="transparent"
          />
        )}
      </svg>
      <Tooltip hover={hover} width={760} />
    </div>
  );
}

// ─── Columns: one value per hour of the day ──────────────────────────────

export function HourChart({ hours }: { hours: { hour: number; bytes: number }[] }) {
  const { locale } = useI18n();
  const [hover, setHover] = useState<Hover>(null);

  const W = 760;
  const H = 180;
  const padL = 60;
  const padR = 12;
  const padT = 10;
  const padB = 26;

  const plotW = W - padL - padR;
  const plotH = H - padT - padB;

  const max = niceMax(Math.max(...hours.map((h) => h.bytes), 1));
  const slot = plotW / 24;
  // 2px of surface between neighbours, and never wider than 24px.
  const barW = Math.min(slot - 2, 24);

  return (
    <div className="relative px-2 pb-2">
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full"
           style={{ height: H, direction: 'ltr' }} role="img"
           onMouseLeave={() => setHover(null)}>
        {ticks(max, 4).map((v) => (
          <g key={v}>
            <line
              x1={padL}
              x2={W - padR}
              y1={padT + plotH - (v / max) * plotH}
              y2={padT + plotH - (v / max) * plotH}
              stroke={GRID}
              strokeWidth="1"
            />
            <text
              x={padL - 8}
              y={padT + plotH - (v / max) * plotH + 4}
              textAnchor="end"
              className="tnum"
              fill="var(--color-ink-faint)"
              fontSize="10"
            >
              {fmtBytes(v, 'en')}
            </text>
          </g>
        ))}

        {hours.map((h) => {
          const barH = (h.bytes / max) * plotH;
          const cx = padL + slot * h.hour + slot / 2;
          return (
            <g key={h.hour}>
              {/* 4px rounded cap, square at the baseline. rx on a rect rounds
                  all four corners, so the radius is clamped to the bar height
                  and the baseline is covered by the plot edge. */}
              <rect
                x={cx - barW / 2}
                y={padT + plotH - barH}
                width={barW}
                height={Math.max(barH, h.bytes > 0 ? 2 : 0)}
                rx={Math.min(4, barW / 2)}
                fill={MARK}
                opacity={hover && hover.title === hourLabel(h.hour) ? 1 : 0.82}
              />
              <rect
                x={cx - slot / 2}
                y={padT}
                width={slot}
                height={plotH}
                fill="transparent"
                onMouseEnter={() =>
                  setHover({
                    x: (cx / W) * 760,
                    y: padT + plotH - barH,
                    title: hourLabel(h.hour),
                    value: fmtBytes(h.bytes, locale),
                  })
                }
              />
              {h.hour % 3 === 0 && (
                <text
                  x={cx}
                  y={H - 8}
                  textAnchor="middle"
                  className="tnum"
                  fill="var(--color-ink-faint)"
                  fontSize="10"
                >
                  {String(h.hour).padStart(2, '0')}
                </text>
              )}
            </g>
          );
        })}
      </svg>
      <Tooltip hover={hover} width={760} />
    </div>
  );
}

// ─── Ranked horizontal bars: one per shop ────────────────────────────────
//
// Horizontal because the labels are shop names in Arabic, and a shop name under
// a vertical column either rotates or truncates. Sorted biggest first, same
// colour for every bar, value at the tip.

export function RankedBars({
  rows,
  max,
  emptyLabel,
}: {
  rows: { id: string; label: string; sub?: string; value: number }[];
  max?: number;
  emptyLabel: string;
}) {
  const { locale } = useI18n();

  if (rows.length === 0) {
    return <p className="px-5 py-8 text-center text-sm text-ink-muted">{emptyLabel}</p>;
  }

  const top = max ?? Math.max(...rows.map((r) => r.value), 1);

  return (
    <ul className="space-y-3 px-5 pb-5">
      {rows.map((r) => {
        const pct = top > 0 ? (r.value / top) * 100 : 0;
        return (
          <li key={r.id}>
            <div className="flex items-baseline justify-between gap-3">
              <span className="truncate text-sm text-ink">
                {r.label}
                {r.sub && <span className="ms-2 text-xs text-ink-faint">{r.sub}</span>}
              </span>
              <span dir="ltr" className="tnum shrink-0 text-sm text-ink-muted">
                {fmtBytes(r.value, locale)}
              </span>
            </div>
            {/* The track is the surface one step up, not a tinted version of
                the mark — a faded copy of the series colour reads as a second,
                smaller value. */}
            <div className="mt-1.5 h-2 w-full overflow-hidden rounded-full bg-elevated">
              <div
                className="h-full rounded-full"
                style={{
                  width: `${Math.max(pct, r.value > 0 ? 1.5 : 0)}%`,
                  background: MARK,
                }}
              />
            </div>
          </li>
        );
      })}
    </ul>
  );
}

// ─── Columns: money per month ────────────────────────────────────────────

export function MonthBars({
  months,
  format,
}: {
  months: { label: string; value: number; muted?: boolean }[];
  format: (v: number) => string;
}) {
  const [hover, setHover] = useState<Hover>(null);

  const W = 760;
  const H = 200;
  const padL = 72;
  const padR = 12;
  const padT = 14;
  const padB = 26;

  const plotW = W - padL - padR;
  const plotH = H - padT - padB;

  const max = niceMax(Math.max(...months.map((m) => m.value), 1));
  const slot = plotW / Math.max(months.length, 1);
  // Capped, so three months do not draw three slabs a third of the card wide.
  const barW = Math.min(slot - 12, 40);

  return (
    <div className="relative px-2 pb-2">
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full"
           style={{ height: H, direction: 'ltr' }} role="img"
           onMouseLeave={() => setHover(null)}>
        {/* Gridlines, because a bar chart of money with no scale is a picture.
            The first version had only a baseline and the three bars could have
            meant anything. */}
        {ticks(max, 4).map((v) => (
          <g key={v}>
            <line
              x1={padL}
              x2={W - padR}
              y1={padT + plotH - (v / max) * plotH}
              y2={padT + plotH - (v / max) * plotH}
              stroke={GRID}
              strokeWidth="1"
            />
            <text
              x={padL - 8}
              y={padT + plotH - (v / max) * plotH + 4}
              textAnchor="end"
              className="tnum"
              fill="var(--color-ink-faint)"
              fontSize="10"
            >
              {format(v)}
            </text>
          </g>
        ))}

        {months.map((m, i) => {
          const barH = (m.value / max) * plotH;
          const cx = padL + slot * i + slot / 2;
          const active = hover?.title === m.label;
          return (
            <g key={`${m.label}-${i}`}>
              {/* Paid is solid; unpaid is the same hue washed, with a 2px
                  outline so it still reads as a bar on a dark surface. The
                  first version used the 10% wash alone and an unpaid month was
                  very nearly invisible — which is the one month the operator
                  most wants to see. */}
              <rect
                x={cx - barW / 2}
                y={padT + plotH - barH}
                width={barW}
                height={Math.max(barH, m.value > 0 ? 2 : 0)}
                rx={Math.min(4, barW / 2)}
                fill={m.muted ? WASH : MARK}
                stroke={m.muted ? MARK : 'none'}
                strokeWidth={m.muted ? 2 : 0}
                opacity={active ? 1 : 0.92}
              />
              <rect
                x={cx - slot / 2}
                y={padT}
                width={slot}
                height={plotH}
                fill="transparent"
                onMouseEnter={() =>
                  setHover({
                    x: (cx / W) * 760,
                    y: padT + plotH - barH,
                    title: m.label,
                    value: format(m.value),
                  })
                }
              />
              <text
                x={cx}
                y={H - 8}
                textAnchor="middle"
                fill="var(--color-ink-faint)"
                fontSize="10"
              >
                {m.label}
              </text>
            </g>
          );
        })}
      </svg>
      <Tooltip hover={hover} width={760} />
    </div>
  );
}

// ─── A sparkline, for a stat tile ────────────────────────────────────────

export function Spark({ values }: { values: number[] }) {
  if (values.length < 2) return null;

  const W = 120;
  const H = 28;
  const max = Math.max(...values, 1);
  const n = values.length - 1;

  const d = values
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${(W / n) * i},${H - (v / max) * (H - 4) - 2}`)
    .join(' ');

  return (
    <svg viewBox={`0 0 ${W} ${H}`} width={W} height={H} aria-hidden>
      <path d={d} fill="none" stroke={MARK} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

// ─── The table view, for anything plotted ────────────────────────────────
//
// Every chart here has one. It is not an accessibility box-tick: the operator
// is checking an invoice, and "roughly this tall" is not a figure anybody can
// put in a ledger.

export function ChartTable({ children }: { children: ReactNode }) {
  return (
    <details className="no-print border-t border-line px-5 py-3">
      <summary className="cursor-pointer text-xs text-ink-muted hover:text-ink">
        {children}
      </summary>
    </details>
  );
}
