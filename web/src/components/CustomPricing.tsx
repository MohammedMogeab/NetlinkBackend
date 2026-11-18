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

  const [perGb, setPerGb] = useState('');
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

  const cost = data.costPerGb;
  const belowCost = asMinor !== null && cost !== null && asMinor <= cost.amount;

  return (
    <Card className="mb-6">
      <h2 className="mb-1 text-h3 font-semibold">{t('custom.title')}</h2>
      <p className="mb-4 text-micro text-ink-muted">{t('custom.subtitle')}</p>

      <div className="grid gap-4 sm:grid-cols-2">
        {/* The cost, first and not editable. It is the number the price has
            to beat, so it is the number read first. */}
        <div className="rounded-lg bg-surface p-3">
          <div className="text-micro text-ink-muted">{t('custom.cost')}</div>
          <div className="mt-1 text-h3 font-bold">
            {cost ? money(cost.amount, cost.currency) : t('custom.costUnknown')}
          </div>
          <div className="mt-1 text-micro text-ink-muted">{t('finance.perGb')}</div>
        </div>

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

      {mayEdit && (
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <Button
            variant="primary"
            compact
            disabled={save.isPending || belowCost}
            onClick={() =>
              save.mutate({ pricePerGb: asMinor, validity: factors ?? [] })
            }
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
