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

  /*
    Everything about a package except its price.

    The comment above explains why repricing had to exist. The same was true
    of every other field and for longer: a package created with a ten-minute
    re-login interval kept it for six weeks, because the dashboard could
    create and retire and nothing in between, and the only way to correct a
    number was somebody running an UPDATE against production by hand.

    Empty means "leave this alone". That is why the fields start blank
    rather than pre-filled with the current values: a form that shows
    everything invites you to save everything, and sending eleven fields to
    change one is how the other ten get overwritten with whatever was on
    screen.
  */
  const [editing, setEditing] = useState<Package | null>(null);
  const [edit, setEdit] = useState({
    nameAr: '',
    nameEn: '',
    validityDays: '',
    dataGb: '',
    hours: '',
    upMbps: '',
    downMbps: '',
    sessionMinutes: '',
    idleMinutes: '',
  });

  /*
    Removing a limit is its own switch.

    A blank box cannot mean both "leave this alone" and "make it unlimited",
    and guessing between those two is how a package silently loses its cap.
    Typing 0 does not work either: zero is a real limit the database refuses,
    which is the trap the create form's own hint warns about.
  */
  const [clear, setClear] = useState({
    data: false,
    time: false,
    session: false,
    idle: false,
  });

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

  const update = useMutation({
    mutationFn: ({
      id,
      input,
      reason,
    }: {
      id: string;
      input: Parameters<typeof api.packages.update>[1];
      reason: string;
    }) => api.packages.update(id, input, reason),
    onSuccess: () => {
      void queries.invalidateQueries({ queryKey: ['packages'] });
      // Same reason as repricing: the custom-package card prices against
      // these, so a limit moving can change what it quotes.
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
                    {p.isActive && can('packages.write') && (
                      <Button
                        variant="ghost"
                        compact
                        onClick={() => {
                          setEditing(p);
                          setEdit({
                            nameAr: '',
                            nameEn: '',
                            validityDays: '',
                            dataGb: '',
                            hours: '',
                            upMbps: '',
                            downMbps: '',
                            sessionMinutes: '',
                            idleMinutes: '',
                          });
                          setClear({ data: false, time: false, session: false, idle: false });
                        }}
                      >
                        <Pencil className="size-3.5" />
                        {t('packages.edit')}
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
        open={editing !== null}
        onOpenChange={(open) => !open && setEditing(null)}
        title={`${t('packages.edit')} — ${editing?.nameAr ?? ''}`}
        description={t('packages.editNote')}
        submitLabel={t('common.save')}
        onSubmit={async (reason) => {
          if (!editing) return;

          // Only what was typed. An untouched field is not sent at all, so
          // the server leaves that column as it was — which is the whole
          // difference between editing a package and overwriting it.
          const input: Parameters<typeof api.packages.update>[1] = {};
          const num = (v: string) => (v.trim() === '' ? undefined : Number(v));

          if (edit.nameAr.trim()) input.nameAr = edit.nameAr.trim();
          if (edit.nameEn.trim()) input.nameEn = edit.nameEn.trim();

          const days = num(edit.validityDays);
          if (days !== undefined) input.validityDays = days;

          const up = num(edit.upMbps);
          if (up !== undefined) input.uploadBps = Math.round(up * 1_000_000);

          const down = num(edit.downMbps);
          if (down !== undefined) input.downloadBps = Math.round(down * 1_000_000);

          // Value or removal, never both. The switch wins nothing by being
          // clever here: if somebody ticks "remove" and also types a number,
          // that is a contradiction and they should see it rather than have
          // one silently chosen for them.
          const pair = <K extends keyof typeof input>(
            key: K,
            cleared: boolean,
            typed: number | undefined,
            scale: number,
            label: string,
          ) => {
            if (cleared && typed !== undefined) {
              throw new Error(`${label}: ${t('packages.bothGiven')}`);
            }
            if (cleared) (input[key] as unknown) = null;
            else if (typed !== undefined) (input[key] as unknown) = Math.round(typed * scale);
          };

          pair('dataLimitBytes', clear.data, num(edit.dataGb), 1_000_000_000, t('packages.data'));
          pair('timeLimitSeconds', clear.time, num(edit.hours), 3600, t('packages.hours'));
          pair('sessionTimeoutSeconds', clear.session, num(edit.sessionMinutes), 60, t('packages.session'));
          pair('idleTimeoutSeconds', clear.idle, num(edit.idleMinutes), 60, t('packages.idle'));

          if (Object.keys(input).length === 0) {
            throw new Error(t('packages.nothingToChange'));
          }

          await update.mutateAsync({ id: editing.id, input, reason });
          setEditing(null);
        }}
      >
        <p className="text-micro text-ink-faint">{t('packages.blankKeeps')}</p>

        <Field label={t('packages.nameAr')}>
          <Input value={edit.nameAr} onChange={(e) => setEdit({ ...edit, nameAr: e.target.value })} />
        </Field>
        <Field label={t('packages.nameEn')}>
          <Input value={edit.nameEn} onChange={(e) => setEdit({ ...edit, nameEn: e.target.value })} />
        </Field>

        <Field label={t('packages.days')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={edit.validityDays}
            onChange={(e) => setEdit({ ...edit, validityDays: e.target.value })}
          />
        </Field>

        <Field label={t('packages.data')}>
          <Input
            dir="ltr"
            inputMode="decimal"
            disabled={clear.data}
            value={edit.dataGb}
            onChange={(e) => setEdit({ ...edit, dataGb: e.target.value })}
          />
          <label className="mt-1 flex items-center gap-2 text-micro text-ink-faint">
            <input
              type="checkbox"
              checked={clear.data}
              onChange={(e) => setClear({ ...clear, data: e.target.checked })}
            />
            {t('packages.removeLimit')}
          </label>
        </Field>

        <Field label={t('packages.hours')}>
          <Input
            dir="ltr"
            inputMode="decimal"
            disabled={clear.time}
            value={edit.hours}
            onChange={(e) => setEdit({ ...edit, hours: e.target.value })}
          />
          <label className="mt-1 flex items-center gap-2 text-micro text-ink-faint">
            <input
              type="checkbox"
              checked={clear.time}
              onChange={(e) => setClear({ ...clear, time: e.target.checked })}
            />
            {t('packages.removeLimit')}
          </label>
        </Field>

        <Field label={t('packages.up')}>
          <Input
            dir="ltr"
            inputMode="decimal"
            value={edit.upMbps}
            onChange={(e) => setEdit({ ...edit, upMbps: e.target.value })}
          />
        </Field>
        <Field label={t('packages.down')}>
          <Input
            dir="ltr"
            inputMode="decimal"
            value={edit.downMbps}
            onChange={(e) => setEdit({ ...edit, downMbps: e.target.value })}
          />
        </Field>

        {/* The two that caused the six weeks. */}
        <Field label={t('packages.session')} hint={t('packages.sessionHint')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            disabled={clear.session}
            value={edit.sessionMinutes}
            onChange={(e) => setEdit({ ...edit, sessionMinutes: e.target.value })}
          />
          <label className="mt-1 flex items-center gap-2 text-micro text-ink-faint">
            <input
              type="checkbox"
              checked={clear.session}
              onChange={(e) => setClear({ ...clear, session: e.target.checked })}
            />
            {t('packages.useDefault')}
          </label>
        </Field>

        <Field label={t('packages.idle')} hint={t('packages.idleHint')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            disabled={clear.idle}
            value={edit.idleMinutes}
            onChange={(e) => setEdit({ ...edit, idleMinutes: e.target.value })}
          />
          <label className="mt-1 flex items-center gap-2 text-micro text-ink-faint">
            <input
              type="checkbox"
              checked={clear.idle}
              onChange={(e) => setClear({ ...clear, idle: e.target.checked })}
            />
            {t('packages.removeLimit')}
          </label>
        </Field>

        <p className="text-micro text-ink-faint">{t('packages.soldCardsKeep')}</p>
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
