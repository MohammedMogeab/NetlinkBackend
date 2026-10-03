import { useState } from 'react';
import { motion } from 'motion/react';
import {
  ArrowLeft,
  ArrowRight,
  ChevronDown,
  Lock,
  Mail,
  Router,
  ShieldOff,
  Wifi,
} from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, IconTile, Lede, Reveal, Section } from '@/components/common';
import { EarningsCalculator } from '@/components/EarningsCalculator';
import { NetworkDiagram } from '@/components/NetworkDiagram';
import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * The page the business needs today.
 *
 * NetLink is recruiting network owners right now, and the home page gives them
 * a section. This gives them the whole argument, in the order a sceptical shop
 * owner actually asks it: what do I get, what does it cost me, what do I have
 * to give up, what do I have to do, and who else can see my network.
 *
 * ─── Why the copy lives here and not in lib/i18n ─────────────────────────
 *
 * i18n.tsx holds the strings that appear on more than one page. Page-specific
 * copy sits with its page, the same way PhoneMockup and NetworkDiagram keep
 * their own small word lists. Forty keys for one page in the shared dictionary
 * makes the shared dictionary hard to read and tells you nothing about where
 * they are used.
 *
 * ─── The numbers ─────────────────────────────────────────────────────────
 *
 * The worked example is labelled مثال / Example and uses round figures, because
 * it illustrates the ARITHMETIC and is not a promise about earnings. Nobody
 * should be able to quote it back as a commitment.
 */

