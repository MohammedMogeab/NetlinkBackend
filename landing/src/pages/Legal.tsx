import { AlertTriangle } from 'lucide-react';

import { Reveal } from '@/components/common';
import { useI18n } from '@/lib/i18n';
import { useMeta } from '@/lib/meta';

/**
 * Privacy, terms, refunds.
 *
 * ─── READ THIS BEFORE PUBLISHING ─────────────────────────────────────────
 *
 * These are a FIRST DRAFT written from what the system actually does — not
 * from a template, and not by a lawyer. They are specific on purpose: the
 * privacy document names per-session traffic volumes tied to a phone number,
 * because that is what NetLink records and most boilerplate policies would not
 * mention it.
 *
 * DRAFT below renders a warning banner on every one of these pages. It is true
 * by default and must stay true until somebody qualified has read them. Set it
 * to false in one place when that has happened.
 *
 * Why a banner rather than a note in a commit message: Apple and Google require
 * a privacy policy URL as a submission field, so there is real pressure to
 * publish these the day before a release. A page that looks finished is a page
 * that ships.
 *
 * LAST_UPDATED must also be set by hand when the text changes. A policy that
 * claims a date it does not have is worse than one with no date.
 */
const DRAFT = true;
const LAST_UPDATED = '2026-11-21';

type Doc = {
  title: string;
  intro: string;
  sections: { h: string; p: string[] }[];
};

// ─── Privacy ────────────────────────────────────────────────────────────

