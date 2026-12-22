import { basePath } from '@/lib/shared';

/**
 * An image in a page, with the base path applied.
 *
 * ─── Why this exists rather than a plain <img> ───────────────────────────
 *
 * These docs are served at netlinks.dev/docs, so Next is built with
 * basePath: '/docs'. Next rewrites the URLs it generates — links, scripts,
 * stylesheets — but it cannot rewrite a string inside an MDX file. A plain
 * `<img src="/diagrams/x.svg">` therefore asks for netlinks.dev/diagrams/x.svg
 * and gets a 404, which is invisible in a build log and shows up as a blank
 * space on the page.
 *
 * So pages give a path relative to public/, and the prefix is added here, in
 * one place. If the docs ever move to a subdomain and basePath becomes '',
 * nothing in content/ has to change.
 */
export function Figure({
  src,
  alt,
  className = '',
}: {
  /** Path inside public/, with no leading slash: "diagrams/architecture.svg" */
  src: string;
  /** Required. A diagram nobody can see is the one that most needs describing. */
  alt: string;
  className?: string;
}) {
  return (
    <img
      src={`${basePath}/${src.replace(/^\//, '')}`}
      alt={alt}
      loading="lazy"
      className={`my-6 w-full rounded-xl border border-fd-border ${className}`}
    />
  );
}
