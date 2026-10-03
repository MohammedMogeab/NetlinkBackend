import { useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import {
  ArrowLeft,
  ArrowRight,
  Building2,
  Check,
  CircleAlert,
  Clock,
  FileText,
  Handshake,
  Phone,
  Router,
  Wallet,
} from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Field, Input, Textarea } from '@/components/ui/field';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

// /join — a shop owner asking to put their network on NetLink.
//
// ─── Three steps, not one page ───────────────────────────────────────────
//
// Eleven fields shown at once is a page a person on a phone closes. Three
// screens of three or four are finishable, and the progress bar is what makes
// that a promise rather than a trick: it is drawn from the real step count, so
// it cannot say "almost done" and then produce another screen.
//
// ─── What this form creates ──────────────────────────────────────────────
//
// A row in a queue. No operator, no login, no role — see migration 0020. The
// copy says so in the success state, because an applicant who believes they
// have an account will try to sign in and conclude the system is broken.
//
// ─── The direction of every animation is computed, never written ─────────
//
// Steps slide in from the side you came from. In Arabic that side is the other
// one, so the sign comes from `dir` rather than a hard-coded +40. Getting this
// wrong is not subtle — the page appears to move backwards as you go forwards.

const CITIES = [
  'صنعاء',
  'عدن',
  'تعز',
  'الحديدة',
  'إب',
  'ذمار',
  'المكلا',
  'سيئون',
  'عتق',
  'مأرب',
  'صعدة',
  'حجة',
  'البيضاء',
  'لحج',
  'أبين',
  'عمران',
  'المحويت',
  'الضالع',
  'ريمة',
  'الجوف',
  'شبوة',
  'المهرة',
  'سقطرى',
];

type Form = {
  legalName: string;
  contactName: string;
  city: string;
  district: string;
  shops: string;
  routers: string;
  upstream: string;
  phone: string;
  email: string;
  note: string;
};

const EMPTY: Form = {
  legalName: '',
  contactName: '',
  city: '',
  district: '',
  shops: '1',
  routers: '1',
  upstream: '',
  phone: '+967',
  email: '',
  note: '',
};

const TOTAL = 3;

