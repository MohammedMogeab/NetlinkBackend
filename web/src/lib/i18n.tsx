import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';

/**
 * Arabic and English, with Arabic first.
 *
 * ─── Why this is not a translation layer added later ─────────────────────
 *
 * The direction of the document changes the layout, not just the words. A
 * sidebar on the left in English is on the right in Arabic; a chevron that means
 * "forward" points the other way; a table's first column moves. Retrofitting
 * that into a finished English UI means revisiting every component, and the
 * usual result is an Arabic mode where half the screen is still mirrored wrong.
 *
 * So `dir` is set on <html> and the layout is written in logical properties
 * (start/end, not left/right) from the beginning. Tailwind's ms-/me-/ps-/pe-
 * utilities do this; `ml-`/`mr-` do not, and should not appear in this codebase.
 *
 * ─── Numbers stay Western ────────────────────────────────────────────────
 *
 * Deliberately: 'ar' formatting, not 'ar-EG'. Access codes, tunnel addresses,
 * NAS identifiers, basis points and prices are all read against a terminal, a
 * router config or a bank statement that uses Western digits. Rendering ٧٧١ next
 * to a phone number somebody has to type back in is how transcription errors
 * happen.
 */

export type Lang = 'ar' | 'en';

const STORAGE_KEY = 'netlink.lang';

type Dict = Record<string, string>;

