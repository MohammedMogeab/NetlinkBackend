import React from 'react';
import { AbsoluteFill } from 'remotion';

/**
 * NetLink, documented.
 *
 * The visual language follows network documentation rather than architecture
 * marketing: titled cards with a tab, small-caps section headers, nested
 * detail cards, monospace addresses in their own colour, a flow table and a
 * line-type key down the side, and dashed regions for the places a packet
 * physically is.
 *
 * Every address, port and attribute in here is read from the repository, not
 * invented. That is the whole point of a figure like this.
 */

export const W = 2200;
export const H = 1500;

/* ── palette ──────────────────────────────────────────────────────────── */

const BG      = '#0b0f14';
const PANEL   = '#111820';
const CARD    = '#151d26';
const INNER   = '#1a232e';
const EDGE    = '#243140';
const EDGE_HI = '#35475c';

const INK     = '#eef2f6';
const BODY    = '#b9c4d0';
const MUTE    = '#7d8da0';
const FAINT   = '#5b6b7d';

const FLAME   = '#ff6b2c';   // --color-flame   the login path
const GOLD    = '#ffb627';   // --color-gold    addresses
const EMBER   = '#f0400e';
const CYAN    = '#4aa8d8';   // hostnames
const GREEN   = '#3fb950';   // accept
const VIOLET  = '#a371f7';   // management
const RED     = '#f85149';   // reject

const mono = 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';
const sans = 'Inter, ui-sans-serif, system-ui, -apple-system, Segoe UI, sans-serif';

/* ── primitives ───────────────────────────────────────────────────────── */

type TProps = {
  x: number; y: number; children: React.ReactNode; s?: number; f?: string;
  w?: number; a?: 'start' | 'middle' | 'end'; m?: boolean; ls?: string;
};
const T: React.FC<TProps> = ({ x, y, children, s = 13, f = BODY, w = 400, a = 'start', m, ls }) => (
  <text x={x} y={y} fontSize={s} fill={f} fontWeight={w} textAnchor={a}
    fontFamily={m ? mono : sans} letterSpacing={ls}>{children}</text>
);

/** Small-caps section header, as the reference uses for HARDWARE / SERVICES. */
const Section: React.FC<{ x: number; y: number; label: string }> = ({ x, y, label }) => (
  <T x={x} y={y} s={10.5} f={FAINT} w={700} ls="0.14em">{label.toUpperCase()}</T>
);

/** A card with a tab label sitting on its top-left border. */
const Card: React.FC<React.PropsWithChildren<{
  x: number; y: number; w: number; h: number; name: string; kind: string;
  ours?: boolean; accent?: string;
}>> = ({ x, y, w, h, name, kind, ours, accent, children }) => {
  const tabW = name.length * 10.2 + kind.length * 6.6 + 42;
  const col = accent ?? (ours ? FLAME : EDGE_HI);
  return (
    <g>
      <rect x={x} y={y} width={w} height={h} rx={10} fill={CARD} stroke={ours ? '#3a4a5e' : EDGE} />
      <rect x={x + 14} y={y - 13} width={tabW} height={26} rx={7} fill={PANEL} stroke={ours ? '#3a4a5e' : EDGE} />
      <rect x={x + 14} y={y - 13} width={3} height={26} rx={1.5} fill={col} />
      <T x={x + 26} y={y + 5} s={14.5} f={INK} w={680}>{name}</T>
      <T x={x + 26 + name.length * 9.4 + 8} y={y + 5} s={12} f={FAINT}>· {kind}</T>
      {children}
    </g>
  );
};

/** A nested detail row: icon slot, bold name, grey note, optional right value. */
const Row: React.FC<{
  x: number; y: number; w: number; name: string; note?: string; right?: string;
  rightColour?: string; dot?: string;
}> = ({ x, y, w, name, note, right, rightColour = GOLD, dot }) => (
  <g>
    <rect x={x} y={y} width={w} height={note ? 40 : 28} rx={6} fill={INNER} stroke={EDGE} />
    {dot && <rect x={x} y={y + 6} width={3} height={(note ? 40 : 28) - 12} rx={1.5} fill={dot} />}
    <T x={x + 14} y={y + (note ? 17 : 18.5)} s={12.5} f={INK} w={600}>{name}</T>
    {note && <T x={x + 14} y={y + 32} s={11} f={MUTE}>{note}</T>}
    {right && <T x={x + w - 12} y={y + (note ? 17 : 18.5)} s={11.5} f={rightColour} a="end" m>{right}</T>}
  </g>
);

