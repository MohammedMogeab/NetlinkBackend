import React from 'react';
import { AbsoluteFill, interpolate, useCurrentFrame, spring, useVideoConfig } from 'remotion';
import {
  PhoneIcon, LaptopIcon, DashboardIcon, RouterIcon, ShieldIcon,
  ServiceIcon, DatabaseIcon, KeyIcon,
} from './icons';

/* ── palette ───────────────────────────────────────────────────────────── */

const BG       = '#0e0c0a';
const SURFACE  = '#17130f';
const SURFACE2 = '#1d1813';
const HAIR     = '#2e2620';
const TEXT     = '#f7f2e8';
const MUTED    = '#8d8275';
const GOLD     = '#d4a033';
const FLAME    = '#e06c2b';
const EMBER    = '#c8452a';

export const W = 1600;
export const H = 846;

/* ── layout ────────────────────────────────────────────────────────────── */

type Node = {
  id: string; x: number; y: number; w: number; h: number;
  title: string; sub: string; accent: string;
  /** true when this is code in these repositories, false when it is software we run. */
  ours?: boolean;
  Icon: React.FC<{ size?: number; color?: string }>;
};

const CW = 232, CH = 104;

export const nodes: Node[] = [
  { id: 'app',    x: 92,   y: 190, w: CW, h: CH, title: 'Customer app',  sub: 'balance, codes',      accent: GOLD,  ours: true, Icon: PhoneIcon },
  { id: 'dash',   x: 92,   y: 330, w: CW, h: CH, title: 'Dashboards',    sub: 'staff · operators',   accent: GOLD,  ours: true, Icon: DashboardIcon },
  { id: 'device', x: 92,   y: 496, w: CW, h: CH, title: 'Any device',    sub: 'joins the hotspot',   accent: MUTED, Icon: LaptopIcon },

  { id: 'router', x: 452,  y: 496, w: CW, h: CH, title: 'MikroTik',      sub: 'RouterOS hotspot',    accent: MUTED, Icon: RouterIcon },
  { id: 'radius', x: 784,  y: 496, w: CW, h: CH, title: 'FreeRADIUS',    sub: 'wire protocol only',  accent: MUTED, Icon: ShieldIcon },

  { id: 'api',    x: 1116, y: 190, w: CW, h: CH, title: 'netlink-api',   sub: 'app · dashboards',    accent: EMBER, ours: true, Icon: ServiceIcon },
  { id: 'aaa',    x: 1116, y: 496, w: CW, h: CH, title: 'netlink-aaa',   sub: 'every decision',      accent: EMBER, ours: true, Icon: ServiceIcon },
  { id: 'prov',   x: 452,  y: 658, w: CW, h: CH, title: 'netlink-provision', sub: 'routers · keys',  accent: EMBER, ours: true, Icon: KeyIcon },

  { id: 'db',     x: 1116, y: 375, w: CW, h: CH, title: 'PostgreSQL',    sub: 'TimescaleDB',         accent: MUTED, Icon: DatabaseIcon },
];

const N = Object.fromEntries(nodes.map((n) => [n.id, n]));
const R = (n: Node) => ({ l: n.x, r: n.x + n.w, t: n.y, b: n.y + n.h, cx: n.x + n.w / 2, cy: n.y + n.h / 2 });

/** An orthogonal path with rounded corners — the look every good diagram uses. */
function elbow(pts: [number, number][], r = 18) {
  let d = `M ${pts[0][0]} ${pts[0][1]}`;
  for (let i = 1; i < pts.length - 1; i++) {
    const [px, py] = pts[i - 1], [cx, cy] = pts[i], [nx, ny] = pts[i + 1];
    const d1 = Math.hypot(cx - px, cy - py), d2 = Math.hypot(nx - cx, ny - cy);
    const rr = Math.min(r, d1 / 2, d2 / 2);
    const a: [number, number] = [cx - ((cx - px) / (d1 || 1)) * rr, cy - ((cy - py) / (d1 || 1)) * rr];
    const b: [number, number] = [cx + ((nx - cx) / (d2 || 1)) * rr, cy + ((ny - cy) / (d2 || 1)) * rr];
    d += ` L ${a[0]} ${a[1]} Q ${cx} ${cy} ${b[0]} ${b[1]}`;
  }
  const e = pts[pts.length - 1];
  return `${d} L ${e[0]} ${e[1]}`;
}

type Edge = { id: string; d: string; label?: string; lx?: number; ly?: number; hero?: boolean; dim?: boolean };

const GAP = 42;

