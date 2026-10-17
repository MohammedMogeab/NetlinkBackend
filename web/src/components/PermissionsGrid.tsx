import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Check, RotateCcw } from 'lucide-react';

import { api, type PermissionInfo, type PermissionTier } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Button, Empty, ErrorNote, Loading, Pill } from './ui';

/**
 * What one staff member may see and do.
 *
 * ─── Why a grid and not a list of checkboxes ─────────────────────────────
 *
 * The first version was a flat list grouped by area. It was readable and
 * answered the wrong question: an admin does not think "which of these
 * nineteen keys", they think "may Ahmed touch the routers, and may he change
 * them". Areas down the side and read / change / danger across the top is
 * that question, drawn.
 *
 * ─── Why the columns come from the server ────────────────────────────────
 *
 * Each permission carries its own area and tier, so this file never parses a
 * key. A dashboard that split on the dot would put `notifications.send` in a
 * column called "send" and the grid would gain a column every time somebody
 * named a key slightly differently.
 *
 * ─── Why there is no delete column ───────────────────────────────────────
 *
 * Because nothing in /v1/admin deletes a row, and a column that grants
 * nothing is worse than a missing one — it reads as a decision somebody made.
 * A package is retired, not deleted, because a card was bought from it. So
 * the third column is the destructive thing that does exist.
 */

const TIERS: PermissionTier[] = ['read', 'write', 'danger'];

