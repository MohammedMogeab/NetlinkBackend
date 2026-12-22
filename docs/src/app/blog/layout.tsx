import { HomeLayout } from 'fumadocs-ui/layouts/home';
import { baseOptions } from '@/lib/layout.shared';

/**
 * The blog's own layout.
 *
 * HomeLayout rather than DocsLayout: a post is read top to bottom and has no
 * sibling pages to navigate between, so the docs sidebar would be a column of
 * unrelated headings beside it. The header is the same one — same wordmark,
 * same Docs/Blog links, same search — because it is the same site.
 */
export default function Layout({ children }: LayoutProps<'/blog'>) {
  return <HomeLayout {...baseOptions()}>{children}</HomeLayout>;
}
