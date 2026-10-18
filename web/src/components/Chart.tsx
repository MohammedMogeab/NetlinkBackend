import { useId } from 'react';

/**
 * The two charts the finance screen needs, and nothing else.
 *
 * ─── Why there is no charting library ────────────────────────────────────
 *
 * Because this is two shapes: a pair of bars per day, and a proportion. A
 * library is a hundred kilobytes onto a bundle already over five hundred, and
 * it brings its own theming and its own answer to right-to-left — which this
 * dashboard has already answered, in Arabic, everywhere else.
 *
 * The same reasoning internal/coa/coa.go gives for building a RADIUS packet by
 * hand: taking a dependency means auditing somebody else's decisions anyway,
 * on the one path whose failure is quiet.
 *
 * If these ever need zoom, tooltips that follow the cursor, or a second axis,
 * that is the moment to take the dependency — not before.
 *
 * ─── Why the time axis stays left-to-right in Arabic ─────────────────────
 *
 * Deliberately. A date axis is read like a number line, and numbers are not
 * mirrored in Arabic — ٢٠٢٦-١٠-١٥ still runs in the same direction. Mirroring
 * the month would put the 31st on the left and read as a mistake. The labels
 * and the legend are translated and mirrored; the axis is not.
 */

/** One day of the revenue-against-cost chart. */
export interface DayPoint {
  day: string;
  revenue: number;
  cost: number;
}

/**
 * Revenue and cost, side by side, one pair per day.
 *
 * Grouped bars rather than two lines, because the question is "which was
 * bigger on that day" and a line chart answers "what was the trend" — the
 * trend is the easy part here and the comparison is the point.
 */
export function DayBars({
  data,
  labels,
  format,
}: {
  data: DayPoint[];
  labels: { revenue: string; cost: string };
  format: (minor: number) => string;
}) {
  const id = useId();

  // A tall-enough viewBox that the bars have resolution, scaled to the
  // container by CSS. Fixed coordinates keep the arithmetic readable.
  const H = 160;
  const W = Math.max(data.length * 12, 120);
  const max = Math.max(1, ...data.map((d) => Math.max(d.revenue, d.cost)));

  // Each day gets a slot; the pair sits inside it with a gap between days.
  const slot = W / Math.max(data.length, 1);
  const barW = Math.max(1.5, slot / 2 - 0.8);

  const y = (v: number) => H - (v / max) * H;

  const first = data[0];
  const last = data[data.length - 1];

  return (
    <figure className="m-0">
      <figcaption className="mb-3 flex flex-wrap items-center gap-4 text-micro text-ink-muted">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-xs bg-flame" aria-hidden />
          {labels.revenue}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-xs bg-info" aria-hidden />
          {labels.cost}
        </span>
      </figcaption>

      {/* dir=ltr on the wrapper, not the <svg>: SVG has no dir attribute, and
          the coordinates inside are absolute anyway. See the note at the top
          of this file for why the time axis is not mirrored. */}
      <div dir="ltr">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className="h-40 w-full"
        role="img"
        aria-labelledby={id}
      >
        <title id={id}>
          {labels.revenue} / {labels.cost}
        </title>

        {data.map((d, i) => {
          const x = i * slot;
          return (
            <g key={d.day}>
              {/*
                A title per day, so hovering any bar names the date and both
                amounts. Native SVG tooltips rather than a floating div: they
                work on every browser, need no positioning code, and are read
                out by screen readers.
              */}
              <title>
                {d.day} — {labels.revenue} {format(d.revenue)} · {labels.cost}{' '}
                {format(d.cost)}
              </title>
              <rect
                x={x}
                y={y(d.revenue)}
                width={barW}
                height={H - y(d.revenue)}
                className="fill-flame"
              />
              <rect
                x={x + barW + 0.8}
                y={y(d.cost)}
                width={barW}
                height={H - y(d.cost)}
                className="fill-info"
              />
            </g>
          );
        })}
      </svg>
      </div>

      {/* First and last day under the axis. A label per day is unreadable at
          thirty-one of them, and the hover already names each one. */}
      {first && last && (
        <div dir="ltr" className="mt-1 flex justify-between text-micro text-ink-faint">
          <span>{first.day}</span>
          <span>{last.day}</span>
        </div>
      )}
    </figure>
  );
}

/**
 * A proportion, as a bar.
 *
 * A div and a width, not SVG: a horizontal bar is exactly what a block
 * element already is, and it mirrors correctly in Arabic for free because the
 * document direction does it.
 */
export function Meter({
  bps,
  tone = 'brand',
}: {
  /** Basis points, so the caller never passes a float. */
  bps: number;
  tone?: 'brand' | 'danger' | 'muted';
}) {
  const pct = Math.max(0, Math.min(100, bps / 100));
  const fill =
    tone === 'danger' ? 'bg-danger' : tone === 'muted' ? 'bg-ink-faint' : 'bg-flame';

  return (
    <div
      className="h-1.5 w-full overflow-hidden rounded-xs bg-elevated"
      role="img"
      aria-label={`${pct.toFixed(1)}%`}
    >
      <div className={`h-full ${fill}`} style={{ width: `${pct}%` }} />
    </div>
  );
}