const PRIVACY: Record<'ar' | 'en', Doc> = {
  ar: {
    title: 'سياسة الخصوصية',
    intro:
      'توضّح هذه الصفحة ما الذي تجمعه نت لينك عنك، ولماذا، ومن يمكنه رؤيته، وكيف تطلب حذفه. كُتبت لتُقرأ، لا لتُوقَّع.',
    sections: [
      {
        h: 'من نحن',
        p: [
          'نت لينك خدمة تُشغّلها شركة SSTD. عندما تقول هذه الصفحة "نحن"، فهي تعني تلك الشركة، وهي الجهة المسؤولة عن بياناتك.',
          'للتواصل بخصوص الخصوصية أو حذف حسابك: support@netlinks.dev',
        ],
      },
      {
        h: 'ما الذي نجمعه',
        p: [
          'رقم هاتفك واسمك، لأنهما حسابك. ورمز التحقق الذي نرسله عند التسجيل أو استعادة كلمة المرور.',
          'بيانات الجهاز الذي تستخدمه: نوعه ونظامه وإصدار التطبيق. نستخدمها لحل المشكلات ولمعرفة الأجهزة المرتبطة بحسابك.',
          'رموز الكروت التي تملكها. لا نحفظ الرمز نفسه بصيغة يمكن قراءتها — نحفظ بصمة مشفّرة منه، فمن ينسخ قاعدة البيانات لا يحصل على رموز صالحة.',
          'بيانات جلساتك: كمية البيانات التي استهلكتها، ومدة الجلسة، ومن أي شبكة اتصلت، ومتى. هذا هو الجزء الحسّاس، ونذكره صراحة لأن أغلب السياسات لا تذكره: نحن نعرف كم استهلكت وأين ومتى.',
          'سجلّ مشترياتك: الباقة والسعر وطريقة الدفع ووقت العملية.',
        ],
      },
      {
        h: 'لماذا نجمعه',
        p: [
          'لنتمكن من تشغيل الخدمة: التحقق من هويتك، وخصم ما تستهلكه من رصيدك، وإيقاف الاتصال عند انتهاء الرصيد.',
          'لنحاسب أصحاب الشبكات بدقة. الغيغابايتات التي تمر عبر شبكة ما هي أساس ما نَدفعه لصاحبها.',
          'لمنع إساءة الاستخدام، مثل استخدام رمز واحد على أجهزة كثيرة في وقت واحد.',
        ],
      },
      {
        h: 'من يرى بياناتك',
        p: [
          'صاحب الشبكة التي تتصل منها لا يرى اسمك ولا رقم هاتفك. يرى أن جلسة حدثت وكم استهلكت، لأن هذا أساس مستحقاته.',
          'مزوّد الرسائل النصية يرى رقم هاتفك ورمز التحقق، لأنه هو من يوصله إليك.',
          'مزوّد الدفع يرى ما يلزم لإتمام العملية.',
          'لا نبيع بياناتك، ولا نشاركها لأغراض إعلانية.',
        ],
      },
      {
        h: 'كم نحتفظ بها',
        p: [
          'بيانات الحساب تبقى ما بقي حسابك.',
          'بيانات الجلسات والمشتريات تبقى للمدة التي تلزم للمحاسبة وحل النزاعات مع أصحاب الشبكات.',
          'عند حذف حسابك نحذف بياناتك الشخصية. تبقى السجلات المحاسبية بصيغة لا ترتبط بك شخصيًا، لأن ما دُفع لصاحب شبكة لا يمكن محوه من دفاتره.',
        ],
      },
      {
        h: 'حقوقك',
        p: [
          'تستطيع طلب نسخة من بياناتك، أو تصحيحها، أو حذف حسابك.',
          'تستطيع الاعتراض على أي رقم في استهلاكك، وسنعرض لك تفصيله.',
          'للطلب: support@netlinks.dev',
        ],
      },
      {
        h: 'الحماية',
        p: [
          'كلمات المرور لا تُحفظ كما هي. رموز الكروت لا تُحفظ كما هي. الاتصال بين شبكات المشغّلين ومنصتنا مشفّر، ولا يحتاج أي راوتر إلى منفذ مفتوح على الإنترنت.',
          'التغييرات الإدارية تُسجَّل في سجل يكشف أي عبث لاحق به.',
        ],
      },
      {
        h: 'تغييرات هذه الصفحة',
        p: ['إذا تغيّرت، يتغيّر التاريخ أعلاه. التغييرات الجوهرية نُعلم بها داخل التطبيق.'],
      },
    ],
  },
  en: {
    title: 'Privacy policy',
    intro:
      'What NetLink records about you, why, who can see it, and how to have it deleted. Written to be read, not signed.',
    sections: [
      {
        h: 'Who we are',
        p: [
          'NetLink is a service operated by SSTD. Where this page says "we", it means that company, and that company is responsible for your data.',
          'For anything about privacy or deleting your account: support@netlinks.dev',
        ],
      },
      {
        h: 'What we collect',
        p: [
          'Your phone number and name, because together they are your account. And the one-time code we send when you register or reset a password.',
          'Information about your device: type, operating system and app version. Used to resolve problems and to show you which devices are on your account.',
          'The card codes you hold. The code itself is never stored in readable form — we keep a keyed fingerprint of it, so copying the database does not yield a working code.',
          'Your session data: how much data you used, how long you were connected, which network you connected through, and when. This is the sensitive part, and we state it plainly because most policies would not: we know how much you used, where, and when.',
          'Your purchases: the package, the price, the payment method and the time.',
        ],
      },
      {
        h: 'Why we collect it',
        p: [
          'To run the service: to verify who you are, to deduct what you use from your balance, and to disconnect you when it runs out.',
          'To pay network owners accurately. The gigabytes carried by a network are the basis of what its owner is owed.',
          'To prevent abuse, such as one code being used on many devices at once.',
        ],
      },
      {
        h: 'Who sees it',
        p: [
          'The owner of the network you connect through does not see your name or your phone number. They see that a session happened and how much it used, because that is the basis of what they are owed.',
          'The SMS provider sees your phone number and the one-time code, because they are the ones delivering it.',
          'The payment provider sees what is needed to complete the transaction.',
          'We do not sell your data and we do not share it for advertising.',
        ],
      },
      {
        h: 'How long we keep it',
        p: [
          'Account data stays while your account does.',
          'Session and purchase records are kept for as long as needed for billing and for resolving disputes with network owners.',
          'When you delete your account we delete your personal data. Accounting records remain in a form not linked to you personally, because what was paid to a network owner cannot be erased from their books.',
        ],
      },
      {
        h: 'Your rights',
        p: [
          'You can ask for a copy of your data, have it corrected, or delete your account.',
          'You can dispute any figure in your usage, and we will show you its breakdown.',
          'To ask: support@netlinks.dev',
        ],
      },
      {
        h: 'Security',
        p: [
          'Passwords are not stored as written. Card codes are not stored as written. The link between an operator network and our platform is encrypted, and no router needs a port open to the internet.',
          'Administrative changes are written to a record that reveals later tampering.',
        ],
      },
      {
        h: 'Changes to this page',
        p: [
          'If it changes, the date above changes. Material changes are announced in the app.',
        ],
      },
    ],
  },
};

