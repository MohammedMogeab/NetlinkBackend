import Link from 'next/link';
import type { Metadata } from 'next';
import { allPosts, formatDate } from '@/lib/blog';
import { appName } from '@/lib/shared';

export const metadata: Metadata = {
  title: 'Blog',
  description:
    'How NetLink is built: the bugs worth writing down, and what each one ' +
    'changed about the way we work.',
};

export default function BlogIndex() {
  const posts = allPosts();

  return (
    <main className="mx-auto w-full max-w-3xl px-5 py-16 sm:px-8">
      <p className="mb-3 text-xs font-semibold uppercase tracking-[0.18em] text-fd-primary">
        {appName}
      </p>
      <h1 className="mb-4 text-3xl font-bold tracking-tight sm:text-4xl">Blog</h1>
      <p className="mb-12 text-fd-muted-foreground">
        How this system is built, and the bugs worth writing down. Mostly
        engineering, occasionally what a field visit taught us that no test
        could.
      </p>

      {posts.length === 0 ? (
        <p className="text-fd-muted-foreground">Nothing published yet.</p>
      ) : (
        <ul className="flex flex-col divide-y divide-fd-border border-y border-fd-border">
          {posts.map((post) => (
            <li key={post.url}>
              <Link href={post.url} className="group block py-6 transition-colors">
                <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-fd-muted-foreground">
                  <span className="text-fd-primary">{post.data.tag}</span>
                  <span aria-hidden>·</span>
                  <time dateTime={post.data.date}>{formatDate(post.data.date)}</time>
                </div>

                <h2 className="mb-2 text-xl font-semibold leading-snug group-hover:text-fd-primary">
                  {post.data.title}
                </h2>

                <p className="text-sm leading-relaxed text-fd-muted-foreground">
                  {post.data.description}
                </p>

                <p className="mt-3 text-xs text-fd-muted-foreground">
                  {post.data.author} · {post.data.role}
                </p>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}
