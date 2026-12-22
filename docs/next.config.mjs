import { createMDX } from 'fumadocs-mdx/next';

const withMDX = createMDX();

/**
 * Built to be served at netlinks.dev/docs, as static files.
 *
 * ─── Why static, and not a Node process behind nginx ─────────────────────
 *
 * The host already serves the brochure from /var/www/netlink-site and the
 * operator portal from a subdirectory of it, kept separate so one rsync
 * cannot delete the other. These docs are the third of exactly that shape, so
 * they ship the same way: a folder of files, no systemd unit, no port, no
 * restart policy, nothing to be running at 3am.
 *
 * ─── What static export costs ────────────────────────────────────────────
 *
 * No route handlers, so /api/search cannot exist. Fumadocs' static search
 * replaces it: the index is built at compile time and shipped as a file the
 * client fetches, which is the right trade for a few dozen pages.
 *
 * The llms.txt routes went for the same reason — they were handlers. They can
 * come back as generated files when somebody wants them.
 *
 * ─── basePath ────────────────────────────────────────────────────────────
 *
 * basePath supplies the /docs segment, so the app's own routes sit at its
 * root: src/app/(docs)/[[...slug]] serves netlinks.dev/docs/concepts/… with
 * no second /docs. docsRoute in src/lib/shared.ts is '/' for the same reason;
 * the two must agree or every internal link gains or loses a segment.
 */

/** @type {import('next').NextConfig} */
const config = {
  reactStrictMode: true,

  basePath: '/docs',
  output: 'export',

  // Static export has no image optimiser to call at request time.
  images: { unoptimized: true },

  // Each page becomes a directory with an index.html, which is what a plain
  // file server needs to resolve /docs/concepts/cost-weighting without a
  // rewrite rule.
  trailingSlash: true,
};

export default withMDX(config);