// ─── Terms ──────────────────────────────────────────────────────────────

const TERMS: Record<'ar' | 'en', Doc> = {
  ar: {
    title: 'شروط الاستخدام',
    intro: 'ما تحصل عليه عند شراء رمز نت لينك، وما لا تحصل عليه.',
    sections: [
      {
        h: 'الخدمة',
        p: [
          'نت لينك خدمة تُشغّلها شركة SSTD. هذه الشروط اتفاق بينك وبين تلك الشركة.',
          'نت لينك تجمع شبكات واي فاي مستقلة في اليمن، ليعمل رمز واحد ورصيد واحد عبرها جميعًا. الشبكات يملكها ويشغّلها أصحابها، لا نحن.',
        ],
      },
      {
        h: 'حسابك ورمزك',
        p: [
          'حسابك مرتبط برقم هاتفك. أنت مسؤول عمّا يحدث عبره.',
          'الرمز الذي تشتريه هو حسابك عند الاتصال. من يملك الرمز يستطيع استهلاك رصيده، فاحتفظ به كما تحتفظ بالنقود.',
          'لا يُسمح باستخدام رمز واحد على عدة أجهزة في الوقت نفسه، وقد يُوقف الرمز إذا حدث ذلك.',
        ],
      },
      {
        h: 'ما الذي تمنحه الباقة',
        p: [
          'كل باقة لها ثلاثة حدود منفصلة: كمية البيانات، ومدة الاتصال، وصلاحية زمنية بالأيام. ينتهي رصيدك عند بلوغ أيٍّ منها أولًا.',
          'تبدأ الصلاحية من أول اتصال ناجح، لا من لحظة الشراء. الرمز غير المستخدم لا يخسر أيامًا.',
          'ما لم تستهلكه عند انتهاء الصلاحية لا يُرحَّل ولا يُعاد.',
        ],
      },
      {
        h: 'الدفع',
        p: [
          'الأسعار معروضة قبل الشراء. تُحسم العملية بعد تأكيد الدفع، ويصدر الرمز بعدها.',
          'راجع صفحة الاسترجاع لمعرفة متى يمكن استرداد المبلغ.',
        ],
      },
      {
        h: 'شبكات المشغّلين',
        p: [
          'جودة الاتصال وسرعته تعتمدان على شبكة المحل الذي تتصل منه وعلى خطه. نحن لا نملك هذه الشبكات ولا نتحكم في انقطاعها.',
          'إذا انقطعت شبكة أثناء جلستك، لا يُحسب عليك ما لم يصلك.',
        ],
      },
      {
        h: 'الاستخدام المقبول',
        p: [
          'لا تستخدم الشبكة في ما يخالف القانون، ولا في ما يضرّ بشبكة المشغّل أو بمستخدميها.',
          'يحق لنا إيقاف رمز أو حساب عند إساءة الاستخدام.',
        ],
      },
      {
        h: 'حدود المسؤولية',
        p: [
          'نقدّم الخدمة كما هي. مسؤوليتنا تجاهك محدودة بما دفعته مقابل الباقة محل النزاع.',
        ],
      },
      {
        h: 'تغيير الشروط',
        p: ['قد تتغير هذه الشروط. يتغير التاريخ أعلاه، ونُعلم بالتغييرات الجوهرية داخل التطبيق.'],
      },
    ],
  },
  en: {
    title: 'Terms of service',
    intro: 'What you get when you buy a NetLink code, and what you do not.',
    sections: [
      {
        h: 'The service',
        p: [
          'NetLink is a service operated by SSTD. These terms are an agreement between you and that company.',
          'NetLink joins independent wifi networks across Yemen so that one code and one balance work across all of them. The networks are owned and run by their owners, not by us.',
        ],
      },
      {
        h: 'Your account and your code',
        p: [
          'Your account is tied to your phone number. You are responsible for what happens through it.',
          'The code you buy is your account when connecting. Whoever holds the code can spend its balance, so keep it as you would keep money.',
          'One code may not be used on several devices at the same time, and may be suspended if it is.',
        ],
      },
      {
        h: 'What a package gives you',
        p: [
          'Every package has three separate limits: an amount of data, a connected time, and a validity in days. Your balance ends when whichever comes first is reached.',
          'Validity starts at your first successful connection, not at purchase. An unused code loses no days.',
          'Anything unused when validity ends is not carried over and not refunded.',
        ],
      },
      {
        h: 'Payment',
        p: [
          'Prices are shown before purchase. The transaction completes on payment confirmation, and the code is issued after that.',
          'See the refunds page for when money can be returned.',
        ],
      },
      {
        h: "Operators' networks",
        p: [
          'Connection quality and speed depend on the network you connect through and on its line. We do not own those networks and do not control their outages.',
          'If a network drops during your session, you are not charged for what did not reach you.',
        ],
      },
      {
        h: 'Acceptable use',
        p: [
          "Do not use the network unlawfully, or in ways that harm an operator's network or its other users.",
          'We may suspend a code or an account for abuse.',
        ],
      },
      {
        h: 'Limits of liability',
        p: [
          'The service is provided as it is. Our liability to you is limited to what you paid for the package in dispute.',
        ],
      },
      {
        h: 'Changes to these terms',
        p: [
          'These terms may change. The date above changes, and material changes are announced in the app.',
        ],
      },
    ],
  },
};

