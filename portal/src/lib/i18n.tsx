import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';

// Arabic first, English second.
//
// The operator is a shop owner in Taiz or Sanaa. Arabic is the default and the
// document starts RTL in index.html, so the first paint is already correct —
// a page that loads left-to-right and flips a moment later looks broken on a
// slow connection, which is the connection these are read on.
//
// The English is a real translation, not a fallback. Some operators run
// networks for organisations that report in English, and a half-translated
// screen is worse than one language done properly.

export type Locale = 'ar' | 'en';

const STORAGE_KEY = 'netlink.operator.locale';

const en = {
  // ─── Shell ─────────────────────────────────────────────────────────────
  'nav.overview': 'Overview',
  'nav.statements': 'Statements',
  'nav.usage': 'Usage',
  'nav.routers': 'My routers',
  'nav.account': 'Account',
  'nav.signOut': 'Sign out',
  'nav.lang': 'العربية',
  'nav.section.money': 'Money',
  'nav.section.network': 'Network',

  // ─── Sign in ───────────────────────────────────────────────────────────
  'login.title': 'Operator sign in',
  'login.subtitle': 'See what your network earned, and what we owe you.',
  'login.phone': 'Phone number',
  'login.phoneHint': 'The number NetLink registered for you, starting with +967',
  'login.password': 'Password',
  'login.submit': 'Sign in',
  'login.working': 'Signing in…',
  'login.failed': 'That phone number and password do not match.',
  'login.notOperator':
    'This account can sign in, but it is not linked to a network. Please contact NetLink.',
  'login.noAccount': 'Not with NetLink yet?',
  'login.apply': 'Apply to join',
  'login.forgot': 'Forgotten your password? Call us and we will reset it.',

  // ─── Overview ──────────────────────────────────────────────────────────
  'overview.title': 'Overview',
  'overview.greeting': 'Your network, last 30 days',

  'stat.unpaid': 'Owed to you',
  'stat.unpaidNote': '{n} statement awaiting payment',
  'stat.unpaidNotePlural': '{n} statements awaiting payment',
  'stat.unpaidNone': 'Nothing outstanding',
  'stat.month': 'This month so far',
  'stat.monthSince': 'Since {date}',
  'stat.estimate': 'About {amount}',
  'stat.noRate': 'No agreed price yet',
  'stat.noRateHelp':
    'We have not agreed a price per GB with you yet, so there is nothing to estimate from. Your traffic is still being recorded.',
  'stat.online': 'Online now',
  'stat.onlinePeople': 'people using your Wi-Fi',
  'stat.routers': 'Routers working',
  'stat.routersOf': '{live} of {total} live',
  'stat.sites': '{n} shops',

  'card.daily': 'Traffic each day',
  'card.dailyNote': 'Upload and download together, in gigabytes',
  'card.hours': 'Busiest hours',
  'card.hoursNote': 'Totals by hour of the day, over the whole period',
  'card.hoursHelp':
    'The hours that justify a faster line, and the hours nobody is using it.',
  'card.shops': 'Traffic by shop',
  'card.shopsNote': 'Which of your shops is serving the most',
  'card.earnings': 'What you earned',
  'card.earningsNote': 'Issued statements, newest last',
  'card.recent': 'Recent statements',
  'card.yesterday': 'Yesterday',

  // ─── Statements ────────────────────────────────────────────────────────
  'statements.title': 'Statements',
  'statements.subtitle': 'One for each month. We issue it after the month ends.',
  'statements.empty': 'No statement yet',
  'statements.emptyBody':
    'We issue a statement after a month has finished and its numbers have settled — usually in the first few days of the following month. Nothing is missing.',
  'statements.month': 'Month',
  'statements.data': 'Data',
  'statements.amount': 'Amount',
  'statements.status': 'Status',
  'statements.yours': 'Your figure',
  'statements.notSent': 'Not sent yet',
  'statements.open': 'Open',

  'status.issued': 'Issued',
  'status.disputed': 'Disputed',
  'status.paid': 'Paid',
  'status.agreed': 'You agreed',
  'status.awaiting': 'Waiting for you',

  // ─── One statement ─────────────────────────────────────────────────────
  'statement.back': 'All statements',
  'statement.issuedOn': 'Issued {date}',
  'statement.paidOn': 'Paid {date}',
  'statement.print': 'Print',
  'statement.total': 'Total',
  'statement.atRate': '{gb} GB at {rate}',

  'reconcile.title': 'Before you compare with your own counter',
  'reconcile.billed': 'Billed to NetLink cards',
  'reconcile.unbilled': 'Served, not billed',
  'reconcile.atLeast': 'At least this much crossed your router',
  'reconcile.note':
    'Only the first line is invoiced. Your router will show MORE than the total, and that is normal: the login page, the payment sites and everything before a code is entered cross your router without a NetLink session, so those bytes never reach us at all.',
  'reconcile.warning':
    '{gb} GB was served at your routers this month for codes we could not match. That is a fault on our side, not yours, and we are looking at it.',

  'lines.title': 'By shop and by day',
  'lines.day': 'Day',
  'lines.shop': 'Shop',
  'lines.down': 'Down',
  'lines.up': 'Up',
  'lines.total': 'Total',
  'lines.rate': 'Price/GB',
  'lines.amount': 'Amount',
  'lines.rateChanged': 'Price changed on this day',
  'lines.subtotal': 'Subtotal',
  'lines.empty': 'This month has no recorded traffic.',

  'claim.title': 'Does this match your records?',
  'claim.body':
    'Compare the total above with your own router. If it is close, confirm it. If it is not, tell us your figure and we will check.',
  'claim.agree': 'This is correct',
  'claim.disagree': 'My number is different',
  'claim.agreeWorking': 'Saving…',
  'claim.formTitle': 'Your figures',
  'claim.bytes': 'Data your router recorded',
  'claim.bytesUnit': 'GB',
  'claim.amount': 'Amount you are invoicing',
  'claim.amountUnit': 'YER',
  'claim.note': 'What is different?',
  'claim.notePlaceholder': 'For example: my router shows 431 GB for September.',
  'claim.noteRequired': 'Please tell us what is different, so we can check it.',
  'claim.submit': 'Send my figures',
  'claim.cancel': 'Cancel',
  'claim.difference': 'Difference from our figure',
  'claim.above': '{pct} above ours',
  'claim.below': '{pct} below ours',
  'claim.same': 'The same as ours',
  'claim.recorded': 'You sent your figures on {date}',
  'claim.yourBytes': 'You said',
  'claim.ourBytes': 'We recorded',
  'claim.change': 'Change my figures',
  'claim.frozen':
    'The amount on this statement does not change when you disagree. Your figure is recorded beside ours and somebody will look at both.',
  'claim.paidLocked': 'This statement is settled.',

  // ─── Usage ─────────────────────────────────────────────────────────────
  'usage.title': 'Usage',
  'usage.subtitle': 'What your shops served, over any period up to 92 days.',
  'usage.from': 'From',
  'usage.to': 'To',
  'usage.apply': 'Show',
  'usage.preset7': '7 days',
  'usage.preset30': '30 days',
  'usage.preset90': '90 days',
  'usage.total': 'Total in this period',
  'usage.customers': 'Cards seen',
  'usage.busiest': 'Busiest day',
  'usage.table': 'Day by day',
  'usage.noData': 'No traffic recorded in this period.',

  // ─── Routers ───────────────────────────────────────────────────────────
  'routers.title': 'My routers',
  'routers.subtitle': 'One line per router. Green means it is talking to us.',
  'routers.empty': 'No routers yet',
  'routers.emptyBody':
    'When NetLink sets up a router at one of your shops it appears here. Contact us to add one.',
  'routers.name': 'Router',
  'routers.shop': 'Shop',
  'routers.state': 'State',
  'routers.lastSeen': 'Last contact',
  'routers.today': 'Last 24 hours',
  'routers.now': 'Online now',
  'routers.quietWarning': 'Live, but has served nothing for a day',

  'rstatus.live': 'Working',
  'rstatus.enrolling': 'Being set up',
  'rstatus.suspended': 'Paused',
  'rstatus.offline': 'Not reachable',
  'rstatus.removed': 'Removed',

  // ─── Account ───────────────────────────────────────────────────────────
  'account.title': 'Account',
  'account.network': 'Your network',
  'account.legalName': 'Name on invoices',
  'account.since': 'With NetLink since',
  'account.contact': 'Sign-in contact',
  'account.rates': 'Agreed price per GB',
  'account.ratesNote':
    'The whole history. An older statement is priced at the rate that applied then, not at today\'s.',
  'account.from': 'From',
  'account.price': 'Price',
  'account.noRates': 'No price agreed yet. Contact NetLink.',
  'account.current': 'Current',
  'account.shops': 'Your shops',
  'account.shopName': 'Shop',
  'account.city': 'City',
  'account.routerCount': 'Routers',
  'account.changeHelp':
    'To change anything on this page, contact NetLink. We make the change and it is recorded.',

  // ─── Shared ────────────────────────────────────────────────────────────
  'common.loading': 'Loading…',
  'common.retry': 'Try again',
  'common.error': 'Something went wrong',
  'common.gb': 'GB',
  'common.of': 'of',
  'common.none': '—',
  'common.notFound': 'We cannot find that page.',
  'common.goHome': 'Back to overview',
};

