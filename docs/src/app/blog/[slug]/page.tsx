import Link from 'next/link';
import type { Metadata } from 'next';
import { notFound } from 'next/navigation';
import { InlineTOC } from 'fumadocs-ui/components/inline-toc';
import { blog, formatDate, readingTime } from '@/lib/blog';
import { getMDXComponents } from '@/components/mdx';

export async function generateStaticParams() {
  return blog.getPages().map((page) => ({ slug: page.slugs[0] }));
}

export async function generateMetadata(props: PageProps<'/blog/[slug]'>): Promise<Metadata> {
  const { slug } = await props.params;
  const page = blog.getPage([slug]);
  if (!page) notFound();

  return {
    title: page.data.title,
    description: page.data.description,
  };
}

export default async function Post(props: PageProps<'/blog/[slug]'>) {
  const { slug } = await props.params;
  const page = blog.getPage([slug]);
  if (!page) notFound();

  const { body: MDX, toc } = await page.data.load();

  // Reading time from the source, with code stripped — see src/lib/blog.ts.
  const minutes = readingTime(await page.data.getText('raw'));

  return (
    <main className="mx-auto w-full max-w-3xl px-5 py-12 sm:px-8">
      <nav className="mb-6 text-sm text-fd-muted-foreground">
        <Link href="/blog" className="hover:text-fd-foreground">
          Blog
        </Link>
        <span className="mx-1.5" aria-hidden>
          /
        </span>
        <span className="text-fd-primary">{page.data.tag}</span>
      </nav>

      <div className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-fd-muted-foreground">
        <time dateTime={page.data.date}>{formatDate(page.data.date)}</time>
        <span aria-hidden>·</span>
        <span>{minutes} min read</span>
      </div>

      {/* Monospace, like the headline in the reference design. A post about a
          SQL COALESCE reads as what it is, rather than as marketing. */}
      <h1 className="mb-6 font-mono text-3xl font-bold leading-tight tracking-tight sm:text-4xl">
        {page.data.title}
      </h1>

      <div className="mb-10 flex items-center gap-3 border-b border-fd-border pb-8">
        {/* Initials rather than a photo: an avatar file is one more asset whose
            redistribution rights have to be confirmed before this repository
            goes public, for no gain. */}
        <span
          aria-hidden
          className="flex size-10 shrink-0 items-center justify-center rounded-full border border-fd-border bg-fd-muted text-sm font-semibold"
        >
          {page.data.author
            .split(' ')
            .map((part) => part[0])
            .slice(0, 2)
            .join('')}
        </span>
        <span className="leading-tight">
          <span className="block text-sm font-semibold">{page.data.author}</span>
          <span className="block text-sm text-fd-muted-foreground">{page.data.role}</span>
        </span>
      </div>

      {toc.length > 0 && (
        <InlineTOC items={toc} className="mb-10">
          On this page
        </InlineTOC>
      )}

      <div className="prose">
        <MDX components={getMDXComponents()} />
      </div>

      <div className="mt-14 border-t border-fd-border pt-8">
        <Link href="/blog" className="text-sm text-fd-primary hover:underline">
          ← All posts
        </Link>
      </div>
    </main>
  );
}