// ─── Refunds ────────────────────────────────────────────────────────────

const REFUNDS: Record<'ar' | 'en', Doc> = {
  ar: {
    title: 'الاسترجاع والإلغاء',
    intro:
      'البيانات المدفوعة مسبقًا ليست سلعة تُعاد في كيسها. هذه الصفحة تقول بوضوح متى نُعيد المال ومتى لا نُعيده.',
    sections: [
      {
        h: 'قبل أول استخدام',
        p: [
          'إذا اشتريت رمزًا ولم تتصل به بعد، يمكنك طلب استرجاع كامل خلال أربعة عشر يومًا من الشراء.',
        ],
      },
      {
        h: 'بعد أول استخدام',
        p: [
          'بمجرد أول اتصال ناجح تبدأ الباقة، ولا تُسترجع قيمتها — لأن الخدمة قُدِّمت فعلًا والمشغّل استُحق عنها.',
        ],
      },
      {
        h: 'إذا كان العطل منّا',
        p: [
          'إذا لم تستطع الاتصال بسبب عطل في منصّتنا، نُعيد ما لم تستهلكه أو نمنحك بديلًا، باختيارك.',
          'انقطاع شبكة محل واحد ليس عطلًا في المنصّة، لكن ما لم يصلك لا يُحسب عليك.',
        ],
      },
      {
        h: 'انتهاء الصلاحية',
        p: ['الرصيد المتبقي عند انتهاء مدة الباقة لا يُسترجع ولا يُرحَّل. المدة جزء من السعر.'],
      },
      {
        h: 'كيف تطلب',
        p: [
          'راسلنا على support@netlinks.dev ومعك رقم هاتفك ووقت الشراء تقريبًا.',
          'نردّ خلال يومي عمل. إذا قُبل الطلب يُعاد المبلغ بالطريقة نفسها التي دفعت بها.',
        ],
      },
    ],
  },
  en: {
    title: 'Refunds and cancellation',
    intro:
      'Prepaid data is not goods you can return in their packaging. This page says plainly when money comes back and when it does not.',
    sections: [
      {
        h: 'Before first use',
        p: [
          'If you bought a code and have not connected with it, you can request a full refund within fourteen days of purchase.',
        ],
      },
      {
        h: 'After first use',
        p: [
          'Once you connect successfully the package has started and is not refundable — the service was delivered and the network owner has earned on it.',
        ],
      },
      {
        h: 'If the fault is ours',
        p: [
          'If you could not connect because of a fault on our platform, we refund what you did not use or replace it, whichever you prefer.',
          'One shop going offline is not a platform fault — but you are never charged for what did not reach you.',
        ],
      },
      {
        h: 'Expiry',
        p: [
          'A balance left when the package expires is not refunded and not carried over. The validity period is part of the price.',
        ],
      },
      {
        h: 'How to ask',
        p: [
          'Write to support@netlinks.dev with your phone number and roughly when you bought.',
          'We reply within two working days. If accepted, the refund goes back the way you paid.',
        ],
      },
    ],
  },
};

