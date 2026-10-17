"""Add the permissions-grid, team and access-denied keys.

Run once: python scripts/add-permission-keys.py

A script rather than a hand edit for the same reason as add-i18n-keys.py:
i18n.tsx holds two dictionaries that must stay in step, and adding thirty keys
to each by hand is how one of them ends up with twenty-nine.
"""

import io
import re

EN = {
    # ─── The grid ────────────────────────────────────────────────────────
    'perm.title': 'Permissions',
    'perm.subtitle': (
        'What this person may see and change. Ticking a box takes effect the '
        'next time they load the dashboard.'
    ),
    'perm.area': 'Area',
    'perm.tier.read': 'See',
    'perm.tier.write': 'Change',
    'perm.tier.danger': 'Cannot be undone',
    'perm.presets': 'Start from:',
    'perm.preset.support': 'Support',
    'perm.preset.field': 'Field work',
    'perm.preset.finance': 'Accounts',
    'perm.clearAll': 'Clear all',
    'perm.clearRow': 'Click to clear this row',
    'perm.save': 'Save permissions',
    'perm.savedNote': 'Saved.',
    'perm.unsaved': 'Not saved yet',
    'perm.discard': 'Discard changes',
    'perm.count': '{n} of {total} granted',
    'perm.dangerGranted': 'You are granting these, and they cannot be undone',
    'perm.adminAll': 'An admin may do everything.',
    'perm.adminWhy': (
        'Admins hold no permissions of their own — they pass every check by '
        'being an admin. That is deliberate: if permissions could be taken '
        'away from the last admin, nobody could grant them back.'
    ),
    'perm.staffOnly': (
        'Only staff hold permissions. A customer reaches none of these '
        'screens.'
    ),

    # ─── The team page ───────────────────────────────────────────────────
    'team.permissionsHeld': '{n} of {total}',
    'team.allPermissions': 'Everything',
    'team.nobody': 'No team accounts yet.',
    'team.roleFloor': 'The role sets the floor; permissions decide the rest.',
    'team.roleStaff': (
        'Staff reach only what they have been granted below. A new account '
        'starts with nothing.'
    ),
    'team.roleAdmin': (
        'Admin may do everything, and only an admin may create accounts, '
        'change a role, grant permissions, or read the audit log.'
    ),
    'team.open': 'Permissions',
    'team.member': 'Person',
    'team.role': 'Role',
    'team.granted': 'Granted',

    # ─── Being refused ───────────────────────────────────────────────────
    'access.denied': 'You do not have access to this screen.',
    'access.deniedBody': (
        'An admin can give you access. Nothing is wrong with your account.'
    ),
    'access.needs': 'This screen needs: {permission}',
    'access.loadFailed': 'We could not load what you are allowed to do.',
    'access.loadFailedBody': (
        'The sidebar is showing less than it should. This is not a change to '
        'your access.'
    ),
    'access.retry': 'Try again',
}

AR = {
    'perm.title': 'الصلاحيات',
    'perm.subtitle': (
        'ما يمكن لهذا الشخص رؤيته وتغييره. '
        'يسري التغيير عند فتحه للوحة في المرة القادمة.'
    ),
    'perm.area': 'القسم',
    'perm.tier.read': 'اطلاع',
    'perm.tier.write': 'تعديل',
    'perm.tier.danger': 'لا يمكن التراجع',
    'perm.presets': 'ابدأ من:',
    'perm.preset.support': 'الدعم',
    'perm.preset.field': 'العمل الميداني',
    'perm.preset.finance': 'الحسابات',
    'perm.clearAll': 'مسح الكل',
    'perm.clearRow': 'اضغط لمسح هذا الصف',
    'perm.save': 'حفظ الصلاحيات',
    'perm.savedNote': 'تم الحفظ.',
    'perm.unsaved': 'لم يُحفظ بعد',
    'perm.discard': 'تجاهل التغييرات',
    'perm.count': 'ممنوح {n} من {total}',
    'perm.dangerGranted': 'أنت تمنح هذه، ولا يمكن التراجع عنها',
    'perm.adminAll': 'المدير يستطيع كل شيء.',
    'perm.adminWhy': (
        'المدير لا يملك صلاحيات خاصة به — '
        'يتجاوز كل فحص لأنه مدير. '
        'هذا مقصود: لو أمكن سحب الصلاحيات من آخر مدير، '
        'لما استطاع أحد إعادتها.'
    ),
    'perm.staffOnly': (
        'الصلاحيات للموظفين فقط. '
        'العميل لا يصل إلى هذه الشاشات.'
    ),

    'team.permissionsHeld': '{n} من {total}',
    'team.allPermissions': 'كل شيء',
    'team.nobody': 'لا توجد حسابات فريق بعد.',
    'team.roleFloor': 'الدور يحدد الحد الأدنى، والصلاحيات تحدد الباقي.',
    'team.roleStaff': (
        'الموظف لا يصل إلا إلى ما مُنح له أدناه. '
        'الحساب الجديد يبدأ بلا شيء.'
    ),
    'team.roleAdmin': (
        'المدير يستطيع كل شيء، '
        'ووحده من يستطيع إنشاء الحسابات وتغيير الأدوار '
        'ومنح الصلاحيات وقراءة سجل التدقيق.'
    ),
    'team.open': 'الصلاحيات',
    'team.member': 'الشخص',
    'team.role': 'الدور',
    'team.granted': 'الممنوح',

    'access.denied': 'ليس لديك صلاحية لهذه الشاشة.',
    'access.deniedBody': (
        'يمكن للمدير منحك الصلاحية. لا توجد مشكلة في حسابك.'
    ),
    'access.needs': 'تحتاج هذه الشاشة إلى: {permission}',
    'access.loadFailed': 'تعذّر تحميل صلاحياتك.',
    'access.loadFailedBody': (
        'القائمة الجانبية تعرض أقل مما ينبغي. '
        'هذا ليس تغييراً في صلاحياتك.'
    ),
    'access.retry': 'حاول مرة أخرى',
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

    if "'perm.title'" in source:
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
