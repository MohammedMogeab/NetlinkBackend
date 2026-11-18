import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Check } from 'lucide-react';

import { api, type ValidityFactor } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Button, Card, Cell, ErrorNote, Field, Input, Loading, Row, Table } from './ui';

/**
 * What a package somebody builds themselves sells for.
 *
 * ─── Why this screen exists ──────────────────────────────────────────────
 *
 * The app has had a finished build-your-own screen for months — a slider
 * from 1 to 100 GB, four validity choices — and it has never worked, because
 * nothing in the system could answer the only question it asks: what do we
 * charge for a gigabyte?
 *
 * internal/api/contract_test.go carried that as a declared gap with an
 * honest reason: "inventing what the business charges per gigabyte is not a
 * decision code should make". It still is not. This is where a person
 * decides it.
 *
 * ─── Why the cost sits next to the price ─────────────────────────────────
 *
 * Because the mistake this is meant to prevent already happened once. The
 * "1 giga" package sold a gigabyte for 200 while serving one cost 237, for
 * weeks, and it was found by adding it up by hand. A price field with no
 * cost beside it is the same screen that allowed that.
 *
 * ─── Why the examples come from the server ───────────────────────────────
 *
 * They are priced by the same function the customer's quote will use. Worked
 * out here instead, they would be a second implementation of the price — and
 * the first time the two disagreed, this screen would be confidently wrong
 * about what people are charged.
 */
