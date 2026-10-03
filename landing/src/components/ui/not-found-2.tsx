import { Button } from '@/components/ui/button';
import { Empty, EmptyContent, EmptyDescription, EmptyHeader } from '@/components/ui/empty';
import { HomeIcon, CompassIcon } from 'lucide-react';

import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * The 404.
 *
 * The supplied component with two changes, both because this site is Arabic
 * first. `text-nowrap` is removed — it was holding an English two-line sentence
 * on one line, and the Arabic is longer, so it overflowed on a phone. And the
 * copy comes from the dictionary rather than being hardcoded English.
 *
 * nginx serves index.html for any unknown path, so this renders in place of
 * whatever was asked for. The status code is still 404 at the server.
 */
export function NotFound() {
  const { lang } = useI18n();
  const ar = lang === 'ar';

  // Without this the 404 wears the home page's title, so a broken link shared
  // in a chat previews as though it were the homepage. The path is deliberately
  // not the one that was asked for — there is no point making every typo its
  // own canonical URL.
  useMeta({
    title: ar ? 'الصفحة غير موجودة — نت لينك' : 'Page not found — NetLink',
    description: ar
      ? 'الصفحة التي تبحث عنها ربما نُقلت أو أنها غير موجودة.'
      : "The page you're looking for might have been moved or doesn't exist.",
    path: '/404',
  });

  return (
    <div className="relative flex min-h-screen w-full items-center justify-center overflow-hidden">
      <div className="dot-grid pointer-events-none absolute inset-0" aria-hidden />
      <Empty className="relative">
        <EmptyHeader>
          {/* A real h1, not EmptyTitle.

              Every page needs exactly one h1 and the supplied EmptyTitle is a
              div, so this page had none — a page with no heading is one a
              screen reader cannot announce.

              The first attempt at this passed `render={<h1/>}` to EmptyTitle,
              which is Base UI's API. EmptyTitle is a plain div that spreads its
              props, so that would have put a React element into a DOM
              attribute. Exactly the Radix/Base-UI confusion flagged on the
              globe demo and the navigation menu — easy to make, silent when
              made. */}
          <h1 className="mask-b-from-20% mask-b-to-80% brand-text text-9xl font-extrabold leading-none tracking-tight">
            404
          </h1>
          <EmptyDescription className="-mt-8 text-pretty text-foreground/80">
            {ar
              ? 'الصفحة التي تبحث عنها ربما نُقلت أو أنها غير موجودة.'
              : "The page you're looking for might have been moved or doesn't exist."}
          </EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <div className="flex flex-wrap justify-center gap-2">
            <Button asChild variant="brand">
              <a href="/">
                <HomeIcon className="size-4" data-icon="inline-start" />
                {ar ? 'الصفحة الرئيسية' : 'Go home'}
              </a>
            </Button>

            <Button asChild variant="glass">
              <a href="/#coverage">
                <CompassIcon className="size-4" data-icon="inline-start" />
                {ar ? 'تصفّح التغطية' : 'Explore coverage'}
              </a>
            </Button>
          </div>
        </EmptyContent>
      </Empty>
    </div>
  );
}

export default NotFound;