export const edges: Edge[] = (() => {
  const a = R(N.app), dsh = R(N.dash), dev = R(N.device), rt = R(N.router),
        rad = R(N.radius), api = R(N.api), aaa = R(N.aaa), db = R(N.db), pv = R(N.prov);

  // Customer app and netlink-api share a row, so the main HTTPS line is simply
  // straight. The dashboards join it rather than running a second line beside
  // it — one trunk reads as one protocol, which is what it is.
  const trunk = a.r + GAP;
  return [
    // the hero path: a device reaching the decision, straight across one row
    { id: 'e1', d: elbow([[dev.r, dev.cy], [rt.l, rt.cy]]),  label: 'Wi-Fi',  lx: (dev.r + rt.l) / 2, ly: dev.cy - 16, hero: true },
    { id: 'e2', d: elbow([[rt.r, rt.cy], [rad.l, rad.cy]]),  label: 'RADIUS', lx: (rt.r + rad.l) / 2, ly: rt.cy - 16, hero: true },
    { id: 'e3', d: elbow([[rad.r, rad.cy], [aaa.l, aaa.cy]]), label: 'HTTP',  lx: (rad.r + aaa.l) / 2, ly: rad.cy - 16, hero: true },

    // the apps reaching the API
    { id: 'e4', d: elbow([[a.r, a.cy], [api.l, api.cy]]),
      label: 'HTTPS', lx: (trunk + api.l) / 2, ly: api.cy - 16 },
    { id: 'e5', d: elbow([[dsh.r, dsh.cy], [trunk, dsh.cy], [trunk, api.cy], [api.l, api.cy]]) },

    // services to the database
    { id: 'e6', d: elbow([[api.cx + 46, api.b], [api.cx + 46, db.t]]) },
    { id: 'e7', d: elbow([[aaa.cx + 46, aaa.t], [aaa.cx + 46, db.b]]) },

    // out-of-band management, dimmed: it is not traffic
    { id: 'e8', d: elbow([[pv.cx, pv.t], [pv.cx, rt.b]]), label: 'SSH · API', lx: pv.cx + 74, ly: (pv.t + rt.b) / 2 + 5, dim: true },
  ];
})();

/* ── pieces ────────────────────────────────────────────────────────────── */

const Card: React.FC<{ n: Node; appear: number }> = ({ n, appear }) => (
  <g transform={`translate(${n.x} ${n.y})`} opacity={appear} style={{ transform: `translate(${n.x}px, ${n.y}px) scale(${0.96 + appear * 0.04})`, transformOrigin: `${n.x + n.w / 2}px ${n.y + n.h / 2}px` }}>
    <rect width={n.w} height={n.h} rx={18} fill={n.ours ? SURFACE : '#131010'}
      stroke={n.ours ? '#3a2f24' : HAIR} strokeWidth={1} />
    <rect width={n.w} height={n.h} rx={18} fill="url(#sheen)" opacity={n.ours ? 0.6 : 0.25} />
    <rect x={0} y={0} width={4} height={n.h} rx={2} fill={n.accent} opacity={n.ours ? 1 : 0.42} />

    <rect x={22} y={24} width={40} height={40} rx={11} fill={SURFACE2} stroke={HAIR} strokeWidth={1} />
    <g transform="translate(30 32)">
      <n.Icon size={24} color={n.accent} />
    </g>

    <text x={78} y={44} fill={n.ours ? TEXT : '#b9b0a3'} fontSize={19} fontWeight={600}
      letterSpacing="-0.01em">{n.title}</text>
    <text x={78} y={66} fill={MUTED} fontSize={14}>{n.sub}</text>
  </g>
);

/** A packet travelling an edge, which is what makes the picture a system. */
const Packet: React.FC<{ d: string; t: number; color: string }> = ({ d, t, color }) => {
  if (t < 0 || t > 1) return null;
  const fade = Math.min(1, Math.min(t, 1 - t) * 8);
  return (
    <g opacity={fade}>
      <circle r={9} fill={color} opacity={0.22}>
        <animateMotion dur="1s" repeatCount="1" keyPoints={`${t};${t}`} keyTimes="0;1" path={d} />
      </circle>
      <circle r={3.6} fill={color}>
        <animateMotion dur="1s" repeatCount="1" keyPoints={`${t};${t}`} keyTimes="0;1" path={d} />
      </circle>
    </g>
  );
};

/* ── the composition ───────────────────────────────────────────────────── */

