import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';
import { appName, basePath, gitConfig } from './shared';

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      /*
       * The real mark, copied from web/public/brand/mark.png — the same file
       * the dashboard and the brochure serve, so the three never drift.
       *
       * This used to be an SVG drawn here by hand, on the reasoning that a
       * binary asset is one more thing whose redistribution rights have to be
       * confirmed before the repository goes public. That was the wrong trade:
       * it is NetLink's own logo, the rights are not in question, and a
       * hand-drawn approximation of a brand is just a brand rendered wrong.
       *
       * src carries the basePath because this is a plain <img>. Next rewrites
       * the URLs it generates, not strings written here — the same trap the
       * diagrams fell into. See src/components/figure.tsx.
       */
      title: (
        <span className="flex items-center gap-2">
          <img
            src={`${basePath}/brand/mark.png`}
            alt=""
            width={28}
            height={28}
            className="size-7"
          />
          <span className="netlink-wordmark text-[1.05rem]">{appName}</span>
        </span>
      ),
    },
    // Docs and Blog share a nav because they share a site — the blog is a
    // second content collection in this same app, not a separate deploy.
    links: [
      { text: 'Docs', url: '/', active: 'nested-url' },
      { text: 'Blog', url: '/blog', active: 'nested-url' },
    ],
    githubUrl: `https://github.com/${gitConfig.user}/${gitConfig.repo}`,
  };
}