export function PermissionsGrid({ userId, role }: { userId: string; role: string }) {
  const { t } = useI18n();
  const queries = useQueryClient();

  const [chosen, setChosen] = useState<Set<string> | null>(null);
  const [saved, setSaved] = useState(false);

  const isStaff = role === 'staff';

  const catalogue = useQuery({
    queryKey: ['permissions', 'catalogue'],
    queryFn: () => api.permissions.catalogue(),
    enabled: isStaff,
  });

  const current = useQuery({
    queryKey: ['permissions', userId],
    queryFn: () => api.customers.permissions(userId),
    enabled: isStaff,
  });

  // Seeded from the server once, then owned by this component — otherwise a
  // refetch would throw away boxes the admin had just ticked.
  useEffect(() => {
    if (current.data && chosen === null) setChosen(new Set(current.data.permissions));
  }, [current.data, chosen]);

  const save = useMutation({
    mutationFn: (permissions: string[]) =>
      api.customers.setPermissions(userId, permissions, 'changed from the team page'),
    onSuccess: (res) => {
      setChosen(new Set(res.permissions));
      setSaved(true);
      void queries.invalidateQueries({ queryKey: ['permissions', userId] });
    },
  });

  // Rows in the order the server listed them, which is the order of the
  // sidebar. Built before the early returns so the hook count never changes.
  const areas = useMemo(() => {
    const out = new Map<string, Partial<Record<PermissionTier, PermissionInfo>>>();
    for (const p of catalogue.data ?? []) {
      const row = out.get(p.area) ?? {};
      row[p.tier] = p;
      out.set(p.area, row);
    }
    return [...out];
  }, [catalogue.data]);

  /*
    An admin holds no rows, by design — they pass every check by role. Showing
    them an empty grid would read as "this person may do nothing", which is
    the exact opposite of the truth, so the grid is replaced by the sentence.
  */
  if (role === 'admin') {
    return (
      <Section title={t('perm.title')}>
        <div className="rounded-lg bg-surface p-3 text-caption">
          <div className="font-medium">{t('perm.adminAll')}</div>
          <p className="mt-1 text-micro text-ink-muted">{t('perm.adminWhy')}</p>
        </div>
      </Section>
    );
  }

  if (!isStaff) {
    return (
      <Section title={t('perm.title')}>
        <Empty>{t('perm.staffOnly')}</Empty>
      </Section>
    );
  }

  if (catalogue.isPending || current.isPending || chosen === null) {
    return (
      <Section title={t('perm.title')}>
        <Loading />
      </Section>
    );
  }
  if (catalogue.error) return <Section title={t('perm.title')}><ErrorNote error={catalogue.error} /></Section>;
  if (current.error) return <Section title={t('perm.title')}><ErrorNote error={current.error} /></Section>;

  const held = new Set(current.data.permissions);
  const changed =
    chosen.size !== held.size || [...chosen].some((k) => !held.has(k));

  // Ticking "change" without "see" produces somebody who may edit a screen
  // they cannot open. The server would allow it; it is simply never what
  // anybody means, so the read key comes along.
  const toggleWithRead = (p: PermissionInfo, row: Partial<Record<PermissionTier, PermissionInfo>>) => {
    setSaved(false);
    setChosen((prev) => {
      const next = new Set(prev);
      if (next.has(p.key)) {
        next.delete(p.key);
      } else {
        next.add(p.key);
        if (p.tier !== 'read' && row.read) next.add(row.read.key);
      }
      return next;
    });
  };

  // And the reverse: unticking "see" takes the rest of the row with it,
  // rather than leaving grants that can never be exercised.
  const clearRow = (row: Partial<Record<PermissionTier, PermissionInfo>>) => {
    setSaved(false);
    setChosen((prev) => {
      const next = new Set(prev);
      for (const tier of TIERS) {
        const p = row[tier];
        if (p) next.delete(p.key);
      }
      return next;
    });
  };

  const applyPreset = (keys: string[]) => {
    setSaved(false);
    setChosen(new Set(keys));
  };

  const dangerHeld = (catalogue.data ?? []).filter(
    (p) => p.tier === 'danger' && chosen.has(p.key),
  );

  return (
    <Section title={t('perm.title')} subtitle={t('perm.subtitle')}>
      {/*
        Presets, because the common case is "this person answers support" and
        clicking nineteen boxes to say so is how an admin ends up ticking
        everything instead. Each one REPLACES the set, which is what the
        labels say — a preset that merged would quietly keep whatever was
        there before.
      */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <span className="text-micro text-ink-muted">{t('perm.presets')}</span>
        {presets(catalogue.data ?? []).map((preset) => (
          <Button
            key={preset.id}
            compact
            onClick={() => applyPreset(preset.keys)}
            title={preset.keys.join(' · ')}
          >
            {t(`perm.preset.${preset.id}`)}
          </Button>
        ))}
        <Button compact onClick={() => applyPreset([])}>
          <RotateCcw className="size-3.5" />
          {t('perm.clearAll')}
        </Button>
      </div>

      <div className="overflow-x-auto">
        <table className="w-full min-w-[30rem] text-caption">
          <thead>
            <tr className="text-micro text-ink-muted">
              <th className="p-2 text-start font-medium">{t('perm.area')}</th>
              <th className="p-2 font-medium">{t('perm.tier.read')}</th>
              <th className="p-2 font-medium">{t('perm.tier.write')}</th>
              <th className="p-2 font-medium">
                <span className="inline-flex items-center gap-1">
                  <AlertTriangle className="size-3.5 text-warning" />
                  {t('perm.tier.danger')}
                </span>
              </th>
            </tr>
          </thead>
          <tbody>
            {areas.map(([area, row]) => {
              const any = TIERS.some((tier) => row[tier] && chosen.has(row[tier]!.key));
              return (
                <tr key={area} className="border-t border-[var(--border-subtle)]">
                  {/* A button only while there is something to clear. A
                      control that looks pressable and does nothing on half
                      the rows teaches people not to trust the other half. */}
                  <td className="p-2 font-medium">
                    {any ? (
                      <button
                        type="button"
                        className="text-start hover:underline"
                        onClick={() => clearRow(row)}
                        title={t('perm.clearRow')}
                      >
                        {t(`nav.${area}`)}
                      </button>
                    ) : (
                      t(`nav.${area}`)
                    )}
                  </td>
                  {TIERS.map((tier) => {
                    const p = row[tier];
                    return (
                      <td key={tier} className="p-2 text-center">
                        {p ? (
                          <label
                            className="inline-flex cursor-pointer items-center justify-center"
                            title={`${p.key} — ${p.description}`}
                          >
                            <input
                              type="checkbox"
                              className="size-4"
                              checked={chosen.has(p.key)}
                              onChange={() => toggleWithRead(p, row)}
                            />
                            <span className="sr-only">{p.key}</span>
                          </label>
                        ) : (
                          // An em-dash, not an unticked box. There is no such
                          // route, so a box here would be one an admin could
                          // tick that grants nothing.
                          <span className="text-ink-muted">—</span>
                        )}
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      {/*
        Spelled out in full, every time, for the ones that are ticked.

        A checkbox under a column headed "danger" does not say that retiring a
        package removes it from the app for every customer at once. The
        description does, and the person doing the granting is the one who
        needs to read it — so it is on the page rather than behind a hover
        that a touchscreen never fires.
      */}
      {dangerHeld.length > 0 && (
        <div className="mt-3 rounded-lg border border-warning/30 bg-surface p-3">
          <div className="mb-2 flex items-center gap-2 text-micro font-semibold">
            <AlertTriangle className="size-4 text-warning" />
            {t('perm.dangerGranted')}
          </div>
          <ul className="space-y-1.5">
            {dangerHeld.map((p) => (
              <li key={p.key} className="text-micro text-ink-muted">
                <span className="font-mono text-ink">{p.key}</span> — {p.description}
              </li>
            ))}
          </ul>
        </div>
      )}

      {save.error ? <ErrorNote error={save.error} /> : null}

      <div className="mt-4 flex flex-wrap items-center gap-3">
        <Button
          variant="primary"
          compact
          disabled={save.isPending || !changed}
          onClick={() => save.mutate([...chosen])}
        >
          {t('perm.save')}
        </Button>

        {changed ? (
          <>
            <Pill tone="warning">{t('perm.unsaved')}</Pill>
            <button
              type="button"
              className="text-micro text-ink-muted hover:underline"
              onClick={() => {
                setChosen(new Set(held));
                setSaved(false);
              }}
            >
              {t('perm.discard')}
            </button>
          </>
        ) : null}

        {saved && !changed ? (
          <span className="inline-flex items-center gap-1 text-micro text-success">
            <Check className="size-4" />
            {t('perm.savedNote')}
          </span>
        ) : null}

        <span className="text-micro text-ink-muted">
          {t('perm.count')
            .replace('{n}', String(chosen.size))
            .replace('{total}', String((catalogue.data ?? []).length))}
        </span>
      </div>
    </Section>
  );
}

function Section({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle?: string;
  children: React.ReactNode;
}) {
  return (
    <section className="mt-8">
      <h2 className="mb-1 text-caption font-semibold">{title}</h2>
      {subtitle ? <p className="mb-3 text-micro text-ink-muted">{subtitle}</p> : null}
      {children}
    </section>
  );
}

/**
 * The three jobs people actually have here.
 *
 * Built from the catalogue rather than written as literal key lists, so a new
 * permission cannot leave a preset silently granting less than its label
 * claims. Each preset says which areas and how far, and the keys fall out.
 */
function presets(catalogue: PermissionInfo[]) {
  const keysFor = (areas: string[], tiers: PermissionTier[]) =>
    catalogue
      .filter((p) => areas.includes(p.area) && tiers.includes(p.tier))
      .map((p) => p.key);

  return [
    {
      id: 'support',
      keys: keysFor(['support'], ['read', 'write']).concat(
        keysFor(['customers', 'packages'], ['read']),
      ),
    },
    {
      id: 'field',
      keys: keysFor(['routers', 'sites'], ['read', 'write']).concat(
        keysFor(['operators', 'packages'], ['read']),
      ),
    },
    {
      id: 'finance',
      keys: keysFor(['statements'], ['read', 'write']).concat(
        keysFor(['operators', 'packages'], ['read']),
      ),
    },
  ];
}