export default function JoinPage() {
  const { t, dir, lang } = useI18n();
  const reduce = useReducedMotion();

  useMeta({
    title: t('join.meta.title'),
    description: t('join.meta.desc'),
    path: '/join',
  });

  const [step, setStep] = useState(0);
  const [form, setForm] = useState<Form>(EMPTY);
  const [errors, setErrors] = useState<Partial<Record<keyof Form, string>>>({});
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [done, setDone] = useState<null | { repeat: boolean }>(null);

  // Which way the last move went, so the next screen enters from the right
  // side. Stored rather than derived, because going back from step 2 to 1 and
  // forward from 0 to 1 both land on the same step number.
  const [forward, setForward] = useState(true);
  const topRef = useRef<HTMLDivElement>(null);

  function set<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((f) => ({ ...f, [key]: value }));
    // Clear the error as soon as they start fixing it. Leaving it until the
    // next submit makes the page feel like it is arguing.
    setErrors((e) => (e[key] ? { ...e, [key]: undefined } : e));
  }

  function validate(which: number): boolean {
    const next: Partial<Record<keyof Form, string>> = {};

    if (which === 0) {
      if (!form.legalName.trim()) next.legalName = t('join.legalNameError');
      if (!form.contactName.trim()) next.contactName = t('join.contactNameError');
      if (!form.city.trim()) next.city = t('join.cityError');
    }
    if (which === 2) {
      // The same rule the server applies, so a valid form is never refused by
      // the API and an invalid one never travels.
      if (!/^\+\d{8,}$/.test(form.phone.trim())) next.phone = t('join.phoneError');
    }

    setErrors(next);
    return Object.keys(next).length === 0;
  }

  function go(to: number) {
    if (to > step && !validate(step)) return;
    setForward(to > step);
    setStep(to);
    // Scrolling to the top of the card, not the page: on a phone the heading
    // is above the fold and jumping to it hides the field they are about to
    // fill in.
    topRef.current?.scrollIntoView({
      behavior: reduce ? 'auto' : 'smooth',
      block: 'start',
    });
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!validate(2)) return;

    setBusy(true);
    setFailed(false);
    try {
      const res = await fetch('/v1/public/operator-applications', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          legalName: form.legalName.trim(),
          contactName: form.contactName.trim(),
          phone: form.phone.trim(),
          email: form.email.trim(),
          city: form.city.trim(),
          district: form.district.trim(),
          shops: Number(form.shops) || 1,
          routers: Number(form.routers) || 1,
          upstream: form.upstream.trim(),
          note: form.note.trim(),
          locale: lang,
        }),
      });

      if (!res.ok) {
        setFailed(true);
        return;
      }

      // The server answers 200 with repeat:true when this number already has
      // an open application. Not an error — we have their request, and telling
      // them it failed is what makes somebody apply again from another number.
      const body = (await res.json()) as { received?: boolean; repeat?: boolean };
      setDone({ repeat: Boolean(body.repeat) });
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  }

  const slide = reduce ? 0 : dir === 'rtl' ? -40 : 40;

  const steps = useMemo(
    () => [t('join.step1'), t('join.step2'), t('join.step3')],
    [t],
  );

  if (done) return <Done repeat={done.repeat} phone={form.phone} />;

  return (
    <main className="relative mx-auto max-w-6xl px-5 pt-28 pb-24 lg:px-8">
      <Glow />

      <div className="grid gap-10 lg:grid-cols-[minmax(0,1fr)_20rem] lg:gap-14">
        {/* ─── The form ─────────────────────────────────────────────── */}
        <div ref={topRef} className="scroll-mt-24">
          <motion.h1
            initial={reduce ? false : { opacity: 0, y: 12 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.4 }}
            className="text-3xl font-bold tracking-tight text-balance sm:text-4xl"
          >
            {t('join.title')}
          </motion.h1>
          <motion.p
            initial={reduce ? false : { opacity: 0, y: 12 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.4, delay: 0.06 }}
            className="mt-3 max-w-xl leading-relaxed text-ink-muted"
          >
            {t('join.lede')}
          </motion.p>

          <Stepper step={step} steps={steps} />

          <form onSubmit={submit} noValidate className="mt-7">
            {/* mode="wait" so the outgoing step is gone before the next
                arrives. Crossfading two forms means two sets of inputs in the
                DOM for 200ms, and a tab press lands in the one leaving. */}
            <AnimatePresence mode="wait" initial={false}>
              <motion.div
                key={step}
                initial={{ opacity: 0, x: forward ? slide : -slide }}
                animate={{ opacity: 1, x: 0 }}
                exit={{ opacity: 0, x: forward ? -slide : slide }}
                transition={{ duration: reduce ? 0 : 0.26, ease: [0.22, 1, 0.36, 1] }}
                className="space-y-5 rounded-3xl border border-line bg-raised/60 p-6 backdrop-blur sm:p-7"
              >
                {step === 0 && (
                  <>
                    <Field
                      id="legalName"
                      label={t('join.legalName')}
                      hint={t('join.legalNameHint')}
                      error={errors.legalName}
                      required
                    >
                      {(p) => (
                        <Input
                          {...p}
                          autoComplete="organization"
                          value={form.legalName}
                          onChange={(e) => set('legalName', e.target.value)}
                        />
                      )}
                    </Field>

                    <Field
                      id="contactName"
                      label={t('join.contactName')}
                      error={errors.contactName}
                      required
                    >
                      {(p) => (
                        <Input
                          {...p}
                          autoComplete="name"
                          value={form.contactName}
                          onChange={(e) => set('contactName', e.target.value)}
                        />
                      )}
                    </Field>

                    <div className="grid gap-5 sm:grid-cols-2">
                      <Field
                        id="city"
                        label={t('join.city')}
                        hint={t('join.cityHint')}
                        error={errors.city}
                        required
                      >
                        {(p) => (
                          <>
                            {/* A datalist, not a select: the list is the 23
                                governorates and the operator may be in a town
                                that is not one of them. Suggest, never
                                constrain. */}
                            <Input
                              {...p}
                              list="nl-cities"
                              autoComplete="address-level2"
                              value={form.city}
                              onChange={(e) => set('city', e.target.value)}
                            />
                            <datalist id="nl-cities">
                              {CITIES.map((c) => (
                                <option key={c} value={c} />
                              ))}
                            </datalist>
                          </>
                        )}
                      </Field>

                      <Field
                        id="district"
                        label={t('join.district')}
                        hint={t('join.districtHint')}
                      >
                        {(p) => (
                          <Input
                            {...p}
                            value={form.district}
                            onChange={(e) => set('district', e.target.value)}
                          />
                        )}
                      </Field>
                    </div>
                  </>
                )}

                {step === 1 && (
                  <>
                    <div className="grid gap-5 sm:grid-cols-2">
                      <Field id="shops" label={t('join.shops')} hint={t('join.shopsHint')}>
                        {(p) => (
                          <Counter
                            {...p}
                            value={form.shops}
                            onChange={(v) => set('shops', v)}
                          />
                        )}
                      </Field>
                      <Field id="routers" label={t('join.routers')} hint={t('join.routersHint')}>
                        {(p) => (
                          <Counter
                            {...p}
                            value={form.routers}
                            onChange={(v) => set('routers', v)}
                          />
                        )}
                      </Field>
                    </div>

                    <Field id="upstream" label={t('join.upstream')} hint={t('join.upstreamHint')}>
                      {(p) => (
                        <Input
                          {...p}
                          value={form.upstream}
                          onChange={(e) => set('upstream', e.target.value)}
                        />
                      )}
                    </Field>
                  </>
                )}

                {step === 2 && (
                  <>
                    <Field
                      id="phone"
                      label={t('join.phone')}
                      hint={t('join.phoneHint')}
                      error={errors.phone}
                      required
                    >
                      {(p) => (
                        <Input
                          {...p}
                          type="tel"
                          inputMode="tel"
                          autoComplete="tel"
                          dir="ltr"
                          className="text-start"
                          value={form.phone}
                          onChange={(e) => set('phone', e.target.value)}
                        />
                      )}
                    </Field>

                    <Field id="email" label={t('join.email')} hint={t('join.emailHint')}>
                      {(p) => (
                        <Input
                          {...p}
                          type="email"
                          inputMode="email"
                          autoComplete="email"
                          dir="ltr"
                          className="text-start"
                          value={form.email}
                          onChange={(e) => set('email', e.target.value)}
                        />
                      )}
                    </Field>

                    <Field id="note" label={t('join.note')} hint={t('join.noteHint')}>
                      {(p) => (
                        <Textarea
                          {...p}
                          rows={4}
                          maxLength={2000}
                          placeholder={t('join.notePlaceholder')}
                          value={form.note}
                          onChange={(e) => set('note', e.target.value)}
                        />
                      )}
                    </Field>

                    {failed && (
                      <p
                        role="alert"
                        className="flex items-start gap-2 rounded-xl border border-danger/30 bg-danger/5 px-4 py-3 text-sm text-ink"
                      >
                        <CircleAlert className="mt-0.5 size-4 shrink-0 text-danger" />
                        {t('join.failed')}
                      </p>
                    )}
                  </>
                )}
              </motion.div>
            </AnimatePresence>

            <div className="mt-6 flex items-center gap-3">
              {step > 0 && (
                <Button type="button" variant="glass" onClick={() => go(step - 1)}>
                  {dir === 'rtl' ? <ArrowRight className="size-4" /> : <ArrowLeft className="size-4" />}
                  {t('join.back')}
                </Button>
              )}

              {step < TOTAL - 1 ? (
                <Button type="button" variant="brand" onClick={() => go(step + 1)}>
                  {t('join.next')}
                  {dir === 'rtl' ? <ArrowLeft className="size-4" /> : <ArrowRight className="size-4" />}
                </Button>
              ) : (
                <Button type="submit" variant="brand" disabled={busy}>
                  {busy ? t('join.sending') : t('join.submit')}
                </Button>
              )}
            </div>
          </form>

          <p className="mt-8 text-sm text-ink-muted">
            {t('join.already')}{' '}
            <a href="/operator/login" className="font-semibold text-flame hover:text-gold">
              {t('join.signin')}
            </a>
          </p>
        </div>

        {/* ─── What happens next ────────────────────────────────────── */}
        <Aside />
      </div>
    </main>
  );
}

