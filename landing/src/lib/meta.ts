import { useEffect } from 'react';

/**
 * Per-page title, description and link preview.
 *
 * A static build serves one index.html for every route, so without this every
 * page on the site shares the home page's title. That is not only an SEO
 * problem: this link will travel on WhatsApp, and WhatsApp reads these tags.
 * A link to /operators that previews as "رمز واحد. واي فاي في كل اليمن" tells
 * the network owner you sent it to nothing about why you sent it.
 *
 * Crawlers that do not run JavaScript will still see the index.html defaults.
 * That is a real limit of a static SPA and the fix is prerendering, which is
 * worth doing once there are fourteen pages — not now, with two.
 */

const SITE = 'https://netlinks.dev';

function set(selector: string, attr: string, value: string) {
  const el = document.head.querySelector(selector);
  if (el) el.setAttribute(attr, value);
}

export function useMeta(opts: { title: string; description: string; path: string }) {
  const { title, description, path } = opts;

  useEffect(() => {
    document.title = title;
    set('meta[name="description"]', 'content', description);
    set('meta[property="og:title"]', 'content', title);
    set('meta[property="og:description"]', 'content', description);
    set('meta[property="og:url"]', 'content', SITE + path);
    set('link[rel="canonical"]', 'href', SITE + path);
  }, [title, description, path]);
}
