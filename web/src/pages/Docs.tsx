import { useEffect, useMemo, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { marked } from 'marked';
import { ChevronLeft, ChevronRight } from 'lucide-react';

import { useI18n } from '../lib/i18n';
import { Card, Loading } from '../components/ui';

/**
 * The team guide, inside the dashboard.
 *
 * ─── Why it lives here and not on its own site ───────────────────────────
 *
 * The people reading it are already signed in, and it describes the exact
 * screens they are looking at. A separate site would need another vhost,
 * another certificate and another deploy path — and would drift from the app,
 * because it would ship separately.
 *
 * ─── Why the bundle does not grow ────────────────────────────────────────
 *
 * This module is loaded with React.lazy from App.tsx, and the markdown is
 * pulled in with import.meta.glob, so both the pages and `marked` land in a
 * chunk nobody downloads until they open the guide. The dashboard itself is
 * unchanged in size.
 *
 * ─── Why raw HTML is not a worry ─────────────────────────────────────────
 *
 * The only content here is the markdown in src/docs, written by us and
 * reviewed like any other file. Nothing user-supplied is ever rendered, so
 * this is not the sanitisation problem it would be in a comment box.
 */

// eager: false, so each page is fetched when it is opened rather than all of
// them at once. The Arabic and English sets are separate globs because Vite
// needs a literal path to analyse.
const AR = import.meta.glob('../docs/ar/*.md', { query: '?raw', import: 'default' });
const EN = import.meta.glob('../docs/en/*.md', { query: '?raw', import: 'default' });

/** Page is one entry in the guide. */
interface Page {
  /** The url slug: `routers` from `04-routers.md`. */
  slug: string;
  /** The numeric prefix decides the order, and never appears in a url. */
  order: number;
  load: () => Promise<unknown>;
}

function pagesFor(lang: string): Page[] {
  const set = lang === 'en' ? EN : AR;

  return Object.entries(set)
    .map(([path, load]) => {
      // ../docs/ar/04-routers.md -> 04-routers
      const file = path.split('/').pop()!.replace(/\.md$/, '');
      const [num, ...rest] = file.split('-');
      return { slug: rest.join('-'), order: Number(num), load };
    })
    .sort((a, b) => a.order - b.order);
}

/** titleOf reads the first `# heading` rather than keeping a separate list.
 *
 * Two lists of titles is two lists to forget to update. */
function titleOf(markdown: string): string {
  const line = markdown.split('\n').find((l) => l.startsWith('# '));
  return line ? line.slice(2).trim() : '';
}

/** The contents page. */
export function DocsIndex() {
  const { lang, t } = useI18n();
  const pages = useMemo(() => pagesFor(lang), [lang]);
  const [titles, setTitles] = useState<Record<string, string>>({});

  useEffect(() => {
    let live = true;
    // Only the titles are needed here, but a markdown file is a few kilobytes
    // and there are eight of them. Fetching all of them for the contents page
    // is cheaper than maintaining a second list of titles by hand.
    Promise.all(
      pages.map(async (p) => [p.slug, titleOf((await p.load()) as string)] as const),
    ).then((pairs) => {
      if (live) setTitles(Object.fromEntries(pairs));
    });
    return () => {
      live = false;
    };
  }, [pages]);

  return (
    <>
      <h1 className="mb-2 text-h1 font-bold text-ink">{t('docs.title')}</h1>
      <p className="mb-8 text-caption text-ink-muted">{t('docs.subtitle')}</p>

      <div className="grid gap-4 sm:grid-cols-2">
        {pages.map((p, i) => (
          <Link key={p.slug} to={`/docs/${p.slug}`} className="group">
            <Card className="h-full transition-colors group-hover:border-flame/40">
              <div className="mb-1 text-micro text-ink-faint tabular">
                {String(i + 1).padStart(2, '0')}
              </div>
              <div className="text-h3 font-semibold text-ink group-hover:text-flame">
                {titles[p.slug] ?? '…'}
              </div>
            </Card>
          </Link>
        ))}
      </div>
    </>
  );
}

/** One page of the guide. */
export function DocsPage() {
  const { slug = '' } = useParams();
  const { lang, t } = useI18n();

  const pages = useMemo(() => pagesFor(lang), [lang]);
  const index = pages.findIndex((p) => p.slug === slug);
  const page = index >= 0 ? pages[index] : undefined;

  const [html, setHtml] = useState<string | null>(null);

  useEffect(() => {
    if (!page) {
      setHtml(null);
      return;
    }
    let live = true;
    setHtml(null);
    page.load().then((md) => {
      if (live) setHtml(marked.parse(md as string, { async: false }) as string);
    });
    return () => {
      live = false;
    };
  }, [page]);

  if (!page) {
    return (
      <Card>
        <p className="text-caption text-ink-muted">{t('docs.missing')}</p>
        <Link to="/docs" className="mt-3 inline-block text-caption text-flame hover:underline">
          {t('docs.back')}
        </Link>
      </Card>
    );
  }

  // Previous and next follow reading order, and swap sides under RTL — the
  // icons are chosen by direction rather than by name for that reason.
  const prev = index > 0 ? pages[index - 1] : undefined;
  const next = index < pages.length - 1 ? pages[index + 1] : undefined;
  const Back = lang === 'en' ? ChevronLeft : ChevronRight;
  const Fwd = lang === 'en' ? ChevronRight : ChevronLeft;

  return (
    <>
      <Link
        to="/docs"
        className="mb-6 inline-flex items-center gap-1.5 text-micro text-ink-muted transition-colors hover:text-flame"
      >
        <Back className="size-3.5" />
        {t('docs.back')}
      </Link>

      {html === null ? <Loading /> : <article className="doc" dangerouslySetInnerHTML={{ __html: html }} />}

      <nav className="mt-12 flex items-center justify-between gap-4 border-t border-[var(--border-subtle)] pt-6">
        {prev ? (
          <Link
            to={`/docs/${prev.slug}`}
            className="inline-flex items-center gap-1.5 text-caption text-ink-muted transition-colors hover:text-flame"
          >
            <Back className="size-4" />
            {t('docs.previous')}
          </Link>
        ) : (
          <span />
        )}

        {next ? (
          <Link
            to={`/docs/${next.slug}`}
            className="inline-flex items-center gap-1.5 text-caption text-ink-muted transition-colors hover:text-flame"
          >
            {t('docs.next')}
            <Fwd className="size-4" />
          </Link>
        ) : (
          <span />
        )}
      </nav>
    </>
  );
}