export const Diagram: React.FC<{ still?: boolean }> = ({ still = false }) => {
  const frame = useCurrentFrame();
  const { fps, durationInFrames } = useVideoConfig();

  const show = (i: number) =>
    still ? 1 : spring({ frame: frame - 6 - i * 3, fps, config: { damping: 200, mass: 0.5 } });

  // one packet sweeping the hero path, then the reply
  const cycle = durationInFrames || 1;
  const p = (frame % cycle) / cycle;
  const seg = (from: number, to: number) => (p - from) / (to - from);

  return (
    <AbsoluteFill style={{ backgroundColor: BG, fontFamily: 'Inter, ui-sans-serif, system-ui, sans-serif' }}>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`}>
        <defs>
          <linearGradient id="sheen" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#ffffff" stopOpacity="0.045" />
            <stop offset="100%" stopColor="#ffffff" stopOpacity="0" />
          </linearGradient>
          <radialGradient id="glow" cx="50%" cy="0%" r="90%">
            <stop offset="0%" stopColor={FLAME} stopOpacity="0.10" />
            <stop offset="100%" stopColor={FLAME} stopOpacity="0" />
          </radialGradient>
          <pattern id="grid" width="36" height="36" patternUnits="userSpaceOnUse">
            <path d="M36 0H0V36" fill="none" stroke="#ffffff" strokeOpacity="0.022" strokeWidth="1" />
          </pattern>
        </defs>

        <rect width={W} height={H} fill="url(#grid)" />
        <rect width={W} height={H} fill="url(#glow)" />

        {/* header */}
        <text x={92} y={88} fill={TEXT} fontSize={30} fontWeight={700} letterSpacing="-0.02em">
          The protocol is off the shelf.
          <tspan fill={FLAME}> Every decision is ours.</tspan>
        </text>
        <text x={92} y={120} fill={MUTED} fontSize={16}>
          RADIUS carries the packets. The rules are Go, with tests — not stored procedures nobody can run twice.
        </text>

        {/* edges */}
        {edges.map((e, i) => (
          <g key={e.id}>
            <path
              d={e.d}
              fill="none"
              stroke={e.hero ? FLAME : '#3a3029'}
              strokeOpacity={e.hero ? 0.95 : e.dim ? 0.55 : 0.9}
              strokeWidth={e.hero ? 2.3 : 1.4}
              strokeDasharray={e.dim ? '5 6' : undefined}
              strokeLinecap="round"
              opacity={still ? 1 : interpolate(frame, [4 + i * 2, 20 + i * 2], [0, 1], { extrapolateRight: 'clamp' })}
            />
            {e.label && (
              <text x={e.lx} y={e.ly} fill={e.hero ? '#c9a179' : MUTED} fontSize={13}
                textAnchor="middle" fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                opacity={still ? 1 : interpolate(frame, [12 + i * 2, 26 + i * 2], [0, 1], { extrapolateRight: 'clamp' })}>
                {e.label}
              </text>
            )}
          </g>
        ))}

        {/* packets along the hero path, then the accept coming back */}
        {!still && (
          <>
            <Packet d={edges[0].d} t={seg(0.06, 0.20)} color={GOLD} />
            <Packet d={edges[1].d} t={seg(0.20, 0.34)} color={FLAME} />
            <Packet d={edges[2].d} t={seg(0.34, 0.48)} color={FLAME} />
            <Packet d={edges[6].d} t={1 - seg(0.48, 0.58)} color={EMBER} />
            <Packet d={edges[2].d} t={1 - seg(0.60, 0.74)} color={'#5fb87a'} />
            <Packet d={edges[1].d} t={1 - seg(0.74, 0.86)} color={'#5fb87a'} />
            <Packet d={edges[0].d} t={1 - seg(0.86, 0.98)} color={'#5fb87a'} />
          </>
        )}

        {nodes.map((n, i) => <Card key={n.id} n={n} appear={show(i)} />)}

        {/* legend */}
        <g opacity={still ? 1 : interpolate(frame, [30, 46], [0, 1], { extrapolateRight: 'clamp' })}>
          <rect x={92} y={787} width={13} height={13} rx={4} fill={SURFACE} stroke="#3a2f24" />
          <rect x={92} y={787} width={3} height={13} rx={1.5} fill={EMBER} />
          <text x={115} y={798} fill={MUTED} fontSize={13.5}>built here</text>

          <rect x={222} y={787} width={13} height={13} rx={4} fill="#131010" stroke={HAIR} />
          <text x={245} y={798} fill={MUTED} fontSize={13.5}>software we run</text>

          <circle cx={404} cy={794} r={4} fill={FLAME} />
          <text x={418} y={798} fill={MUTED} fontSize={13.5}>the path a login takes</text>
          <text x={W - 92} y={799} fill={MUTED} fontSize={13.5} textAnchor="end">netlinks.dev/docs</text>
        </g>
      </svg>
    </AbsoluteFill>
  );
};
