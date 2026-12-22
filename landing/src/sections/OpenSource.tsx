import { BookOpen, Code2, Scale } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, IconTile, Lede, Reveal, Section } from '@/components/common';
import { useI18n } from '@/lib/i18n';

/**
 * "Built in the open."
 *
 * ─── Why this is behind a flag ───────────────────────────────────────────
 *
 * This section makes a claim of fact: that the source can be read. It must not
 * render until that is true, because a "View the source" button leading to a
 * 404 is worse than no section at all — it reads as a company saying something
 * it has not done.
 *
 * As of 20 December 2026 both repositories are private, there is no LICENSE
 * file, and the encrypted production secrets are still present in two commits
 * of history. OPEN-SOURCE-PLAN.md lists what has to happen first; the short
 * version is: rotate, split, rewrite history once, add a licence, then flip.
 *
 * Flip the constant below in the same commit that makes the repository public,
 * and not before. The section is written and styled so that is a one-line
 * change rather than a day's work at the moment somebody wants to announce it.
 *
 * ─── Why it is worth having at all ───────────────────────────────────────
 *
 * The rest of this page speaks to customers, shop owners and distributors.
 * This speaks to engineers, who are otherwise given nothing — and in a market
 * where few teams publish anything, a readable codebase with real
 * documentation is the most credible recruiting asset the company has.
 */
export const SOURCE_IS_PUBLIC = false;

/**
 * A local preview, without editing the flag above.
 *
 *   VITE_PREVIEW_OPEN_SOURCE=1 npm run dev
 *
 * Looking at the section used to mean flipping SOURCE_IS_PUBLIC to true, and a
 * flag flipped "just to look" is a flag that gets committed and then deployed
 * by somebody who was not there. Vite only exposes variables that are set at
 * build time, so a production build with nothing set gets `undefined` and the
 * section stays hidden — which is the point.
 */
const PREVIEW = import.meta.env.VITE_PREVIEW_OPEN_SOURCE === '1';

const REPO_URL = 'https://github.com/MohammedMogeab/NetlinkBackend';
const DOCS_URL = 'https://docs.netlinks.dev';

export function OpenSource() {
  const { t } = useI18n();

  if (!SOURCE_IS_PUBLIC && !PREVIEW) return null;

  return (
    <Section id="open-source" className="border-t border-line">
      <Reveal>
        <Eyebrow>{t('oss.eyebrow')}</Eyebrow>
        <Heading>{t('oss.title')}</Heading>
        <Lede>{t('oss.body')}</Lede>

        <div className="mt-9 flex flex-wrap gap-3">
          <Button asChild variant="brand" size="lg">
            <a href={DOCS_URL} target="_blank" rel="noreferrer">
              <BookOpen className="size-4" />
              {t('oss.docs')}
            </a>
          </Button>
          <Button asChild variant="glass" size="lg">
            <a href={REPO_URL} target="_blank" rel="noreferrer">
              <Code2 className="size-4" />
              {t('oss.source')}
            </a>
          </Button>
        </div>

        <div className="mt-12 grid gap-4 sm:grid-cols-3">
          <Card>
            <IconTile>
              <Code2 className="size-5" />
            </IconTile>
            <h3 className="text-lg font-semibold">{t('oss.c1.title')}</h3>
            <p className="mt-2 text-sm leading-relaxed text-ink-muted">{t('oss.c1.body')}</p>
          </Card>

          <Card>
            <IconTile>
              <BookOpen className="size-5" />
            </IconTile>
            <h3 className="text-lg font-semibold">{t('oss.c2.title')}</h3>
            <p className="mt-2 text-sm leading-relaxed text-ink-muted">{t('oss.c2.body')}</p>
          </Card>

          <Card>
            <IconTile>
              <Scale className="size-5" />
            </IconTile>
            <h3 className="text-lg font-semibold">{t('oss.c3.title')}</h3>
            <p className="mt-2 text-sm leading-relaxed text-ink-muted">{t('oss.c3.body')}</p>
          </Card>
        </div>
      </Reveal>
    </Section>
  );
}
