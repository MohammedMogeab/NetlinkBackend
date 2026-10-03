import { motion, useReducedMotion } from 'motion/react';

import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';

/**
 * How NetLink is shaped.
 *
 * One SVG rather than divs with lines drawn behind them. A diagram built from
 * positioned HTML has to be re-tuned at every breakpoint and the connectors
 * drift away from the boxes; in one SVG with a fixed viewBox the geometry is
 * decided once and the whole thing scales.
 *
 * ─── What it must not say ────────────────────────────────────────────────
 *
 * The reference diagram labels its connectors "peer-to-peer WireGuard® tunnel".
 * Ours deliberately does not name anything. Two reasons: a public diagram
 * naming the tunnel and the authentication server is a list of what to go and
 * probe at every shop in the country, and it invites the reader to decide the
 * product is a wrapper around things they could download. The connectors say
 * what they do — an encrypted link — and the centre says what it holds.
 *
 * ─── The argument it makes ───────────────────────────────────────────────
 *
 * Four independent networks, four different owners, who do not trust each
 * other and cannot see each other. One balance in the middle that all of them
 * read. That is the whole product in one picture, and it is why the centre is
 * labelled with the balance rather than with a server.
 */

const W = { ar: {
  centre: 'نت لينك',
  centreSub: 'الرصيد المركزي',
  link: 'وصلة مشفّرة',
  owner: 'مالك مستقل',
  nets: ['شبكة في تعز', 'شبكة في صنعاء', 'شبكة في عدن', 'شبكة في الحديدة'],
  caption: 'أربع شبكات مستقلة. أربعة ملاك. رصيد واحد يقرؤونه جميعًا.',
}, en: {
  centre: 'NetLink',
  centreSub: 'one shared balance',
  link: 'encrypted link',
  owner: 'independent owner',
  nets: ['A network in Taiz', 'A network in Sanaa', 'A network in Aden', 'A network in Hodeidah'],
  caption: 'Four independent networks. Four owners. One balance all of them read.',
} } as const;

// Box geometry, in viewBox units. Declared once so the connectors can be
// computed from it rather than typed twice and drifting.
const BOXES = [
  { x: 60, y: 56, anchor: 'br' },
  { x: 700, y: 56, anchor: 'bl' },
  { x: 60, y: 452, anchor: 'tr' },
  { x: 700, y: 452, anchor: 'tl' },
] as const;
const BW = 240;
const BH = 132;

const CX = 380;
const CY = 252;
const CW = 240;
const CH = 136;