type Key = keyof typeof en;

const ar: Record<Key, string> = {
  'nav.overview': 'نظرة عامة',
  'nav.statements': 'كشوف الحساب',
  'nav.usage': 'الاستهلاك',
  'nav.routers': 'أجهزتي',
  'nav.account': 'الحساب',
  'nav.signOut': 'تسجيل الخروج',
  'nav.lang': 'English',
  'nav.section.money': 'المال',
  'nav.section.network': 'الشبكة',

  'login.title': 'دخول المشغّلين',
  'login.subtitle': 'اطّلع على ما حققته شبكتك، وما لك علينا.',
  'login.phone': 'رقم الجوال',
  'login.phoneHint': 'الرقم المسجّل لدى نت لينك، يبدأ بـ ‎+967',
  'login.password': 'كلمة المرور',
  'login.submit': 'دخول',
  'login.working': 'جارٍ الدخول…',
  'login.failed': 'رقم الجوال وكلمة المرور غير متطابقين.',
  'login.notOperator':
    'هذا الحساب يستطيع الدخول، لكنه غير مرتبط بأي شبكة. تواصل مع نت لينك من فضلك.',
  'login.noAccount': 'لست مع نت لينك بعد؟',
  'login.apply': 'قدّم طلب انضمام',
  'login.forgot': 'نسيت كلمة المرور؟ اتصل بنا ونعيد ضبطها.',

  'overview.title': 'نظرة عامة',
  'overview.greeting': 'شبكتك خلال آخر ٣٠ يوماً',

  'stat.unpaid': 'المستحق لك',
  'stat.unpaidNote': 'كشف واحد بانتظار السداد',
  'stat.unpaidNotePlural': '{n} كشوف بانتظار السداد',
  'stat.unpaidNone': 'لا يوجد مستحق',
  'stat.month': 'هذا الشهر حتى الآن',
  'stat.monthSince': 'منذ {date}',
  'stat.estimate': 'نحو {amount}',
  'stat.noRate': 'لم يُتفق على سعر بعد',
  'stat.noRateHelp':
    'لم نتفق معك بعد على سعر الجيجا، فلا يوجد ما نقدّر منه. استهلاكك مسجَّل على كل حال.',
  'stat.online': 'متصلون الآن',
  'stat.onlinePeople': 'شخصاً يستخدمون شبكتك',
  'stat.routers': 'أجهزة تعمل',
  'stat.routersOf': '{live} من {total}',
  'stat.sites': '{n} محلات',

  'card.daily': 'الاستهلاك اليومي',
  'card.dailyNote': 'الرفع والتنزيل معاً، بالجيجابايت',
  'card.hours': 'أكثر الساعات ازدحاماً',
  'card.hoursNote': 'المجموع حسب ساعة اليوم، خلال كامل الفترة',
  'card.hoursHelp': 'الساعات التي تستحق خطاً أسرع، والساعات التي لا يستخدمها أحد.',
  'card.shops': 'الاستهلاك حسب المحل',
  'card.shopsNote': 'أي محالك يخدم أكثر',
  'card.earnings': 'ما حصّلته',
  'card.earningsNote': 'الكشوف الصادرة، الأحدث في الآخر',
  'card.recent': 'آخر الكشوف',
  'card.yesterday': 'أمس',

  'statements.title': 'كشوف الحساب',
  'statements.subtitle': 'كشف لكل شهر. نُصدره بعد انتهاء الشهر.',
  'statements.empty': 'لا يوجد كشف بعد',
  'statements.emptyBody':
    'نُصدر الكشف بعد أن ينتهي الشهر وتستقر أرقامه، عادةً في الأيام الأولى من الشهر التالي. لا شيء ناقص.',
  'statements.month': 'الشهر',
  'statements.data': 'الاستهلاك',
  'statements.amount': 'المبلغ',
  'statements.status': 'الحالة',
  'statements.yours': 'رقمك',
  'statements.notSent': 'لم يُرسل بعد',
  'statements.open': 'فتح',

  'status.issued': 'صادر',
  'status.disputed': 'محل اعتراض',
  'status.paid': 'مدفوع',
  'status.agreed': 'وافقت عليه',
  'status.awaiting': 'بانتظارك',

  'statement.back': 'كل الكشوف',
  'statement.issuedOn': 'صدر في {date}',
  'statement.paidOn': 'دُفع في {date}',
  'statement.print': 'طباعة',
  'statement.total': 'الإجمالي',
  'statement.atRate': '{gb} جيجا بسعر {rate}',

  'reconcile.title': 'قبل أن تقارن بعدّاد جهازك',
  'reconcile.billed': 'محسوب على كروت نت لينك',
  'reconcile.unbilled': 'مستهلك ولم يُحسب',
  'reconcile.atLeast': 'هذا أقل ما مرّ عبر جهازك',
  'reconcile.note':
    'السطر الأول وحده هو المفوتر. عدّاد جهازك سيُظهر رقماً أكبر من الإجمالي، وهذا طبيعي: صفحة الدخول ومواقع الدفع وكل ما يحدث قبل إدخال الكرت يمر عبر جهازك دون جلسة نت لينك، فهذه البايتات لا تصل إلينا أصلاً.',
  'reconcile.warning':
    'تم استهلاك {gb} جيجا على أجهزتك هذا الشهر بكروت لم نستطع مطابقتها. هذا خلل من جهتنا لا من جهتك، ونحن نعمل على معالجته.',

  'lines.title': 'حسب المحل وحسب اليوم',
  'lines.day': 'اليوم',
  'lines.shop': 'المحل',
  'lines.down': 'تنزيل',
  'lines.up': 'رفع',
  'lines.total': 'الإجمالي',
  'lines.rate': 'سعر الجيجا',
  'lines.amount': 'المبلغ',
  'lines.rateChanged': 'تغيّر السعر في هذا اليوم',
  'lines.subtotal': 'مجموع المحل',
  'lines.empty': 'لا يوجد استهلاك مسجَّل في هذا الشهر.',

  'claim.title': 'هل يطابق هذا سجلاتك؟',
  'claim.body':
    'قارن الإجمالي أعلاه بعدّاد جهازك. إن كان قريباً فأكّده، وإن لم يكن فأخبرنا برقمك وسنتحقق.',
  'claim.agree': 'الرقم صحيح',
  'claim.disagree': 'رقمي مختلف',
  'claim.agreeWorking': 'جارٍ الحفظ…',
  'claim.formTitle': 'أرقامك أنت',
  'claim.bytes': 'الاستهلاك الذي سجّله جهازك',
  'claim.bytesUnit': 'جيجا',
  'claim.amount': 'المبلغ الذي تطالب به',
  'claim.amountUnit': 'ريال',
  'claim.note': 'ما الذي يختلف؟',
  'claim.notePlaceholder': 'مثال: جهازي يُظهر ٤٣١ جيجا لشهر سبتمبر.',
  'claim.noteRequired': 'اذكر لنا ما الذي يختلف، حتى نتمكن من التحقق.',
  'claim.submit': 'إرسال أرقامي',
  'claim.cancel': 'إلغاء',
  'claim.difference': 'الفرق عن رقمنا',
  'claim.above': 'أعلى من رقمنا بـ {pct}',
  'claim.below': 'أقل من رقمنا بـ {pct}',
  'claim.same': 'مطابق لرقمنا',
  'claim.recorded': 'أرسلت أرقامك في {date}',
  'claim.yourBytes': 'أنت تقول',
  'claim.ourBytes': 'نحن سجّلنا',
  'claim.change': 'تعديل أرقامي',
  'claim.frozen':
    'المبلغ في هذا الكشف لا يتغيّر عند الاعتراض. يُسجَّل رقمك بجانب رقمنا ويطّلع عليهما شخص من فريقنا.',
  'claim.paidLocked': 'هذا الكشف مُسوّى.',

  'usage.title': 'الاستهلاك',
  'usage.subtitle': 'ما خدمته محالك، في أي فترة حتى ٩٢ يوماً.',
  'usage.from': 'من',
  'usage.to': 'إلى',
  'usage.apply': 'عرض',
  'usage.preset7': '٧ أيام',
  'usage.preset30': '٣٠ يوماً',
  'usage.preset90': '٩٠ يوماً',
  'usage.total': 'الإجمالي في هذه الفترة',
  'usage.customers': 'كروت ظهرت',
  'usage.busiest': 'أكثر يوم ازدحاماً',
  'usage.table': 'يوماً بيوم',
  'usage.noData': 'لا يوجد استهلاك مسجَّل في هذه الفترة.',

  'routers.title': 'أجهزتي',
  'routers.subtitle': 'سطر لكل جهاز. الأخضر يعني أنه يتواصل معنا.',
  'routers.empty': 'لا توجد أجهزة بعد',
  'routers.emptyBody':
    'عندما تركّب نت لينك جهازاً في أحد محالك سيظهر هنا. تواصل معنا لإضافة جهاز.',
  'routers.name': 'الجهاز',
  'routers.shop': 'المحل',
  'routers.state': 'الحالة',
  'routers.lastSeen': 'آخر اتصال',
  'routers.today': 'آخر ٢٤ ساعة',
  'routers.now': 'متصلون الآن',
  'routers.quietWarning': 'يعمل، لكنه لم يخدم شيئاً منذ يوم',

  'rstatus.live': 'يعمل',
  'rstatus.enrolling': 'قيد التركيب',
  'rstatus.suspended': 'موقوف مؤقتاً',
  'rstatus.offline': 'غير متصل',
  'rstatus.removed': 'مُزال',

  'account.title': 'الحساب',
  'account.network': 'شبكتك',
  'account.legalName': 'الاسم في الفواتير',
  'account.since': 'مع نت لينك منذ',
  'account.contact': 'جهة الاتصال للدخول',
  'account.rates': 'سعر الجيجا المتفق عليه',
  'account.ratesNote':
    'السجل كامل. الكشف القديم يُسعَّر بالسعر الذي كان سارياً وقتها، لا بسعر اليوم.',
  'account.from': 'من تاريخ',
  'account.price': 'السعر',
  'account.noRates': 'لم يُتفق على سعر بعد. تواصل مع نت لينك.',
  'account.current': 'الحالي',
  'account.shops': 'محالك',
  'account.shopName': 'المحل',
  'account.city': 'المدينة',
  'account.routerCount': 'الأجهزة',
  'account.changeHelp':
    'لتعديل أي شيء في هذه الصفحة تواصل مع نت لينك. نحن نجري التعديل ويُسجَّل.',

  'common.loading': 'جارٍ التحميل…',
  'common.retry': 'إعادة المحاولة',
  'common.error': 'حدث خطأ',
  'common.gb': 'جيجا',
  'common.of': 'من',
  'common.none': '—',
  'common.notFound': 'لم نعثر على هذه الصفحة.',
  'common.goHome': 'العودة للنظرة العامة',
};

