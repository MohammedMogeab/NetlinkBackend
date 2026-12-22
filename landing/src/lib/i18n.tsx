import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';

/**
 * Arabic first, English second.
 *
 * Not a translation of an English page: the Arabic is the one a customer in
 * Taiz reads, so it is written to be read aloud, and the English follows it.
 * Where the two differ in length the layout has to survive both, which is why
 * nothing on this page is positioned by a fixed width.
 *
 * One document, one URL, a toggle — not /ar and /en. Two URLs means two pages
 * to keep equal and one of them going stale, and this site is small enough
 * that the toggle costs nothing.
 */

export type Lang = 'ar' | 'en';

const STORAGE_KEY = 'netlink.site.lang';

// ─── The words ──────────────────────────────────────────────────────────
//
// NOTE ON NAMING: nothing here names the software we run. Not the tunnel, not
// the authentication server, not the database. Two reasons, both practical.
// Naming them hands anyone who wants to attack a shop the exact list of what to
// probe. And it invites the reader to conclude the product is a thin wrapper
// around free software, which undersells what was actually built. So the page
// says what the system DOES, under our own names, and the component names stay
// in the repository where they belong.

const en = {
  'nav.customers': 'For customers',
  'nav.operators': 'For shop owners',
  'nav.coverage': 'Coverage',
  'nav.how': 'How it works',
  'nav.faq': 'Questions',
  'nav.cta': 'Bring NetLink to your shop',
  'nav.login': 'Operator login',
  'nav.lang': 'العربية',

  'hero.badge': 'Now connecting shops across Yemen',
  'hero.title1': 'One code.',
  'hero.title2': 'Every hotspot in Yemen.',
  'hero.body':
    'Buy once. Connect at any shop on the NetLink network — Taiz, Sanaa, Aden — and your balance follows you. No new code at every door, no second payment, no account to lose.',
  'hero.store': 'The app is coming soon',
  'hero.appstore': 'App Store',
  'hero.googleplay': 'Google Play',
  'hero.secondary': 'I own a shop',
  'hero.note': 'You do not need the app to get online. The code works at the hotspot page.',

  'strip.one': 'One balance, every shop',
  'strip.two': 'Works on the router you already own',
  'strip.three': 'Paid per gigabyte, every month',
  'strip.four': 'No contract, no exclusivity',

  'how.eyebrow': 'How it works',
  'how.title': 'Three steps, then it is just internet',
  'how.1.title': 'Buy a code',
  'how.1.body':
    'Pick a package in the app or from any NetLink shop. You get one code. That is the whole account.',
  'how.2.title': 'Type it in, anywhere',
  'how.2.body':
    'Connect to the wifi at any shop on the network and enter your code. Nothing to install, works on any phone or laptop.',
  'how.3.title': 'Your balance follows you',
  'how.3.body':
    'Move to another shop, another city, another owner — the same code, the same balance, carrying on from where it stopped.',

  'aud.eyebrow': 'Two sides, one network',
  'aud.title': 'Built for the person connecting, and the person who owns the router',
  'aud.tab.customer': 'I want internet',
  'aud.tab.operator': 'I own a shop',

  'aud.c.1.title': 'Buy once, use everywhere',
  'aud.c.1.body':
    'Your gigabytes are not tied to one shop. Spend them wherever the network reaches.',
  'aud.c.2.title': 'See exactly what is left',
  'aud.c.2.body':
    'Data, time and days remaining — all three, all the time. No guessing why you got cut off.',
  'aud.c.3.title': 'Nothing expires in a drawer',
  'aud.c.3.body':
    'Your days start the first time you connect, not the day you paid. An unused code loses nothing.',
  'aud.c.4.title': 'No app needed to connect',
  'aud.c.4.body':
    'The app is for buying and checking your balance. Getting online only needs the code.',

  'aud.o.1.title': 'Keep your router, keep your customers',
  'aud.o.1.body':
    'Your hardware stays yours and the shop stays yours. NetLink adds a network behind it; it does not take it over.',
  'aud.o.2.title': 'Earn from people who are not yours',
  'aud.o.2.body':
    'Every NetLink customer who connects at your shop earns you money, including the ones who bought their code somewhere else.',
  'aud.o.3.title': 'Paid per gigabyte, monthly',
  'aud.o.3.body':
    'An agreed price per gigabyte your shop carries, totalled every month into one statement you can check line by line.',
  'aud.o.4.title': 'Join in an afternoon',
  'aud.o.4.body':
    'One script into your router and the shop is on the network. No new hardware, no rewiring, no downtime for the customers you already have.',

  'map.eyebrow': 'Coverage',
  'map.title': 'The network, shop by shop',
  'map.body':
    'Every point is an independent shop with its own owner. They do not compete for your balance — they share one.',
  'map.live': 'live',
  'map.soon': 'coming soon',
  'map.disclaimer': 'Positions are approximate. Exact shop addresses are in the app.',

  'money.eyebrow': 'For shop owners',
  'money.title': 'What you earn, and how you can check it',
  'money.body':
    'There is no revenue share to argue about and no black box. You agree a price per gigabyte. We count the gigabytes your shop carried. At the end of every month that becomes a statement.',
  'money.1.title': 'One agreed rate',
  'money.1.body':
    'A price per gigabyte, written down, in rials. Change it later and past months keep the price they were billed at.',
  'money.2.title': 'A statement you can audit',
  'money.2.body':
    'Every day of the month, every gigabyte, every rial. If you disagree with a number you can tell us which day it is.',
  'money.3.title': 'Counted both ways',
  'money.3.body':
    'We bill from our own measurements and you can compare them with yours. When they differ we show you where, rather than averaging it away.',
  'money.cta': 'Talk to us about your shop',

  'layer.eyebrow': 'Under the surface',
  'layer.title': 'NetLink Layers',
  'layer.body':
    'The parts that make one code work in a hundred shops without any of them trusting each other.',
  'layer.1.title': 'NetLink Secure Link',
  'layer.1.body':
    'Each shop joins the network over its own private encrypted link. The router needs no open port to the internet, and no shop can see another shop.',
  'layer.2.title': 'NetLink Access Control',
  'layer.2.body':
    'Every connection is checked against the live balance before it is allowed, and metered while it runs. Out of data means off the network, not a bill to argue about later.',
  'layer.3.title': 'NetLink Ledger',
  'layer.3.body':
    'Every gigabyte is written once and never edited. Administrative changes are recorded in a chain that reveals tampering, so what you are paid can be traced back to what happened.',
  'layer.4.title': 'NetLink Roaming',
  'layer.4.body':
    'One balance held in one place, so two shops can never sell the same gigabyte twice, even when a customer moves between them mid-session.',

  'proof.eyebrow': 'From the people running it',
  'proof.title': 'What shop owners say',
  'proof.placeholder': 'PLACEHOLDER — replace before launch',
  'proof.note':
    'These are not real quotes. Collect them from your operators and replace this section before the site goes public.',

  'faq.eyebrow': 'Questions',
  'faq.title': 'The things people ask first',
  'faq.1.q': 'Do I need the app to get online?',
  'faq.1.a':
    'No. Connect to the wifi at any NetLink shop and enter your code on the page that appears. The app is for buying packages and watching your balance.',
  'faq.2.q': 'What happens when my data runs out?',
  'faq.2.a':
    'You are disconnected, and the code stops working until you top it up. Your days and your remaining time are not affected.',
  'faq.3.q': 'If I buy at one shop, can I use it at another?',
  'faq.3.a':
    'Yes. That is the whole point. One code, one balance, every shop on the network.',
  'faq.4.q': 'I own a shop. Do I have to replace my router?',
  'faq.4.a':
    'No. If you run a MikroTik, it joins the network with one configuration script. Your hardware stays yours.',
  'faq.5.q': 'Do I have to stop selling my own cards?',
  'faq.5.a':
    'No. There is no exclusivity. NetLink is extra income from customers you would not otherwise have served.',
  'faq.6.q': 'How do I know the gigabytes you bill me for are real?',
  'faq.6.a':
    'Your monthly statement breaks down to the day. You can compare it against your own router and tell us which day you disagree with.',

  // "Built in the open." Rendered only when SOURCE_IS_PUBLIC is true — see
  // src/sections/OpenSource.tsx for why that gate exists.
  'oss.eyebrow': 'For engineers',
  'oss.title': 'Built in the open',
  'oss.body':
    'The billing engine, the RADIUS service and the router provisioning are ' +
    'open source. The documentation explains the parts that are unusual — why ' +
    'a card’s balance is money rather than bytes, and what happens in the two ' +
    'seconds after somebody types a code.',
  'oss.docs': 'Read the documentation',
  'oss.source': 'View the source',
  'oss.c1.title': 'The whole engine',
  'oss.c1.body':
    'Go, PostgreSQL and a RADIUS service written as a product rather than a ' +
    'configuration file. Run it on a laptop with one command.',
  'oss.c2.title': 'Documented, not dumped',
  'oss.c2.body':
    'Concepts, architecture, the data model and the RADIUS contract — ' +
    'including the parts that do not work yet, named as such.',
  'oss.c3.title': 'Yours to build on',
  'oss.c3.body':
    'A permissive licence. Fork it, run your own network, or take the parts ' +
    'that are useful.',

  'cta.title': 'Bring NetLink to your shop',
  'cta.body':
    'If you own a hotspot anywhere in Yemen, you can be on the network this week. Tell us where you are and we will take it from there.',
  'cta.button': 'Start the conversation',
  'cta.secondary': 'Or read how it works',

  'foot.tagline': 'One prepaid code. One balance. Every NetLink hotspot in Yemen.',
  'foot.product': 'Product',
  'foot.operators': 'Shop owners',
  'foot.company': 'Company',
  'foot.legal': 'Legal',
  'foot.rights': 'All rights reserved.',
  'foot.built': 'Built in Yemen.',

  // ─── The join form, /join ─────────────────────────────────────────────
  //
  // Three steps, not one long page. A shop owner filling this in on a phone
  // abandons a form that opens as twenty fields; three screens of four feel
  // finishable, and the progress bar is what makes that true rather than a
  // trick.
  'join.meta.title': 'Join NetLink — bring your network into the national one',
  'join.meta.desc':
    'Apply to put your hotspot on NetLink. One prepaid code works at every shop in the country, and we pay you for every gigabyte you serve.',

  'join.title': 'Bring your network into NetLink',
  'join.lede':
    'Tell us about your network. Somebody from our team calls you, usually within two working days, and we agree a price per gigabyte before anything is installed.',

  'join.step': 'Step {n} of {total}',
  'join.step1': 'Your network',
  'join.step2': 'What you have',
  'join.step3': 'How we reach you',

  'join.next': 'Continue',
  'join.back': 'Back',
  'join.submit': 'Send my application',
  'join.sending': 'Sending…',

  'join.legalName': 'Business name',
  'join.legalNameHint': 'The name you would want on an invoice from us.',
  'join.legalNameError': 'Please tell us what your business is called.',
  'join.contactName': 'Your name',
  'join.contactNameError': 'Please tell us your name.',
  'join.city': 'City',
  'join.cityHint': 'Where most of your network is.',
  'join.cityError': 'Please choose or type your city.',
  'join.district': 'Area or district',
  'join.districtHint': 'Optional, but it helps us route your call.',

  'join.shops': 'How many shops?',
  'join.shopsHint': 'Places where people connect to your Wi-Fi.',
  'join.routers': 'How many routers?',
  'join.routersHint': 'MikroTik or otherwise — we will check the model with you.',
  'join.upstream': 'Who is your internet from?',
  'join.upstreamHint': 'Optional. Your upstream provider, if you want to say.',

  'join.phone': 'Phone number',
  'join.phoneHint': 'The number we should call. WhatsApp is fine.',
  'join.phoneError': 'Please enter a phone number starting with +967.',
  'join.email': 'Email',
  'join.emailHint': 'Optional. We will use the phone first.',
  'join.note': 'Anything else?',
  'join.noteHint': 'Optional. Anything you want us to know before we call.',
  'join.notePlaceholder': 'For example: I already have 300 customers on prepaid cards.',

  'join.failed': 'We could not send that. Please try again in a moment.',

  'join.doneTitle': 'We have your application',
  'join.doneBody':
    'Somebody from our team will call {phone}, usually within two working days. Nothing is installed and nothing changes at your shop until you have agreed a price with us.',
  'join.doneRepeat':
    'We already have an application from this number, so you are in the queue. There is no need to send another.',
  'join.doneBack': 'Back to the home page',
  'join.doneOperators': 'Read how we pay operators',

  'join.aside.title': 'What happens next',
  'join.aside.s1': 'We call you',
  'join.aside.s1b': 'Usually within two working days, to understand your network.',
  'join.aside.s2': 'We agree a price per GB',
  'join.aside.s2b': 'Written down before anything is installed. It never changes without you.',
  'join.aside.s3': 'We set up your routers',
  'join.aside.s3b': 'Your existing customers keep working exactly as they do now.',
  'join.aside.s4': 'You get paid monthly',
  'join.aside.s4b': 'A statement each month, with every day and every shop on it.',

  'join.trust.1': 'No cost to join, and no exclusivity.',
  'join.trust.2': 'Your prices for your own customers stay yours.',
  'join.trust.3': 'You can see every gigabyte we count, daily.',

  'join.already': 'Already with NetLink?',
  'join.signin': 'Sign in to your dashboard',
} as const;