// ─── Stepper ─────────────────────────────────────────────────────────────

function Stepper({ step, steps }: { step: number; steps: string[] }) {
  const { t } = useI18n();
  const reduce = useReducedMotion();
  const pct = ((step + 1) / steps.length) * 100;

  return (
    <div className="mt-8">
      <div className="flex items-center justify-between text-xs">
        <span className="font-medium text-ink">{steps[step]}</span>
        <span className="text-ink-faint">
          {t('join.step').replace('{n}', String(step + 1)).replace('{total}', String(steps.length))}
        </span>
      </div>

      {/* One track, filled. Not three separate pills: a segmented bar at step 2
          of 3 has one segment half-lit and reads as a bug. */}
      <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-elevated">
        <motion.div
          className="h-full rounded-full bg-[linear-gradient(90deg,var(--color-gold),var(--color-ember))]"
          initial={false}
          animate={{ width: `${pct}%` }}
          transition={{ duration: reduce ? 0 : 0.45, ease: [0.22, 1, 0.36, 1] }}
        />
      </div>
    </div>
  );
}

// ─── A number field a thumb can use ──────────────────────────────────────

function Counter({
  id,
  value,
  onChange,
  invalid,
  ...rest
}: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  invalid?: boolean;
  'aria-describedby'?: string;
}) {
  const n = Number(value) || 0;
  const step = (by: number) => onChange(String(Math.max(1, Math.min(9999, n + by))));

  const btn =
    'flex size-10 shrink-0 items-center justify-center rounded-xl border border-line bg-elevated text-lg text-ink transition-colors hover:border-flame/50 hover:text-flame active:scale-95';

  return (
    <div className="flex items-center gap-2">
      <button type="button" onClick={() => step(-1)} className={btn} aria-label="-1" tabIndex={-1}>
        −
      </button>
      <Input
        {...rest}
        id={id}
        invalid={invalid}
        type="number"
        inputMode="numeric"
        min={1}
        max={9999}
        dir="ltr"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="text-center [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
      />
      <button type="button" onClick={() => step(1)} className={btn} aria-label="+1" tabIndex={-1}>
        +
      </button>
    </div>
  );
}

