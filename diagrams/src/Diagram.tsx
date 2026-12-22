import React from 'react';
import { AbsoluteFill } from 'remotion';

/**
 * A technical figure, not a slide.
 *
 * Rules it follows, which are why it does not look like a template:
 *   - paper, not a dark gradient. It prints, and it reads at thumbnail size.
 *   - every hop carries its real protocol and port. Specifics are what make a
 *     diagram look drawn by somebody who runs the thing.
 *   - trust boundaries are drawn, because they are the part that matters: what
 *     sits at the hotspot, what crosses the tunnel, what never leaves the host.
 *   - one accent colour, used only for the path a login takes.
 *   - no icon chips, no glow, no sheen.
 */

export const W = 1680;
export const H = 1016;

// Straight from web/src/styles/theme.css, so the figure and the product are
// the same object. True black, not a warm near-black: the muddy brown-black
// with a glow over it is the thing that reads as generated.
const INK   = '#ffffff';   // --color-ink
const BODY  = '#c9c9c9';
const MUTE  = '#9e9e9e';   // --color-ink-muted
const FAINT = '#6b6b6b';   // --color-ink-faint
const HAIR  = '#2a2a2c';
const PAPER = '#000000';   // --color-base
const CARD  = '#121212';   // --color-surface
const ZONE  = '#0b0b0b';
const FLAME = '#ff6b2c';   // --color-flame
const GOLD  = '#ffb627';   // --color-gold

const mono = 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';
const sans = 'Inter, ui-sans-serif, system-ui, -apple-system, Segoe UI, sans-serif';

/* ── primitives ────────────────────────────────────────────────────────── */

const T: React.FC<{
  x: number; y: number; children: React.ReactNode; size?: number; fill?: string;
  weight?: number; anchor?: 'start' | 'middle' | 'end'; m?: boolean; ls?: string;
}> = ({ x, y, children, size = 14, fill = BODY, weight = 400, anchor = 'start', m, ls }) => (
  <text x={x} y={y} fontSize={size} fill={fill} fontWeight={weight} textAnchor={anchor}
    fontFamily={m ? mono : sans} letterSpacing={ls}>{children}</text>
);

/** A component box: name, what it is, and its real address. */
const Box: React.FC<{
  x: number; y: number; w: number; h: number; name: string; role: string;
  addr?: string; ours?: boolean; lines?: string[];
}> = ({ x, y, w, h, name, role, addr, ours, lines = [] }) => (
  <g>
    <rect x={x} y={y} width={w} height={h} rx={8} fill={CARD}
      stroke={ours ? '#3d3d40' : HAIR} strokeWidth={1} />
    {ours && <rect x={x} y={y} width={w} height={3} rx={1.5} fill={FLAME} />}
    <T x={x + 18} y={y + 33} size={18} weight={640} fill={INK}>{name}</T>
    <T x={x + 18} y={y + 55} size={13.5} fill={MUTE}>{role}</T>
    {addr && <T x={x + 18} y={y + 80} size={12.5} m fill={GOLD}>{addr}</T>}
    {lines.map((l, i) => (
      <T key={i} x={x + 18} y={y + (addr ? 102 : 80) + i * 19} size={12.5} m fill={FAINT}>{l}</T>
    ))}
  </g>
);

/** A dashed trust boundary with a tab label. */
const Zone: React.FC<{ x: number; y: number; w: number; h: number; label: string; note?: string }> =
  ({ x, y, w, h, label, note }) => (
    <g>
      <rect x={x} y={y} width={w} height={h} rx={12} fill={ZONE} stroke={HAIR}
        strokeWidth={1} strokeDasharray="7 5" />
      <T x={x + 18} y={y + 26} size={12} weight={700} fill={MUTE} ls="0.12em">{label.toUpperCase()}</T>
      {note && <T x={x + w - 18} y={y + 26} size={12} anchor="end" m fill={FAINT}>{note}</T>}
    </g>
  );

const Line: React.FC<{ d: string; accent?: boolean; dashed?: boolean }> = ({ d, accent, dashed }) => (
  <path d={d} fill="none" stroke={accent ? FLAME : '#4a4a4d'} strokeWidth={accent ? 1.8 : 1.2}
    strokeDasharray={dashed ? '5 4' : undefined} strokeLinecap="round" strokeLinejoin="round" />
);