const W = {
  ar: {
    meta: {
      title: 'نت لينك — لأصحاب الشبكات',
      desc: 'اربط شبكتك بنت لينك واربح عن كل غيغابايت يمر عبرها. راوترك لك، وزبائنك لك، وبلا حصرية.',
    },
    eyebrow: 'لأصحاب الشبكات',
    h1a: 'شبكتك تبقى لك.',
    h1b: 'ودخلك يزيد.',
    lede: 'كل مستخدم نت لينك يتصل من شبكتك يدرّ عليك دخلًا — حتى لو اشترى رمزه من مدينة أخرى. لا تغيّر أجهزتك، ولا تتوقف عن بيع كروتك، ولا توقّع حصرية.',
    cta: 'تحدث معنا عن شبكتك',
    ctaNote: 'نردّ خلال يوم عمل.',

    earnEyebrow: 'الدخل',
    earnTitle: 'كيف تُحسب أرباحك',
    earnBody:
      'لا نسبة أرباح يُتنازع عليها، ولا صندوق مغلق. تتفق معنا على سعر لكل غيغابايت، ونحسب ما مرّ عبر شبكتك، وفي نهاية الشهر يصبح كشفًا.',
    exLabel: 'مثال للتوضيح فقط',
    exRate: 'السعر المتفق عليه',
    exRateV: '150 ريال / غيغابايت',
    exUsed: 'ما مرّ عبر شبكتك في الشهر',
    exUsedV: '500 غيغابايت',
    exTotal: 'المستحق لك',
    exTotalV: '75,000 ريال',
    exNote: 'أرقام توضيحية. السعر يُتفق عليه معك، والكمية تعتمد على شبكتك.',

    keepEyebrow: 'ما لا يتغيّر',
    keepTitle: 'ما الذي تتخلى عنه؟ لا شيء.',
    keeps: [
      { t: 'راوترك يبقى راوترك', b: 'لا نطلب منك شراء أجهزة ولا استبدال ما لديك. يكفي ميكروتك وخط إنترنت.' },
      { t: 'زبائنك يبقون زبائنك', b: 'استمر في بيع كروتك بأسعارك. نت لينك دخل إضافي من زبائن ما كنت لتخدمهم أصلًا.' },
      { t: 'بلا حصرية وبلا عقد', b: 'لا نطلب منك التوقف عن أي شيء، ويمكنك الخروج متى شئت.' },
      { t: 'شبكتك لا يراها أحد', b: 'كل شبكة تنضم عبر وصلة خاصة بها. لا ترى أي شبكة شبكةً أخرى، ولا نطلب فتح أي منفذ.' },
    ],

    stepsEyebrow: 'الانضمام',
    stepsTitle: 'أربع خطوات، وتكون على الشبكة',
    steps: [
      { t: 'تخبرنا عن شبكتك', b: 'المدينة، وعدد المستخدمين تقريبًا، ونوع الراوتر.' },
      { t: 'نتفق على السعر', b: 'سعر لكل غيغابايت، مكتوب، بالريال.' },
      { t: 'نرسل لك أمر الإعداد', b: 'سطور تلصقها في راوترك. لا أجهزة جديدة ولا تمديدات.' },
      { t: 'تصبح شبكتك ضمن نت لينك', b: 'ويبدأ أي مستخدم نت لينك بالاتصال من عندك.' },
    ],

    needEyebrow: 'المتطلبات',
    needTitle: 'ما تحتاجه فعلًا',
    needs: ['راوتر ميكروتك', 'خط إنترنت تعمل به اليوم', 'لا شيء غير ذلك'],

    shapeEyebrow: 'الشكل',
    shapeTitle: 'أين تقع شبكتك من الصورة',

    faqEyebrow: 'أسئلة أصحاب الشبكات',
    faqTitle: 'ما يُسأل أولًا',
    faq: [
      { q: 'هل عليّ شراء أجهزة جديدة؟', a: 'لا. إذا كان لديك ميكروتك فهو ينضم بأمر إعداد واحد. أجهزتك تبقى ملكك.' },
      { q: 'هل أتوقف عن بيع كروتي؟', a: 'لا. لا توجد حصرية، ولا نطلب منك تغيير أسعارك أو زبائنك.' },
      { q: 'من يدفع ثمن البيانات؟', a: 'أنت تشتري خطك كما تفعل اليوم، ونحن ندفع لك عن كل غيغابايت يستهلكه مستخدمو نت لينك عبر شبكتك.' },
      { q: 'متى أُدفع؟', a: 'شهريًا. يصدر الكشف بعد انتهاء الشهر بيومين أو ثلاثة، لأن بيانات متأخرة تظل تصل.' },
      { q: 'كيف أتأكد أن الأرقام صحيحة؟', a: 'الكشف مفصّل حتى مستوى اليوم. قارنه براوترك، وإذا اختلفت مع رقم فحدد لنا اليوم بعينه.' },
      { q: 'هل يستطيع مشغّل آخر رؤية شبكتي؟', a: 'لا. كل شبكة معزولة عن الأخرى، ولا يحتاج راوترك إلى أي منفذ مفتوح على الإنترنت.' },
      { q: 'ماذا لو أردت الخروج؟', a: 'تخرج. لا عقد ولا مدة التزام. نحذف إعداد شبكتك ويعود كل شيء كما كان.' },
    ],

    finalTitle: 'ابدأ بسؤال واحد',
    finalBody: 'أخبرنا بمدينتك ونوع راوترك، ونخبرك خلال يوم إن كانت شبكتك جاهزة للانضمام.',
  },

  en: {
    meta: {
      title: 'NetLink — for network owners',
      desc: 'Join your network to NetLink and earn on every gigabyte that passes through it. Your router stays yours, your customers stay yours, no exclusivity.',
    },
    eyebrow: 'For network owners',
    h1a: 'Your network stays yours.',
    h1b: 'Your income grows.',
    lede: 'Every NetLink customer who connects through your network earns you money — even the ones who bought their code in another city. No new hardware, no need to stop selling your own cards, no exclusivity to sign.',
    cta: 'Talk to us about your network',
    ctaNote: 'We reply within one working day.',

    earnEyebrow: 'The money',
    earnTitle: 'How your earnings are worked out',
    earnBody:
      'No revenue share to argue about and no black box. You agree a price per gigabyte, we count what passed through your network, and at the end of the month it becomes a statement.',
    exLabel: 'Example only',
    exRate: 'Agreed rate',
    exRateV: '150 YER / GB',
    exUsed: 'Carried by your network this month',
    exUsedV: '500 GB',
    exTotal: 'Owed to you',
    exTotalV: '75,000 YER',
    exNote: 'Illustrative figures. The rate is agreed with you; the volume depends on your network.',

    keepEyebrow: 'What does not change',
    keepTitle: 'What do you give up? Nothing.',
    keeps: [
      { t: 'Your router stays yours', b: 'We do not ask you to buy equipment or replace what you have. A MikroTik and an internet line is enough.' },
      { t: 'Your customers stay yours', b: 'Keep selling your own cards at your own prices. NetLink is extra income from people you would not otherwise have served.' },
      { t: 'No exclusivity, no contract', b: 'We do not ask you to stop anything, and you can leave whenever you want.' },
      { t: 'Nobody can see your network', b: 'Each network joins over its own private link. No network can see another, and we ask you to open no ports.' },
    ],

    stepsEyebrow: 'Joining',
    stepsTitle: 'Four steps and you are on the network',
    steps: [
      { t: 'Tell us about your network', b: 'Your city, roughly how many users, and which router.' },
      { t: 'We agree the rate', b: 'A price per gigabyte, written down, in rials.' },
      { t: 'We send you the configuration', b: 'Lines you paste into your router. No new hardware, no rewiring.' },
      { t: 'Your network joins NetLink', b: 'And any NetLink customer can start connecting through you.' },
    ],

    needEyebrow: 'Requirements',
    needTitle: 'What you actually need',
    needs: ['A MikroTik router', 'The internet line you already run on', 'Nothing else'],

    shapeEyebrow: 'The shape',
    shapeTitle: 'Where your network sits',

    faqEyebrow: 'Questions from network owners',
    faqTitle: 'What gets asked first',
    faq: [
      { q: 'Do I have to buy new equipment?', a: 'No. If you run a MikroTik it joins with a single configuration script. Your hardware stays yours.' },
      { q: 'Do I stop selling my own cards?', a: 'No. There is no exclusivity, and we do not ask you to change your prices or your customers.' },
      { q: 'Who pays for the data?', a: 'You buy your line as you do today, and we pay you for every gigabyte NetLink customers use through your network.' },
      { q: 'When am I paid?', a: 'Monthly. The statement is issued two or three days after the month ends, because late data keeps arriving.' },
      { q: 'How do I know the numbers are right?', a: 'The statement breaks down to the day. Compare it against your own router, and if you disagree with a number, name the day.' },
      { q: 'Can another operator see my network?', a: 'No. Each network is isolated from the others, and your router needs no port open to the internet.' },
      { q: 'What if I want to leave?', a: 'You leave. No contract and no minimum term. We remove your configuration and everything goes back to how it was.' },
    ],

    finalTitle: 'Start with one question',
    finalBody:
      'Tell us your city and which router you run, and within a day we will tell you whether your network is ready to join.',
  },
} as const;

