import { Mail, MapPin } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, Lede, Reveal, Section } from '@/components/common';
import { YemenMap } from '@/components/YemenMap';
import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * Where the network reaches.
 *
 * The home page has the picture; this page has the answer to "is there one near
 * me", which is a different question and deserves a list rather than a map.
 *
 * ─── The cities are declared in one place ────────────────────────────────
 *
 * CITIES below is the only list. YemenMap has its own pins because it needs
 * coordinates, and the two must agree — if a city goes live, it changes in both
 * or the map and the list contradict each other on the same screen.
 *
 * Keeping "soon" honest matters more than it looks. A customer who travels to a
 * city because this page said soon, and finds nothing, does not come back. If a
 * city is not actually being worked on, take it off rather than leave it as
 * decoration.
 */

type Status = 'live' | 'soon';

const CITIES: { ar: string; en: string; status: Status }[] = [
  { ar: 'تعز', en: 'Taiz', status: 'live' },
  { ar: 'صنعاء', en: 'Sanaa', status: 'live' },
  { ar: 'عدن', en: 'Aden', status: 'soon' },
  { ar: 'الحديدة', en: 'Hodeidah', status: 'soon' },
  { ar: 'إب', en: 'Ibb', status: 'soon' },
  { ar: 'المكلا', en: 'Mukalla', status: 'soon' },
];

const W = {
  ar: {
    meta: { t: 'نت لينك — التغطية', d: 'أين تصل شبكة نت لينك في اليمن، مدينة بمدينة.' },
    eyebrow: 'التغطية',
    h1: 'أين تصل الشبكة',
    lede: 'كل نقطة شبكة مستقلة بمالكها. تنضم إلى نت لينك فيعمل رصيدك فيها، دون أن تتوقف عن كونها شبكته.',
    listTitle: 'المدن',
    live: 'يعمل الآن',
    soon: 'قريبًا',
    liveNote: 'تستطيع الاتصال اليوم',
    soonNote: 'نتحدث مع شبكات فيها',
    ctaTitle: 'مدينتك ليست هنا؟',
    ctaBody:
      'إن كنت تملك شبكة في مدينة غير مذكورة، فهي أسرع طريق لوصول نت لينك إليها. وإن كنت مستخدمًا، أخبرنا بمدينتك ونأخذها في الحسبان.',
    ctaBtn: 'أخبرنا بمدينتك',
    exact: 'العناوين بالتفصيل تظهر داخل التطبيق، لأن المحلات تفتح وتغلق وتتغير.',
  },
  en: {
    meta: { t: 'NetLink — coverage', d: 'Where the NetLink network reaches in Yemen, city by city.' },
    eyebrow: 'Coverage',
    h1: 'Where the network reaches',
    lede: 'Every point is an independent network with its own owner. It joins NetLink so your balance works there, without ever stopping being theirs.',
    listTitle: 'Cities',
    live: 'Live now',
    soon: 'Coming soon',
    liveNote: 'You can connect today',
    soonNote: 'We are talking to networks there',
    ctaTitle: 'Your city is not here?',
    ctaBody:
      'If you own a network in a city not listed, that is the fastest way for NetLink to reach it. And if you are a customer, tell us your city and we will count it.',
    ctaBtn: 'Tell us your city',
    exact: 'Exact addresses live in the app, because shops open, close and move.',
  },
} as const;

export default function CoveragePage() {
  const { lang } = useI18n();
  const w = W[lang];

  useMeta({ title: w.meta.t, description: w.meta.d, path: '/coverage' });

  const live = CITIES.filter((c) => c.status === 'live');
  const soon = CITIES.filter((c) => c.status === 'soon');

  return (
    <>
      <section className="relative overflow-hidden px-5 pb-10 pt-32 sm:px-8 md:pt-40">
        <div className="dot-grid pointer-events-none absolute inset-0 -z-20" aria-hidden />
        <div className="mx-auto w-full max-w-3xl text-center">
          <Reveal>
            <Eyebrow>{w.eyebrow}</Eyebrow>
            <h1 className="text-balance text-4xl font-extrabold tracking-tight sm:text-5xl">
              {w.h1}
            </h1>
            <Lede className="mx-auto mt-6 text-center">{w.lede}</Lede>
          </Reveal>
        </div>
      </section>

      <Section className="pt-6">
        <Reveal>
          <YemenMap />
        </Reveal>
      </Section>

      <Section className="border-t border-line">
        <Reveal>
          <Heading className="text-center">{w.listTitle}</Heading>
        </Reveal>

        <div className="mx-auto mt-12 max-w-3xl space-y-10">
          <CityGroup
            title={w.live}
            note={w.liveNote}
            cities={live}
            lang={lang}
            status="live"
          />
          <CityGroup
            title={w.soon}
            note={w.soonNote}
            cities={soon}
            lang={lang}
            status="soon"
          />
          <p className="text-center text-sm text-ink-faint">{w.exact}</p>
        </div>
      </Section>

      <Section className="border-t border-line">
        <Reveal className="mx-auto max-w-2xl text-center">
          <Heading>
            <span className="brand-text">{w.ctaTitle}</span>
          </Heading>
          <Lede className="mx-auto text-center">{w.ctaBody}</Lede>
          <Button asChild variant="brand" size="lg" className="mt-8">
            <a href="mailto:hello@netlinks.dev?subject=NetLink%20-%20my%20city">
              <Mail className="size-4" />
              {w.ctaBtn}
            </a>
          </Button>
        </Reveal>
      </Section>
    </>
  );
}

function CityGroup({
  title,
  note,
  cities,
  lang,
  status,
}: {
  title: string;
  note: string;
  cities: typeof CITIES;
  lang: 'ar' | 'en';
  status: Status;
}) {
  if (cities.length === 0) return null;
  return (
    <Reveal>
      <div className="mb-4 flex items-center gap-3">
        <span
          className={cn(
            'size-2.5 rounded-full',
            status === 'live' ? 'bg-success' : 'bg-ink-faint',
          )}
        />
        <h3 className="text-lg font-semibold">{title}</h3>
        <span className="text-sm text-ink-faint">— {note}</span>
      </div>
      <div className="grid gap-3 sm:grid-cols-2 md:grid-cols-3">
        {cities.map((c) => (
          <Card
            key={c.en}
            className={cn('flex items-center gap-3 p-4', status === 'soon' && 'opacity-70')}
          >
            <MapPin
              className={cn('size-5 shrink-0', status === 'live' ? 'text-success' : 'text-ink-faint')}
            />
            <span className="font-medium">{lang === 'ar' ? c.ar : c.en}</span>
          </Card>
        ))}
      </div>
    </Reveal>
  );
}