/** A dashed region: where a packet physically is. */
const Region: React.FC<{ x: number; y: number; w: number; h: number; label: string; note: string }> =
  ({ x, y, w, h, label, note }) => (
    <g>
      <rect x={x} y={y} width={w} height={h} rx={14} fill="#0d131a" stroke={EDGE} strokeDasharray="6 6" />
      <T x={x + 20} y={y + 26} s={13} f={BODY} w={700}>{label}</T>
      <T x={x + 20} y={y + 44} s={11.5} f={FAINT}>{note}</T>
    </g>
  );

const Path: React.FC<{ d: string; c?: string; w?: number; dash?: string }> =
  ({ d, c = EDGE_HI, w = 1.6, dash }) => (
    <path d={d} fill="none" stroke={c} strokeWidth={w} strokeDasharray={dash}
      strokeLinecap="round" strokeLinejoin="round" />
  );

const Tip: React.FC<{ x: number; y: number; dir: 'r' | 'l' | 'u' | 'd'; c?: string; w?: number }> =
  ({ x, y, dir, c = EDGE_HI, w = 1.6 }) => {
    const p: Record<string, string> = {
      r: `M${x - 9},${y - 5} L${x},${y} L${x - 9},${y + 5}`,
      l: `M${x + 9},${y - 5} L${x},${y} L${x + 9},${y + 5}`,
      u: `M${x - 5},${y + 9} L${x},${y} L${x + 5},${y + 9}`,
      d: `M${x - 5},${y - 9} L${x},${y} L${x + 5},${y - 9}`,
    };
    return <path d={p[dir]} fill="none" stroke={c} strokeWidth={w} strokeLinecap="round" strokeLinejoin="round" />;
  };

const Step: React.FC<{ x: number; y: number; n: string; c?: string }> = ({ x, y, n, c = FLAME }) => (
  <g>
    <circle cx={x} cy={y} r={11} fill={c} stroke={BG} strokeWidth={2.5} />
    <T x={x} y={y + 4.5} s={12} f="#0b0f14" w={800} a="middle">{n}</T>
  </g>
);

/* ── the figure ───────────────────────────────────────────────────────── */

