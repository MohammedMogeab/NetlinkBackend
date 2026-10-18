"""Add the Finance screen's keys.

Run once: python scripts/add-finance-keys.py
"""

import io
import re

EN = {
    'nav.finance': 'Finance',

    'finance.title': 'Finance',
    'finance.subtitle': 'What we earned, what we paid operators, and the difference.',

    'finance.revenue': 'Revenue',
    'finance.cost': 'Paid to operators',
    'finance.margin': 'Kept',
    'finance.blended': 'Real cost per GB',
    'finance.perGb': 'across every operator',
    'finance.noSales': 'nothing sold this month',

    'finance.byDay': 'Day by day',
    'finance.byPackage': 'Each package',
    'finance.byPackageNote': (
        'Cost is the traffic used by cards from this package, priced where it '
        'was served. A package whose cost per GB is above its price loses '
        'money every time somebody uses it.'
    ),
    'finance.package': 'Package',
    'finance.sold': 'Sold',
    'finance.costPerGb': 'Cost per GB',

    'finance.byOperator': 'Each operator',
    'finance.byOperatorNote': (
        'What each operator served and is owed. These are the same figures '
        'their statement will show.'
    ),
    'finance.operator': 'Operator',
    'finance.customers': 'Codes seen',
    'finance.data': 'Data',
    'finance.rate': 'Rate',
    'finance.share': 'Share of cost',
    'finance.noRate': 'no agreed rate',

    'finance.nothing': 'Nothing happened this month.',
    'finance.footnote': (
        '{gb} served · {cards} codes used · {buyers} customers bought. '
        'Amounts are priced day by day at the rate agreed for that day, the '
        'same way operator statements are.'
    ),

    'finance.alertLosing': (
        '{n} package(s) lost money this month: {names}. Either the price is '
        'too low or an operator serving it costs too much.'
    ),
    'finance.alertNoRate': (
        '{n} operator(s) served traffic with no agreed rate. Their cost is '
        'NOT in the totals above, and their month cannot be invoiced until a '
        'rate covers it.'
    ),
    'finance.alertUnbilled': (
        '{gb} was served that matched no code. We are charged for it and '
        'nobody was charged for it.'
    ),
}

AR = {
    'nav.finance': 'المالية',

    'finance.title': 'المالية',
    'finance.subtitle': 'ما حصّلناه، وما دفعناه للمشغّلين، والفرق بينهما.',

    'finance.revenue': 'الإيراد',
    'finance.cost': 'المدفوع للمشغّلين',
    'finance.margin': 'المتبقي لنا',
    'finance.blended': 'التكلفة الحقيقية للجيجا',
    'finance.perGb': 'على مستوى كل المشغّلين',
    'finance.noSales': 'لا مبيعات هذا الشهر',

    'finance.byDay': 'يوماً بيوم',
    'finance.byPackage': 'حسب الباقة',
    'finance.byPackageNote': (
        'التكلفة هي استهلاك بطاقات هذه الباقة، '
        'مسعّراً حيث استُهلك. '
        'الباقة التي تتجاوز تكلفة الجيجا فيها سعرها تخسر في كل استخدام.'
    ),
    'finance.package': 'الباقة',
    'finance.sold': 'المُباع',
    'finance.costPerGb': 'تكلفة الجيجا',

    'finance.byOperator': 'حسب المشغّل',
    'finance.byOperatorNote': (
        'ما قدّمه كل مشغّل وما له علينا. '
        'هذه هي نفس الأرقام التي ستظهر في كشفه.'
    ),
    'finance.operator': 'المشغّل',
    'finance.customers': 'الرموز المستخدمة',
    'finance.data': 'البيانات',
    'finance.rate': 'السعر',
    'finance.share': 'النسبة من التكلفة',
    'finance.noRate': 'لا سعر متفق عليه',

    'finance.nothing': 'لم يحدث شيء هذا الشهر.',
    'finance.footnote': (
        '{gb} مُقدَّمة · {cards} رمزاً مستخدماً · {buyers} عميلاً اشتروا. '
        'تُسعَّر المبالغ يوماً بيوم بالسعر المتفق عليه لذلك اليوم، '
        'تماماً كما تُسعَّر كشوف المشغّلين.'
    ),

    'finance.alertLosing': (
        'خسرت {n} باقة هذا الشهر: {names}. '
        'إما أن السعر منخفض أو أن مشغّلاً يقدّمها تكلفته مرتفعة.'
    ),
    'finance.alertNoRate': (
        '{n} مشغّل قدّم خدمة بلا سعر متفق عليه. '
        'تكلفته غير محتسبة في المجاميع أعلاه، '
        'ولا يمكن إصدار كشف شهره حتى يُحدَّد سعر يغطيه.'
    ),
    'finance.alertUnbilled': (
        '{gb} قُدِّمت ولم تطابق أي رمز. '
        'نُحاسَب عليها ولم يُحاسَب عليها أحد.'
    ),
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

    if "'finance.title'" in source:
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