export function NetworkDiagram({ className }: { className?: string }) {
  const { lang } = useI18n();
  const reduce = useReducedMotion();
  const w = W[lang];

  // Each connector runs from the corner of a box that faces the centre to the
  // nearest edge of the centre box.
  const links = BOXES.map((b) => {
    const fromX = b.anchor.includes('r') ? b.x + BW : b.x;
    const fromY = b.anchor.startsWith('b') ? b.y + BH : b.y;
    const toX = b.anchor.includes('r') ? CX : CX + CW;
    const toY = b.anchor.startsWith('b') ? CY : CY + CH;
    return { fromX, fromY, toX, toY };
  });

  return (
    <div className={cn('relative w-full', className)}>
      <svg
        viewBox="0 0 1000 640"
        className="w-full"
        preserveAspectRatio="xMidYMid meet"
        role="img"
        aria-label={w.caption}
      >
        <defs>
          <linearGradient id="dg-line" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stopColor="var(--color-ember)" stopOpacity="0.25" />
            <stop offset="50%" stopColor="var(--color-flame)" stopOpacity="0.9" />
            <stop offset="100%" stopColor="var(--color-gold)" stopOpacity="0.25" />
          </linearGradient>
          <linearGradient id="dg-centre" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stopColor="var(--color-flame)" stopOpacity="0.16" />
            <stop offset="100%" stopColor="var(--color-ember)" stopOpacity="0.04" />
          </linearGradient>
          <filter id="dg-glow" x="-60%" y="-60%" width="220%" height="220%">
            <feGaussianBlur stdDeviation="14" result="b" />
            <feMerge>
              <feMergeNode in="b" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
        </defs>

        {/* ─── Connectors ─────────────────────────────────────────────── */}
        {links.map((l, i) => {
          const d = `M${l.fromX},${l.fromY} C${(l.fromX + l.toX) / 2},${l.fromY} ${(l.fromX + l.toX) / 2},${l.toY} ${l.toX},${l.toY}`;
          return (
            <g key={i}>
              <motion.path
                d={d}
                fill="none"
                stroke="url(#dg-line)"
                strokeWidth="2"
                initial={reduce ? false : { pathLength: 0, opacity: 0 }}
                whileInView={{ pathLength: 1, opacity: 1 }}
                viewport={{ once: true, margin: '-60px' }}
                transition={{ duration: 1.1, delay: 0.25 + i * 0.12, ease: 'easeInOut' }}
              />
              {/* Traffic. A dash travelling toward the centre, because the
                  direction is the point: the shops report to the balance. */}
              {!reduce && (
                <path
                  d={d}
                  fill="none"
                  stroke="var(--color-gold)"
                  strokeWidth="2.5"
                  strokeLinecap="round"
                  strokeDasharray="6 150"
                  opacity="0.9"
                >
                  <animate
                    attributeName="stroke-dashoffset"
                    from="156"
                    to="0"
                    dur="3.2s"
                    begin={`${i * 0.8}s`}
                    repeatCount="indefinite"
                  />
                </path>
              )}
            </g>
          );
        })}

        {/* ─── The four networks ──────────────────────────────────────── */}
        {BOXES.map((b, i) => (
          <motion.g
            key={i}
            initial={reduce ? false : { opacity: 0, y: 14 }}
            whileInView={{ opacity: 1, y: 0 }}
            viewport={{ once: true }}
            transition={{ duration: 0.5, delay: i * 0.1 }}
          >
            <rect
              x={b.x}
              y={b.y}
              width={BW}
              height={BH}
              rx="18"
              fill="var(--color-raised)"
              stroke="var(--color-line)"
              strokeWidth="1.5"
            />
            {/* Router glyph, drawn rather than an icon font so it scales with
                the diagram and needs no extra request. */}
            <g transform={`translate(${b.x + BW / 2 - 14}, ${b.y + 24})`}>
              <rect x="0" y="12" width="28" height="12" rx="3" fill="var(--color-flame)" opacity="0.9" />
              <circle cx="7" cy="18" r="1.6" fill="var(--color-base)" />
              <circle cx="13" cy="18" r="1.6" fill="var(--color-base)" />
              <path
                d="M5 8 Q14 -2 23 8"
                fill="none"
                stroke="var(--color-flame)"
                strokeWidth="2"
                strokeLinecap="round"
                opacity="0.7"
              />
            </g>
            <text
              x={b.x + BW / 2}
              y={b.y + 76}
              textAnchor="middle"
              className="fill-ink"
              style={{ fontSize: 19, fontWeight: 600 }}
              direction={lang === 'ar' ? 'rtl' : 'ltr'}
            >
              {w.nets[i]}
            </text>
            <text
              x={b.x + BW / 2}
              y={b.y + 101}
              textAnchor="middle"
              className="fill-ink-faint"
              style={{ fontSize: 14 }}
              direction={lang === 'ar' ? 'rtl' : 'ltr'}
            >
              {w.owner}
            </text>
          </motion.g>
        ))}

        {/* ─── The centre ─────────────────────────────────────────────── */}
        <motion.g
          initial={reduce ? false : { opacity: 0, scale: 0.9 }}
          whileInView={{ opacity: 1, scale: 1 }}
          viewport={{ once: true }}
          transition={{ duration: 0.6, delay: 0.5 }}
          style={{ transformOrigin: `${CX + CW / 2}px ${CY + CH / 2}px` }}
        >
          <rect
            x={CX}
            y={CY}
            width={CW}
            height={CH}
            rx="20"
            fill="url(#dg-centre)"
            stroke="var(--color-flame)"
            strokeWidth="1.8"
            filter="url(#dg-glow)"
          />
          <text
            x={CX + CW / 2}
            y={CY + 58}
            textAnchor="middle"
            className="fill-ink"
            style={{ fontSize: 26, fontWeight: 800 }}
          >
            {w.centre}
          </text>
          <text
            x={CX + CW / 2}
            y={CY + 90}
            textAnchor="middle"
            className="fill-flame"
            style={{ fontSize: 15, fontWeight: 600 }}
            direction={lang === 'ar' ? 'rtl' : 'ltr'}
          >
            {w.centreSub}
          </text>
        </motion.g>

        {/* Connector labels. Placed last so they sit above the lines. */}
        {links.map((l, i) => (
          <text
            key={`lbl-${i}`}
            x={(l.fromX + l.toX) / 2}
            y={(l.fromY + l.toY) / 2 - 10}
            textAnchor="middle"
            className="fill-ink-muted"
            style={{ fontSize: 13 }}
            direction={lang === 'ar' ? 'rtl' : 'ltr'}
          >
            {w.link}
          </text>
        ))}
      </svg>

      <p className="mt-6 text-center text-sm text-ink-muted">{w.caption}</p>
    </div>
  );
}

export default NetworkDiagram;
