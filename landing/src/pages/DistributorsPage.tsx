import { ArrowLeft, ArrowRight, BarChart3, Boxes, Mail, Send, Wallet } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, IconTile, Lede, Reveal, Section } from '@/components/common';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * The third audience.
 *
 * Not an invention: `supplier` is a real role in the system, with a wallet,
 * inventory, distributions, a customer list and reports — eleven API routes
 * the phone app already calls. The website spoke to customers and network
 * owners and said nothing about the people who actually move codes.
 *
 * ─── This page is also part of a security fix ────────────────────────────
 *
 * Today the supplier role is SELF-ASSIGNABLE at registration, and it grants
 * wholesale price visibility. That is a hole on the open list. It stays open
 * partly because there is no other way in — so closing it needs a defined
 * route to becoming a distributor, which is this page. Build the front door,
 * then lock the window.
 *
 * Nothing here promises a margin or a price. Those are commercial terms that
 * get agreed per distributor, and a number on a public page becomes a number
 * somebody quotes back in a negotiation.
 */

const W = {
  ar: {
    meta: {
      t: 'نت لينك — للموزّعين',
      d: 'وزّع رموز نت لينك في مدينتك: رصيد بالجملة، ومحفظة، وتقارير لما بعته.',
    },
    eyebrow: 'للموزّعين',
    h1a: 'بِع نت لينك',
    h1b: 'في مدينتك.',
    lede: 'إن كنت تبيع كروت الإنترنت أصلًا، فأنت تعرف الزبائن وتعرف السوق. نت لينك تضيف إلى رفّك رمزًا يعمل في أكثر من شبكة — وهذا ما لا يستطيع أي كرت محلي أن يقوله.',
    cta: 'تحدث معنا عن التوزيع',
    ctaNote: 'نردّ خلال يوم عمل.',

    whatE: 'ما تحصل عليه',
    whatT: 'أدوات التوزيع، لا وعود',
    what: [
      { t: 'رصيد بالجملة', b: 'تشحن محفظتك مرة واحدة، وتسحب منها رموزًا متى احتجت. لا تنتظر موافقة على كل عملية.' },
      { t: 'مخزون تراه', b: 'كم رمزًا لديك، ومن أي باقة، وكم بعت. بلا دفتر ولا تخمين.' },
      { t: 'توزيع مباشر', b: 'أرسل الرمز إلى زبونك من لوحتك، وأعد إرساله إن لم يصل.' },
      { t: 'تقارير', b: 'ما بعته ومتى. أرقام تستطيع مراجعتها، لا ملخّص تثق به على عماه.' },
    ],

    howE: 'الانضمام',
    howT: 'كيف تصبح موزّعًا',
    how: [
      { t: 'تتواصل معنا', b: 'مدينتك، وما تبيعه اليوم، وحجمك تقريبًا.' },
      { t: 'نتفق على الشروط', b: 'الشروط التجارية تُتفق عليها معك مباشرة، ولا تُنشر هنا.' },
      { t: 'نفتح لك حسابًا', b: 'حساب موزّع بصلاحياته. لا يُفتح بالتسجيل الذاتي.' },
      { t: 'تشحن وتبيع', b: 'تشحن محفظتك وتبدأ.' },
    ],

    noteT: 'حساب الموزّع لا يُفتح بالتسجيل',
    noteB:
      'التسجيل في التطبيق يعطيك حساب مستخدم. حساب الموزّع يُفتح لنا بعد الاتفاق، لأنه يرى أسعار الجملة. إن رأيت طريقة لفتحه بنفسك فأخبرنا — نعتبرها ثغرة لا ميزة.',

    finalT: 'ابدأ بسؤال',
    finalB: 'أخبرنا بمدينتك وما تبيعه اليوم، ونخبرك إن كان التوزيع مناسبًا لك.',
  },
  en: {
    meta: {
      t: 'NetLink — for distributors',
      d: 'Distribute NetLink codes in your city: wholesale credit, a wallet, and reports on what you sold.',
    },
    eyebrow: 'For distributors',
    h1a: 'Sell NetLink',
    h1b: 'in your city.',
    lede: 'If you already sell internet cards, you know the customers and you know the market. NetLink adds a code to your shelf that works across more than one network — something no local card can claim.',
    cta: 'Talk to us about distributing',
    ctaNote: 'We reply within one working day.',

    whatE: 'What you get',
    whatT: 'Tools for distributing, not promises',
    what: [
      { t: 'Wholesale credit', b: 'Top your wallet up once and draw codes from it when you need them. No approval on every sale.' },
      { t: 'Stock you can see', b: 'How many codes you hold, from which package, and how many you sold. No ledger, no guessing.' },
      { t: 'Send it directly', b: 'Send a code to your customer from your own panel, and resend it if it did not arrive.' },
      { t: 'Reports', b: 'What you sold and when. Numbers you can check, not a summary you have to trust blindly.' },
    ],

    howE: 'Joining',
    howT: 'How to become a distributor',
    how: [
      { t: 'You get in touch', b: 'Your city, what you sell today, and roughly your size.' },
      { t: 'We agree terms', b: 'Commercial terms are agreed with you directly and are not published here.' },
      { t: 'We open your account', b: 'A distributor account with its own permissions. It is not opened by signing up.' },
      { t: 'Top up and sell', b: 'Load your wallet and start.' },
    ],

    noteT: 'A distributor account is not opened by registering',
    noteB:
      'Registering in the app gives you a customer account. A distributor account is opened by us after terms are agreed, because it can see wholesale prices. If you find a way to open one yourself, tell us — we would treat that as a hole, not a feature.',

    finalT: 'Start with a question',
    finalB: 'Tell us your city and what you sell today, and we will tell you whether distributing suits you.',
  },
} as const;