export default function OperatorsPage() {
  const { lang } = useI18n();
  const w = W[lang];
  const Forward = lang === 'ar' ? ArrowLeft : ArrowRight;

  useMeta({ title: w.meta.title, description: w.meta.desc, path: '/operators' });

  return (
    <>
      {/* ─── Hero ───────────────────────────────────────────────────── */}
      <section className="relative overflow-hidden px-5 pb-16 pt-32 sm:px-8 md:pt-40">
        <div className="dot-grid pointer-events-none absolute inset-0 -z-20" aria-hidden />
        <div
          aria-hidden
          className="pointer-events-none absolute left-1/2 top-[-12rem] -z-10 h-[30rem] w-[56rem] -translate-x-1/2 opacity-35"
          style={{
            background: 'radial-gradient(50% 50% at 50% 50%, var(--color-ember) 0%, transparent 72%)',
            filter: 'blur(90px)',
          }}
        />
        <div className="mx-auto w-full max-w-4xl text-center">
          <Reveal>
            <Eyebrow>{w.eyebrow}</Eyebrow>
            <h1 className="text-balance text-4xl font-extrabold leading-[1.1] tracking-tight sm:text-5xl md:text-6xl">
              {w.h1a}
              <br />
              <span className="brand-text">{w.h1b}</span>
            </h1>
            <Lede className="mx-auto mt-6 text-center">{w.lede}</Lede>
            <div className="mt-9 flex flex-col items-center gap-3">
              <Button asChild variant="brand" size="lg">
                <a href="#apply">
                  <Mail className="size-4" />
                  {w.cta}
                  <Forward className="size-4" />
                </a>
              </Button>
              <p className="text-xs text-ink-faint">{w.ctaNote}</p>
            </div>
          </Reveal>
        </div>
      </section>

      {/* ─── The money ──────────────────────────────────────────────── */}
      <Section className="border-t border-line">
        <div className="grid gap-12 lg:grid-cols-2 lg:items-center">
          <Reveal>
            <Eyebrow>{w.earnEyebrow}</Eyebrow>
            <Heading>{w.earnTitle}</Heading>
            <Lede>{w.earnBody}</Lede>
          </Reveal>

          <Reveal delay={0.12} className="space-y-6">
            <EarningsCalculator />
            <Card className="gradient-ring border-transparent bg-raised">
              <span className="mb-5 inline-block rounded-full border border-warning/40 bg-warning/10 px-3 py-1 text-xs font-semibold text-warning">
                {w.exLabel}
              </span>
              <dl className="space-y-4">
                <Row label={w.exRate} value={w.exRateV} />
                <Row label={w.exUsed} value={w.exUsedV} />
                <div className="rule-fade my-2" />
                <Row label={w.exTotal} value={w.exTotalV} big />
              </dl>
              <p className="mt-5 text-xs leading-relaxed text-ink-faint">{w.exNote}</p>
            </Card>
          </Reveal>
        </div>
      </Section>

      {/* ─── What stays yours ───────────────────────────────────────── */}
      <Section className="border-t border-line">
        <Reveal>
          <Eyebrow>{w.keepEyebrow}</Eyebrow>
          <Heading>{w.keepTitle}</Heading>
        </Reveal>
        <div className="mt-12 grid gap-5 sm:grid-cols-2">
          {w.keeps.map((k, i) => (
            <Reveal key={k.t} delay={i * 0.07}>
              <Card className="h-full">
                <IconTile>
                  {[<Router className="size-5" />, <Wifi className="size-5" />, <ShieldOff className="size-5" />, <Lock className="size-5" />][i]}
                </IconTile>
                <h3 className="text-lg font-semibold">{k.t}</h3>
                <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">{k.b}</p>
              </Card>
            </Reveal>
          ))}
        </div>
      </Section>

      {/* ─── Steps ──────────────────────────────────────────────────── */}
      <Section className="border-t border-line">
        <Reveal>
          <Eyebrow>{w.stepsEyebrow}</Eyebrow>
          <Heading>{w.stepsTitle}</Heading>
        </Reveal>
        <div className="mt-12 grid gap-5 md:grid-cols-2 lg:grid-cols-4">
          {w.steps.map((s, i) => (
            <Reveal key={s.t} delay={i * 0.08}>
              <Card className="relative h-full">
                <span
                  className="pointer-events-none absolute end-5 top-3 text-6xl font-extrabold text-ink/[0.045]"
                  aria-hidden
                >
                  {i + 1}
                </span>
                <h3 className="text-base font-semibold">{s.t}</h3>
                <p className="mt-2 text-sm leading-relaxed text-ink-muted">{s.b}</p>
              </Card>
            </Reveal>
          ))}
        </div>

        <Reveal delay={0.1} className="mt-10">
          <div className="flex flex-wrap items-center justify-center gap-3">
            <span className="text-sm font-semibold text-ink-muted">{w.needTitle}:</span>
            {w.needs.map((n) => (
              <span
                key={n}
                className="rounded-full border border-line bg-raised px-4 py-1.5 text-sm text-ink-muted"
              >
                {n}
              </span>
            ))}
          </div>
        </Reveal>
      </Section>

      {/* ─── The diagram ────────────────────────────────────────────── */}
      <Section className="border-t border-line">
        <Reveal className="text-center">
          <Eyebrow>{w.shapeEyebrow}</Eyebrow>
          <Heading>{w.shapeTitle}</Heading>
        </Reveal>
        <Reveal delay={0.12} className="mt-12">
          <NetworkDiagram />
        </Reveal>
      </Section>

      {/* ─── FAQ ────────────────────────────────────────────────────── */}
      <Section className="border-t border-line">
        <Reveal className="text-center">
          <Eyebrow>{w.faqEyebrow}</Eyebrow>
          <Heading>{w.faqTitle}</Heading>
        </Reveal>
        <OperatorFAQ items={w.faq} />
      </Section>

      {/* ─── Apply ──────────────────────────────────────────────────── */}
      <section id="apply" className="relative overflow-hidden border-t border-line px-5 py-28 sm:px-8">
        <div
          aria-hidden
          className="pointer-events-none absolute left-1/2 top-1/2 -z-10 h-[24rem] w-[48rem] -translate-x-1/2 -translate-y-1/2 opacity-30"
          style={{
            background: 'radial-gradient(50% 50% at 50% 50%, var(--color-flame) 0%, transparent 70%)',
            filter: 'blur(80px)',
          }}
        />
        <Reveal className="mx-auto max-w-2xl text-center">
          <h2 className="text-balance text-3xl font-bold tracking-tight sm:text-4xl md:text-5xl">
            <span className="brand-text">{w.finalTitle}</span>
          </h2>
          <p className="mx-auto mt-5 text-pretty leading-relaxed text-ink-muted sm:text-lg">
            {w.finalBody}
          </p>
          <div className="mt-9 flex flex-wrap justify-center gap-3">
            <Button asChild variant="brand" size="lg">
              <a href="mailto:hello@netlinks.dev?subject=NetLink%20-%20my%20network">
                <Mail className="size-4" />
                {w.cta}
                <Forward className="size-4" />
              </a>
            </Button>
          </div>
          <p className="mt-5 text-xs text-ink-faint">{w.ctaNote}</p>
        </Reveal>
      </section>
    </>
  );
}

