import { Hero } from '@/sections/Hero';
import { Audiences, HowItWorks, Strip, TryIt } from '@/sections/Explain';
import { Coverage, Layers_, Money } from '@/sections/Operators';
import { FAQ, Testimonials } from '@/sections/Proof';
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
      <Testimonials />
      <FAQ />
      <CallToAction />
    </>
  );
}
