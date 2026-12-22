import { loader } from 'fumadocs-core/source';
import { defineCollections } from 'fumadocs-mdx/macro';
import { z } from 'zod';

/**
 * The engineering blog.
 *
 * A second content collection in the same app as the docs, which is why the
 * blog gets the theme, the search index and the MDX components for free.
 *
 * ─── On the schema ───────────────────────────────────────────────────────
 *
 * Every field below is required except `tag`. A post with no date cannot be
 * ordered, and a post with no author is a claim nobody stands behind — these
 * are engineering posts about a system that handles other people's money, and
 * the name matters.
 *
 * `date` is a string, not z.date(). YAML parses an unquoted 2026-11-30 into a
 * Date in the local timezone, which in Aden is nine hours from where it was
 * written, and a post can appear to be published the day before it was. A
 * string parsed explicitly as UTC does not drift.
 */
export const blogPosts = defineCollections({
  type: 'doc',
  dir: 'content/blog',
  schema: z.object({
    title: z.string(),
    description: z.string(),

    /** ISO date, YYYY-MM-DD. Quoted in the frontmatter so YAML keeps it a string. */
    date: z.string().regex(/^\d{4}-\d{2}-\d{2}$/, 'date must be YYYY-MM-DD, quoted'),

    author: z.string(),
    /** What they do, shown under the name. "Engineer", not a job ladder rung. */
    role: z.string(),

    /** One word for the breadcrumb: Engineering, Product, Field notes. */
    tag: z.string().default('Engineering'),
  }),
});

export const blog = loader({
  source: blogPosts.toFumadocsSource(),
  baseUrl: '/blog',
});

/** Newest first. The only order a blog index is ever read in. */
export function allPosts() {
  return [...blog.getPages()].sort((a, b) =>
    a.data.date < b.data.date ? 1 : a.data.date > b.data.date ? -1 : 0,
  );
}

/**
 * The date, written out, in a fixed locale and timezone.
 *
 * Both are pinned deliberately. The pages are prerendered on whatever machine
 * runs the build, and a date formatted in the build machine's locale is a date
 * that changes when somebody else builds it — which shows up as a diff nobody
 * made.
 */
export function formatDate(iso: string) {
  return new Date(`${iso}T00:00:00Z`).toLocaleDateString('en-GB', {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
    timeZone: 'UTC',
  });
}

/**
 * Reading time, from the words actually in the file.
 *
 * 200 words a minute is the usual figure for technical prose. Code blocks are
 * stripped first: nobody reads a shell transcript at reading speed, and
 * counting them turns a short post with a long log into "14 min read", which
 * is the opposite of the signal the number is there to give.
 */
export function readingTime(content: string) {
  const prose = content
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/<[^>]+>/g, ' ');
  const words = prose.split(/\s+/).filter(Boolean).length;
  return Math.max(1, Math.round(words / 200));
}
