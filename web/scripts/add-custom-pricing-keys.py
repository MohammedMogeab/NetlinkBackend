"""Add the custom-package pricing and edit-price keys.

Run once: python scripts/add-custom-pricing-keys.py
"""

import io
import re

EN = {
    'custom.title': 'Build-your-own package',
    'custom.subtitle': (
        'What a customer pays when they choose their own size in the app. '
        'Until a price is set here, that screen cannot quote anything.'
    ),
    'custom.cost': 'A gigabyte costs you',
    'custom.costUnknown': 'not set',
    'custom.price': 'You sell a gigabyte for',
    'custom.priceHint': 'In riyals. Must be more than it costs you.',
    'custom.pricePlaceholder': 'e.g. 300',
    'custom.belowCost': (
        'This is at or below what a gigabyte costs you. Every one sold would '
        'lose money.'
    ),
    'custom.examples': 'What a customer would pay',
    'custom.examplesNote': (
        'Priced by the server with the same rule the customer’s quote uses, '
        'so these are the real figures.'
    ),
    'custom.size': 'Size',
    'custom.validity': 'Valid for',
    'custom.customerPays': 'Customer pays',
    'custom.gb': '{n} GB',
    'custom.days': '{n} days',
    'custom.factors': 'Longer cards cost more',
    'custom.factorsNote': (
        'A multiplier per duration. 1.0 is no change. A one-day card is often '
        'never finished; a ninety-day one almost always is, so it costs you '
        'more to honour.'
    ),
    'custom.takeOffSale': 'Take off sale',
    'custom.notOnSale': 'Not on sale — the app cannot quote a custom package.',

    'packages.editPrice': 'Price',
    'packages.editPriceNote': (
        'Changes what new customers pay. Anybody who already bought keeps the '
        'price they paid — that is stored on their order.'
    ),
    'packages.price': 'Price in riyals',
    'packages.priceHint': 'What the customer pays for this package.',
    'packages.priceInvalid': 'Enter a price greater than zero.',
}

AR = {
    'custom.title': 'الباقة المخصصة',
    'custom.subtitle': (
        'ما يدفعه العميل عندما يختار حجمه بنفسه في التطبيق. '
        'حتى يُحدَّد سعر هنا، لا تستطيع تلك الشاشة تسعير أي شيء.'
    ),
    'custom.cost': 'الجيجا تكلّفك',
    'custom.costUnknown': 'غير محدد',
    'custom.price': 'تبيع الجيجا بـ',
    'custom.priceHint': 'بالريال. يجب أن يكون أعلى من تكلفتها عليك.',
    'custom.pricePlaceholder': 'مثلاً 300',
    'custom.belowCost': (
        'هذا يساوي تكلفة الجيجا عليك أو أقل منها. '
        'كل جيجا تُباع بهذا السعر تخسر.'
    ),
    'custom.examples': 'ما سيدفعه العميل',
    'custom.examplesNote': (
        'يُسعِّرها الخادم بنفس القاعدة التي يُسعَّر بها عرض السعر للعميل، '
        'فهذه هي الأرقام الحقيقية.'
    ),
    'custom.size': 'الحجم',
    'custom.validity': 'الصلاحية',
    'custom.customerPays': 'يدفع العميل',
    'custom.gb': '{n} جيجا',
    'custom.days': '{n} يوم',
    'custom.factors': 'البطاقات الأطول أغلى',
    'custom.factorsNote': (
        'معامل لكل مدة. 1.0 يعني بلا تغيير. '
        'بطاقة يوم واحد غالباً لا تُستهلك كاملة، '
        'وبطاقة تسعين يوماً تُستهلك دائماً تقريباً، فتكلّفك أكثر.'
    ),
    'custom.takeOffSale': 'إيقاف البيع',
    'custom.notOnSale': 'غير معروضة للبيع — لا يستطيع التطبيق تسعير باقة مخصصة.',

    'packages.editPrice': 'السعر',
    'packages.editPriceNote': (
        'يغيّر ما يدفعه العملاء الجدد. '
        'من اشترى سابقاً يبقى على السعر الذي دفعه — فهو محفوظ في طلبه.'
    ),
    'packages.price': 'السعر بالريال',
    'packages.priceHint': 'ما يدفعه العميل مقابل هذه الباقة.',
    'packages.priceInvalid': 'أدخل سعراً أكبر من صفر.',
}


def ts_literal(value: str) -> str:
    return "'" + value.replace('\\', '\\\\').replace("'", "\\'") + "'"


def block(pairs: dict) -> str:
    return ''.join(
        '  %s: %s,\n' % (ts_literal(k), ts_literal(v)) for k, v in pairs.items()
    )


def main() -> None:
    path = 'src/lib/i18n.tsx'
    source = io.open(path, encoding='utf-8').read()

    if "'custom.title'" in source:
        print('already added; nothing to do')
        return

    marker = '};\n\nconst ar: Dict = {'
    at = source.index(marker)
    source = source[:at] + block(EN) + source[at:]

    start = source.index('const ar: Dict = {')
    end = start + re.search(r'\n};\n', source[start:]).start() + 1
    source = source[:end] + block(AR) + source[end:]

    io.open(path, 'w', encoding='utf-8', newline='').write(source)
    print('added %d English and %d Arabic keys' % (len(EN), len(AR)))


if __name__ == '__main__':
    main()
