# netlinks.dev — the whole website

Written 2026-10-02. Supersedes the earlier version, which planned a landing page
and not a site.

**Out of scope, decided:** the hotspot login page. Every operator serves their
own. Nothing here touches it.

---

## Who the site is actually for

Three outside audiences, not two. This matters because the current home page
speaks to two of them and the third already exists in the system:

| audience | what they want from the site | exists in the system as |
| --- | --- | --- |
| **المستخدم** — the customer | buy, connect, check balance, find a shop | `customer` role |
| **صاحب الشبكة** — the operator | what they earn, how to join, how they are paid | `operator` (role not built yet) |
| **الموزّع** — the distributor | wholesale codes, credit, reports | `supplier` role, 11 API routes |

The distributor is the one nobody has planned for. `supplier` is a real role
with a wallet, inventory, distributions and reports — and today it is
**self-assignable at registration**, which is a hole. A page that defines who a
distributor is and how you become one is part of closing it.

---

## The site map

```
netlinks.dev/
│
├── /                     Home ............................ BUILT
│
├── /customers            For customers
├── /operators            For network owners
├── /distributors         For distributors
│
├── /coverage             Where the network reaches
├── /pricing              Packages and prices
├── /help                 Help centre
│   ├── /help/connect         How to connect
│   ├── /help/code            My code is not working
│   └── /help/balance         Data, time and validity
│
├── /about                The company
├── /contact              Talk to us
├── /status               Is the network up
│
├── /privacy              Privacy policy
├── /terms                Terms of service
├── /refunds              Refunds and cancellation
└── /acceptable-use       What you may not do on the network
```

14 pages. Plus the home page, which is done.

---

## Page by page

### P0 — blocks something you have already committed to

#### `/privacy`, `/terms`, `/refunds`
**Blocks the app launch.** Apple and Google both require a privacy policy URL as
a submission field; the app cannot be published without this page resolving.
Payment providers ask for refund terms during onboarding.

The privacy page must be honest about the unusual part: you record per-session
traffic volumes tied to a phone number. Most policies do not have to say that.

These are writing, not engineering. I can build the pages and draft them, but a
lawyer should be the last reader — not me.

#### `/operators`
**This is what the business is doing right now.** You are recruiting network
owners. The home page gives them a section; they need a page: what they earn,
how the monthly statement works, what hardware is required, what happens to
their existing customers, and a form that reaches somebody.

The single most valuable page on the site for the next three months.

---

### P1 — needed by launch

#### `/distributors`
Defines the third audience and the route to becoming one. Pairs with closing the
self-assignable `supplier` hole: once there is a defined way in, the open one
can be shut.

#### `/coverage`
The map plus a real searchable list by city. The home page has the picture; this
has the answer to "is there one near me".

#### `/help` and its three children
Customers will ask the same three questions: how do I connect, why is my code
refused, where did my data go. Writing them down once is cheaper than answering
them forever, and the `/help/balance` page is where you explain that data, time
and validity are three separate limits — which is the single most confusing
thing about the product.

#### `/pricing`
Needs a decision first: **are customer prices the same at every shop, or does
each operator set their own?** The system supports one catalogue today. If
operators will price differently, this page cannot exist in its simple form and
the question should be settled before it is built.

---

### P2 — after launch

- `/about` — matters to partners, suppliers and anyone deciding whether you are
  real. Not to a customer buying 1 GB.
- `/contact` — a form with routing, replacing the `mailto:`.
- `/status` — operators will ask "is it you or is it me". A status page answers
  it without a phone call. Worth more once there are twenty shops than two.
- `/acceptable-use` — what a customer may not do on an operator's line. Protects
  the operator, and you will want it the first time somebody misuses a shop's
  connection.

---

## What this changes about the build

The home page is a single document with anchors. Fourteen pages is a site, and
that needs three things it does not have:

1. **A router.** `react-router-dom` — already a dependency in `web/`, so the
   same one.
2. **A real navigation menu**, since there will finally be somewhere to drop
   down to. It should be the Radix navigation menu, matching the tooltip,
   avatar and slot already here — **not** the Base UI one that was supplied.
   Mixing the two libraries is how the globe demo ended up unable to compile:
   Radix uses `asChild`, Base UI uses `render`, and the mismatch renders nothing
   with no error.
3. **Per-page `<title>`, description and OG tags.** A static build serves one
   `index.html`, so this needs handling in the app — or the whole site shares
   the home page's title in every WhatsApp preview, which is how the link will
   actually travel.

---

## Order I would build in

1. `/operators` — the business need today
2. `/privacy`, `/terms`, `/refunds` — unblocks the app
3. Router + navigation menu + per-page meta — the plumbing the rest needs
4. `/help` ×4, `/coverage`, `/distributors`
5. `/pricing` — after the pricing question is answered
6. `/about`, `/contact`, `/status`, `/acceptable-use`

---

## Still open from the home page

| | |
| --- | --- |
| DNS | `netlinks.dev` is parked at Hostinger. Nothing is visible until it points at the server. |
| Deploy | vhost written; Ansible tasks not added. |
| Bundle | 510 KB, 164 KB gzipped. Too heavy for Yemeni mobile data. |
| Contact | `mailto:` only — `hello@netlinks.dev` must exist. |
| OG image | the logo, which crops badly in a WhatsApp preview. |
| Testimonials | deliberate placeholders, still there. |
| Coming-soon cities | Aden, Hodeidah, Ibb, Mukalla are claimed on the map. True? |

---

## Before the operator dashboard

Separate from this site, and it has a dependency nobody has built:
`users.role` has no `operator` value, and ownership scoping runs through
`operators.contact_user_id`, which nothing reads. One migration and a round of
query changes before a single screen can be drawn.