const en: Dict = {
  'app.name': 'NetLink',
  'app.tagline': 'Connect people. Empower communities.',

  'nav.overview': 'Overview',
  'nav.operators': 'Operators',
  'nav.sites': 'Sites',
  'nav.routers': 'Routers',
  'nav.packages': 'Packages',
  'nav.staff': 'Team',
  'nav.audit': 'Audit log',
  'nav.signOut': 'Sign out',
  'nav.docs': 'Guide',

  'docs.title': 'The team guide',
  'docs.subtitle': 'How this system is used, and what it deliberately does not do.',
  'docs.back': 'All pages',
  'docs.previous': 'Previous',
  'docs.next': 'Next',
  'docs.missing': 'That page is not in the guide.',

  'login.title': 'Sign in',
  'login.phone': 'Phone',
  'login.password': 'Password',
  'login.submit': 'Sign in',
  'login.working': 'Signing in…',
  'login.needsCode':
    'This account needs a one-time code, which the dashboard does not handle yet. Use netlinkctl.',

  'common.search': 'Search',
  'common.loading': 'Loading…',
  'common.none': 'Nothing here yet',
  'common.cancel': 'Cancel',
  'common.save': 'Save',
  'common.create': 'Create',
  'common.close': 'Close',
  'common.retry': 'Try again',
  'common.copy': 'Copy',
  'common.copied': 'Copied',
  'common.download': 'Download',
  'common.reason': 'Why (recorded)',
  'common.reasonHint': 'In six months this is worth more than knowing only that it changed.',
  'common.requestId': 'Request',
  'common.of': 'of',
  'common.all': 'All',
  'common.yes': 'Yes',
  'common.no': 'No',
  'common.never': 'Never',
  'common.unknown': 'Unknown',
  'common.refresh': 'Refresh',

  'role.staff': 'Staff',
  'role.admin': 'Admin',
  'role.adminOnly': 'Admin only',
  'role.cannot': 'This account cannot do that.',

  'operators.title': 'Operators',
  'operators.subtitle': 'The businesses that own the routers.',
  'operators.new': 'New operator',
  'operators.legalName': 'Legal name',
  'operators.share': 'Revenue share',
  'operators.shareHint': 'Basis points. 1500 is 15%. Never a decimal.',
  'operators.sites': 'Sites',
  'operators.routers': 'Routers',
  'operators.status': 'Status',
  'operators.edit': 'Change',
  'operators.suspendNote':
    'Suspending is a business status. It does not stop their routers — customers stay online.',

  'sites.title': 'Sites',
  'sites.subtitle': 'One shop, cafe or building.',
  'sites.new': 'New site',
  'sites.name': 'Name',
  'sites.city': 'City',
  'sites.district': 'District',
  'sites.operator': 'Operator',

  'routers.title': 'Routers',
  'routers.subtitle': 'Every router, and how far it got.',
  'routers.new': 'Enrol a router',
  'routers.name': 'Name',
  'routers.nas': 'NAS identifier',
  'routers.nasWarning':
    'This decides which operator is paid. Wrong here means the money goes to the wrong person, and it cannot be repointed later.',
  'routers.version': 'RouterOS version',
  'routers.board': 'Board',
  'routers.address': 'Tunnel address',
  'routers.key': 'Key',
  'routers.keyWaiting': 'Waiting',
  'routers.keyRecorded': 'Recorded',
  'routers.revision': 'Revision',
  'routers.lastSeen': 'Last seen',
  'routers.hotspotProfile': 'Hotspot profile',
  'routers.hotspotHint': 'Leave blank for hsprof1. Wrong here and the hotspot never uses RADIUS.',
  'routers.listenPort': 'Listen port',
  'routers.confirm': 'Confirm key',
  'routers.publicKey': 'Public key',
  'routers.publicKeyHint': '44 characters, from /interface/wireguard print',
  'routers.goLive': 'Take it live',
  'routers.goLiveWarning':
    'This only checks that a key was recorded. It does not check the tunnel, RADIUS or the walled garden.',
  'routers.script': 'Configuration script',
  'routers.scriptWarning':
    'This holds the RADIUS secret and the preshared key in the clear. Do not put it in a chat group. Delete it once it is applied.',
  'routers.scriptNext':
    'The operator pastes this into Winbox → New Terminal. Then read the public key with /interface/wireguard print and confirm it here.',
  'routers.waitMinute': 'Wait a minute after confirming — a timer rewrites the server side.',

  'status.enrolling': 'Enrolling',
  'status.live': 'Live',
  'status.suspended': 'Suspended',
  'status.offline': 'Offline',
  'status.pending': 'Pending',
  'status.active': 'Active',
  'status.ended': 'Ended',

  'packages.title': 'Packages',
  'packages.subtitle': 'A package is a price. Admin only.',
  'packages.new': 'New package',
  'packages.nameAr': 'Arabic name',
  'packages.nameArHint': 'Not optional. Most customers cannot read the English name.',
  'packages.nameEn': 'English name',
  'packages.price': 'Price',
  'packages.priceHint': 'Minor units, no decimal point. 150000 is 150,000 rials.',
  'packages.days': 'Valid for (days)',
  'packages.daysHint': 'Counted from first use, not from the sale.',
  'packages.data': 'Data (GB)',
  'packages.dataHint': 'Leave empty for unlimited. Zero is not unlimited and is refused.',
  'packages.hours': 'Time (hours)',
  'packages.up': 'Upload (Mbps)',
  'packages.down': 'Download (Mbps)',
  'packages.speedHint': 'These apply whether or not you change them.',
  'packages.idle': 'Idle timeout (minutes)',
  'packages.idleHint':
    'On an hourly package, without this a customer who walks away keeps draining the hours he paid for.',
  'packages.session': 'Re-login every (minutes)',
  'packages.region': 'Region',
  'packages.limit': 'Limit',
  'packages.onSale': 'On sale',
  'packages.retire': 'Take off sale',
  'packages.retireNote': 'Cards already sold keep working. Nothing is deleted.',
  'packages.showRetired': 'Include retired',
  'packages.unlimited': 'Unlimited',

  'staff.title': 'Team',
  'staff.subtitle': 'Who can use any of this.',
  'staff.new': 'New login',
  'staff.fullName': 'Full name',
  'staff.phone': 'Phone',
  'staff.password': 'Password',
  'staff.role': 'Role',
  'staff.passwordNote': 'Tell them the password yourself. It is not stored, only its hash.',
  'staff.roleNote': 'The line is money, not seniority. Give most people staff.',

  'audit.title': 'Audit log',
  'audit.subtitle': 'Who did what, when, and why.',
  'audit.when': 'When',
  'audit.who': 'Who',
  'audit.action': 'Action',
  'audit.target': 'Target',
  'audit.why': 'Why',
  'audit.verify': 'Check the chain',
  'audit.verifying': 'Walking the chain…',
  'audit.intact': 'The audit log is intact.',
  'audit.broken': 'THE AUDIT LOG HAS BEEN CHANGED',
  'audit.brokenHelp':
    'A row was edited, removed or reordered after it was written. Everything from that position on cannot be relied on.',
  'audit.noSchedule': 'Nothing checks this automatically yet. Run it yourself about once a week.',
  'audit.more': 'Load older',
  'audit.filterAction': 'Action',
  'audit.filterTarget': 'Target id',

  'overview.title': 'Overview',
  'overview.liveRouters': 'Routers live',
  'overview.enrolling': 'Still enrolling',
  'overview.operators': 'Operators',
  'overview.packages': 'Packages on sale',
  'overview.stuck': 'Waiting for the operator to run the script',
  'overview.recent': 'Recent activity',
};