export const Diagram: React.FC = () => (
  <AbsoluteFill style={{ backgroundColor: BG, fontFamily: sans }}>
    <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`}>
      <defs>
        <pattern id="dots" width="26" height="26" patternUnits="userSpaceOnUse">
          <circle cx="1.5" cy="1.5" r="1" fill="#ffffff" fillOpacity="0.05" />
        </pattern>
      </defs>
      <rect width={W} height={H} fill="url(#dots)" />

      {/* ── title ── */}
      <T x={44} y={62} s={38} f={INK} w={760} ls="-0.02em">NetLink</T>
      <T x={44} y={88} s={14} f={MUTE}>One prepaid code, any hotspot, one balance</T>

      {/* ══ SIDEBAR ══ */}
      <rect x={44} y={122} width={408} height={498} rx={12} fill={PANEL} stroke={EDGE} />
      <T x={66} y={152} s={15} f={INK} w={700}>What crosses each hop</T>
      {[
        [GOLD,   'code@nl',          'PAP, over the hotspot page',       'typed'],
        [FLAME,  'Access-Request',   'UDP 1812, inside the tunnel',      '1812'],
        [FLAME,  'POST /authorize',  'rlm_rest, loopback only',          '8090'],
        [GREEN,  'Access-Accept',    'Session-Timeout, Total-Limit',     '200'],
        [RED,    'Access-Reject',    'no body, no reason to the router', '401'],
        [CYAN,   'Interim-Update',   'UDP 1813, every 300 s',            '1813'],
        [EMBER,  'Disconnect / CoA', 'server to router, port 3799',      '3799'],
        [VIOLET, 'Provisioning',     'SSH and the RouterOS API',         'mgmt'],
      ].map(([c, name, note, right], i) => (
        <Row key={name as string} x={66} y={170 + i * 50} w={364}
          name={name as string} note={note as string} right={right as string}
          rightColour={c as string} dot={c as string} />
      ))}

      {/* line key */}
      <rect x={44} y={640} width={408} height={212} rx={12} fill={PANEL} stroke={EDGE} />
      <Section x={66} y={668} label="Reading the lines" />
      {[
        ['the path a login takes', FLAME, 2.6, undefined],
        ['the answer coming back', GREEN, 2.2, '7 5'],
        ['app and dashboard traffic', CYAN, 1.8, undefined],
        ['out-of-band management', VIOLET, 1.8, '3 5'],
        ['anything else', EDGE_HI, 1.4, undefined],
      ].map(([label, c, w, dash], i) => (
        <g key={label as string}>
          <Path d={`M66,${694 + i * 30} L128,${694 + i * 30}`} c={c as string}
            w={w as number} dash={dash as string} />
          <T x={142} y={698 + i * 30} s={12} f={MUTE}>{label as string}</T>
        </g>
      ))}

      {/* what is ours */}
      <rect x={44} y={872} width={408} height={104} rx={12} fill={PANEL} stroke={EDGE} />
      <Section x={66} y={900} label="Who wrote it" />
      <rect x={66} y={914} width={14} height={14} rx={4} fill={CARD} stroke="#3a4a5e" />
      <rect x={66} y={914} width={3} height={14} rx={1.5} fill={FLAME} />
      <T x={90} y={925} s={12.5} f={BODY}>built here — these repositories</T>
      <rect x={66} y={942} width={14} height={14} rx={4} fill={CARD} stroke={EDGE} />
      <T x={90} y={953} s={12.5} f={MUTE}>software we run, configured not written</T>

      {/* the rule */}
      <rect x={44} y={996} width={408} height={160} rx={12} fill={PANEL} stroke={EDGE} />
      <Section x={66} y={1024} label="The seam" />
      <T x={66} y={1048} s={12.5} f={BODY}>FreeRADIUS decides nothing. It asks</T>
      <T x={66} y={1068} s={12.5} f={BODY}>netlink-aaa and applies the answer,</T>
      <T x={66} y={1088} s={12.5} f={BODY}>which is one HTTP status code:</T>
      <T x={66} y={1114} s={12} f={GREEN} m>200 → Access-Accept + attributes</T>
      <T x={66} y={1132} s={12} f={RED} m>401 → Access-Reject</T>
      <T x={66} y={1150} s={12} f={MUTE} m>204 → nothing to add</T>

      {/* ══ REGIONS ══ */}
      <Region x={500} y={690} w={700}  h={590} label="At the hotspot" note="hardware the operator owns and we do not" />
      <Region x={1246} y={122} w={912} h={1158} label="One host" note="nothing inside listens on a public interface" />

      {/* ══ CLIENTS ══ */}
      <Card x={500} y={168} w={330} h={176} name="Customer app" kind="React Native" ours>
        <Section x={520} y={46 + 168} label="What it does" />
        <Row x={520} y={168 + 56} w={290} name="Buy a code" note="one balance, any hotspot" />
        <Row x={520} y={168 + 104} w={290} name="See what is left" note="in ten languages, RTL first" />
      </Card>

      <Card x={500} y={404} w={330} h={176} name="Dashboards" kind="React + Vite" ours>
        <Section x={520} y={404 + 46} label="Two audiences" />
        <Row x={520} y={404 + 56} w={290} name="Staff console" note="operators, cards, finance, audit" />
        <Row x={520} y={404 + 104} w={290} name="Operator portal" note="their routers and their earnings" />
      </Card>

      {/* ══ HOTSPOT ══ */}
      <Card x={530} y={766} w={290} h={132} name="Any device" kind="customer">
        <Row x={550} y={766 + 44} w={250} name="Joins the SSID" note="phone, laptop, anything" />
        <Row x={550} y={766 + 92} w={250} name="Types the code" note="on the hotspot page" />
      </Card>

      <Card x={880} y={766} w={290} h={330} name="MikroTik" kind="RouterOS">
        <Section x={900} y={766 + 44} label="Hotspot" />
        <Row x={900} y={766 + 54} w={250} name="Walled garden" note="checked daily by provision" />
        <Row x={900} y={766 + 102} w={250} name="PAP only" note="split-user-domain = yes" />
        <Section x={900} y={766 + 172} label="Identity" />
        <Row x={900} y={766 + 182} w={250} name="NAS-Identifier" note="decides which operator is paid" />
        <Row x={900} y={766 + 230} w={250} name="RADIUS client" note="its own shared secret" right="1 of n" rightColour={MUTE} />
      </Card>

      {/* ══ TUNNEL ══ */}
      <rect x={1198} y={840} width={60} height={150} rx={9} fill={PANEL} stroke={EDGE} strokeDasharray="5 5" />
      <T x={1228} y={876} s={11} f={VIOLET} w={700} a="middle" ls="0.08em">WG</T>
      <T x={1228} y={900} s={10.5} f={MUTE} a="middle" m>wg0</T>
      <T x={1228} y={918} s={10.5} f={MUTE} a="middle" m>10.77</T>
      <T x={1228} y={934} s={10.5} f={MUTE} a="middle" m>.0.0/24</T>
      <T x={1228} y={960} s={10.5} f={FAINT} a="middle" m>51820</T>
      <T x={1228} y={1012} s={11} f={MUTE} a="middle">WireGuard</T>

      {/* ══ HOST ══ */}
      <Card x={1290} y={766} w={320} h={330} name="FreeRADIUS" kind="wire protocol">
        <Section x={1310} y={766 + 44} label="Listens" />
        <Row x={1310} y={766 + 54} w={280} name="Authentication" right="udp/1812" />
        <Row x={1310} y={766 + 92} w={280} name="Accounting" right="udp/1813" />
        <Row x={1310} y={766 + 130} w={280} name="CoA · Disconnect" right="udp/3799" />
        <Section x={1310} y={766 + 200} label="Decides" />
        <Row x={1310} y={766 + 210} w={280} name="Nothing" note="rlm_rest asks netlink-aaa" />
        <Row x={1310} y={766 + 258} w={280} name="Checks the secret" note="per router, then forwards" />
      </Card>

      <Card x={1670} y={766} w={330} h={330} name="netlink-aaa" kind="Go service" ours>
        <Row x={1690} y={766 + 36} w={290} name="Listening on" right="127.0.0.1:8090" />
        <Section x={1690} y={766 + 108} label="Every decision" />
        <Row x={1690} y={766 + 118} w={290} name="Is the code real?" note="HMAC lookup, no plaintext stored" />
        <Row x={1690} y={766 + 166} w={290} name="Is it free?" note="the lease, which expires by itself" />
        <Row x={1690} y={766 + 214} w={290} name="What does it cost?" note="bytes × that operator's weight" />
        <Row x={1690} y={766 + 262} w={290} name="How much is left?" note="entitlements, newest first" />
      </Card>

      <Card x={1290} y={200} w={320} h={210} name="netlink-api" kind="Go service" ours>
        <Row x={1310} y={236} w={280} name="Listening on" right="127.0.0.1:4000" />
        <Row x={1310} y={276} w={280} name="Reached through" right="nginx · TLS" rightColour={CYAN} />
        <Section x={1310} y={340} label="Serves" />
        <Row x={1310} y={350} w={280} name="The app and both dashboards" />
      </Card>

      <Card x={1290} y={470} w={320} h={210} name="netlink-jobs" kind="Go service" ours>
        <Row x={1310} y={506} w={280} name="Metrics on" right="127.0.0.1:4001" />
        <Section x={1310} y={570} label="On a timer" />
        <Row x={1310} y={580} w={280} name="Reaps dead sessions" note="when a router never sent a stop" />
        <Row x={1310} y={628} w={280} name="Builds statements" note="what each operator is owed" />
      </Card>

      <Card x={1670} y={200} w={330} h={480} name="PostgreSQL" kind="+ TimescaleDB">
        <Section x={1690} y={236} label="How a code is kept" />
        <Row x={1690} y={246} w={290} name="code_lookup" note="HMAC, indexed — finds the card" />
        <Row x={1690} y={294} w={290} name="code_mac" note="HMAC, verified on every login" />
        <Row x={1690} y={342} w={290} name="code_encrypted" note="only so it can be reprinted" />
        <T x={1690} y={404} s={11.5} f={FAINT}>The key lives outside the database. A</T>
        <T x={1690} y={422} s={11.5} f={FAINT}>stolen dump yields no usable codes.</T>
        <Section x={1690} y={460} label="And" />
        <Row x={1690} y={470} w={290} name="Usage" note="hypertables, 15-minute rollups" />
        <Row x={1690} y={518} w={290} name="Audit log" note="each row hashes the one before it" />
        <Row x={1690} y={566} w={290} name="Money" note="integer minor units, never float" />
      </Card>

      <Card x={1290} y={1136} w={710} h={122} name="netlink-provision" kind="Go CLI" ours accent={VIOLET}>
        <Row x={1310} y={1172} w={330} name="Enrols a router" note="one line pasted into RouterOS" />
        <Row x={1660} y={1172} w={330} name="Tests the walled garden" note="every day, against the real list" />
      </Card>

      {/* the signature piece of arithmetic */}
      <Card x={880} y={380} w={300} h={290} name="Cost weighting" kind="why one balance works">
        <T x={900} y={424} s={11.5} f={BODY}>Routers cost different amounts per GB,</T>
        <T x={900} y={442} s={11.5} f={BODY}>so a balance cannot be counted in bytes.</T>
        <Section x={900} y={474} label="The conversion" />
        <rect x={900} y={484} width={260} height={38} rx={6} fill={INNER} stroke={EDGE} />
        <T x={914} y={508} s={12} f={GOLD} m>weight = rate × 10000 / standard</T>
        <Section x={900} y={556} label="Worked" />
        <Row x={900} y={566} w={260} name="Standard rate" right="150.00" />
        <Row x={900} y={604} w={260} name="This operator" right="142.00" />
        <Row x={900} y={642} w={260} name="Weight" right="9466 bps" rightColour={FLAME} />
      </Card>

      {/* ══ WIRING ══ */}
      {/* clients → api */}
      <Path d="M830,256 L1060,256 L1060,305 L1290,305" c={CYAN} w={1.8} />
      <Tip x={1290} y={305} dir="r" c={CYAN} w={1.8} />
      <T x={1060} y={240} s={11.5} f={CYAN} a="middle" m>HTTPS · 443</T>
      <Path d="M830,492 L858,492 L858,305 L1060,305" c={CYAN} w={1.8} />

      {/* the login path */}
      <Path d="M820,832 L880,832" c={FLAME} w={2.6} />
      <Tip x={880} y={832} dir="r" c={FLAME} w={2.6} />
      <Step x={850} y={790} n="1" />

      <Path d="M1170,880 L1198,880" c={FLAME} w={2.6} />
      <Path d="M1258,880 L1290,880" c={FLAME} w={2.6} />
      <Tip x={1290} y={880} dir="r" c={FLAME} w={2.6} />
      <Step x={1184} y={838} n="2" />

      <Path d="M1610,880 L1670,880" c={FLAME} w={2.6} />
      <Tip x={1670} y={880} dir="r" c={FLAME} w={2.6} />
      <Step x={1640} y={838} n="3" />

      {/* aaa → database */}
      <Path d="M1835,766 L1835,680" c={EDGE_HI} w={1.6} />
      <Tip x={1835} y={680} dir="u" c={EDGE_HI} />
      <T x={1848} y={726} s={11} f={FAINT} m>reads · writes</T>

      {/* api / jobs → database */}
      <Path d="M1610,305 L1640,305 L1640,360 L1670,360" c={EDGE_HI} w={1.4} />
      <Tip x={1670} y={360} dir="r" c={EDGE_HI} w={1.4} />
      <Path d="M1610,575 L1640,575 L1640,520 L1670,520" c={EDGE_HI} w={1.4} />
      <Tip x={1670} y={520} dir="r" c={EDGE_HI} w={1.4} />

      {/* the answer coming back */}
      <Path d="M1670,1060 L1642,1060 L1642,1108 L905,1108 L905,1096" c={GREEN} w={2.2} dash="7 5" />
      <Tip x={905} y={1096} dir="u" c={GREEN} w={2.2} />
      <Step x={1178} y={1108} n="4" c={GREEN} />
      <T x={980} y={1130} s={11.5} f={GREEN} m>Access-Accept</T>
      <T x={980} y={1147} s={11} f={MUTE} m>Session-Timeout · Mikrotik-Total-Limit</T>

      {/* provisioning, out of band */}
      <Path d="M1290,1197 L1230,1197 L1230,1210 L1025,1210 L1025,1096" c={VIOLET} w={1.8} dash="3 5" />
      <Tip x={1025} y={1096} dir="u" c={VIOLET} w={1.8} />
      <Tip x={1290} y={1197} dir="l" c={VIOLET} w={1.8} />
      <T x={1120} y={1232} s={11.5} f={VIOLET} a="middle" m>SSH + RouterOS API</T>

      {/* ══ FOOTER ══ */}
      <rect x={500} y={1320} width={1658} height={104} rx={12} fill={PANEL} stroke={EDGE} />
      <Section x={524} y={1350} label="Then, every 300 seconds" />
      <T x={524} y={1376} s={13} f={BODY}>
        The router sends Interim-Update on 1813. netlink-aaa converts the bytes to cost at that operator&apos;s weight,
        decrements the balance and extends the lease.
      </T>
      <T x={524} y={1398} s={13} f={MUTE}>
        The lease expiring on its own is what stops a router that lost power from locking a customer out of their own card.
      </T>

      <T x={44} y={1398} s={11.5} f={FAINT} m>netlinks.dev/docs</T>
    </svg>
  </AbsoluteFill>
);
