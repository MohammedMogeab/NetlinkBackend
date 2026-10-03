import { motion, useReducedMotion } from 'motion/react';

import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip';

/**
 * Where the network is.
 *
 * This replaces the world globe that came with the brief. Two reasons, one
 * practical and one about the product.
 *
 * Practical: that component imported `globe-utils/svg-globe-path` and
 * `globe-utils/pulse`, neither of which was supplied, and its demo used Base
 * UI's `<TooltipTrigger render={…}>` against a Radix tooltip. It could not have
 * compiled.
 *
 * The product: NetLink is a Yemeni network. A spinning globe says "we are
 * everywhere", which is not true and not the promise. A map of Yemen with Taiz
 * and Aden on it says "we are where you are", which is both true and the point.
 *
 * ─── About the outline ───────────────────────────────────────────────────
 *
 * It is a simplification, traced from coordinates rather than survey data: the
 * border is about twenty points and the coast is smoothed. Good enough to be
 * recognised, not good enough to settle an argument about a border, and the
 * caption under it says the positions are approximate. If this ever needs to be
 * exact, replace the path with real GeoJSON rather than refining this by eye.
 */

// lon/lat to SVG units. One function, so the outline and the pins can never
// drift apart — a pin placed by hand is a pin that ends up in the sea.
const SCALE = 61.5;
const LON0 = 42.0;
const LAT0 = 19.5;
const px = (lon: number) => (lon - LON0) * SCALE;
const py = (lat: number) => (LAT0 - lat) * SCALE;

const BORDER: [number, number][] = [
  [42.8, 16.95],
  [43.2, 17.4],
  [46.5, 17.3],
  [47.5, 17.1],
  [49.0, 18.2],
  [51.0, 19.0],
  [52.8, 19.0],
  [52.5, 17.5],
  [52.2, 16.5],
  [52.2, 15.6],
  [51.0, 15.1],
  [49.5, 14.0],
  [48.0, 14.0],
  [46.5, 13.6],
  [45.0, 12.8],
  [44.0, 12.6],
  [43.4, 12.6],
  [43.3, 13.5],
  [42.9, 14.8],
  [42.8, 15.9],
];

const OUTLINE =
  BORDER.map(([lon, lat], i) => `${i === 0 ? 'M' : 'L'}${px(lon).toFixed(1)},${py(lat).toFixed(1)}`).join(
    ' ',
  ) + ' Z';

type Site = {
  id: string;
  lon: number;
  lat: number;
  ar: string;
  en: string;
  live: boolean;
};

// Live means a router is enrolled and serving. Soon means a conversation, not a
// promise — keep this honest, because a customer who travels to a "coming soon"
// city and finds nothing does not come back.
const SITES: Site[] = [
  { id: 'taiz', lon: 44.02, lat: 13.58, ar: 'تعز', en: 'Taiz', live: true },
  { id: 'sanaa', lon: 44.21, lat: 15.35, ar: 'صنعاء', en: 'Sanaa', live: true },
  { id: 'aden', lon: 45.03, lat: 12.79, ar: 'عدن', en: 'Aden', live: false },
  { id: 'hodeidah', lon: 42.95, lat: 14.8, ar: 'الحديدة', en: 'Hodeidah', live: false },
  { id: 'ibb', lon: 44.18, lat: 13.97, ar: 'إب', en: 'Ibb', live: false },
  { id: 'mukalla', lon: 49.13, lat: 14.54, ar: 'المكلا', en: 'Mukalla', live: false },
];