const Head: React.FC<{ x: number; y: number; dir: 'r' | 'l' | 'u' | 'd'; accent?: boolean }> =
  ({ x, y, dir, accent }) => {
    const m: Record<string, string> = {
      r: `M${x - 8},${y - 4.5} L${x},${y} L${x - 8},${y + 4.5}`,
      l: `M${x + 8},${y - 4.5} L${x},${y} L${x + 8},${y + 4.5}`,
      u: `M${x - 4.5},${y + 8} L${x},${y} L${x + 4.5},${y + 8}`,
      d: `M${x - 4.5},${y - 8} L${x},${y} L${x + 4.5},${y - 8}`,
    };
    return <path d={m[dir]} fill="none" stroke={accent ? FLAME : '#4a4a4d'}
      strokeWidth={accent ? 1.8 : 1.2} strokeLinecap="round" strokeLinejoin="round" />;
  };

/** A numbered marker, so the figure can be read in order. */
const Step: React.FC<{ x: number; y: number; n: number }> = ({ x, y, n }) => (
  <g>
    <circle cx={x} cy={y} r={10.5} fill={FLAME} />
    <T x={x} y={y + 4.5} size={12} weight={700} fill="#fff" anchor="middle">{String(n)}</T>
  </g>
);

/* ── the figure ────────────────────────────────────────────────────────── */