type Key = keyof typeof en;

const ar: Record<Key, string> = {
  'nav.customers': 'للمستخدمين',
  'nav.operators': 'لأصحاب الشبكات',
  'nav.coverage': 'التغطية',
  'nav.how': 'كيف يعمل',
  'nav.faq': 'أسئلة',
  // NOT "اربط محلك بنت لينك". The ب runs into نت and the eye reads
  // "بنت لينك" — Link's daughter — on the most prominent button on the page.
  // Anything that puts a letter immediately before نت has this problem, so the
  // rule is simply never to prefix it.
  'nav.cta': 'انضم إلى نت لينك',
  'nav.login': 'دخول المشغّلين',
  'nav.lang': 'English',

  // "نجمع شبكات اليمن في شبكة واحدة" — the central-network idea, and true
  // today. The old line claimed several cities while two routers were live,
  // and the one reader who cannot be lost is a network owner in Aden who
  // believes it and finds nothing.
  'hero.badge': 'نجمع شبكات اليمن في شبكة واحدة',
  'hero.title1': 'رمز واحد.',
  // Not "نقطة واي فاي" — a literal calque of "hotspot" that nobody says.
  'hero.title2': 'واي فاي في كل اليمن.',
  'hero.body':
    'اشترِ مرة واحدة، واتصل في أي مكان ضمن شبكة نت لينك — تعز، صنعاء، عدن — ورصيدك يتنقل معك. لا رمز جديد عند كل باب، ولا دفعة ثانية، ولا حساب تفقده.',
  'hero.store': 'التطبيق قريبًا',
  'hero.appstore': 'App Store',
  'hero.googleplay': 'Google Play',
  'hero.secondary': 'أنا صاحب شبكة',
  'hero.note': 'لا تحتاج التطبيق للاتصال. الرمز يعمل من صفحة الدخول مباشرة.',

  'strip.one': 'رصيد واحد في كل الشبكات',
  'strip.two': 'يعمل على الراوتر الذي لديك',
  'strip.three': 'تُدفع لك عن كل غيغابايت شهريًا',
  'strip.four': 'بدون عقد وبدون حصرية',

  'how.eyebrow': 'كيف يعمل',
  'how.title': 'ثلاث خطوات، وبعدها إنترنت فقط',
  'how.1.title': 'اشترِ رمزًا',
  'how.1.body':
    'اختر الباقة من التطبيق أو من أي شبكة ضمن نت لينك. تحصل على رمز واحد، وهذا هو حسابك كله.',
  'how.2.title': 'اكتبه في أي مكان',
  'how.2.body':
    'اتصل بالواي فاي في أي مكان ضمن نت لينك وأدخل رمزك. لا شيء تثبّته، ويعمل على أي هاتف أو حاسوب.',
  'how.3.title': 'رصيدك يتبعك',
  'how.3.body':
    'انتقل إلى شبكة أخرى أو مدينة أخرى أو مالك آخر — نفس الرمز، ونفس الرصيد، ويكمل من حيث توقف.',

  'aud.eyebrow': 'طرفان، شبكة واحدة',
  'aud.title': 'مبنية لمن يتصل، ولمن يملك الراوتر',
  'aud.tab.customer': 'أريد إنترنت',
  'aud.tab.operator': 'أملك شبكة',

  'aud.c.1.title': 'اشترِ مرة، واستخدم في كل مكان',
  'aud.c.1.body': 'غيغاباياتك ليست مرتبطة بشبكة واحدة. أنفقها أينما وصلت نت لينك.',
  'aud.c.2.title': 'اعرف بالضبط ما تبقى لك',
  'aud.c.2.body':
    'البيانات والوقت والأيام المتبقية — الثلاثة معًا وفي كل وقت. لا تخمين لسبب انقطاعك.',
  'aud.c.3.title': 'لا شيء ينتهي وهو في الدرج',
  'aud.c.3.body':
    'أيامك تبدأ من أول اتصال، لا من يوم الدفع. الرمز غير المستخدم لا يخسر شيئًا.',
  'aud.c.4.title': 'لا تحتاج تطبيقًا للاتصال',
  'aud.c.4.body': 'التطبيق للشراء ومتابعة الرصيد. الاتصال نفسه لا يحتاج سوى الرمز.',

  'aud.o.1.title': 'راوترك لك، وزبائنك لك',
  'aud.o.1.body':
    'أجهزتك تبقى ملكك وشبكتك تبقى شبكتك. نت لينك تضيف طبقة خلفها، ولا تأخذها منك.',
  'aud.o.2.title': 'اربح من زبائن ليسوا زبائنك',
  'aud.o.2.body':
    'كل مستخدم نت لينك يتصل من شبكتك يدرّ عليك دخلًا، حتى لو اشترى رمزه من مكان آخر.',
  'aud.o.3.title': 'تُدفع لك عن كل غيغابايت، شهريًا',
  'aud.o.3.body':
    'سعر متفق عليه لكل غيغابايت يمر عبر شبكتك، يُجمع كل شهر في كشف واحد تستطيع مراجعته سطرًا سطرًا.',
  // Not "خلال فترة بعد الظهر" — that is the English idiom "in an afternoon"
  // translated word for word, and in Arabic it reads as a literal time of day.
  'aud.o.4.title': 'تنضم في ساعات',
  'aud.o.4.body':
    'أمر واحد يُلصق في الراوتر وتصبح شبكتك ضمن نت لينك. بلا أجهزة جديدة، وبلا انقطاع عن زبائنك الحاليين.',

  'map.eyebrow': 'التغطية',
  'map.title': 'أين تصل الشبكة',
  'map.body':
    'كل نقطة هي شبكة مستقلة بمالكها. هذه الشبكات لا تتنافس على رصيدك — بل تتشارك رصيدًا واحدًا.',
  'map.live': 'يعمل',
  'map.soon': 'قريبًا',
  'map.disclaimer': 'المواقع تقريبية. العناوين بالتفصيل داخل التطبيق.',

  'money.eyebrow': 'لأصحاب الشبكات',
  'money.title': 'ما الذي تكسبه، وكيف تتحقق منه',
  'money.body':
    'لا نسبة أرباح يُتنازع عليها ولا صندوق مغلق. تتفق على سعر لكل غيغابايت، ونحن نحسب الغيغابايتات التي مرّت عبر شبكتك، وفي نهاية كل شهر تصبح كشفًا.',
  'money.1.title': 'سعر واحد متفق عليه',
  'money.1.body':
    'سعر لكل غيغابايت، مكتوب، بالريال. وإذا تغيّر لاحقًا تبقى الأشهر السابقة بسعرها الذي صدرت به.',
  'money.2.title': 'كشف يمكن مراجعته',
  'money.2.body':
    'كل يوم في الشهر، وكل غيغابايت، وكل ريال. وإذا اختلفت مع رقم تستطيع أن تحدد لنا اليوم بعينه.',
  'money.3.title': 'محسوب من الطرفين',
  'money.3.body':
    'نحن نحتسب من قياساتنا وأنت تقارنها بقياساتك. وعند الاختلاف نعرض لك أين وقع، بدل أن نذيبه في متوسط.',
  'money.cta': 'تحدث معنا عن شبكتك',

  'layer.eyebrow': 'تحت السطح',
  'layer.title': 'طبقات نت لينك',
  'layer.body':
    'الأجزاء التي تجعل رمزًا واحدًا يعمل في مئة شبكة، دون أن تحتاج أي منها إلى الوثوق بالأخرى.',
  'layer.1.title': 'الوصلة الآمنة',
  'layer.1.body':
    'كل شبكة تنضم إلى نت لينك عبر وصلة مشفّرة خاصة بها. لا يحتاج الراوتر إلى منفذ مفتوح على الإنترنت، ولا ترى أي شبكة شبكةً أخرى.',
  'layer.2.title': 'التحقق والتحكم',
  'layer.2.body':
    'كل اتصال يُراجع مقابل الرصيد الحي قبل السماح به، ويُقاس أثناء عمله. انتهاء البيانات يعني الخروج من الشبكة، لا فاتورة يُختلف عليها لاحقًا.',
  'layer.3.title': 'السجل',
  'layer.3.body':
    'كل غيغابايت يُكتب مرة واحدة ولا يُعدّل. والتغييرات الإدارية تُسجَّل في سلسلة تكشف أي عبث، فما تُدفع به يعود إلى ما حدث فعلًا.',
  'layer.4.title': 'التنقل',
  'layer.4.body':
    'رصيد واحد محفوظ في مكان واحد، فلا تستطيع شبكتان بيع نفس الغيغابايت مرتين، حتى لو انتقل المستخدم بينهما أثناء الجلسة.',

  'proof.eyebrow': 'من الذين يشغّلونها',
  'proof.title': 'ماذا يقول أصحاب الشبكات',
  'proof.placeholder': 'نص مؤقت — يُستبدل قبل الإطلاق',
  'proof.note':
    'هذه ليست اقتباسات حقيقية. اجمعها من المشغّلين واستبدل هذا القسم قبل نشر الموقع.',

  'faq.eyebrow': 'أسئلة',
  'faq.title': 'ما يسأل عنه الناس أولًا',
  'faq.1.q': 'هل أحتاج التطبيق للاتصال؟',
  'faq.1.a':
    'لا. اتصل بالواي فاي في أي مكان ضمن نت لينك وأدخل رمزك في الصفحة التي تظهر. التطبيق لشراء الباقات ومتابعة الرصيد.',
  'faq.2.q': 'ماذا يحدث عند انتهاء بياناتي؟',
  'faq.2.a':
    'ينقطع اتصالك، ويتوقف الرمز حتى تشحنه. أما أيامك ووقتك المتبقي فلا يتأثران.',
  'faq.3.q': 'إذا اشتريت من شبكة، هل أستخدمه في شبكة أخرى؟',
  'faq.3.a': 'نعم، وهذا هو جوهر الفكرة. رمز واحد ورصيد واحد وكل شبكات نت لينك.',
  'faq.4.q': 'أملك شبكة. هل عليّ تغيير الراوتر؟',
  'faq.4.a':
    'لا. إذا كان لديك ميكروتك فهو ينضم إلى الشبكة بأمر إعداد واحد. أجهزتك تبقى ملكك.',
  'faq.5.q': 'هل عليّ التوقف عن بيع كروتي الخاصة؟',
  'faq.5.a':
    'لا. لا توجد حصرية. نت لينك دخل إضافي من زبائن ما كنت لتخدمهم أصلًا.',
  'faq.6.q': 'كيف أتأكد أن الغيغابايتات المحتسبة عليّ حقيقية؟',
  'faq.6.a':
    'كشفك الشهري مفصّل حتى مستوى اليوم. قارنه براوترك وأخبرنا باليوم الذي تختلف عليه.',

  // المصدر المفتوح — لا يُعرَض إلا عندما يصبح المستودع عامًا فعلًا.
  'oss.eyebrow': 'للمطوّرين',
  'oss.title': 'مبنيّة في العلن',
  'oss.body':
    'محرّك الفوترة، وخدمة RADIUS، وتهيئة الراوترات — كلها مفتوحة المصدر. ' +
    'التوثيق يشرح الأجزاء غير المألوفة: لماذا رصيد البطاقة مالٌ وليس بايتات، ' +
    'وماذا يحدث في الثانيتين اللتين تليان كتابة الرمز.',
  'oss.docs': 'اقرأ التوثيق',
  'oss.source': 'اطّلع على المصدر',
  'oss.c1.title': 'المحرّك كاملًا',
  'oss.c1.body':
    'Go وPostgreSQL وخدمة RADIUS مكتوبة كمُنتَج لا كملف إعدادات. ' +
    'شغّلها على جهازك بأمر واحد.',
  'oss.c2.title': 'موثّقة، لا مُلقاة',
  'oss.c2.body':
    'المفاهيم والبنية ونموذج البيانات وعقد RADIUS — ' +
    'بما في ذلك ما لا يعمل بعد، مذكورًا باسمه.',
  'oss.c3.title': 'لك أن تبني عليها',
  'oss.c3.body':
    'رخصة متسامحة. انسخها، أو شغّل شبكتك الخاصة، أو خذ ما يفيدك منها.',

  'cta.title': 'انضم بشبكتك إلى نت لينك',
  'cta.body':
    'إذا كنت تملك شبكة واي فاي في أي مكان في اليمن، يمكن أن تكون ضمن نت لينك هذا الأسبوع. أخبرنا بموقعك ونتكفل بالباقي.',
  'cta.button': 'ابدأ المحادثة',
  'cta.secondary': 'أو اقرأ كيف يعمل',

  'foot.tagline': 'رمز مدفوع مسبقًا. رصيد واحد. كل شبكات نت لينك في اليمن.',
  'foot.product': 'المنتج',
  'foot.operators': 'أصحاب الشبكات',
  'foot.company': 'الشركة',
  'foot.legal': 'قانوني',
  'foot.rights': 'جميع الحقوق محفوظة.',
  'foot.built': 'صُنع في اليمن.',

  'join.meta.title': 'انضم إلى نت لينك — اربط شبكتك بالشبكة الوطنية',
  'join.meta.desc':
    'قدّم طلباً لضم نقاط الواي فاي لديك إلى نت لينك. كرت واحد يعمل في كل محل في البلد، وندفع لك عن كل جيجابايت تخدمه.',

  'join.title': 'اضمّ شبكتك إلى نت لينك',
  'join.lede':
    'أخبرنا عن شبكتك. يتصل بك أحد من فريقنا، عادةً خلال يومي عمل، ونتفق على سعر الجيجابايت قبل تركيب أي شيء.',

  'join.step': 'الخطوة {n} من {total}',
  'join.step1': 'شبكتك',
  'join.step2': 'ما لديك',
  'join.step3': 'كيف نصل إليك',

  'join.next': 'متابعة',
  'join.back': 'رجوع',
  'join.submit': 'إرسال الطلب',
  'join.sending': 'جارٍ الإرسال…',

  'join.legalName': 'اسم النشاط',
  'join.legalNameHint': 'الاسم الذي تريده على الفاتورة التي نرسلها لك.',
  'join.legalNameError': 'اذكر لنا اسم نشاطك من فضلك.',
  'join.contactName': 'اسمك',
  'join.contactNameError': 'اذكر لنا اسمك من فضلك.',
  'join.city': 'المدينة',
  'join.cityHint': 'المكان الذي فيه معظم شبكتك.',
  'join.cityError': 'اختر مدينتك أو اكتبها من فضلك.',
  'join.district': 'المديرية أو الحي',
  'join.districtHint': 'اختياري، لكنه يساعدنا في توجيه اتصالنا بك.',

  'join.shops': 'كم عدد المحلات؟',
  'join.shopsHint': 'الأماكن التي يتصل فيها الناس بشبكتك.',
  'join.routers': 'كم عدد الأجهزة؟',
  'join.routersHint': 'مايكروتك أو غيرها — سنتحقق من الموديل معك.',
  'join.upstream': 'من أين تحصل على الإنترنت؟',
  'join.upstreamHint': 'اختياري. مزوّد الخدمة لديك، إن أردت ذكره.',

  'join.phone': 'رقم الجوال',
  'join.phoneHint': 'الرقم الذي نتصل به. واتساب مناسب أيضاً.',
  'join.phoneError': 'أدخل رقم جوال يبدأ بـ ‎+967 من فضلك.',
  'join.email': 'البريد الإلكتروني',
  'join.emailHint': 'اختياري. سنبدأ بالاتصال الهاتفي.',
  'join.note': 'شيء آخر؟',
  'join.noteHint': 'اختياري. أي شيء تريدنا أن نعرفه قبل أن نتصل بك.',
  'join.notePlaceholder': 'مثال: لدي بالفعل ٣٠٠ مشترك على كروت مدفوعة مسبقاً.',

  'join.failed': 'تعذّر الإرسال. حاول مرة أخرى بعد قليل من فضلك.',

  'join.doneTitle': 'وصلنا طلبك',
  'join.doneBody':
    'سيتصل بك أحد من فريقنا على {phone}، عادةً خلال يومي عمل. لا يُركّب شيء ولا يتغيّر شيء في محلك قبل أن تتفق معنا على السعر.',
  'join.doneRepeat':
    'لدينا طلب من هذا الرقم بالفعل، وأنت ضمن القائمة. لا داعي لإرسال طلب آخر.',
  'join.doneBack': 'العودة للصفحة الرئيسية',
  'join.doneOperators': 'اقرأ كيف ندفع للمشغّلين',

  'join.aside.title': 'ماذا يحدث بعد ذلك',
  'join.aside.s1': 'نتصل بك',
  'join.aside.s1b': 'عادةً خلال يومي عمل، لنفهم طبيعة شبكتك.',
  'join.aside.s2': 'نتفق على سعر الجيجا',
  'join.aside.s2b': 'مكتوب قبل تركيب أي شيء، ولا يتغيّر من دونك.',
  'join.aside.s3': 'نجهّز أجهزتك',
  'join.aside.s3b': 'مشتركوك الحاليون يستمرون في العمل تماماً كما هم الآن.',
  'join.aside.s4': 'تستلم مستحقاتك شهرياً',
  'join.aside.s4b': 'كشف كل شهر، فيه كل يوم وكل محل.',

  'join.trust.1': 'الانضمام مجاني، ولا حصرية.',
  'join.trust.2': 'أسعارك لمشتركيك تبقى أسعارك أنت.',
  'join.trust.3': 'ترى كل جيجابايت نحسبه، يومياً.',

  'join.already': 'أنت مع نت لينك بالفعل؟',
  'join.signin': 'ادخل إلى لوحتك',

};

