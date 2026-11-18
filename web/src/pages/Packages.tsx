import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus, Archive, Pencil } from 'lucide-react';

import { api, type Package } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import {
  Button,
  Cell,
  Empty,
  ErrorNote,
  Field,
  Input,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';
import { CustomPricing } from '../components/CustomPricing';

// A GB is 10^9 bytes, not 2^30.
//
// This said 1024*1024*1024 while internal/billing says 10^9. So a package
// created here granted 1,073,741,824 bytes and the operator was invoiced for
// 1.0737 GB of it — 7.4% of every package given away, on every package ever
// created. It was invisible because the list column divided by 2^30 as well,
// so "1" went in and "1.00 GB" came back out.
//
// The server-side constant is internal/billing.BytesPerGB. Keep them equal.
const GB = 1_000_000_000;

export function Packages() {
  const { t, num, money } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const [showRetired, setShowRetired] = useState(false);
  const [creating, setCreating] = useState(false);
  const [retiring, setRetiring] = useState<Package | null>(null);

  /*
    Correcting a price, which nothing could do until now.

    packages had create and retire and nothing between, so the "1 GB"
    package sat on sale at 1,500 YER for a gigabyte — beside another selling
    the same gigabyte for 200 — and the only way to fix it was to retire it
    and make a new one, losing the history every card on it points to.
  */
  const [repricing, setRepricing] = useState<Package | null>(null);
  const [newPrice, setNewPrice] = useState('');

  const [form, setForm] = useState({
    nameAr: '',
    nameEn: '',
    priceMinor: '',
    validityDays: '',
    dataGb: '',
    hours: '',
    upMbps: '2',
    downMbps: '4',
    region: '',
    idleMinutes: '',
    sessionMinutes: '',
  });

  const packages = useQuery({
    queryKey: ['packages', showRetired],
    queryFn: () => api.packages.list(showRetired),
  });

  const done = () => void queries.invalidateQueries({ queryKey: ['packages'] });

  const add = useMutation({
    mutationFn: ({ input, reason }: { input: Parameters<typeof api.packages.create>[0]; reason: string }) =>
      api.packages.create(input, reason),
    onSuccess: done,
  });

  const reprice = useMutation({
    mutationFn: ({
      id,
      priceMinor,
      reason,
    }: {
      id: string;
      priceMinor: number;
      reason: string;
    }) => api.packages.setPrice(id, { priceMinor }, reason),
    onSuccess: () => {
      void queries.invalidateQueries({ queryKey: ['packages'] });
      // The custom-package card shows cost against price, and a package
      // price moving can change which of them is the cheapest on sale.
      void queries.invalidateQueries({ queryKey: ['custom-pricing'] });
    },
  });

  const retire = useMutation({
    mutationFn: ({ id, reason }: { id: string; reason: string }) => api.packages.retire(id, reason),
    onSuccess: done,
  });

  return (
    <>
      <PageHeader
        title={t('packages.title')}
        subtitle={t('packages.subtitle')}
        action={
          can('packages.write') && (
            <Button variant="primary" compact onClick={() => setCreating(true)}>
              <Plus className="size-4" />
              {t('packages.new')}
            </Button>
          )
        }
      />

      {/* What a build-your-own package sells for. Above the catalogue
          because it is the one price that applies to everything below it. */}
      <CustomPricing />

      <label className="mb-5 flex w-fit cursor-pointer items-center gap-2 text-caption text-ink-muted">
        <input
          type="checkbox"
          checked={showRetired}
          onChange={(e) => setShowRetired(e.target.checked)}
          className="size-4 accent-[var(--color-flame)]"
        />
        {t('packages.showRetired')}
      </label>

      {packages.isLoading && <Loading />}
      {packages.error && <ErrorNote error={packages.error} onRetry={() => void packages.refetch()} />}

      {packages.data &&
        (packages.data.packages.length === 0 ? (
          <Empty />
        ) : (
          <Table
            head={[
              t('packages.nameAr'),
              t('packages.price'),
              t('packages.limit'),
              t('packages.days'),
              t('packages.onSale'),
              '',
            ]}
          >
            {packages.data.packages.map((p) => (
              <Row key={p.id}>
                <Cell>
                  <div className="font-medium">{p.nameAr}</div>
                  {p.nameEn && <div className="text-micro text-ink-faint">{p.nameEn}</div>}
                </Cell>
                <Cell className="tabular">{money(p.priceMinor, p.currency)}</Cell>
                <Cell>
                  <div>{p.limit}</div>
                  <div className="text-micro text-ink-faint tabular" dir="ltr">
                    {num(Math.round(p.uploadBps / 1_000_000))}↑ /{' '}
                    {num(Math.round(p.downloadBps / 1_000_000))}↓ Mbps
                  </div>
                </Cell>
                <Cell className="tabular">{num(p.validityDays)}</Cell>
                <Cell>
                  <Pill tone={p.isActive ? 'success' : 'neutral'}>
                    {p.isActive ? t('common.yes') : t('common.no')}
                  </Pill>
                </Cell>
                <Cell>
                  <div className="flex gap-1">
                    {can('packages.write') && (
                      <Button
                        variant="ghost"
                        compact
                        onClick={() => {
                          setRepricing(p);
                          // Shown in riyals, which is what a person says out
                          // loud; the wire carries minor units.
                          setNewPrice(String(p.priceMinor / 100));
                        }}
                      >
                        <Pencil className="size-3.5" />
                        {t('packages.editPrice')}
                      </Button>
                    )}
                    {p.isActive && can('packages.retire') && (
                      <Button variant="ghost" compact onClick={() => setRetiring(p)}>
                        <Archive className="size-3.5" />
                        {t('packages.retire')}
                      </Button>
                    )}
                  </div>
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('packages.new')}
        onSubmit={async (reason) => {
          await add.mutateAsync({
            input: {
              nameAr: form.nameAr,
              nameEn: form.nameEn || undefined,
              priceMinor: Number(form.priceMinor),
              validityDays: Number(form.validityDays),
              uploadBps: Math.round(Number(form.upMbps) * 1_000_000),
              downloadBps: Math.round(Number(form.downMbps) * 1_000_000),
              region: form.region || undefined,

              // Absent, not zero. Zero is a real limit the database refuses,
              // and nil means unlimited — they are different answers, and this
              // is where a person types the difference.
              dataLimitBytes: form.dataGb ? Math.round(Number(form.dataGb) * GB) : undefined,
              timeLimitSeconds: form.hours ? Math.round(Number(form.hours) * 3600) : undefined,
              idleTimeoutSeconds: form.idleMinutes ? Number(form.idleMinutes) * 60 : undefined,
              sessionTimeoutSeconds: form.sessionMinutes
                ? Number(form.sessionMinutes) * 60
                : undefined,
            },
            reason,
          });
          setForm({
            nameAr: '',
            nameEn: '',
            priceMinor: '',
            validityDays: '',
            dataGb: '',
            hours: '',
            upMbps: '2',
            downMbps: '4',
            region: '',
            idleMinutes: '',
            sessionMinutes: '',
          });
        }}
      >
        <Field label={t('packages.nameAr')} hint={t('packages.nameArHint')} required>
          <Input
            dir="rtl"
            value={form.nameAr}
            onChange={(e) => setForm({ ...form, nameAr: e.target.value })}
            required
          />
        </Field>

        <Field label={t('packages.nameEn')}>
          <Input
            dir="ltr"
            value={form.nameEn}
            onChange={(e) => setForm({ ...form, nameEn: e.target.value })}
          />
        </Field>

        <div className="grid grid-cols-2 gap-4">
          <Field label={t('packages.price')} hint={t('packages.priceHint')} required>
            <Input
              dir="ltr"
              inputMode="numeric"
              value={form.priceMinor}
              onChange={(e) => setForm({ ...form, priceMinor: e.target.value })}
              required
            />
          </Field>

          <Field label={t('packages.days')} hint={t('packages.daysHint')} required>
            <Input
              dir="ltr"
              inputMode="numeric"
              value={form.validityDays}
              onChange={(e) => setForm({ ...form, validityDays: e.target.value })}
              required
            />
          </Field>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <Field label={t('packages.data')} hint={t('packages.dataHint')}>
            <Input
              dir="ltr"
              inputMode="decimal"
              placeholder={t('packages.unlimited')}
              value={form.dataGb}
              onChange={(e) => setForm({ ...form, dataGb: e.target.value })}
            />
          </Field>

          <Field label={t('packages.hours')}>
            <Input
              dir="ltr"
              inputMode="decimal"
              placeholder={t('packages.unlimited')}
              value={form.hours}
              onChange={(e) => setForm({ ...form, hours: e.target.value })}
            />
          </Field>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <Field label={t('packages.up')} hint={t('packages.speedHint')}>
            <Input
              dir="ltr"
              inputMode="decimal"
              value={form.upMbps}
              onChange={(e) => setForm({ ...form, upMbps: e.target.value })}
            />
          </Field>

          <Field label={t('packages.down')}>
            <Input
              dir="ltr"
              inputMode="decimal"
              value={form.downMbps}
              onChange={(e) => setForm({ ...form, downMbps: e.target.value })}
            />
          </Field>
        </div>

        <Field label={t('packages.idle')} hint={t('packages.idleHint')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={form.idleMinutes}
            onChange={(e) => setForm({ ...form, idleMinutes: e.target.value })}
          />
        </Field>

        <Field label={t('packages.session')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={form.sessionMinutes}
            onChange={(e) => setForm({ ...form, sessionMinutes: e.target.value })}
          />
        </Field>

        <Field label={t('packages.region')}>
          <Select value={form.region} onChange={(e) => setForm({ ...form, region: e.target.value })}>
            <option value="">{t('common.all')}</option>
            <option value="sanaa">sanaa</option>
            <option value="aden">aden</option>
          </Select>
        </Field>
      </FormDialog>

      <FormDialog
        open={repricing !== null}
        onOpenChange={(open) => !open && setRepricing(null)}
        title={`${t('packages.editPrice')} — ${repricing?.nameAr ?? ""}`}
        description={t('packages.editPriceNote')}
        submitLabel={t('common.save')}
        onSubmit={async (reason) => {
          if (!repricing) return;

          const riyals = Number(newPrice);
          if (!Number.isFinite(riyals) || riyals <= 0) {
            throw new Error(t('packages.priceInvalid'));
          }

          await reprice.mutateAsync({
            id: repricing.id,
            priceMinor: Math.round(riyals * 100),
            reason,
          });
          setRepricing(null);
        }}
      >
        {/* Riyals, NOT minor units.
            The create form above asks for minor units and its hint says to
            multiply by 100 — which is how a package ended up on sale at
            1,500 YER for a gigabyte. This field takes the number a person
            says out loud and multiplies for them, so the two must never
            share a label. */}
        <Field
          label={t('packages.priceRiyals')}
          hint={t('packages.priceRiyalsHint')}
          required
        >
          <Input
            dir="ltr"
            inputMode="decimal"
            value={newPrice}
            onChange={(e) => setNewPrice(e.target.value)}
            required
          />
        </Field>
      </FormDialog>

      <FormDialog
        open={retiring !== null}
        onOpenChange={(open) => !open && setRetiring(null)}
        title={t('packages.retire')}
        description={t('packages.retireNote')}
        submitLabel={t('packages.retire')}
        onSubmit={async (reason) => {
          if (!retiring) return;
          await retire.mutateAsync({ id: retiring.id, reason });
          setRetiring(null);
        }}
      >
        <p className="text-caption text-ink">{retiring?.nameAr}</p>
      </FormDialog>
    </>
  );
}