const ar: Dict = {
  'app.name': 'نت لينك',
  'app.tagline': 'نربط الناس. نُمكّن المجتمعات.',

  'nav.overview': 'نظرة عامة',
  'nav.operators': 'المشغّلون',
  'nav.sites': 'المواقع',
  'nav.routers': 'الراوترات',
  'nav.packages': 'الباقات',
  'nav.staff': 'الفريق',
  'nav.audit': 'سجل التدقيق',
  'nav.signOut': 'تسجيل الخروج',
  'nav.docs': 'الدليل',

  'docs.title': 'دليل الفريق',
  'docs.subtitle': 'كيف يُستخدم هذا النظام، وما لا يفعله عمداً.',
  'docs.back': 'كل الصفحات',
  'docs.previous': 'السابق',
  'docs.next': 'التالي',
  'docs.missing': 'هذه الصفحة ليست في الدليل.',

  'login.title': 'تسجيل الدخول',
  'login.phone': 'رقم الهاتف',
  'login.password': 'كلمة المرور',
  'login.submit': 'دخول',
  'login.working': 'جارٍ الدخول…',
  'login.needsCode': 'هذا الحساب يحتاج رمزاً لمرة واحدة، ولوحة التحكم لا تدعمه بعد. استخدم netlinkctl.',

  'common.search': 'بحث',
  'common.loading': 'جارٍ التحميل…',
  'common.none': 'لا يوجد شيء بعد',
  'common.cancel': 'إلغاء',
  'common.save': 'حفظ',
  'common.create': 'إنشاء',
  'common.close': 'إغلاق',
  'common.retry': 'حاول مرة أخرى',
  'common.copy': 'نسخ',
  'common.copied': 'تم النسخ',
  'common.download': 'تنزيل',
  'common.reason': 'السبب (يُسجَّل)',
  'common.reasonHint': 'بعد ستة أشهر، هذا أهم من معرفة أن شيئاً قد تغيّر فقط.',
  'common.requestId': 'الطلب',
  'common.of': 'من',
  'common.all': 'الكل',
  'common.yes': 'نعم',
  'common.no': 'لا',
  'common.never': 'أبداً',
  'common.unknown': 'غير معروف',
  'common.refresh': 'تحديث',

  'role.staff': 'موظف',
  'role.admin': 'مدير',
  'role.adminOnly': 'للمدير فقط',
  'role.cannot': 'هذا الحساب لا يملك صلاحية ذلك.',

  'operators.title': 'المشغّلون',
  'operators.subtitle': 'الجهات التي تملك الراوترات.',
  'operators.new': 'مشغّل جديد',
  'operators.legalName': 'الاسم القانوني',
  'operators.share': 'حصة الإيراد',
  'operators.shareHint': 'بالنقاط الأساسية. 1500 تعني 15%. لا تستخدم الكسور العشرية.',
  'operators.sites': 'المواقع',
  'operators.routers': 'الراوترات',
  'operators.status': 'الحالة',
  'operators.edit': 'تعديل',
  'operators.suspendNote': 'الإيقاف حالة إدارية فقط. لا يوقف راوتراتهم — العملاء يبقون متصلين.',

  'sites.title': 'المواقع',
  'sites.subtitle': 'محل أو مقهى أو مبنى واحد.',
  'sites.new': 'موقع جديد',
  'sites.name': 'الاسم',
  'sites.city': 'المدينة',
  'sites.district': 'المديرية',
  'sites.operator': 'المشغّل',

  'routers.title': 'الراوترات',
  'routers.subtitle': 'كل راوتر، وإلى أين وصل.',
  'routers.new': 'تسجيل راوتر',
  'routers.name': 'الاسم',
  'routers.nas': 'معرّف NAS',
  'routers.nasWarning':
    'هذا يحدد المشغّل الذي يُدفع له. الخطأ هنا يعني ذهاب المال للشخص الخطأ، ولا يمكن تغييره لاحقاً.',
  'routers.version': 'إصدار RouterOS',
  'routers.board': 'الجهاز',
  'routers.address': 'عنوان النفق',
  'routers.key': 'المفتاح',
  'routers.keyWaiting': 'بانتظاره',
  'routers.keyRecorded': 'مُسجَّل',
  'routers.revision': 'المراجعة',
  'routers.lastSeen': 'آخر ظهور',
  'routers.hotspotProfile': 'ملف الهوتسبوت',
  'routers.hotspotHint': 'اتركه فارغاً لـ hsprof1. الخطأ هنا يعني أن الهوتسبوت لن يستخدم RADIUS.',
  'routers.listenPort': 'منفذ الاستماع',
  'routers.confirm': 'تأكيد المفتاح',
  'routers.publicKey': 'المفتاح العام',
  'routers.publicKeyHint': '44 حرفاً، من /interface/wireguard print',
  'routers.goLive': 'تشغيله',
  'routers.goLiveWarning':
    'هذا يتحقق فقط من تسجيل المفتاح. لا يتحقق من النفق ولا RADIUS ولا البوابة المسموحة.',
  'routers.script': 'ملف الإعداد',
  'routers.scriptWarning':
    'يحتوي على سر RADIUS والمفتاح المشترك بشكل واضح. لا ترسله في مجموعة محادثة. احذفه بعد تطبيقه.',
  'routers.scriptNext':
    'يلصقه المشغّل في Winbox ← New Terminal. ثم اقرأ المفتاح العام بـ /interface/wireguard print وأكّده هنا.',
  'routers.waitMinute': 'انتظر دقيقة بعد التأكيد — مؤقّت على الخادم يعيد كتابة الإعداد.',

  'status.enrolling': 'قيد التسجيل',
  'status.live': 'يعمل',
  'status.suspended': 'موقوف',
  'status.offline': 'غير متصل',
  'status.pending': 'قيد الانتظار',
  'status.active': 'نشط',
  'status.ended': 'منتهٍ',

  'packages.title': 'الباقات',
  'packages.subtitle': 'الباقة هي سعر. للمدير فقط.',
  'packages.new': 'باقة جديدة',
  'packages.nameAr': 'الاسم بالعربية',
  'packages.nameArHint': 'ليس اختيارياً. معظم العملاء لا يقرؤون الاسم الإنجليزي.',
  'packages.nameEn': 'الاسم بالإنجليزية',
  'packages.price': 'السعر',
  'packages.priceHint': 'بالوحدات الصغرى، بدون فاصلة عشرية. 150000 تعني 150,000 ريال.',
  'packages.days': 'صالحة لـ (أيام)',
  'packages.daysHint': 'تُحسب من أول استخدام، لا من تاريخ البيع.',
  'packages.data': 'البيانات (غيغا)',
  'packages.dataHint': 'اتركه فارغاً لغير محدود. الصفر ليس غير محدود ويُرفض.',
  'packages.hours': 'الوقت (ساعات)',
  'packages.up': 'الرفع (ميغابت)',
  'packages.down': 'التنزيل (ميغابت)',
  'packages.speedHint': 'تُطبَّق سواء غيّرتها أم لا.',
  'packages.idle': 'مهلة الخمول (دقائق)',
  'packages.idleHint':
    'في الباقات بالساعة، بدونها يستمر استهلاك ساعات العميل وهو بعيد عن الجهاز.',
  'packages.session': 'إعادة الدخول كل (دقائق)',
  'packages.region': 'المنطقة',
  'packages.limit': 'الحد',
  'packages.onSale': 'معروضة',
  'packages.retire': 'سحبها من البيع',
  'packages.retireNote': 'البطاقات المُباعة تستمر بالعمل. لا يُحذف شيء.',
  'packages.showRetired': 'إظهار المسحوبة',
  'packages.unlimited': 'غير محدود',

  'staff.title': 'الفريق',
  'staff.subtitle': 'من يستطيع استخدام هذا.',
  'staff.new': 'حساب جديد',
  'staff.fullName': 'الاسم الكامل',
  'staff.phone': 'رقم الهاتف',
  'staff.password': 'كلمة المرور',
  'staff.role': 'الصلاحية',
  'staff.passwordNote': 'أبلغهم كلمة المرور بنفسك. لا تُخزَّن، تُخزَّن بصمتها فقط.',
  'staff.roleNote': 'الفارق هو المال، لا الأقدمية. أعطِ معظم الفريق صلاحية موظف.',

  'audit.title': 'سجل التدقيق',
  'audit.subtitle': 'من فعل ماذا، ومتى، ولماذا.',
  'audit.when': 'الوقت',
  'audit.who': 'من',
  'audit.action': 'الإجراء',
  'audit.target': 'الهدف',
  'audit.why': 'السبب',
  'audit.verify': 'فحص السلسلة',
  'audit.verifying': 'جارٍ فحص السلسلة…',
  'audit.intact': 'سجل التدقيق سليم.',
  'audit.broken': 'سجل التدقيق تم تغييره',
  'audit.brokenHelp':
    'تم تعديل أو حذف أو إعادة ترتيب سجل بعد كتابته. كل ما بعد ذلك الموضع لا يمكن الاعتماد عليه.',
  'audit.noSchedule': 'لا شيء يفحص هذا تلقائياً بعد. افحصه بنفسك مرة كل أسبوع تقريباً.',
  'audit.more': 'تحميل الأقدم',
  'audit.filterAction': 'الإجراء',
  'audit.filterTarget': 'معرّف الهدف',

  'overview.title': 'نظرة عامة',
  'overview.liveRouters': 'راوترات تعمل',
  'overview.enrolling': 'قيد التسجيل',
  'overview.operators': 'المشغّلون',
  'overview.packages': 'باقات معروضة',
  'overview.stuck': 'بانتظار تشغيل المشغّل للملف',
  'overview.recent': 'النشاط الأخير',
};

