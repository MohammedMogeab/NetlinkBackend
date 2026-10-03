import { useMemo, useState } from 'react';
import { motion } from 'motion/react';

import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';

/**
 * The question every network owner asks in the first minute.
 *
 * "How much would I make?" — and the honest answer is "it depends on two
 * numbers", which is unsatisfying as a sentence and obvious as a slider. So
 * they move the two numbers themselves.
 *
 * ─── Where the arithmetic comes from ─────────────────────────────────────
 *
 * It is the real formula, not an approximation of it. internal/billing does:
 *
 *     amount = bytes × minorPerGB ÷ 10^9,  rounded half up
 *
 * which at whole gigabytes is exactly rate × GB. The rate here is in rials
 * rather than minor units because nobody thinks in minor units — the system
 * stores 15000 and a shop owner says "150 rials".
 *
 * A GB is 10^9. That matters enough that the whole codebase has a test
 * forbidding 2^30, and it would be absurd for the public calculator to use a
 * different gigabyte from the invoice.
 *
 * ─── What it must not become ─────────────────────────────────────────────
 *
 * An earnings promise. Both inputs are the operator's own guesses, the output
 * is labelled an estimate, and nothing here is presented as a rate NetLink
 * offers — the real rate is agreed per network. A public number becomes a
 * number quoted back at you in a negotiation.
 */

const W = {
  ar: {
    title: 'احسبها بنفسك',
    body: 'حرّك الرقمين وانظر. السعر يُتفق عليه معك، والكمية تعرفها أنت عن شبكتك أكثر منّا.',
    rate: 'السعر لكل غيغابايت',
    volume: 'ما يمر عبر شبكتك شهريًا',
    monthly: 'تقديريًا في الشهر',
    yearly: 'في السنة',
    rial: 'ريال',
    gb: 'غيغابايت',
    note: 'تقدير، لا عرض ولا التزام. الرقمان أعلاه من عندك، والسعر الحقيقي يُتفق عليه لكل شبكة على حدة.',
    perDay: 'أي ما يقارب',
    day: 'في اليوم',
  },
  en: {
    title: 'Work it out yourself',
    body: 'Move the two numbers. The rate is agreed with you, and you know your own volume better than we do.',
    rate: 'Rate per gigabyte',
    volume: 'Carried by your network each month',
    monthly: 'Estimated monthly',
    yearly: 'Per year',
    rial: 'YER',
    gb: 'GB',
    note: 'An estimate, not an offer. Both numbers above are yours, and the real rate is agreed per network.',
    perDay: 'roughly',
    day: 'per day',
  },
} as const;

export function EarningsCalculator({ className }: { className?: string }) {
  const { lang } = useI18n();
  const w = W[lang];

  const [rate, setRate] = useState(150); // rials per GB
  const [gb, setGb] = useState(500); // GB per month

  const monthly = useMemo(() => rate * gb, [rate, gb]);
  const nf = useMemo(
    () => new Intl.NumberFormat(lang === 'ar' ? 'ar' : 'en-GB', { numberingSystem: 'latn' }),
    [lang],
  );

  return (
    <div className={cn('gradient-ring rounded-3xl border-transparent bg-raised/70 p-6 sm:p-8', className)}>
      <h3 className="text-xl font-bold">{w.title}</h3>
      <p className="mt-2 text-sm leading-relaxed text-ink-muted">{w.body}</p>

      <div className="mt-8 space-y-7">
        <Slider
          label={w.rate}
          value={rate}
          min={50}
          max={400}
          step={10}
          display={`${nf.format(rate)} ${w.rial} / ${w.gb}`}
          onChange={setRate}
        />
        <Slider
          label={w.volume}
          value={gb}
          min={50}
          max={5000}
          step={50}
          display={`${nf.format(gb)} ${w.gb}`}
          onChange={setGb}
        />
      </div>

      <div className="mt-8 rounded-2xl border border-line bg-elevated/60 p-6 text-center">
        <p className="text-xs text-ink-muted">{w.monthly}</p>
        <motion.p
          key={monthly}
          initial={{ opacity: 0.6, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ duration: 0.18 }}
          className="mt-1 text-4xl font-extrabold tabular-nums brand-text sm:text-5xl"
        >
          {nf.format(monthly)}
        </motion.p>
        <p className="mt-1 text-sm text-ink-muted">{w.rial}</p>

        <div className="rule-fade my-5" />

        <div className="flex flex-wrap justify-center gap-x-8 gap-y-2 text-sm text-ink-muted">
          <span>
            {w.yearly}:{' '}
            <span className="font-semibold tabular-nums text-ink">
              {nf.format(monthly * 12)} {w.rial}
            </span>
          </span>
          <span>
            {w.perDay}{' '}
            <span className="font-semibold tabular-nums text-ink">
              {nf.format(Math.round(monthly / 30))} {w.rial}
            </span>{' '}
            {w.day}
          </span>
        </div>
      </div>

      <p className="mt-4 text-xs leading-relaxed text-ink-faint">{w.note}</p>
    </div>
  );
}

function Slider({
  label,
  value,
  min,
  max,
  step,
  display,
  onChange,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  display: string;
  onChange: (n: number) => void;
}) {
  const pct = ((value - min) / (max - min)) * 100;
  return (
    <div>
      <div className="mb-2 flex items-baseline justify-between gap-4">
        <label className="text-sm text-ink-muted">{label}</label>
        <span className="text-sm font-semibold tabular-nums">{display}</span>
      </div>
      {/*
        A native range input, styled.
        Not a custom drag handler: the native one is reachable with a keyboard,
        announced correctly by a screen reader, and already behaves right under
        a thumb on a phone. Rebuilding that to get a prettier thumb is a bad
        trade on a page whose whole job is to be trusted.

        The filled track is a gradient driven by `pct`, because a range input
        cannot style the portion before its thumb in any cross-browser way.
      */}
      <input
        type="range"
        min={min}
        max={max}
        step={step}
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
        aria-label={label}
        className="h-2 w-full cursor-pointer appearance-none rounded-full bg-elevated outline-none
                   [&::-webkit-slider-thumb]:size-5 [&::-webkit-slider-thumb]:appearance-none
                   [&::-webkit-slider-thumb]:rounded-full [&::-webkit-slider-thumb]:border-2
                   [&::-webkit-slider-thumb]:border-base [&::-webkit-slider-thumb]:bg-flame
                   [&::-webkit-slider-thumb]:shadow-[0_0_0_4px_rgba(255,107,44,0.2)]
                   [&::-moz-range-thumb]:size-5 [&::-moz-range-thumb]:rounded-full
                   [&::-moz-range-thumb]:border-2 [&::-moz-range-thumb]:border-base
                   [&::-moz-range-thumb]:bg-flame"
        style={{
          background: `linear-gradient(to right, var(--color-gold) 0%, var(--color-ember) ${pct}%, var(--color-elevated) ${pct}%)`,
        }}
      />
    </div>
  );
}

export default EarningsCalculator;