// ─── The sticky panel ────────────────────────────────────────────────────

function Aside() {
  const { t } = useI18n();
  const reduce = useReducedMotion();

  const steps = [
    { icon: Phone, title: t('join.aside.s1'), body: t('join.aside.s1b') },
    { icon: Handshake, title: t('join.aside.s2'), body: t('join.aside.s2b') },
    { icon: Router, title: t('join.aside.s3'), body: t('join.aside.s3b') },
    { icon: Wallet, title: t('join.aside.s4'), body: t('join.aside.s4b') },
  ];

  return (
    <aside className="lg:sticky lg:top-28 lg:self-start">
      <div className="rounded-3xl border border-line bg-raised/60 p-6 backdrop-blur">
        <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
          <Clock className="size-4 text-flame" />
          {t('join.aside.title')}
        </h2>

        <ol className="mt-5 space-y-5">
          {steps.map((s, i) => (
            <motion.li
              key={s.title}
              initial={reduce ? false : { opacity: 0, y: 10 }}
              whileInView={{ opacity: 1, y: 0 }}
              viewport={{ once: true, margin: '-40px' }}
              transition={{ duration: 0.35, delay: i * 0.07 }}
              className="relative flex gap-3.5 ps-1"
            >
              {/* The connector stops at the last item, so the list does not
                  trail into nothing. */}
              {i < steps.length - 1 && (
                <span
                  className="absolute top-9 bottom-[-1.25rem] start-[1.3rem] w-px bg-line"
                  aria-hidden
                />
              )}
              <span className="z-10 flex size-9 shrink-0 items-center justify-center rounded-full border border-line bg-elevated">
                <s.icon className="size-4 text-flame" />
              </span>
              <div className="pt-1">
                <p className="text-sm font-semibold text-ink">{s.title}</p>
                <p className="mt-1 text-xs leading-relaxed text-ink-muted">{s.body}</p>
              </div>
            </motion.li>
          ))}
        </ol>

        <ul className="mt-6 space-y-2 border-t border-line pt-5">
          {[t('join.trust.1'), t('join.trust.2'), t('join.trust.3')].map((line) => (
            <li key={line} className="flex items-start gap-2 text-xs text-ink-muted">
              <Check className="mt-px size-3.5 shrink-0 text-success" />
              {line}
            </li>
          ))}
        </ul>
      </div>
    </aside>
  );
}