// ─── Deleting your account ──────────────────────────────────────────────
//
// Required by Google Play: an app that collects user data must publish a URL
// where an account can be deleted, and it must be live, not editable, reachable
// from anywhere, and reachable from inside the app. A 404 here blocks the
// release, which is how this page came to be written.
//
// It says to send an email because that is the route that works today. The
// app's own Delete Account button calls POST /me/deletion-request, which the
// backend does not implement and answers 404. Describing the in-app button
// here would be describing something that does not happen.
//
// Deliberately NOT wrapped in the DRAFT banner the policies carry. This is a
// description of a process we operate, not legal text awaiting review, and a
// compliance page telling Google it should not be published would be its own
// kind of wrong. Every claim below is one we can keep: the retention wording
// matches the privacy policy, and the address is the one already published
// there.

const DELETE_ACCOUNT: Record<'ar' | 'en', Doc> = {
  ar: {
    title: 'حذف حسابك',
    intro:
      'كيف تطلب حذف حسابك في نت لينك، وما الذي يُحذف، وما الذي يبقى ولماذا.',
    sections: [
      {
        h: 'كيف تطلب الحذف',
        p: [
          'راسلنا على support@netlinks.dev واكتب في الرسالة رقم الهاتف المسجّل في حسابك.',
          'سنتواصل معك على الرقم نفسه للتأكد أنك صاحبه. لا نحذف حسابًا بناءً على رسالة وحدها، لأن من يعرف رقمك يستطيع أن يكتبه.',
          'نرد خلال سبعة أيام، ويكتمل الحذف خلال ثلاثين يومًا من تأكيدك.',
        ],
      },
      {
        h: 'ما الذي يُحذف',
        p: [
          'اسمك ورقم هاتفك وبريدك الإلكتروني إن وُجد.',
          'الأجهزة المرتبطة بحسابك.',
          'كروتك وأرصدتها. الكرت المحذوف لا يعمل بعدها في أي شبكة.',
          'سجلّ جلساتك مرتبطًا باسمك: كم استهلكت، ومن أي شبكة، ومتى.',
        ],
      },
      {
        h: 'ما الذي يبقى، ولماذا',
        p: [
          'تبقى السجلات المحاسبية بصيغة لا ترتبط بك شخصيًا. ما دُفع لصاحب شبكة لا يمكن محوه من دفاتره، وهو يُحاسَب على بيانات مرّت عبر جهازه بالفعل.',
          'يعني ذلك أن الرقم يبقى، والاسم لا يبقى.',
          'هذا مذكور أيضًا في سياسة الخصوصية، ولم يتغيّر هنا.',
        ],
      },
      {
        h: 'قبل أن تطلب',
        p: [
          'الرصيد المتبقي في كروتك يضيع عند الحذف ولا يُستبدل نقدًا. إن كان لديك رصيد تريد استخدامه، استخدمه أولًا.',
          'الحذف نهائي. لا توجد طريقة لاستعادة الحساب بعده، وإنشاء حساب جديد بالرقم نفسه لا يعيد ما كان فيه.',
        ],
      },
    ],
  },
  en: {
    title: 'Delete your account',
    intro:
      'How to have your NetLink account deleted, what is removed, and what stays behind and why.',
    sections: [
      {
        h: 'How to ask',
        p: [
          'Email support@netlinks.dev and put the phone number registered to your account in the message.',
          'We will contact you on that same number to confirm it is yours. We do not delete an account on the strength of an email alone, because anybody who knows your number can type it.',
          'We reply within seven days, and the deletion completes within thirty days of your confirmation.',
        ],
      },
      {
        h: 'What is deleted',
        p: [
          'Your name, your phone number, and your email address if we have one.',
          'The devices linked to your account.',
          'Your cards and their balances. A deleted card stops working on every network.',
          'Your session history as it relates to you: how much you used, on whose network, and when.',
        ],
      },
      {
        h: 'What stays, and why',
        p: [
          'Accounting records remain, in a form not linked to you personally. What was paid to a network owner cannot be erased from their books, and they were paid for traffic that really did cross their equipment.',
          'In practice that means the number survives and the name does not.',
          'This is the same as the privacy policy says. Nothing here changes it.',
        ],
      },
      {
        h: 'Before you ask',
        p: [
          'Any balance left on your cards is lost on deletion and is not refunded in cash. If you have credit you want to use, use it first.',
          'Deletion is final. There is no way to recover the account afterwards, and registering again with the same number does not bring any of it back.',
        ],
      },
    ],
  },
};

