import { CircleHelp, Clock, Database, Mail, Signal, Wifi } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, IconTile, Lede, Reveal, Section } from '@/components/common';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * Help.
 *
 * ─── One page, not four ──────────────────────────────────────────────────
 *
 * The plan listed /help with three children. This is one page with three
 * anchored sections instead, and that is a deliberate change: a help centre
 * with three thin articles makes somebody choose before they can read, and the
 * choice is between three things they cannot tell apart yet. One page they can
 * scan — or search with ctrl-F — answers faster.
 *
 * It splits into real pages when there are a dozen topics. Not at three.
 *
 * ─── The section that matters most ───────────────────────────────────────
 *
 * "Three limits, not one" is the single most confusing thing about the product.
 * Data, connected time and validity in days all run at once, any of them can
 * end the package first, and a customer who does not know that experiences it
 * as being cut off for no reason. It is the first section for that reason.
 */

const W = {
  ar: {
    meta: { t: 'نت لينك — المساعدة', d: 'كيف تتصل، ولماذا قد يُرفض رمزك، وكيف يُحسب رصيدك.' },
    eyebrow: 'المساعدة',
    h1: 'أسئلة تُحلّ في دقيقة',
    lede: 'ثلاثة أشياء يسأل عنها الناس أكثر من غيرها. إن لم تجد جوابك هنا، راسلنا.',

    s1: 'رصيدك ثلاثة حدود، لا حدًّا واحدًا',
    s1lede:
      'هذا أكثر ما يُربك. باقتك فيها ثلاثة أرقام تعمل في الوقت نفسه، وتنتهي الباقة عند بلوغ أولها — لا عند بلوغها كلها.',
    limits: [
      { t: 'البيانات', b: 'كم غيغابايت تستطيع استهلاكه. ينقص كلما تصفّحت.' },
      { t: 'مدة الاتصال', b: 'كم ساعة تستطيع أن تبقى متصلًا. تنقص بالوقت، حتى لو لم تتصفّح.' },
      { t: 'الصلاحية', b: 'كم يومًا تعيش الباقة. تبدأ من أول اتصال، لا من يوم الشراء.' },
    ],
    s1note:
      'مثال: باقة فيها 5 غيغابايت و10 ساعات و30 يومًا. إذا انتهت العشر ساعات وبقيت 3 غيغابايت، انتهت الباقة. البيانات المتبقية لا تُسترجع، ولهذا نعرض الثلاثة في التطبيق دائمًا.',

    s2: 'كيف تتصل',
    steps: [
      'اختر شبكة الواي فاي في المحل.',
      'تفتح صفحة تطلب منك رمزًا. إن لم تفتح وحدها، افتح المتصفح واذهب إلى أي موقع.',
      'اكتب رمزك في خانة الاسم وفي خانة كلمة المرور — الرمز نفسه في الاثنين.',
      'إن نجح الاتصال، تصفّح. لا تحتاج التطبيق لهذه الخطوة إطلاقًا.',
    ],

    s3: 'رمزي لا يعمل',
    reasons: [
      { t: 'انتهى رصيدك', b: 'راجع رصيدك في التطبيق. إن كان أحد الحدود الثلاثة قد انتهى، فالرمز توقّف.' },
      { t: 'انتهت صلاحية الباقة', b: 'الأيام تُحسب من أول اتصال. بعد انتهائها يتوقف الرمز ولو بقيت بيانات.' },
      { t: 'الرمز مستخدم على جهاز آخر', b: 'الرمز الواحد لجهاز واحد في الوقت نفسه. افصل الجهاز الآخر ثم أعد المحاولة.' },
      { t: 'خطأ في الكتابة', b: 'الرموز بحروف لاتينية كبيرة وأرقام. انتبه إلى 0 و O، و1 و I.' },
      { t: 'المحل نفسه مقطوع', b: 'إن كان خط المحل متوقفًا فلن يعمل أي رمز. جرّب شبكة أخرى قريبة.' },
    ],

    contactT: 'لم نُجب على سؤالك؟',
    contactB: 'راسلنا ومعك رقم هاتفك ووقت المشكلة تقريبًا، ونرد خلال يوم عمل.',
    contactBtn: 'راسلنا',
  },
  en: {
    meta: { t: 'NetLink — help', d: 'How to connect, why a code might be refused, and how your balance is counted.' },
    eyebrow: 'Help',
    h1: 'Questions that take a minute',
    lede: 'The three things people ask most. If your answer is not here, write to us.',

    s1: 'Your balance is three limits, not one',
    s1lede:
      'This is the most confusing part. A package has three numbers running at the same time, and it ends when the first of them is reached — not when all of them are.',
    limits: [
      { t: 'Data', b: 'How many gigabytes you can use. Falls as you browse.' },
      { t: 'Connected time', b: 'How many hours you can stay connected. Falls with the clock, even if you are not browsing.' },
      { t: 'Validity', b: 'How many days the package lives. Starts at your first connection, not the day you bought it.' },
    ],
    s1note:
      'Example: a package with 5 GB, 10 hours and 30 days. If the 10 hours run out while 3 GB remain, the package is over. The remaining data is not refunded — which is why the app always shows all three.',

    s2: 'How to connect',
    steps: [
      'Choose the wifi network at the shop.',
      'A page opens asking for a code. If it does not open by itself, open a browser and go to any site.',
      'Type your code into both the username and the password field — the same code in both.',
      'If it works, browse. You do not need the app for this step at all.',
    ],

    s3: 'My code is not working',
    reasons: [
      { t: 'Your balance ran out', b: 'Check the app. If any of the three limits has ended, the code has stopped.' },
      { t: 'The package expired', b: 'Days count from your first connection. After that the code stops even if data remains.' },
      { t: 'The code is in use on another device', b: 'One code, one device at a time. Disconnect the other and try again.' },
      { t: 'A typing mistake', b: 'Codes are capital Latin letters and digits. Watch 0 and O, 1 and I.' },
      { t: 'The shop itself is offline', b: 'If the shop line is down, no code will work. Try another network nearby.' },
    ],

    contactT: 'Did we not answer it?',
    contactB: 'Write to us with your phone number and roughly when it happened. We reply within one working day.',
    contactBtn: 'Write to us',
  },
} as const;

