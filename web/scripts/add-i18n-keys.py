"""Add the Customers, Permissions and Notifications keys to the dashboard.

Run once: python scripts/add-i18n-keys.py

Written as a script rather than hand-edited because i18n.tsx holds two
dictionaries that must stay in step, and adding forty keys to each by hand is
how one of them ends up with thirty-nine.
"""

import io
import re

EN = {
    'nav.customers': 'Customers',
    'nav.notifications': 'Notifications',

    'customers.title': 'Customers',
    'customers.subtitle': 'Everybody who buys internet, and what they hold.',
    'customers.search': 'Search by name, phone or email',
    'customers.name': 'Name',
    'customers.phone': 'Phone',
    'customers.codes': 'Codes',
    'customers.dataLeft': 'Data left',
    'customers.spent': 'Spent',
    'customers.joined': 'Joined',
    'customers.none': 'No customers match that.',
    'customers.showing': 'Showing {shown} of {total}',
    'customers.unlimited': 'Unlimited',
    'customers.allRoles': 'All roles',

    'customer.title': 'Customer',
    'customer.cards': 'Cards',
    'customer.noCards': 'This customer has never had a card.',
    'customer.gift': 'For someone else',
    'customer.own': 'Theirs',
    'customer.orders': 'Orders',
    'customer.pending': 'Pending',
    'customer.devices': 'Devices',
    'customer.tickets': 'Open tickets',
    'customer.used': 'used',
    'customer.expires': 'Expires',
    'customer.notStarted': 'Not started',
    'customer.noCode': (
        'Codes are never shown here. There is no password in NetLink — the '
        'code is the whole credential, so anybody who could read one could use '
        'that customer’s internet. If they have lost theirs, issue a new '
        'one from the app.'
    ),
    'customer.permissions': 'Permissions',
    'customer.permissionsSubtitle': 'What this staff member may see and do.',
    'customer.savePermissions': 'Save permissions',
    'customer.permissionsSaved': 'Permissions saved.',
    'customer.staffOnly': (
        'Only staff hold permissions. An admin may do everything, and a '
        'customer reaches none of these screens.'
    ),

    'notify.title': 'Notifications',
    'notify.subtitle': (
        'Send a message to customers. It reaches real phones and cannot be '
        'recalled.'
    ),
    'notify.type': 'Kind',
    'notify.typePromo': 'Offer',
    'notify.typeSystem': 'Service announcement',
    'notify.typePromoHint': 'Only customers who turned offers on will receive it.',
    'notify.typeSystemHint': (
        'Everybody receives it. Use this for outages and changes to the '
        'service, not for marketing.'
    ),
    'notify.audience': 'Who',
    'notify.audienceAll': 'All customers',
    'notify.audienceActive': 'Customers with a usable code',
    'notify.audienceInactive': 'Customers with no usable code',
    'notify.titleAr': 'Title (Arabic)',
    'notify.titleEn': 'Title (English)',
    'notify.bodyAr': 'Message (Arabic)',
    'notify.bodyEn': 'Message (English)',
    'notify.bothLanguages': (
        'Both languages are required. The app shows whichever matches the '
        'phone, so a missing one renders as an empty line.'
    ),
    'notify.deepLink': 'Opens (optional)',
    'notify.check': 'Check who would get this',
    'notify.recipients': '{n} customers would receive this.',
    'notify.nobody': 'Nobody would receive this.',
    'notify.nobodyPromo': (
        'Offers are off by default and nobody has turned them on, so an offer '
        'reaches no one. A service announcement would still reach everybody.'
    ),
    'notify.send': 'Send to {n} customers',
    'notify.confirm': 'Send this to {n} customers?',
    'notify.confirmBody': (
        'There is no undo. Once their phones have buzzed, the only remedy is a '
        'second message.'
    ),
    'notify.sent': 'Sent to {n} customers.',
    'notify.sentNote': (
        'That is how many will see it in the bell. How many phones actually '
        'buzz depends on who has the app installed and notifications allowed.'
    ),
}

