import * as Dialog from '@radix-ui/react-dialog';
import { Download, ShieldAlert, X } from 'lucide-react';

import type { Enrolment } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Button, CopyButton } from './ui';

/**
 * The RouterOS script, shown once.
 *
 * ─── This is the most dangerous screen in the dashboard ──────────────────
 *
 * The body of it contains the router's RADIUS shared secret and its WireGuard
 * preshared key, both in the clear. The router needs them, so there is no
 * version of this that does not show them to somebody.
 *
 * What this screen can do is make where they end up a deliberate choice:
 *
 *   - It is generated once and never stored. The API does not keep it and
 *     neither does this. Closing without saving means enrolling again.
 *   - The download is built in the browser from memory and the object URL is
 *     revoked immediately, so it does not linger in the tab's memory waiting
 *     for a script to find it.
 *   - The warning is above the script, not below it. A warning after the thing
 *     it warns about is read after the mistake.
 *
 * It does NOT stop somebody pasting it into a chat group. Nothing can. So the
 * text says that plainly rather than pretending the file is safe because it
 * came from a dashboard.
 */
export function RouterScript({
  enrolment,
  onClose,
}: {
  enrolment: Enrolment;
  onClose: () => void;
}) {
  const { t } = useI18n();

  function download() {
    const blob = new Blob([enrolment.config], { type: 'text/plain' });
    const url = URL.createObjectURL(blob);

    const a = document.createElement('a');
    a.href = url;
    a.download = `netlink-${enrolment.routerId.slice(0, 8)}.rsc`;
    a.click();

    // Immediately. An object URL left alive is a copy of the secrets still
    // reachable from JavaScript for as long as the tab is open.
    URL.revokeObjectURL(url);
  }

  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/80 backdrop-blur-sm" />
        <Dialog.Content className="fixed start-1/2 top-1/2 z-50 flex max-h-[90vh] w-[min(48rem,calc(100vw-2rem))] translate-x-1/2 -translate-y-1/2 flex-col rounded-lg border border-[var(--border-medium)] bg-surface p-6 rtl:-translate-x-1/2">
          <div className="mb-4 flex items-start justify-between gap-4">
            <div>
              <Dialog.Title className="text-h2 font-semibold text-ink">
                {t('routers.script')}
              </Dialog.Title>
              <Dialog.Description className="mt-1 text-caption text-ink-muted">
                {t('routers.scriptNext')}
              </Dialog.Description>
            </div>
            <Dialog.Close
              className="rounded-sm p-1 text-ink-faint hover:text-ink"
              aria-label={t('common.close')}
            >
              <X className="size-5" />
            </Dialog.Close>
          </div>

          {/* Above the script, deliberately. */}
          <div className="mb-4 flex items-start gap-3 rounded-md border border-danger/30 bg-[var(--tint-danger)] p-4">
            <ShieldAlert className="mt-0.5 size-5 shrink-0 text-danger" aria-hidden />
            <p className="text-caption text-ink">{t('routers.scriptWarning')}</p>
          </div>

          <div className="mb-4 grid grid-cols-3 gap-4 rounded-md bg-elevated p-4 text-caption">
            <div>
              <div className="text-micro text-ink-faint">ID</div>
              <div className="flex items-center gap-1">
                <code className="text-micro">{enrolment.routerId.slice(0, 8)}</code>
                <CopyButton value={enrolment.routerId} label="" />
              </div>
            </div>
            <div>
              <div className="text-micro text-ink-faint">{t('routers.address')}</div>
              <code className="text-micro" dir="ltr">
                {enrolment.tunnelIp}
              </code>
            </div>
            <div>
              <div className="text-micro text-ink-faint">{t('routers.revision')}</div>
              <code className="text-micro">{enrolment.revision}</code>
            </div>
          </div>

          <pre
            dir="ltr"
            className="mb-4 flex-1 overflow-auto rounded-md border border-[var(--border-subtle)] bg-base p-4 text-left font-mono text-micro leading-relaxed text-ink-muted"
          >
            {enrolment.config}
          </pre>

          <div className="flex items-center justify-between gap-3">
            <p className="text-micro text-ink-faint">{t('routers.waitMinute')}</p>
            <div className="flex gap-3">
              <CopyButton value={enrolment.config} label={t('common.copy')} />
              <Button variant="primary" compact onClick={download}>
                <Download className="size-4" />
                {t('common.download')}
              </Button>
            </div>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