export default function HelpPage() {
  const { lang } = useI18n();
  const w = W[lang];

  useMeta({ title: w.meta.t, description: w.meta.d, path: '/help' });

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

      {/* ─── The three limits ───────────────────────────────────────── */}
      <Section id="balance" className="border-t border-line">
        <Reveal>
          <Heading>{w.s1}</Heading>
          <Lede>{w.s1lede}</Lede>
        </Reveal>

        <div className="mt-10 grid gap-5 md:grid-cols-3">
          {w.limits.map((l, i) => (
            <Reveal key={l.t} delay={i * 0.08}>
              <Card className="h-full">
                <IconTile>
                  {[<Database className="size-5" />, <Clock className="size-5" />, <Signal className="size-5" />][i]}
                </IconTile>
                <h3 className="text-lg font-semibold">{l.t}</h3>
                <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">{l.b}</p>
              </Card>
            </Reveal>
          ))}
        </div>

        <Reveal delay={0.1}>
          <div className="gradient-ring mt-6 rounded-2xl border-transparent bg-raised p-6">
            <p className="text-sm leading-relaxed text-ink-muted">{w.s1note}</p>
          </div>
        </Reveal>
      </Section>

      {/* ─── Connecting ─────────────────────────────────────────────── */}
      <Section id="connect" className="border-t border-line">
        <Reveal>
          <Heading className="flex items-center gap-3">
            <Wifi className="size-7 text-flame" />
            {w.s2}
          </Heading>
        </Reveal>
        <ol className="mx-auto mt-10 max-w-2xl space-y-4">
          {w.steps.map((s, i) => (
            <Reveal key={s} delay={i * 0.06}>
              <li className="flex gap-4 rounded-2xl border border-line bg-raised/60 p-5">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-elevated text-sm font-bold text-flame">
                  {i + 1}
                </span>
                <span className="leading-relaxed text-ink-muted">{s}</span>
              </li>
            </Reveal>
          ))}
        </ol>
      </Section>

      {/* ─── Code refused ───────────────────────────────────────────── */}
      <Section id="code" className="border-t border-line">
        <Reveal>
          <Heading className="flex items-center gap-3">
            <CircleHelp className="size-7 text-flame" />
            {w.s3}
          </Heading>
        </Reveal>
        <div className="mt-10 grid gap-5 sm:grid-cols-2">
          {w.reasons.map((r, i) => (
            <Reveal key={r.t} delay={i * 0.06}>
              <Card className="h-full">
                <h3 className="text-base font-semibold">{r.t}</h3>
                <p className="mt-2 text-sm leading-relaxed text-ink-muted">{r.b}</p>
              </Card>
            </Reveal>
          ))}
        </div>
      </Section>

      <Section className="border-t border-line">
        <Reveal className="mx-auto max-w-2xl text-center">
          <Heading>
            <span className="brand-text">{w.contactT}</span>
          </Heading>
          <Lede className="mx-auto text-center">{w.contactB}</Lede>
          <Button asChild variant="brand" size="lg" className="mt-8">
            <a href="mailto:hello@netlinks.dev?subject=NetLink%20-%20help">
              <Mail className="size-4" />
              {w.contactBtn}
            </a>
          </Button>
        </Reveal>
      </Section>
    </>
  );
}