function Row({ label, value, big }: { label: string; value: string; big?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-4">
      <dt className={cn('text-sm', big ? 'font-semibold text-ink' : 'text-ink-muted')}>{label}</dt>
      <dd
        className={cn(
          'whitespace-nowrap tabular-nums',
          big ? 'text-xl font-bold text-flame' : 'text-sm font-medium',
        )}
      >
        {value}
      </dd>
    </div>
  );
}

function OperatorFAQ({ items }: { items: readonly { q: string; a: string }[] }) {
  const [open, setOpen] = useState<number | null>(0);
  return (
    <div className="mx-auto mt-12 max-w-3xl divide-y divide-line border-y border-line">
      {items.map((it, i) => {
        const isOpen = open === i;
        return (
          <div key={it.q}>
            <button
              onClick={() => setOpen(isOpen ? null : i)}
              aria-expanded={isOpen}
              className="flex w-full items-center justify-between gap-6 py-5 text-start"
            >
              <span className="text-base font-medium sm:text-lg">{it.q}</span>
              <ChevronDown
                className={cn(
                  'size-5 shrink-0 text-ink-muted transition-transform duration-300',
                  isOpen && 'rotate-180 text-flame',
                )}
              />
            </button>
            <motion.div
              initial={false}
              animate={{ height: isOpen ? 'auto' : 0, opacity: isOpen ? 1 : 0 }}
              transition={{ duration: 0.28, ease: [0.22, 1, 0.36, 1] }}
              className="overflow-hidden"
            >
              <p className="pb-6 pe-10 text-sm leading-relaxed text-ink-muted">{it.a}</p>
            </motion.div>
          </div>
        );
      })}
    </div>
  );
}