export default function DistributorsPage() {
  const { lang } = useI18n();
  const w = W[lang];
  const Forward = lang === 'ar' ? ArrowLeft : ArrowRight;

  useMeta({ title: w.meta.t, description: w.meta.d, path: '/distributors' });

  return (
    <>
      <section className="relative overflow-hidden px-5 pb-16 pt-32 sm:px-8 md:pt-40">
        <div className="dot-grid pointer-events-none absolute inset-0 -z-20" aria-hidden />
        <div
          aria-hidden
          className="pointer-events-none absolute left-1/2 top-[-12rem] -z-10 h-[30rem] w-[56rem] -translate-x-1/2 opacity-35"
          style={{
            background: 'radial-gradient(50% 50% at 50% 50%, var(--color-gold) 0%, transparent 72%)',
            filter: 'blur(90px)',
          }}
        />
        <div className="mx-auto w-full max-w-4xl text-center">
          <Reveal>
            <Eyebrow>{w.eyebrow}</Eyebrow>
            <h1 className="text-balance text-4xl font-extrabold leading-[1.1] tracking-tight sm:text-5xl md:text-6xl">
              {w.h1a} <span className="brand-text">{w.h1b}</span>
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

      <Section className="border-t border-line">
        <Reveal>
          <Eyebrow>{w.whatE}</Eyebrow>
          <Heading>{w.whatT}</Heading>
        </Reveal>
        <div className="mt-12 grid gap-5 sm:grid-cols-2">
          {w.what.map((x, i) => (
            <Reveal key={x.t} delay={i * 0.07}>
              <Card className="h-full">
                <IconTile>
                  {[<Wallet className="size-5" />, <Boxes className="size-5" />, <Send className="size-5" />, <BarChart3 className="size-5" />][i]}
                </IconTile>
                <h3 className="text-lg font-semibold">{x.t}</h3>
                <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">{x.b}</p>
              </Card>
            </Reveal>
          ))}
        </div>
      </Section>

      <Section className="border-t border-line">
        <Reveal>
          <Eyebrow>{w.howE}</Eyebrow>
          <Heading>{w.howT}</Heading>
        </Reveal>
        <div className="mt-12 grid gap-5 md:grid-cols-2 lg:grid-cols-4">
          {w.how.map((s, i) => (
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

        <Reveal delay={0.1}>
          <div className="gradient-ring mt-8 rounded-2xl border-transparent bg-raised p-6">
            <h3 className="text-base font-semibold">{w.noteT}</h3>
            <p className="mt-2 text-sm leading-relaxed text-ink-muted">{w.noteB}</p>
          </div>
        </Reveal>
      </Section>

      <section id="apply" className="relative overflow-hidden border-t border-line px-5 py-28 sm:px-8">
        <Reveal className="mx-auto max-w-2xl text-center">
          <Heading>
            <span className="brand-text">{w.finalT}</span>
          </Heading>
          <Lede className="mx-auto text-center">{w.finalB}</Lede>
          <Button asChild variant="brand" size="lg" className="mt-8">
            <a href="mailto:hello@netlinks.dev?subject=NetLink%20-%20distribution">
              <Mail className="size-4" />
              {w.cta}
              <Forward className="size-4" />
            </a>
          </Button>
        </Reveal>
      </section>
    </>
  );
}