export function CustomPricing() {
  const { t, money } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const pricing = useQuery({
    queryKey: ['custom-pricing'],
    queryFn: () => api.customPricing(),
  });

  const policy = useQuery({
    queryKey: ['billing-policy'],
    queryFn: () => api.billingPolicy(),
  });

  const [perGb, setPerGb] = useState('');

  /*
    What a gigabyte costs us, editable.

    It was read-only and the number in it had been typed by hand once, with
    nothing on screen saying where it came from — which is the first thing
    anybody asked about this card. It is a commitment, not a measurement:
    with weighting on, a card costs exactly this per gigabyte sold, wherever
    the customer roams. So it belongs to whoever decides what to spend.
  */
  const [cost, setCost] = useState('');
  const [factors, setFactors] = useState<ValidityFactor[] | null>(null);
  const [saved, setSaved] = useState(false);

  // Seeded from the server once, then owned here — otherwise a refetch would
  // throw away a number somebody was halfway through typing.
  useEffect(() => {
    if (!pricing.data || factors !== null) return;
    setFactors(pricing.data.validity);
    setPerGb(
      pricing.data.pricePerGb ? String(pricing.data.pricePerGb.amount / 100) : '',
    );
  }, [pricing.data, factors]);

  useEffect(() => {
    if (!policy.data || cost !== '') return;
    setCost(
      policy.data.standardPerGb ? String(policy.data.standardPerGb.amount / 100) : '',
    );
  }, [policy.data, cost]);

  const saveCost = useMutation({
    mutationFn: (minor: number | null) =>
      api.setBillingPolicy(minor, 'what a gigabyte of balance costs'),
    onSuccess: () => {
      setSaved(true);
      // Every operator's weight is derived from this, and so is every figure
      // on the finance screen.
      void queries.invalidateQueries({ queryKey: ['billing-policy'] });
      void queries.invalidateQueries({ queryKey: ['custom-pricing'] });
      void queries.invalidateQueries({ queryKey: ['finance'] });
    },
  });

  const save = useMutation({
    mutationFn: (input: { pricePerGb: number | null; validity: ValidityFactor[] }) =>
      api.setCustomPricing(input, 'custom package pricing changed'),
    onSuccess: () => {
      setSaved(true);
      void queries.invalidateQueries({ queryKey: ['custom-pricing'] });
    },
  });

  if (pricing.isPending) return <Loading />;
  if (pricing.error) {
    return <ErrorNote error={pricing.error} onRetry={() => void pricing.refetch()} />;
  }

  const data = pricing.data;
  const mayEdit = can('packages.write');

  // Typed in riyals, sent in minor units. The field asks for the number a
  // person says out loud; the wire carries the one the database stores.
  const typed = Number(perGb);
  const asMinor = Number.isFinite(typed) && typed > 0 ? Math.round(typed * 100) : null;

  // The bounds, from the operators themselves. They move when a rate moves.
  const rates = (policy.data?.operators ?? [])
    .map((o) => o.ratePerGb?.amount)
    .filter((a): a is number => typeof a === 'number' && a > 0);

  const cheapest = rates.length > 0 ? Math.min(...rates) : null;
  const dearest = rates.length > 0 ? Math.max(...rates) : null;

  const typedCost = Number(cost);
  const costMinor =
    Number.isFinite(typedCost) && typedCost > 0 ? Math.round(typedCost * 100) : null;

  const range =
    cheapest !== null && dearest !== null
      ? t('custom.costRange')
          .replace('{low}', String(cheapest / 100))
          .replace('{high}', String(dearest / 100))
      : t('custom.costHint');

  // Below the cheapest operator, even the best coverage gives less than the
  // label. That is not a trade-off, it is short-changing everybody.
  const outsideRange = costMinor !== null && cheapest !== null && costMinor < cheapest;

  const belowCost =
    asMinor !== null && costMinor !== null && asMinor <= costMinor;

  return (
    <Card className="mb-6">
      <h2 className="mb-1 text-h3 font-semibold">{t('custom.title')}</h2>
      <p className="mb-4 text-micro text-ink-muted">{t('custom.subtitle')}</p>

      <div className="grid gap-4 sm:grid-cols-2">
        {/*
          The cost, first — it is the number the price has to beat, so it is
          the one read first. Editable, because it is a decision about what
          to spend and not a fact about the operators.

          The hint names the cheapest and dearest rates on the fleet, which
          are the only two numbers that bound a sensible choice: below the
          cheapest, every customer everywhere gets less than the label; at or
          above the dearest, no coverage costs more than standard and the
          weighting stops protecting anything.
        */}
        <Field
          label={t('custom.cost')}
          hint={range}
          error={outsideRange ? t('custom.costBelowCheapest') : undefined}
        >
          <Input
            dir="ltr"
            inputMode="decimal"
            value={cost}
            disabled={!mayEdit}
            onChange={(e) => {
              setCost(e.target.value);
              setSaved(false);
            }}
          />
        </Field>

        <Field
          label={t('custom.price')}
          hint={t('custom.priceHint')}
          error={belowCost ? t('custom.belowCost') : undefined}
        >
          <Input
            dir="ltr"
            inputMode="decimal"
            value={perGb}
            disabled={!mayEdit}
            onChange={(e) => {
              setPerGb(e.target.value);
              setSaved(false);
            }}
            placeholder={t('custom.pricePlaceholder')}
          />
        </Field>
      </div>

      {/* ─── What a customer would actually pay ────────────────────── */}
      {data.examples.length > 0 && (
        <div className="mt-5">
          <h3 className="mb-2 text-caption font-medium">{t('custom.examples')}</h3>
          <Table
            head={[
              t('custom.size'),
              t('custom.validity'),
              t('custom.customerPays'),
              t('finance.cost'),
              t('finance.margin'),
            ]}
          >
            {data.examples.map((e) => (
              <Row key={`${e.gb}-${e.days}`}>
                <Cell>{t('custom.gb').replace('{n}', String(e.gb))}</Cell>
                <Cell>{t('custom.days').replace('{n}', String(e.days))}</Cell>
                <Cell className="font-medium">
                  {money(e.price.amount, e.price.currency)}
                </Cell>
                <Cell>{money(e.cost.amount, e.cost.currency)}</Cell>
                <Cell
                  className={e.keep.amount <= 0 ? 'font-medium text-danger' : 'text-success'}
                >
                  {money(e.keep.amount, e.keep.currency)}
                </Cell>
              </Row>
            ))}
          </Table>
          <p className="mt-2 text-micro text-ink-faint">{t('custom.examplesNote')}</p>
        </div>
      )}

      {/* ─── How much more a longer card costs ─────────────────────── */}
      {factors && factors.length > 0 && (
        <div className="mt-5">
          <h3 className="mb-1 text-caption font-medium">{t('custom.factors')}</h3>
          <p className="mb-3 text-micro text-ink-muted">{t('custom.factorsNote')}</p>

          <div className="flex flex-wrap gap-3">
            {factors.map((v, i) => (
              <label key={v.days} className="w-28">
                <span className="block text-micro text-ink-muted">
                  {t('custom.days').replace('{n}', String(v.days))}
                </span>
                <Input
                  dir="ltr"
                  inputMode="decimal"
                  disabled={!mayEdit}
                  value={String(v.factorBps / 10000)}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (!Number.isFinite(n)) return;
                    const next = [...factors];
                    next[i] = { days: v.days, factorBps: Math.round(n * 10000) };
                    setFactors(next);
                    setSaved(false);
                  }}
                />
              </label>
            ))}
          </div>
        </div>
      )}

      {save.error ? <ErrorNote error={save.error} /> : null}
      {saveCost.error ? <ErrorNote error={saveCost.error} /> : null}

      {/* What the chosen cost means where customers actually are. The number
          on its own says nothing; this says what it does to people. */}
      {policy.data && policy.data.operators.length > 0 && (
        <div className="mt-4 rounded-lg bg-surface p-3">
          <div className="mb-2 text-micro font-medium">{t('custom.whatTheyGet')}</div>
          <ul className="space-y-1">
            {policy.data.operators.map((o) => (
              <li key={o.id} className="flex justify-between text-micro">
                <span className="text-ink-muted">
                  {o.name}
                  {o.ratePerGb ? ` · ${o.ratePerGb.amount / 100}` : ' · —'}
                </span>
                <span className={o.weightBps > 10000 ? 'text-warning' : undefined}>
                  {Math.round(o.dataForOneGb / 1_000_000)} MB
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {mayEdit && (
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <Button
            variant="primary"
            compact
            disabled={save.isPending || saveCost.isPending || belowCost || outsideRange}
            onClick={() => {
              // The cost first: the price floor is checked against it on the
              // server, so saving a price before a raised cost would be
              // refused for a reason that is about to stop being true.
              if (costMinor !== null && costMinor !== data.costPerGb?.amount) {
                saveCost.mutate(costMinor);
              }
              save.mutate({ pricePerGb: asMinor, validity: factors ?? [] });
            }}
          >
            {t('common.save')}
          </Button>

          {/* Taking it off sale is the undo, and it has to be reachable. A
              price set by mistake must be removable without a console. */}
          {data.onSale && (
            <Button
              compact
              disabled={save.isPending}
              onClick={() => {
                setPerGb('');
                save.mutate({ pricePerGb: null, validity: factors ?? [] });
              }}
            >
              {t('custom.takeOffSale')}
            </Button>
          )}

          {!data.onSale && (
            <span className="inline-flex items-center gap-1 text-micro text-warning">
              <AlertTriangle className="size-4" />
              {t('custom.notOnSale')}
            </span>
          )}

          {saved && (
            <span className="inline-flex items-center gap-1 text-micro text-success">
              <Check className="size-4" />
              {t('perm.savedNote')}
            </span>
          )}
        </div>
      )}
    </Card>
  );
}