// ─── Done ────────────────────────────────────────────────────────────────

function Done({ repeat, phone }: { repeat: boolean; phone: string }) {
  const { t } = useI18n();
  const reduce = useReducedMotion();

  return (
    <main className="relative mx-auto flex min-h-[70vh] max-w-xl flex-col items-center justify-center px-5 py-28 text-center">
      <Glow />

      <motion.div
        initial={reduce ? false : { scale: 0.6, opacity: 0 }}
        animate={{ scale: 1, opacity: 1 }}
        transition={{ type: 'spring', stiffness: 220, damping: 18 }}
        className="flex size-16 items-center justify-center rounded-full border border-success/30 bg-success/10"
      >
        <motion.span
          initial={reduce ? false : { pathLength: 0 }}
          animate={{ pathLength: 1 }}
          transition={{ delay: 0.15, duration: 0.4 }}
        >
          <Check className="size-8 text-success" strokeWidth={2.5} />
        </motion.span>
      </motion.div>

      <motion.h1
        initial={reduce ? false : { opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ delay: 0.12, duration: 0.4 }}
        className="mt-6 text-2xl font-bold tracking-tight sm:text-3xl"
      >
        {t('join.doneTitle')}
      </motion.h1>

      <motion.p
        initial={reduce ? false : { opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ delay: 0.18, duration: 0.4 }}
        className="mt-3 leading-relaxed text-ink-muted"
      >
        {/* The real number back, so they can see at a glance if they mistyped
            it — the one mistake that makes this whole form useless. */}
        {repeat
          ? t('join.doneRepeat')
          : // U+2068 FIRST STRONG ISOLATE … U+2069 POP DIRECTIONAL ISOLATE.
            // Without them "+967733445566" is displayed as "967733445566+" in
            // Arabic: the digits are bidi-neutral and the leading + goes with
            // the paragraph, not the number. The one thing on this screen the
            // applicant is checking is whether they mistyped it.
            t('join.doneBody').replace('{phone}', '⁨' + phone + '⁩')}
      </motion.p>

      <div className="mt-8 flex flex-wrap items-center justify-center gap-3">
        <Button asChild variant="brand">
          <Link to="/">{t('join.doneBack')}</Link>
        </Button>
        <Button asChild variant="glass">
          <Link to="/operators">
            <FileText className="size-4" />
            {t('join.doneOperators')}
          </Link>
        </Button>
      </div>
    </main>
  );
}

// ─── Background ──────────────────────────────────────────────────────────

function Glow() {
  return (
    <div className="pointer-events-none absolute inset-0 -z-10 overflow-hidden" aria-hidden>
      <div className="dot-grid absolute inset-0 opacity-50" />
      <div className="absolute -top-32 start-1/4 size-[32rem] rounded-full bg-ember/10 blur-[120px]" />
      <div className="absolute top-40 end-0 size-80 rounded-full bg-gold/5 blur-[100px]" />
      <Building2 className="sr-only" aria-hidden />
    </div>
  );
}