const dictionaries: Record<Locale, Record<Key, string>> = { ar, en };

type Ctx = {
  locale: Locale;
  dir: 'rtl' | 'ltr';
  t: (key: Key, vars?: Record<string, string | number>) => string;
  setLocale: (l: Locale) => void;
  toggle: () => void;
};

const I18nContext = createContext<Ctx | null>(null);

function initial(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved === 'ar' || saved === 'en') return saved;
  } catch {
    /* storage disabled */
  }
  return 'ar';
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(initial);
  const dir = locale === 'ar' ? 'rtl' : 'ltr';

  useEffect(() => {
    document.documentElement.lang = locale;
    document.documentElement.dir = dir;
    try {
      localStorage.setItem(STORAGE_KEY, locale);
    } catch {
      /* storage disabled */
    }
  }, [locale, dir]);

  const t = useCallback(
    (key: Key, vars?: Record<string, string | number>) => {
      let s = dictionaries[locale][key] ?? en[key] ?? key;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) {
          s = s.replaceAll(`{${k}}`, String(v));
        }
      }
      return s;
    },
    [locale],
  );

  const value = useMemo<Ctx>(
    () => ({
      locale,
      dir,
      t,
      setLocale: setLocaleState,
      toggle: () => setLocaleState((l) => (l === 'ar' ? 'en' : 'ar')),
    }),
    [locale, dir, t],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): Ctx {
  const ctx = useContext(I18nContext);
  if (!ctx) throw new Error('useI18n outside I18nProvider');
  return ctx;
}