export const Diagram: React.FC = () => {
  const ctrlY = 190;
  const dataY = 586;

  return (
    <AbsoluteFill style={{ backgroundColor: PAPER, fontFamily: sans }}>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`}>

        <T x={56} y={60} size={31} weight={720} fill={INK} ls="-0.02em">
          The protocol is off the shelf.
          <tspan fill={FLAME}> Every decision is ours.</tspan>
        </T>
        <T x={56} y={92} size={15.5} fill={MUTE}>
          FreeRADIUS reads the packets and decides nothing. It asks netlink-aaa over HTTP on loopback, and applies the answer.
        </T>

        <Zone x={56}  y={514} w={566} h={288} label="At the hotspot" note="operator-owned hardware" />
        <Zone x={716} y={140} w={908} h={662} label="One host" note="nothing here listens on a public port" />

        {/* the tunnel between the two zones */}
        <rect x={634} y={560} width={68} height={118} rx={8} fill={CARD} stroke={HAIR} strokeDasharray="5 4" />
        <T x={668} y={594} size={11.5} weight={700} anchor="middle" fill={MUTE} ls="0.06em">WG</T>
        <T x={668} y={616} size={11} anchor="middle" m fill={MUTE}>wg0</T>
        <T x={668} y={634} size={11} anchor="middle" m fill={MUTE}>10.77</T>
        <T x={668} y={652} size={11} anchor="middle" m fill={MUTE}>.0.0/24</T>
        <T x={668} y={702} size={12} anchor="middle" m fill={MUTE}>UDP 51820</T>
        <T x={668} y={720} size={11.5} anchor="middle" fill={MUTE}>WireGuard</T>

        {/* control plane */}
        <Box x={56}   y={ctrlY}       w={236} h={92}  name="Customer app" role="React Native · 10 languages" ours />
        <Box x={56}   y={ctrlY + 116} w={236} h={92}  name="Dashboards"   role="staff · operators" ours />
        <Box x={1002} y={ctrlY}       w={248} h={126} name="netlink-api"  role="the app and the dashboards"
             addr="127.0.0.1:4000" lines={['behind nginx, TLS']} ours />
        <Box x={1002} y={ctrlY + 162} w={248} h={104} name="netlink-jobs" role="reaper · statements"
             addr="127.0.0.1:4001" ours />

        {/* data plane */}
        <Box x={84}   y={dataY + 16} w={208} h={92}  name="Any device" role="phone, laptop, anything" />
        <Box x={342}  y={dataY - 26} w={248} h={176} name="MikroTik"   role="RouterOS hotspot"
             lines={['hotspot + walled garden', 'PAP, split-user-domain', 'NAS-Id identifies the site']} />
        <Box x={744}  y={dataY - 26} w={226} h={176} name="FreeRADIUS" role="wire protocol only"
             lines={['1812  authentication', '1813  accounting', '3799  CoA / disconnect']} />
        <Box x={1002} y={dataY - 26} w={248} h={176} name="netlink-aaa" role="every decision"
             addr="127.0.0.1:8090" lines={['reached by rlm_rest', '200 accept · 401 reject']} ours />

        <Box x={1316} y={370} w={244} h={252} name="PostgreSQL" role="+ TimescaleDB"
             lines={['codes kept as HMAC', 'usage in hypertables', 'audit log, hash-chained']} />

        {/* control-plane wiring */}
        <Line d={`M292,${ctrlY + 46} L1002,${ctrlY + 46}`} />
        <Head x={1002} y={ctrlY + 46} dir="r" />
        <T x={647} y={ctrlY + 36} size={12.5} anchor="middle" m fill={MUTE}>HTTPS · TLS 443</T>
        <Line d={`M292,${ctrlY + 162} L344,${ctrlY + 162} L344,${ctrlY + 46}`} />

        {/* into the database */}
        <Line d={`M1250,${ctrlY + 63} L1283,${ctrlY + 63} L1283,432 L1316,432`} />
        <Head x={1316} y={432} dir="r" />
        <Line d={`M1250,${ctrlY + 214} L1283,${ctrlY + 214} L1283,496 L1316,496`} />
        <Head x={1316} y={496} dir="r" />
        <Line d={`M1250,${dataY + 62} L1283,${dataY + 62} L1283,560 L1316,560`} />
        <Head x={1316} y={560} dir="r" />

        {/* the login path */}
        <Line d={`M292,${dataY + 62} L342,${dataY + 62}`} accent />
        <Head x={342} y={dataY + 62} dir="r" accent />
        <Step x={317} y={dataY + 22} n={1} />

        <Line d={`M590,${dataY + 62} L634,${dataY + 62}`} accent />
        <Line d={`M702,${dataY + 62} L744,${dataY + 62}`} accent />
        <Head x={744} y={dataY + 62} dir="r" accent />
        <Step x={612} y={dataY + 22} n={2} />

        <Line d={`M970,${dataY + 62} L1002,${dataY + 62}`} accent />
        <Head x={1002} y={dataY + 62} dir="r" accent />
        <Step x={986} y={dataY + 22} n={3} />

        {/* the answer, returning underneath */}
        <Line d={`M1002,${dataY + 122} L986,${dataY + 122} L986,${dataY + 178} L604,${dataY + 178} L604,${dataY + 122} L590,${dataY + 122}`} accent dashed />
        <Head x={590} y={dataY + 122} dir="l" accent />
        <Step x={700} y={dataY + 178} n={4} />

        {/* the key — the names that do not fit in a 45px gap */}
        {[
          ['1', 'code@nl', 'typed into the hotspot page, PAP'],
          ['2', 'Access-Request', 'UDP 1812, through the tunnel'],
          ['3', 'POST /radius/authorize', 'rlm_rest, loopback only'],
          ['4', 'Access-Accept', 'Session-Timeout · Mikrotik-Total-Limit'],
        ].map(([n, name, note], i) => {
          const x = 56 + i * 318;
          return (
            <g key={n}>
              <circle cx={x + 10} cy={842} r={10.5} fill={FLAME} />
              <T x={x + 10} y={846.5} size={12} weight={700} fill="#fff" anchor="middle">{n}</T>
              <T x={x + 30} y={839} size={13} m weight={500} fill={INK}>{name}</T>
              <T x={x + 30} y={857} size={12.5} fill={MUTE}>{note}</T>
            </g>
          );
        })}

        {/* footnote */}
        <T x={56} y={910} size={13.5} weight={700} fill={INK}>Then, every 300 seconds</T>
        <T x={56} y={932} size={13.5} fill={MUTE}>
          the router sends Interim-Update on 1813. netlink-aaa converts bytes to cost at that operator&apos;s weight, decrements
        </T>
        <T x={56} y={952} size={13.5} fill={MUTE}>
          the balance, and extends the lease — so a router that loses power cannot lock a customer out of their own card.
        </T>

        {/* legend */}
        <rect x={1316} y={884} width={12} height={12} rx={3} fill={CARD} stroke="#3d3d40" />
        <rect x={1316} y={884} width={12} height={3} rx={1.5} fill={FLAME} />
        <T x={1338} y={894} size={12.5} fill={MUTE}>built here</T>
        <rect x={1316} y={912} width={12} height={12} rx={3} fill={CARD} stroke={HAIR} />
        <T x={1338} y={922} size={12.5} fill={MUTE}>software we run</T>
        <T x={1624} y={952} size={12.5} anchor="end" fill={MUTE}>netlinks.dev/docs</T>
      </svg>
    </AbsoluteFill>
  );
};