const dicts: Record<Lang, Record<Key, string>> = { ar, en };

interface I18n {
  lang: Lang;
  dir: 'rtl' | 'ltr';
  t: (k: Key) => string;
  toggle: () => void;
}

const Ctx = createContext<I18n | null>(null);

function stored(): Lang {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === 'ar' || v === 'en') return v;
  } catch {
    /* private browsing, or storage disabled — Arabic is the right default */
  }
  return 'ar';
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState<Lang>(stored);
  const dir = lang === 'ar' ? 'rtl' : 'ltr';

  // index.html ships lang="ar" dir="rtl" so the first paint is already correct
  // for most visitors. This corrects it for the minority who chose English,
  // and keeps the two attributes honest for screen readers either way.
  useEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dir = dir;
  }, [lang, dir]);

  const value = useMemo<I18n>(
    () => ({
      lang,
      dir,
      t: (k) => dicts[lang][k] ?? en[k] ?? k,
      toggle: () => {
        const next: Lang = lang === 'ar' ? 'en' : 'ar';
        setLang(next);
        try {
          localStorage.setItem(STORAGE_KEY, next);
        } catch {
          /* the toggle still works for this visit */
        }
      },
    }),
    [lang, dir],
  );

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useI18n(): I18n {
  const v = useContext(Ctx);
  if (!v) throw new Error('useI18n outside I18nProvider');
  return v;
}

export type TKey = Key;
