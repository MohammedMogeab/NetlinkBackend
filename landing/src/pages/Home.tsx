import { Hero } from '@/sections/Hero';
import { Audiences, HowItWorks, Strip, TryIt } from '@/sections/Explain';
import { Coverage, Layers_, Money } from '@/sections/Operators';
// Testimonials is not imported while it is disabled below — the build treats an
// unused import as an error. Add it back to this line when restoring it.
import { FAQ } from '@/sections/Proof';
import { OpenSource } from '@/sections/OpenSource';
import { CallToAction } from '@/sections/Footer';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * The home page.
 *
 * The order is an argument, not a list. What it is, how it works, who it is
 * for, where it reaches, what an owner earns, how it holds together, what
 * people ask — and only then the ask. A page that opens with "contact us" is
 * asking before it has said anything.
 */
export default function Home() {
  const { lang } = useI18n();

  useMeta(
    lang === 'ar'
      ? {
          title: 'نت لينك — رمز واحد. واي فاي في كل اليمن.',
          description:
            'رصيد واحد يعمل في كل شبكات نت لينك في اليمن. اشترِ مرة واحدة، واتصل في أي مكان ضمن الشبكة.',
          path: '/',
        }
      : {
          title: 'NetLink — one code, wifi everywhere in Yemen',
          description:
            'One balance that works across every network on NetLink. Buy once, connect anywhere the network reaches.',
          path: '/',
        },
  );

  return (
    <>
      <Hero />
      <Strip />
      <HowItWorks />
      <TryIt />
      <Audiences />
      <Coverage />
      <Money />
      <Layers_ />

      {/* Testimonials is commented out, not deleted.
       *
       * It renders a warning box reading "these are not real quotes, collect
       * them from operators and replace this section before publishing the
       * site" — an instruction written for us, shown to every visitor on the
       * live site, in Arabic, in a warning colour.
       *
       * The decision behind it was right: writing three convincing quotes "as
       * examples" is exactly how fake testimonials reach production. But a
       * page displaying its own TODO is worse than a page with no
       * testimonials at all.
       *
       * Restore it when three real quotes exist, collected with written
       * permission and real names. See Proof.tsx. */}
      {/* <Testimonials /> */}

      <FAQ />

      {/* Renders nothing until SOURCE_IS_PUBLIC is true. See OpenSource.tsx —
       * the claim must not appear before the repository can actually be read. */}
      <OpenSource />

      <CallToAction />
    </>
  );
}