AR = {
    'nav.customers': 'العملاء',
    'nav.notifications': 'الإشعارات',

    'customers.title': 'العملاء',
    'customers.subtitle': 'كل من يشتري الإنترنت، وما لديه.',
    'customers.search': 'ابحث بالاسم أو الرقم أو البريد',
    'customers.name': 'الاسم',
    'customers.phone': 'رقم الجوال',
    'customers.codes': 'الرموز',
    'customers.dataLeft': 'المتبقي',
    'customers.spent': 'المدفوع',
    'customers.joined': 'تاريخ الانضمام',
    'customers.none': 'لا يوجد عملاء مطابقون.',
    'customers.showing': 'عرض {shown} من {total}',
    'customers.unlimited': 'غير محدود',
    'customers.allRoles': 'كل الأدوار',

    'customer.title': 'العميل',
    'customer.cards': 'البطاقات',
    'customer.noCards': 'لم تكن لدى هذا العميل أي بطاقة.',
    'customer.gift': 'لشخص آخر',
    'customer.own': 'له',
    'customer.orders': 'الطلبات',
    'customer.pending': 'قيد الانتظار',
    'customer.devices': 'الأجهزة',
    'customer.tickets': 'تذاكر مفتوحة',
    'customer.used': 'مستخدم',
    'customer.expires': 'ينتهي',
    'customer.notStarted': 'لم يبدأ',
    'customer.noCode': (
        'لا تُعرض الرموز هنا أبداً. '
        'لا توجد كلمة مرور في نت لينك — '
        'الرمز هو بيانات الدخول كاملة، '
        'فمن يستطيع قراءته يستطيع استخدام إنترنت العميل.'
    ),
    'customer.permissions': 'الصلاحيات',
    'customer.permissionsSubtitle': 'ما يمكن لهذا الموظف رؤيته وفعله.',
    'customer.savePermissions': 'حفظ الصلاحيات',
    'customer.permissionsSaved': 'تم حفظ الصلاحيات.',
    'customer.staffOnly': (
        'الصلاحيات للموظفين فقط. '
        'المدير يستطيع كل شيء، '
        'والعميل لا يصل إلى هذه الشاشات.'
    ),

    'notify.title': 'الإشعارات',
    'notify.subtitle': (
        'أرسل رسالة إلى العملاء. '
        'تصل إلى هواتف حقيقية ولا يمكن التراجع عنها.'
    ),
    'notify.type': 'النوع',
    'notify.typePromo': 'عرض',
    'notify.typeSystem': 'إعلان خدمة',
    'notify.typePromoHint': 'يصل فقط إلى العملاء الذين فعّلوا العروض.',
    'notify.typeSystemHint': (
        'يصل إلى الجميع. '
        'استخدمه للأعطال وتغييرات الخدمة، لا للتسويق.'
    ),
    'notify.audience': 'إلى من',
    'notify.audienceAll': 'كل العملاء',
    'notify.audienceActive': 'العملاء الذين لديهم رمز صالح',
    'notify.audienceInactive': 'العملاء بلا رمز صالح',
    'notify.titleAr': 'العنوان (عربي)',
    'notify.titleEn': 'العنوان (إنجليزي)',
    'notify.bodyAr': 'الرسالة (عربي)',
    'notify.bodyEn': 'الرسالة (إنجليزي)',
    'notify.bothLanguages': (
        'اللغتان مطلوبتان. '
        'يعرض التطبيق ما يطابق لغة الهاتف، '
        'والناقص يظهر سطراً فارغاً.'
    ),
    'notify.deepLink': 'يفتح (اختياري)',
    'notify.check': 'تحقق من عدد المستلمين',
    'notify.recipients': 'سيستلمها {n} عميلاً.',
    'notify.nobody': 'لن يستلمها أحد.',
    'notify.nobodyPromo': (
        'العروض معطّلة افتراضياً ولم يفعّلها أحد، '
        'لذا لن يصل العرض إلى أحد. '
        'أما إعلان الخدمة فيصل إلى الجميع.'
    ),
    'notify.send': 'إرسال إلى {n} عميلاً',
    'notify.confirm': 'إرسال هذا إلى {n} عميلاً؟',
    'notify.confirmBody': (
        'لا يمكن التراجع. '
        'بعد أن تهتز هواتفهم، الحل الوحيد رسالة ثانية.'
    ),
    'notify.sent': 'أُرسلت إلى {n} عميلاً.',
    'notify.sentNote': (
        'هذا عدد من سيراها في الجرس. '
        'أما عدد الهواتف التي ستهتز '
        'فيعتمد على من ثبّت التطبيق وسمح بالإشعارات.'
    ),
}


def ts_literal(value: str) -> str:
    """A single-quoted TypeScript string."""
    return "'" + value.replace('\\', '\\\\').replace("'", "\\'") + "'"


def block(pairs: dict) -> str:
    return ''.join(
        '  %s: %s,\n' % (ts_literal(k), ts_literal(v)) for k, v in pairs.items()
    )


def main() -> None:
    path = 'src/lib/i18n.tsx'
    source = io.open(path, encoding='utf-8').read()

    if "'customers.title'" in source:
        print('already added; nothing to do')
        return

    marker = '};\n\nconst ar: Dict = {'
    at = source.index(marker)
    source = source[:at] + block(EN) + source[at:]

    # The Arabic dictionary is the next object literal; its closing brace is
    # the first "\n};\n" after its declaration.
    start = source.index('const ar: Dict = {')
    end = start + re.search(r'\n};\n', source[start:]).start() + 1
    source = source[:end] + block(AR) + source[end:]

    io.open(path, 'w', encoding='utf-8', newline='').write(source)
    print('added %d English and %d Arabic keys' % (len(EN), len(AR)))


if __name__ == '__main__':
    main()