// ─── Layout ─────────────────────────────────────────────────────────────

function LegalPage({
  doc,
  path,
  // Whether the DRAFT banner applies. True for the policies, which are
  // unreviewed legal text. False for the deletion page, which describes a
  // process rather than making a legal claim — and which Google reads as a
  // compliance requirement, where "do not publish this" would be a strange
  // thing to show a reviewer.
  reviewable = true,
  // Per page, because the pages do not change together. Bumping the shared
  // LAST_UPDATED to cover one of them would have the other three claim a
  // revision that never happened, which is the failure the constant's own
  // comment warns about.
  updated = LAST_UPDATED,
}: {
  doc: Record<'ar' | 'en', Doc>;
  path: string;
  reviewable?: boolean;
  updated?: string;
}) {
  const { lang } = useI18n();
  const d = doc[lang];

  useMeta({ title: `${d.title} — NetLink`, description: d.intro, path });

  return (
    <article className="px-5 pb-28 pt-32 sm:px-8 md:pt-40">
      <div className="mx-auto w-full max-w-3xl">
        {DRAFT && reviewable && (
          <div className="mb-10 flex items-start gap-3 rounded-xl border border-warning/40 bg-warning/10 p-4">
            <AlertTriangle className="mt-0.5 size-5 shrink-0 text-warning" />
            <p className="text-sm leading-relaxed text-warning">
              {lang === 'ar'
                ? 'مسودة. لم تُراجَع قانونيًا بعد، ويجب ألّا تُنشر بهذه الصفة. أزل هذا التنبيه من Legal.tsx بعد المراجعة.'
                : 'Draft. Not yet reviewed by a lawyer and should not be published as final. Remove this notice in Legal.tsx once it has been.'}
            </p>
          </div>
        )}

        <Reveal>
          <h1 className="text-balance text-3xl font-extrabold tracking-tight sm:text-4xl">
            {d.title}
          </h1>
          <p className="mt-3 text-sm text-ink-faint">
            {lang === 'ar' ? 'آخر تحديث' : 'Last updated'}: {updated}
          </p>
          <p className="mt-6 text-pretty text-lg leading-relaxed text-ink-muted">{d.intro}</p>
        </Reveal>

        <div className="rule-fade my-10" />

        <div className="space-y-10">
          {d.sections.map((s, i) => (
            <Reveal key={s.h} delay={Math.min(i * 0.04, 0.2)}>
              <section>
                <h2 className="text-xl font-semibold text-ink">{s.h}</h2>
                <div className="mt-3 space-y-3">
                  {s.p.map((para) => (
                    <p key={para} className="text-pretty leading-relaxed text-ink-muted">
                      {para}
                    </p>
                  ))}
                </div>
              </section>
            </Reveal>
          ))}
        </div>

        <div className="rule-fade my-10" />
        <p className="text-sm text-ink-faint">
          {lang === 'ar' ? 'أسئلة؟' : 'Questions?'}{' '}
          <a href="mailto:support@netlinks.dev" className="text-flame hover:underline">
            support@netlinks.dev
          </a>
        </p>
      </div>
    </article>
  );
}

export function Privacy() {
  return <LegalPage doc={PRIVACY} path="/privacy" />;
}
export function Terms() {
  return <LegalPage doc={TERMS} path="/terms" />;
}
export function Refunds() {
  return <LegalPage doc={REFUNDS} path="/refunds" />;
}

// The URL in the Play Console's data safety declaration. If this path ever
// changes, that field has to change with it, and a 404 here blocks a release.
export function DeleteAccount() {
  return (
    <LegalPage
      doc={DELETE_ACCOUNT}
      path="/delete-account"
      reviewable={false}
      updated="2026-10-08"
    />
  );
}