const dicts: Record<Lang, Dict> = { ar, en };

interface I18n {
  lang: Lang;
  dir: 'rtl' | 'ltr';
  setLang: (l: Lang) => void;
  t: (key: keyof typeof en) => string;
  /** Dates, always with Western digits. See the note at the top. */
  date: (iso?: string) => string;
  /** A price in minor units. */
  money: (minor: number, currency?: string) => string;
  num: (n: number) => string;
}

const Ctx = createContext<I18n | null>(null);

function stored(): Lang {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === 'ar' || v === 'en') return v;
  } catch {
    /* ignore */
  }
  return 'ar';
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(stored);
  const dir = lang === 'ar' ? 'rtl' : 'ltr';

  // On <html>, not on a wrapper div. Dialogs and tooltips render in a portal
  // outside the app tree, and a dir set on a div would leave them mirrored the
  // wrong way while everything else was right.
  useEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dir = dir;
  }, [lang, dir]);

  const value = useMemo<I18n>(() => {
    const dict = dicts[lang];

    // One lookup, used by t() and by date() for its "never" case.
    //
    // The fallback chain is deliberate: the chosen language, then English, then
    // the key itself. A missing Arabic string shows the English one, which is
    // readable; showing the raw key would not be, and showing an empty cell
    // would hide that anything is wrong at all.
    const tr = (key: TKey): string => dict[key] ?? en[key] ?? (key as string);

    // 'ar' and not 'ar-EG': Western digits. Arabic-Indic numerals next to a NAS
    // identifier or a price somebody types into a terminal cause transcription
    // errors, and every number in this dashboard is one somebody acts on.
    const locale = lang === 'ar' ? 'ar' : 'en-GB';
    const numbers = new Intl.NumberFormat(locale, { numberingSystem: 'latn' });

    return {
      lang,
      dir,
      setLang: (l) => {
        setLangState(l);
        try {
          localStorage.setItem(STORAGE_KEY, l);
        } catch {
          /* ignore */
        }
      },
      t: tr,
      date: (iso) => {
        if (!iso) return tr('common.never');
        const d = new Date(iso);
        if (Number.isNaN(d.getTime())) return iso;
        return new Intl.DateTimeFormat(locale, {
          dateStyle: 'medium',
          timeStyle: 'short',
          numberingSystem: 'latn',
        }).format(d);
      },
      money: (minor, currency = 'YER') => `${numbers.format(minor)} ${currency}`,
      num: (n) => numbers.format(n),
    };
  }, [lang, dir]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useI18n(): I18n {
  const v = useContext(Ctx);
  if (!v) throw new Error('useI18n outside I18nProvider');
  return v;
}

/** The translation keys, so a typo is a compile error rather than a blank cell. */
export type TKey = keyof typeof en;
