"""Add the keys for refusing a rate above what we sell for.

Run once: python scripts/add-rate-guard-keys.py
"""

import io
import re

EN = {
    'operators.aboveRetail': 'This rate costs more than we sell for.',
    'operators.aboveRetailTitle': 'This rate loses money on every gigabyte',
    'operators.aboveRetailBody': (
        '{rate} per GB is more than {ceiling}, which is what "{package}" '
        'sells a gigabyte for at {price}. Every gigabyte this operator '
        'serves at this rate costs us more than the customer paid.'
    ),
    'operators.aboveRetailAgain': (
        'Press Save again to agree it anyway. It will be recorded in the '
        'audit log as a rate knowingly agreed above what we sell for.'
    ),
}

AR = {
    'operators.aboveRetail': 'هذا السعر أعلى مما نبيع به.',
    'operators.aboveRetailTitle': 'هذا السعر يخسر في كل جيجابايت',
    'operators.aboveRetailBody': (
        '{rate} للجيجا أعلى من {ceiling}، '
        'وهو ما تبيع به «{package}» الجيجا عند {price}. '
        'كل جيجابايت يقدّمه هذا المشغّل بهذا السعر '
        'يكلّفنا أكثر مما دفعه العميل.'
    ),
    'operators.aboveRetailAgain': (
        'اضغط حفظ مرة أخرى للموافقة رغم ذلك. '
        'سيُسجَّل في سجل التدقيق أنه سعر اتُّفق عليه عن علم '
        'فوق ما نبيع به.'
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

    if "'operators.aboveRetail'" in source:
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
