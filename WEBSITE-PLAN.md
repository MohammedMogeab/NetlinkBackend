# The website — what to change, and why

Written 20 December 2026, after building the documentation site and auditing
both repositories for open-sourcing. Internal planning document; it is safe to
commit but not written for visitors.

Scope: `landing/` (netlinks.dev), plus where the new `docs/` site fits.

---

## What the home page already gets right

Worth saying first, because the instinct with a plan like this is to rewrite
everything and the order here is already an argument rather than a list:

```
Hero → Strip → HowItWorks → TryIt → Audiences → Coverage →
Money → Layers → Testimonials → FAQ → CallToAction
```

What it is, how it works, who it is for, where it reaches, what an owner
earns, how it holds together, what people ask — **and only then the ask.** A
page that opens with "contact us" is asking before it has said anything. Keep
this order; the changes below fit inside it.

---

## 1 · Live now: the site is showing your team a note, in public

**`landing/src/sections/Proof.tsx` — fix before anything else here.**

Verified against **https://netlinks.dev on 20 December 2026**, not against the
repository. Under the heading **ماذا يقول أصحاب الشبكات**, every visitor sees a
yellow warning box containing an instruction written for the team:

> ⚠ هذه ليست اقتباسات حقيقية. اجمعها من المشغّلين واستبدل هذا القسم قبل نشر الموقع.
>
> *"These are not real quotes. Collect them from operators and replace this
> section before publishing the site."*

Then three cards reading نص مؤقت — يُستبدل قبل الإطلاق and صاحب محل ١ / المدينة.

The decision behind it was right, and the code comment says so:

> *Convincing examples are how fake testimonials reach production: somebody
> sees polished copy, assumes it was approved, and ships it.*

Correct call. But the consequence was never carried through, and the result is
worse than a blank section: a prospective operator reads a public page that
tells them this page was not finished, in a warning colour, in their own
language.

**Do this today:** comment the section out of `Home.tsx`. A page with no
testimonials is unremarkable. A page showing its own TODO is not.

```tsx
// Home.tsx — restore when real quotes exist, collected with written permission
// <Testimonials />
```

<!-- -->

> **Note for whoever deploys this.** `landing/dist/` is gitignored and the site
> ships from a local build, so editing the source is not enough — it has to be
> rebuilt and deployed from a machine with the change. That is the same gap
> recorded in the open-sourcing plan, and this is it biting.

---

## 2 · The hero undersells the app, and its buttons go nowhere

Live, the hero reads:

```
رمز واحد. واي فاي في كل اليمن.
…
التطبيق قريبًا
  [ قريبًا على App Store ]    [ قريبًا على Google Play ]
```

Two problems, and the first is the surprising one.

**The app is not "coming soon". It is published.** `v1.0.4-alpha.1`,
versionCode 19, went to Google Play's closed-testing track on 30 November
2026. The site is behind its own product.

**Neither button is a link.** I checked every anchor on the page: there is no
`play.google.com` URL anywhere on the site. They are decorative, so a visitor
who wants the app has nowhere to go and no way to tell you they wanted it.

**Do this.** Closed testing needs twelve testers for fourteen continuous days
before you may even apply for production access — so a tester is not a
nice-to-have, it is the gate to launching at all. Make the button do work:

> **التطبيق في الاختبار المغلق الآن**
> `[ كن من المختبرين ]` → the Play opt-in URL, or a form that collects an email

That single change turns the weakest element on the page into the thing that
unblocks your release.

### And the wider tense problem

The headline promises واي فاي في كل اليمن — wifi everywhere in Yemen — naming
Taiz, Sanaa and Aden, while routers are test units and nobody has bought
anything yet.

Not a reason to be coy; "coming soon" would undersell a system this far along.
But specificity beats confidence:

> **الآن:** اختبار مغلق في صنعاء وتعز. أصحاب الشبكات يمكنهم التقديم اليوم.

One line near the hero. It keeps a visitor who would otherwise bounce on
discovering they cannot buy yet, and it makes every other claim on the page
more credible rather than less.

---

## 3 · The missing audience: engineers

The page addresses customers, shop owners and distributors. After the
open-sourcing work there is a fourth audience with nothing on the site: people
who want to read or run the system.

This is not vanity. For a company hiring engineers in a market where few
teams publish anything, a public codebase with real documentation is the
single most credible recruiting asset available — and it costs nothing extra
now that the docs exist.

**Add:** a short band near the end, before the call to action.

> ### Built in the open
> NetLink's billing engine, RADIUS service and router provisioning are open
> source. The documentation explains the parts that are unusual — why a card's
> balance is money rather than bytes, and what happens in the two seconds
> after somebody types a code.
>
> `[ Read the docs ]`   `[ View the source ]`

Linking to `docs.netlinks.dev` and the public repository.

---

## 4 · Where the docs site lives

```
netlinks.dev           the public site          landing/
admin.netlinks.dev     the team dashboard       web/
docs.netlinks.dev      ← new                    docs/
```

A subdomain, not a path. It is a separate Next.js application and proxying it
under `netlinks.dev/docs` means one more nginx rule and a basePath to keep in
step for no benefit.

Two settings before it is deployed:

| Setting | Why |
|---|---|
| `NEXT_PUBLIC_DOCS_URL=https://docs.netlinks.dev` | Open Graph images otherwise resolve against `localhost:3000` and every shared link previews broken |
| `gitConfig` in `docs/src/lib/shared.ts` | If the repository is renamed on publication, every "Edit on GitHub" link 404s silently |

Note that the subdomain will appear in Certificate Transparency logs the
moment it has a certificate, as all the others already do. That is normal and
is covered in the open-sourcing plan.

---

## 5 · Smaller things worth doing

**The coverage map should state its source.** A map that looks authoritative
but is illustrative will be quoted back at you by an operator. One line under
it saying what it shows and when it was last updated.

**The earnings calculator needs its assumptions visible.** `EarningsCalculator.tsx`
is the most persuasive thing on the page for a shop owner and therefore the
most dangerous: a number somebody plans a business around. Show the inputs it
assumes — price per GB, typical usage — so the figure is a conversation rather
than a promise.

**Arabic is the primary language. Check the English is not the better page.**
The site ships both; it is worth reading the Arabic as a visitor would, because
translated-feeling Arabic on a Yemeni product is a credibility problem the
English reader never sees.

---

## 6 · What not to change

- **The section order.** It is reasoned and it works.
- **The dark, gradient brand.** It is consistent across app, dashboards and now
  the docs, and that consistency is doing real work.
- **The refusal to write plausible fake quotes.** Fix the symptom (§1), keep
  the principle.

---

## Order

```
1. hide the testimonials section              §1   — today; it is live right now
2. make the app button a real link            §2   — it unblocks closed testing
3. add the "now: closed testing" line         §2
4. deploy docs.netlinks.dev                   §4
5. add the "built in the open" band           §3   — after the repo is public
6. the smaller things                         §5
```

Items 1–3 are the ones a visitor notices today, and 2 is the only one on this
page that affects whether you can launch at all. 5 depends on the repository
actually being public, which depends on the open-sourcing plan.

Remember that all of these ship by rebuilding `landing/dist/` and deploying it
from a machine that has the change — the source alone does nothing.

---

## How this was checked

Against the live site with a headless browser on 20 December 2026, reading
rendered text and every anchor — not against the repository. That distinction
matters here: an earlier draft of this document described the testimonials as
showing the English word "PLACEHOLDER", which is the string in the source. The
live Arabic page renders something different and worse, and only looking at
the real page showed it.
