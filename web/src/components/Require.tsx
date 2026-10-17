import type { ReactNode } from 'react';
import { ShieldOff } from 'lucide-react';

import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Card, Loading } from './ui';

/**
 * A screen somebody may not be allowed to open.
 *
 * ─── Why hiding the sidebar entry was not enough ─────────────────────────
 *
 * Addresses get typed, bookmarked, and pasted into chat by a colleague who
 * does have access. Without this the page would mount, fire its queries, and
 * paint a screen full of red error panels — which reads as "the dashboard is
 * broken", not "this one is not yours".
 *
 * ─── Why it names the permission ─────────────────────────────────────────
 *
 * So the person can ask for the right thing. "I need access" starts a
 * conversation; "I need statements.read" ends one. The server already names
 * the missing key in its 403 body for exactly this reason, and the name of a
 * capability is not a secret.
 *
 * ─── What this is not ────────────────────────────────────────────────────
 *
 * It is not the check. Every route is enforced on the server, so deleting
 * this component would make the dashboard rude, not insecure.
 */
export function Require({
  permission,
  adminOnly,
  children,
}: {
  permission?: string;
  adminOnly?: boolean;
  children: ReactNode;
}) {
  const { can, isAdmin, ready } = useAuth();

  // An admin passes everything, as they do on the server. This has to come
  // first: an admin's permission list is filled from the catalogue only once
  // /v1/admin/me has answered, so the checks below would refuse them until it
  // did.
  if (isAdmin) return <>{children}</>;

  if (adminOnly) return <Denied />;

  // Still asking. Showing the refusal here would mean every reload of a page
  // somebody *is* allowed flashes "you do not have access" first.
  if (!ready) return <Loading />;

  if (permission && !can(permission)) return <Denied permission={permission} />;

  return <>{children}</>;
}

function Denied({ permission }: { permission?: string }) {
  const { t } = useI18n();

  return (
    <Card className="mx-auto mt-16 max-w-lg">
      <div className="flex items-start gap-3">
        <ShieldOff className="mt-0.5 size-5 shrink-0 text-ink-faint" />
        <div>
          <p className="text-caption font-medium text-ink">{t('access.denied')}</p>
          <p className="mt-1 text-micro text-ink-muted">{t('access.deniedBody')}</p>
          {permission && (
            <p className="mt-3 text-micro text-ink-faint">
              {t('access.needs').replace('{permission}', '')}
              {/* dir=ltr and monospaced: it is an identifier to be read back
                  to somebody, not a phrase, and Arabic would mirror it. */}
              <span dir="ltr" className="font-mono text-ink-muted">
                {permission}
              </span>
            </p>
          )}
        </div>
      </div>
    </Card>
  );
}
