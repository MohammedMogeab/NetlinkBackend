import { Fragment, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus, Check, ChevronDown, ChevronLeft } from 'lucide-react';

import { api, type CustomerRow } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Button,
  Card,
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
  ShortId,
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';
import { PermissionsGrid } from '../components/PermissionsGrid';

/**
 * The team, and what each of them may do.
 *
 * ─── Why this page used to be empty ──────────────────────────────────────
 *
 * It said so, in English, on an Arabic page: "the API has no endpoint that
 * lists team accounts, only one that creates them." That was true. GET
 * /v1/admin/staff does not exist and still does not.
 *
 * What changed is that GET /v1/admin/users?role=staff does — it was built for
 * the Customers screen, and a staff member is a user. So the list this page
 * always wanted had existed since the day Customers shipped, one query
 * parameter away, while the page went on apologising.
 *
 * ─── Why the permissions grid is here and not only on the customer page ──
 *
 * Because this is where somebody looks. The first version put it on
 * /customers/:id — correct, in that permissions belong to a person and that is
 * the page about a person, and useless, in that nobody hunting for staff
 * permissions thinks to filter the customer list by role.
 *
 * It is one component used in both places, expanded inline here so that
 * granting does not cost a navigation away from the list you are working down.
 */
export function Staff() {
  const { t, num } = useI18n();
  const queries = useQueryClient();

  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const [made, setMade] = useState<{ id: string; role: string; name: string } | null>(null);
  const [form, setForm] = useState({
    fullName: '',
    phone: '',
    password: '',
    role: 'staff' as 'staff' | 'admin',
  });

  // Two queries, because the role filter is an exact match on one value and
  // widening it server-side would mean a list endpoint that takes a set — more
  // API surface than a ten-person team is worth.
  const staff = useQuery({
    queryKey: ['customers', 'team', 'staff'],
    queryFn: () => api.customers.list({ role: 'staff', limit: 200 }),
  });
  const admins = useQuery({
    queryKey: ['customers', 'team', 'admin'],
    queryFn: () => api.customers.list({ role: 'admin', limit: 200 }),
  });

  // Only for the "9 of 19" denominator. The grid fetches it too, and react-query
  // hands both the same cached answer.
  const catalogue = useQuery({
    queryKey: ['permissions', 'catalogue'],
    queryFn: () => api.permissions.catalogue(),
  });

  const add = useMutation({
    mutationFn: ({
      input,
      reason,
    }: {
      input: Parameters<typeof api.staff.create>[0];
      reason: string;
    }) => api.staff.create(input, reason),
    onSuccess: (result, vars) => {
      setMade({ id: result.id, role: result.role, name: vars.input.fullName });

      // So the person appears in the list immediately — otherwise you create an
      // account, look at the table, and it is not there.
      void queries.invalidateQueries({ queryKey: ['customers'] });

      // And their permissions open straight away: a new staff account starts
      // holding nothing, so creating one is half the job. Leaving it closed is
      // how somebody is hired on Sunday and cannot open a single screen.
      if (result.role === 'staff') setOpen(result.id);
    },
  });

  const total = catalogue.data?.length ?? 0;
  const pending = staff.isPending || admins.isPending;
  const error = staff.error ?? admins.error;

  // Admins first: on a team this size, "who can do everything" is asked more
  // often than any other question about it.
  const team: CustomerRow[] = [...(admins.data?.items ?? []), ...(staff.data?.items ?? [])];

  return (
    <>
      <PageHeader
        title={t('staff.title')}
        subtitle={t('staff.subtitle')}
        action={
          <Button variant="primary" compact onClick={() => setCreating(true)}>
            <Plus className="size-4" />
            {t('staff.new')}
          </Button>
        }
      />

      {/*
        The old version of this card listed the screens each role reached, as a
        fixed pair of lists. That stopped being true with migration 30: two staff
        members now see different sidebars. Left as it was, it would have been
        the most confidently wrong sentence on the page.
      */}
      <Card className="mb-6">
        <h2 className="mb-3 text-h3 font-semibold">{t('team.roleFloor')}</h2>
        <dl className="space-y-3 text-caption">
          <div className="flex gap-4">
            <dt className="w-20 shrink-0 font-medium text-flame">{t('role.staff')}</dt>
            <dd className="text-ink-muted">{t('team.roleStaff')}</dd>
          </div>
          <div className="flex gap-4">
            <dt className="w-20 shrink-0 font-medium text-flame">{t('role.admin')}</dt>
            <dd className="text-ink-muted">{t('team.roleAdmin')}</dd>
          </div>
        </dl>
      </Card>

      {made && (
        <Card className="mb-6 border-success/30 bg-[var(--tint-success)]">
          <div className="flex items-start gap-3">
            <Check className="mt-0.5 size-5 shrink-0 text-success" />
            <div>
              <p className="text-caption font-medium text-ink">
                {made.name} — {made.role === 'admin' ? t('role.admin') : t('role.staff')}
              </p>
              <p className="mt-1 text-micro text-ink-muted">{t('staff.passwordNote')}</p>
              <div className="mt-2">
                <ShortId id={made.id} />
              </div>
            </div>
          </div>
        </Card>
      )}

      {pending ? (
        <Loading />
      ) : error ? (
        <ErrorNote
          error={error}
          onRetry={() => {
            void staff.refetch();
            void admins.refetch();
          }}
        />
      ) : team.length === 0 ? (
        <Empty>{t('team.nobody')}</Empty>
      ) : (
        <Table head={[t('team.member'), t('team.role'), t('team.granted'), '']}>
          {team.map((person) => {
            const isOpen = open === person.id;
            const isAdmin = person.role === 'admin';

            return (
              /*
                A fragment holding two rows, not one row containing another.
                A <tr> nested inside a <tr> is invalid, and the browser does
                not complain — it hoists it out, so the grid would render
                above the table instead of under the person it belongs to.
              */
              <Fragment key={person.id}>
                <Row>
                  <Cell>
                    <div className="font-medium">{person.fullName}</div>
                    {/* dir=ltr: a phone number is an identifier, and mirroring
                        it in Arabic shows a different string from the one it
                        was typed as. */}
                    <div dir="ltr" className="text-micro text-ink-muted">
                      {person.phone}
                    </div>
                  </Cell>

                  <Cell>
                    <Pill tone={isAdmin ? 'brand' : 'neutral'}>
                      {isAdmin ? t('role.admin') : t('role.staff')}
                    </Pill>
                  </Cell>

                  <Cell>
                    {isAdmin ? (
                      /* Not "0 of 19". An admin holds no rows and may do
                         everything, so the count is the one number on this
                         page that would be read backwards. */
                      <span className="text-ink-muted">{t('team.allPermissions')}</span>
                    ) : (
                      <span className={person.permissions === 0 ? 'text-warning' : undefined}>
                        {t('team.permissionsHeld')
                          .replace('{n}', num(person.permissions))
                          .replace('{total}', num(total))}
                      </span>
                    )}
                  </Cell>

                  <Cell>
                    <Button compact onClick={() => setOpen(isOpen ? null : person.id)}>
                      {isOpen ? (
                        <ChevronDown className="size-4" />
                      ) : (
                        <ChevronLeft className="size-4 rtl:rotate-180" />
                      )}
                      {t('team.open')}
                    </Button>
                  </Cell>
                </Row>

                {isOpen && (
                  <tr className="border-b border-[var(--border-subtle)] last:border-0">
                    <td colSpan={4} className="bg-base px-4 pb-6">
                      <PermissionsGrid userId={person.id} role={person.role} />
                    </td>
                  </tr>
                )}
              </Fragment>
            );
          })}
        </Table>
      )}

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('staff.new')}
        description={t('staff.passwordNote')}
        onSubmit={async (reason) => {
          await add.mutateAsync({ input: form, reason });
          setForm({ fullName: '', phone: '', password: '', role: 'staff' });
        }}
      >
        <Field label={t('staff.fullName')} required>
          <Input
            value={form.fullName}
            onChange={(e) => setForm({ ...form, fullName: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.phone')} required>
          <Input
            dir="ltr"
            type="tel"
            placeholder="+967771234567"
            value={form.phone}
            onChange={(e) => setForm({ ...form, phone: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.password')} required>
          <Input
            dir="ltr"
            type="password"
            autoComplete="new-password"
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.role')} hint={t('team.roleStaff')} required>
          <Select
            value={form.role}
            onChange={(e) => setForm({ ...form, role: e.target.value as 'staff' | 'admin' })}
          >
            <option value="staff">{t('role.staff')}</option>
            <option value="admin">{t('role.admin')}</option>
          </Select>
        </Field>
      </FormDialog>
    </>
  );
}