export function YemenMap({ className }: { className?: string }) {
  const { lang, t } = useI18n();
  const reduce = useReducedMotion();

  return (
    <TooltipProvider delayDuration={120}>
      {/* Capped, and not at the content width.
       *
       * Yemen is roughly 13 degrees wide by 7 tall, so at full column width the
       * map was 1100px across and over 650 tall — it filled an entire 900px
       * viewport on a laptop and pushed the legend off screen, which made a
       * section about coverage impossible to take in at a glance. Narrower also
       * puts the pins closer together, so the network reads as a network rather
       * than as four dots a long way apart. */}
      <div className={cn('relative mx-auto w-full max-w-3xl', className)}>
        <svg
          viewBox="0 0 800 480"
          className="w-full"
          preserveAspectRatio="xMidYMid meet"
          role="img"
          aria-label={lang === 'ar' ? 'خريطة تغطية نت لينك في اليمن' : 'NetLink coverage in Yemen'}
        >
          <defs>
            <linearGradient id="land" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--color-flame)" stopOpacity="0.18" />
              <stop offset="100%" stopColor="var(--color-ember)" stopOpacity="0.04" />
            </linearGradient>

            {/* The dots are clipped to the country, which is what makes it read
                as a map rather than as a shape on a grid. */}
            <pattern id="dots" width="13" height="13" patternUnits="userSpaceOnUse">
              <circle cx="2" cy="2" r="1.15" fill="var(--color-flame)" fillOpacity="0.32" />
            </pattern>

            <clipPath id="yemen">
              <path d={OUTLINE} />
            </clipPath>
          </defs>

          <path d={OUTLINE} fill="url(#land)" />
          <rect x="0" y="0" width="800" height="480" fill="url(#dots)" clipPath="url(#yemen)" />
          <motion.path
            d={OUTLINE}
            fill="none"
            stroke="var(--color-flame)"
            strokeOpacity="0.55"
            strokeWidth="1.5"
            initial={reduce ? false : { pathLength: 0 }}
            whileInView={{ pathLength: 1 }}
            viewport={{ once: true, margin: '-80px' }}
            transition={{ duration: 1.6, ease: 'easeInOut' }}
          />

          {/* Socotra. Left off most simplified maps of Yemen, and leaving it off
              is the kind of detail a Yemeni visitor notices immediately. */}
          <ellipse
            cx={px(53.9)}
            cy={py(12.5)}
            rx="17"
            ry="7"
            fill="url(#land)"
            stroke="var(--color-flame)"
            strokeOpacity="0.4"
            strokeWidth="1.2"
          />

          {SITES.map((s, n) => (
            <Pin key={s.id} site={s} index={n} reduce={!!reduce} lang={lang} />
          ))}
        </svg>

        {/* Legend */}
        <div className="mt-6 flex flex-wrap items-center justify-center gap-x-6 gap-y-2 text-xs text-ink-muted">
          <span className="flex items-center gap-2">
            <span className="size-2 rounded-full bg-success" />
            {t('map.live')}
          </span>
          <span className="flex items-center gap-2">
            <span className="size-2 rounded-full bg-ink-faint" />
            {t('map.soon')}
          </span>
        </div>
        <p className="mt-3 text-center text-xs text-ink-faint">{t('map.disclaimer')}</p>
      </div>
    </TooltipProvider>
  );
}

function Pin({
  site,
  index,
  reduce,
  lang,
}: {
  site: Site;
  index: number;
  reduce: boolean;
  lang: 'ar' | 'en';
}) {
  const x = px(site.lon);
  const y = py(site.lat);
  const colour = site.live ? 'var(--color-success)' : 'var(--color-ink-faint)';

  return (
    <Tooltip>
      {/* asChild, not render. Radix. */}
      <TooltipTrigger asChild>
        <motion.g
          className="cursor-pointer outline-none"
          tabIndex={0}
          initial={reduce ? false : { opacity: 0, scale: 0.4 }}
          whileInView={{ opacity: 1, scale: 1 }}
          viewport={{ once: true }}
          transition={{ delay: 0.9 + index * 0.12, type: 'spring', stiffness: 220, damping: 18 }}
        >
          {/* A generous invisible target. The visible dot is 5px across, which
              is nothing on a phone; this makes it a 22px tap area without
              making the dot ugly. */}
          <circle cx={x} cy={y} r="22" fill="transparent" />
          {site.live && (
            <circle cx={x} cy={y} r="7" fill={colour} opacity="0.3" className="animate-ping-slow" />
          )}
          <circle cx={x} cy={y} r="5" fill={colour} />
          <circle cx={x} cy={y} r="5" fill="none" stroke="var(--color-base)" strokeWidth="1.5" />
        </motion.g>
      </TooltipTrigger>

      <TooltipContent side="top">
        <p className="font-medium">{lang === 'ar' ? site.ar : site.en}</p>
        <p className={cn('text-xs', site.live ? 'text-success' : 'text-ink-muted')}>
          {site.live
            ? lang === 'ar'
              ? 'يعمل الآن'
              : 'Live now'
            : lang === 'ar'
              ? 'قريبًا'
              : 'Coming soon'}
        </p>
      </TooltipContent>
    </Tooltip>
  );
}

export default YemenMap;
