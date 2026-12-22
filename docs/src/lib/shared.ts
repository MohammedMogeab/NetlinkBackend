export const appName = 'NetLink';

// Must match basePath in next.config.mjs. Anything that builds a URL
// from a string literal — rather than letting Next build it — needs
// this prefix. See src/components/figure.tsx.
export const basePath = '/docs';
// The app root. `/docs` comes from basePath in next.config.mjs, so the
// published URL is netlinks.dev/docs/... with no second /docs segment.
export const docsRoute = '/';

// The repository these docs ship inside.
//
// If the repository is renamed when it is made public — the open-sourcing plan
// proposes `netlink` for the engine and `netlink-ops` for the private half —
// change `repo` here in the same commit. Every "Edit on GitHub" link and the
// header link are built from this, so a stale name here is a page of 404s
// rather than a warning anybody sees.
export const gitConfig = {
  user: 'MohammedMogeab',
  repo: 'NetlinkBackend',
  branch: 'main',
};
