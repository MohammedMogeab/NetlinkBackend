"""Add the operator-detail and customer-usage keys.

Run once: python scripts/add-operator-detail-keys.py
"""

import io
import re

EN = {
    'opdetail.subtitle': 'What this operator served, and what it cost us.',
    'opdetail.routers': 'Routers',
    'opdetail.router': 'Router',
    'opdetail.site': 'Site',
    'opdetail.byHour': 'Hour of the day',
    'opdetail.byHourNote': (
        'When this operator is busy, in Asia/Aden. The shape of a day says '
        'more about a site than any total.'
    ),
    'opdetail.byRouter': 'By router',
    'opdetail.whoUsed': 'Who used it',
    'opdetail.whoUsedNote': (
        'Customers whose codes were seen at this operator this month, largest '
        'first. These add up to exactly the operator’s bill.'
    ),

    'cususage.title': 'Where the data went',
    'cususage.note': (
        'Which operator served this customer, and what each one charged us. '
        'One code works everywhere, so a customer can be served by several '
        'operators at different prices in the same month.'
    ),
    'cususage.paid': 'They paid',
    'cususage.cost': 'They cost us',
    'cususage.result': 'Result',
    'cususage.loss': (
        'This customer cost more to serve than they paid. That happens when '
        'their data was used at an operator whose rate is above what the '
        'package sells for.'
    ),
    'cususage.none': 'This customer used no data this month.',
}

AR = {
    'opdetail.subtitle': 'ما قدّمه هذا المشغّل، وما كلّفنا.',
    'opdetail.routers': 'الراوترات',
    'opdetail.router': 'الراوتر',
    'opdetail.site': 'الموقع',
    'opdetail.byHour': 'ساعات اليوم',
    'opdetail.byHourNote': (
        'متى يكون هذا المشغّل مشغولاً، بتوقيت عدن. '
        'شكل اليوم يقول عن الموقع أكثر من أي إجمالي.'
    ),
    'opdetail.byRouter': 'حسب الراوتر',
    'opdetail.whoUsed': 'من استخدمه',
    'opdetail.whoUsedNote': (
        'العملاء الذين ظهرت رموزهم عند هذا المشغّل هذا الشهر، الأكبر أولاً. '
        'مجموعهم يساوي فاتورة المشغّل بالضبط.'
    ),

    'cususage.title': 'أين ذهبت البيانات',
    'cususage.note': (
        'أي مشغّل خدم هذا العميل، وكم حاسبَنا كلٌّ منهم. '
        'الرمز الواحد يعمل في كل مكان، '
        'فقد يخدم العميلَ عدة مشغّلين بأسعار مختلفة في الشهر نفسه.'
    ),
    'cususage.paid': 'دفع',
    'cususage.cost': 'كلّفنا',
    'cususage.result': 'النتيجة',
    'cususage.loss': (
        'كلّف هذا العميل أكثر مما دفع. '
        'يحدث ذلك عندما تُستهلك بياناته عند مشغّل سعره أعلى مما تُباع به الباقة.'
    ),
    'cususage.none': 'لم يستخدم هذا العميل أي بيانات هذا الشهر.',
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

    if "'opdetail.subtitle'" in source:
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
