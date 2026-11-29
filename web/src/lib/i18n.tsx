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
  'nav.applications': 'Applications',
  // ─── An operator's own login ──────────────────────────────────────────
  'contact.title': 'Operator login',
  'contact.none':
    'This operator has no login yet, so nobody on their side can see what we owe them. Create one and tell them the password yourself.',
  'contact.create': 'Create a login',
  'contact.createBody':
    'One login, for this operator only. It can read their statements and usage and nothing else.',
  'contact.replace': 'Replace the person',
  'contact.replaceBody': 'The person at the shop changed.',
  'contact.replaceHelp':
    'Replacing keeps the old account and removes only its access to this operator. It is not deleted, because the same person is often a customer with cards.',
  'contact.replaceWarning':
    'The current login stops working immediately. Make sure you have the new person on the phone before you press this.',
  'contact.reset': 'Reset the password',
  'contact.resetBody':
    'There is no self-service reset yet, so this is the only way back in for an operator who has forgotten theirs.',
  'contact.name': 'Their name',
  'contact.phone': 'Phone number',
  'contact.phoneHint': 'Starting with + and the country code. This becomes their username.',
  'contact.password': 'First password',
  'contact.newPassword': 'New password',
  'contact.passwordHint':
    'At least 8 characters. Say it to them; it is never shown again and never sent anywhere.',
  'contact.isUsername': 'this number is their username',
  'contact.manage': 'Login',


  // ─── Requests to join, from the public form ──────────────────────────
  'app.subtitle': 'People who asked to join, from the form on netlinks.dev. Oldest first.',
  'app.filterOpen': 'Waiting',
  'app.filterApproved': 'Approved',
  'app.filterRejected': 'Rejected',
  'app.emptyOpen': 'Nobody is waiting. Every application has been decided.',
  'app.emptyOther': 'Nothing here yet.',

  'app.who': 'Who',
  'app.where': 'Where',
  'app.size': 'What they say they have',
  'app.waiting': 'Waiting',
  'app.state': 'State',
  'app.shopsN': '{n} shops',
  'app.routersN': '{n} routers',
  'app.daysN': '{n} days',
  'app.inEnglish': 'Filled in English',

  'app.statusNew': 'New',
  'app.statusContacted': 'Called',
  'app.statusApproved': 'Approved',
  'app.statusRejected': 'Rejected',

  'app.markCalled': 'I called them',
  'app.approve': 'Approve',
  'app.reject': 'Reject',

  'app.approveTitle': 'Approve and create the operator',
  'app.approveBody':
    'Check the name and agree the price first. This cannot be undone from here.',
  'app.legalName': 'Legal name',
  'app.legalNameHint':
    'What goes on every invoice we pay them. The applicant typed this; correct it if it is wrong.',
  'app.rate': 'Price per GB',
  'app.rateHint': 'In rials. 150.00 means we pay 150 rials for every gigabyte they serve.',
  'app.rateEmptyWarning':
    'No price yet. The operator is created and cannot be invoiced until a rate is agreed — which is safe, but somebody has to come back and set it.',

  'app.loginTitle': 'Their login',
  'app.loginBody':
    'Created now, so they can read their statements. This is the only way the operator role is ever granted. Tell them the password yourself — it is not sent anywhere.',
  'app.contactName': 'Contact name',
  'app.phone': 'Phone number',
  'app.phoneHint': 'This becomes their username. It must start with + and a country code.',
  'app.password': 'First password',
  'app.passwordHint': 'At least 8 characters. They should change it once they are in.',

  'app.willCreate1': 'Creates an operator with this name, and a price if you set one.',
  'app.willCreate2': 'Creates one login that can read this operator\u2019s statements and nothing else.',

  'app.rejectTitle': 'Reject this application',
  'app.rejectBody': 'Nothing is created. {name} is not told automatically.',
  'app.rejectWhy': 'Why?',
  'app.rejectWhyHint':
    'Required. A rejected application with no reason cannot answer the phone call it causes.',

  'app.footnote':
    'Shops and routers are not created from this form \u2014 the numbers above are what the applicant typed, not verified. Add their sites and enrol their routers in the usual way once you have spoken to them.',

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
  'common.view': 'Open',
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
  'nav.statements': 'Statements',

  'statements.title': 'Statements',
  'statements.subtitle': 'What we owe each operator for the bandwidth our customers used.',
  'statements.period': 'Month',
  'statements.operator': 'Operator',
  'statements.billed': 'Billed',
  'statements.amount': 'Amount',
  'statements.status': 'Status',
  'statements.preview': 'Check a month',
  'statements.previewNote':
    'Worked out fresh every time and saved nowhere. Look at this before issuing anything.',
  'statements.issue': 'Issue',
  'statements.issueWarning':
    'Issuing freezes this number for good. It cannot be undone, and a month can ' +
    'only be issued once — even if more usage arrives for it later.',
  'statements.issued': 'Issued',
  'statements.notIssued': 'Not issued — preview only',
  'statements.covers': 'Covers',
  'statements.coversHint': 'The end date is not included.',
  'statements.unattributed': 'Could not be charged',
  'statements.unattributedNote':
    'Traffic that arrived for a code we could not find. No customer was billed ' +
    'for it and the operator charges us anyway, so it is pure loss. A small ' +
    'number is normal; a growing one usually means a router is sending the ' +
    'login in a format we do not recognise.',
  'statements.breakdown': 'Day by day',
  'statements.day': 'Day',
  'statements.router': 'Router',
  'statements.perGb': 'Per GB',
  'statements.markPaid': 'Mark paid',
  'statements.markDisputed': 'Mark disputed',
  'statements.disputeNote':
    'The amount never changes. If it really was wrong, correct it on next ' +
    'month\u2019s statement with a note saying why.',
  'statements.note': 'Note',
  'statements.whenToRun':
    'Not on the 1st. Late packets are still arriving for the month that just ' +
    'ended; the 2nd or 3rd gives a settled number.',
  'operators.rate': 'Cost per GB',
  'operators.rateHint':
    'What we pay this operator for each GB our customers use, in rials — ' +
    'type 150 for 150 rials per GB. Fils after a decimal point if you need ' +
    'them. A GB is 1,000,000,000 bytes, agreed in writing with the operator.',
  'operators.rateFrom': 'Applies from',
  'operators.rateFromHint': 'A date in Aden time. Leave empty for today.',
  'operators.rateNone': 'no rate agreed',
  'operators.rateNoneNote':
    'An operator with no agreed cost per GB cannot be invoiced at the end of the month.',
  'operators.setRate': 'Set cost per GB',
  'operators.rateNote': 'Note',
  'operators.rateHistory': 'Cost history',
  'operators.rateChangeNote':
    'A cost applies from a date and older ones are kept, so a past month keeps ' +
    'the price it was billed at. This does not change any month already invoiced.',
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
  'packages.priceHint':
    'Minor units, no decimal point. Multiply the rial price by 100: ' +
    '1,500 rials is 150000.',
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

  // ─── The support queue ───────────────────────────────────────────────
  //
  // Customers have been able to file tickets since migration 0023 and nothing
  // could read them. A complaint landed with a reference and disappeared.
  'nav.support': 'Support',
  'sup.subtitle': 'What customers asked for help with. Oldest first.',
  'sup.oldestWaiting': 'The longest-waiting open ticket has been waiting {n} hours.',

  'sup.filterOpen': 'Open',
  'sup.filterPending': 'Waiting on us',
  'sup.filterResolved': 'Resolved',
  'sup.filterAll': 'All',
  'sup.searchPlaceholder': 'NL-1000, a subject, or a number',

  'sup.emptyOpen': 'Nothing is waiting. Every ticket has been answered.',
  'sup.emptyOther': 'No tickets match that.',

  'sup.reference': 'Reference',
  'sup.who': 'Who',
  'sup.about': 'About',
  'sup.waiting': 'Waiting',
  'sup.state': 'State',
  'sup.read': 'Read',
  'sup.reopen': 'Reopen',

  'sup.hasOrder': 'an order attached',
  'sup.hasCard': 'a code attached',

  'sup.status.open': 'Open',
  'sup.status.pending': 'Waiting on us',
  'sup.status.resolved': 'Resolved',

  'sup.category.account': 'Account',
  'sup.category.buying': 'Buying',
  'sup.category.connecting': 'Connecting',
  'sup.category.payment': 'Payment',
  'sup.category.supplier': 'Supplier',

  'sup.justNow': 'just now',
  'sup.hoursN': '{n}h',
  'sup.daysN': '{n}d',

  'sup.from': 'From',
  'sup.theyWrote': 'What they wrote',
  'sup.screenshot': 'Screenshot they sent',
  'sup.attached': 'What they were doing',
  'sup.order': 'Order',
  'sup.card': 'Code',
  'sup.lastNote': 'The last note on this ticket',
  'sup.note': 'What you did',
  'sup.noteHint': 'For the next person who picks this up. The customer never sees it.',
  'sup.notePlaceholder': 'Rang them and sent a replacement code',
  'sup.noteRequired': 'Say what you did before resolving this.',
  'sup.resolve': 'Resolve',
  'sup.alreadyResolved': 'Already resolved',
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
  'customer.noCode': 'Codes are never shown here. There is no password in NetLink — the code is the whole credential, so anybody who could read one could use that customer’s internet. If they have lost theirs, issue a new one from the app.',
  'customer.permissions': 'Permissions',
  'customer.permissionsSubtitle': 'What this staff member may see and do.',
  'customer.savePermissions': 'Save permissions',
  'customer.permissionsSaved': 'Permissions saved.',
  'customer.staffOnly': 'Only staff hold permissions. An admin may do everything, and a customer reaches none of these screens.',
  'notify.title': 'Notifications',
  'notify.subtitle': 'Send a message to customers. It reaches real phones and cannot be recalled.',
  'notify.type': 'Kind',
  'notify.typePromo': 'Offer',
  'notify.typeSystem': 'Service announcement',
  'notify.typePromoHint': 'Only customers who turned offers on will receive it.',
  'notify.typeSystemHint': 'Everybody receives it. Use this for outages and changes to the service, not for marketing.',
  'notify.audience': 'Who',
  'notify.audienceAll': 'All customers',
  'notify.audienceActive': 'Customers with a usable code',
  'notify.audienceInactive': 'Customers with no usable code',
  'notify.titleAr': 'Title (Arabic)',
  'notify.titleEn': 'Title (English)',
  'notify.bodyAr': 'Message (Arabic)',
  'notify.bodyEn': 'Message (English)',
  'notify.bothLanguages': 'Both languages are required. The app shows whichever matches the phone, so a missing one renders as an empty line.',
  'notify.deepLink': 'Opens (optional)',
  'notify.check': 'Check who would get this',
  'notify.recipients': '{n} customers would receive this.',
  'notify.nobody': 'Nobody would receive this.',
  'notify.nobodyPromo': 'Offers are off by default and nobody has turned them on, so an offer reaches no one. A service announcement would still reach everybody.',
  'notify.send': 'Send to {n} customers',
  'notify.confirm': 'Send this to {n} customers?',
  'notify.confirmBody': 'There is no undo. Once their phones have buzzed, the only remedy is a second message.',
  'notify.sent': 'Sent to {n} customers.',
  'notify.sentNote': 'That is how many will see it in the bell. How many phones actually buzz depends on who has the app installed and notifications allowed.',
  'perm.title': 'Permissions',
  'perm.subtitle': 'What this person may see and change. Ticking a box takes effect the next time they load the dashboard.',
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
  'perm.adminWhy': 'Admins hold no permissions of their own — they pass every check by being an admin. That is deliberate: if permissions could be taken away from the last admin, nobody could grant them back.',
  'perm.staffOnly': 'Only staff hold permissions. A customer reaches none of these screens.',
  'team.permissionsHeld': '{n} of {total}',
  'team.allPermissions': 'Everything',
  'team.nobody': 'No team accounts yet.',
  'team.roleFloor': 'The role sets the floor; permissions decide the rest.',
  'team.roleStaff': 'Staff reach only what they have been granted below. A new account starts with nothing.',
  'team.roleAdmin': 'Admin may do everything, and only an admin may create accounts, change a role, grant permissions, or read the audit log.',
  'team.open': 'Permissions',
  'team.member': 'Person',
  'team.role': 'Role',
  'team.granted': 'Granted',
  'access.denied': 'You do not have access to this screen.',
  'access.deniedBody': 'An admin can give you access. Nothing is wrong with your account.',
  'access.needs': 'This screen needs: {permission}',
  'access.loadFailed': 'We could not load what you are allowed to do.',
  'access.loadFailedBody': 'The sidebar is showing less than it should. This is not a change to your access.',
  'access.retry': 'Try again',
  'overview.nothingHere': 'There is nothing on this page for you yet. The sidebar shows every screen you have been given — if it looks short, an admin can grant you more.',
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
  'finance.byPackageNote': 'Cost is the traffic used by cards from this package, priced where it was served. A package whose cost per GB is above its price loses money every time somebody uses it.',
  'finance.package': 'Package',
  'finance.sold': 'Sold',
  'finance.costPerGb': 'Cost per GB',
  'finance.byOperator': 'Each operator',
  'finance.byOperatorNote': 'What each operator served and is owed. These are the same figures their statement will show.',
  'finance.operator': 'Operator',
  'finance.customers': 'Codes seen',
  'finance.data': 'Data',
  'finance.rate': 'Rate',
  'finance.share': 'Share of cost',
  'finance.noRate': 'no agreed rate',
  'finance.nothing': 'Nothing happened this month.',
  'finance.footnote': '{gb} served · {cards} codes used · {buyers} customers bought. Amounts are priced day by day at the rate agreed for that day, the same way operator statements are.',
  'finance.alertLosing': '{n} package(s) lost money this month: {names}. Either the price is too low or an operator serving it costs too much.',
  'finance.alertNoRate': '{n} operator(s) served traffic with no agreed rate. Their cost is NOT in the totals above, and their month cannot be invoiced until a rate covers it.',
  'finance.alertUnbilled': '{gb} was served that matched no code. We are charged for it and nobody was charged for it.',
  'operators.aboveRetail': 'This rate costs more than we sell for.',
  'operators.aboveRetailTitle': 'This rate loses money on every gigabyte',
  'operators.aboveRetailBody': '{rate} per GB is more than {ceiling}, which is what "{package}" sells a gigabyte for at {price}. Every gigabyte this operator serves at this rate costs us more than the customer paid.',
  'operators.aboveRetailAgain': 'Press Save again to agree it anyway. It will be recorded in the audit log as a rate knowingly agreed above what we sell for.',
  'opdetail.subtitle': 'What this operator served, and what it cost us.',
  'opdetail.routers': 'Routers',
  'opdetail.router': 'Router',
  'opdetail.site': 'Site',
  'opdetail.byHour': 'Hour of the day',
  'opdetail.byHourNote': 'When this operator is busy, in Asia/Aden. The shape of a day says more about a site than any total.',
  'opdetail.byRouter': 'By router',
  'opdetail.whoUsed': 'Who used it',
  'opdetail.whoUsedNote': 'Customers whose codes were seen at this operator this month, largest first. These add up to exactly the operator’s bill.',
  'cususage.title': 'Where the data went',
  'cususage.note': 'Which operator served this customer, and what each one charged us. One code works everywhere, so a customer can be served by several operators at different prices in the same month.',
  'cususage.paid': 'They paid',
  'cususage.cost': 'They cost us',
  'cususage.result': 'Result',
  'cususage.loss': 'This customer cost more to serve than they paid. That happens when their data was used at an operator whose rate is above what the package sells for.',
  'cususage.none': 'This customer used no data this month.',
  'opdetail.perGb': 'per gigabyte',
  'finance.alertBelowCost': 'These packages cost more to serve a gigabyte than they sell one for: {names}. The margin above may still look healthy because the cards sold have not been used yet — but every gigabyte that is used loses money.',
  'finance.sellsFor': 'sells for {price}',
  'custom.title': 'Build-your-own package',
  'custom.subtitle': 'What a customer pays when they choose their own size in the app. Until a price is set here, that screen cannot quote anything.',
  'custom.cost': 'A gigabyte costs you',
  'custom.costUnknown': 'not set',
  'custom.price': 'You sell a gigabyte for',
  'custom.priceHint': 'In riyals. Must be more than it costs you.',
  'custom.pricePlaceholder': 'e.g. 300',
  'custom.belowCost': 'This is at or below what a gigabyte costs you. Every one sold would lose money.',
  'custom.examples': 'What a customer would pay',
  'custom.examplesNote': 'Priced by the server with the same rule the customer’s quote uses, so these are the real figures.',
  'custom.size': 'Size',
  'custom.validity': 'Valid for',
  'custom.customerPays': 'Customer pays',
  'custom.gb': '{n} GB',
  'custom.days': '{n} days',
  'custom.factors': 'Longer cards cost more',
  'custom.factorsNote': 'A multiplier per duration. 1.0 is no change. A one-day card is often never finished; a ninety-day one almost always is, so it costs you more to honour.',
  'custom.takeOffSale': 'Take off sale',
  'custom.notOnSale': 'Not on sale — the app cannot quote a custom package.',
  'packages.edit': 'Edit',
  'packages.editNote': 'Change anything except the price. Cards already sold are not affected.',
  'packages.blankKeeps': 'Leave a field blank to keep it as it is.',
  'packages.removeLimit': 'Remove this limit (unlimited)',
  'packages.useDefault': 'Use the server default',
  'packages.bothGiven': 'you typed a value and also asked to remove it',
  'packages.nothingToChange': 'Nothing was changed.',
  'packages.soldCardsKeep': 'Cards already sold keep what they were sold. Shortening validity does affect cards nobody has used yet.',
  'packages.sessionHint': 'How often the customer retypes the code. Blank uses the server default.',
  'packages.editPrice': 'Price',
  'packages.editPriceNote': 'Changes what new customers pay. Anybody who already bought keeps the price they paid — that is stored on their order.',
  'packages.priceInvalid': 'Enter a price greater than zero.',
  'packages.priceRiyals': 'Price, in riyals',
  'packages.priceRiyalsHint': 'Just the riyals — 200 means 200 YER. No need to multiply by anything.',
  'custom.costRange': 'Your operators charge between {low} and {high} per GB.',
  'custom.costHint': 'What you spend on bandwidth for every gigabyte you sell.',
  'custom.costBelowCheapest': 'This is below your cheapest operator. Every customer, everywhere, would get less data than the package says.',
  'custom.whatTheyGet': 'What a 1 GB card gives at each operator',
};

const ar: Dict = {
  'app.name': 'نت لينك',
  'app.tagline': 'نربط الناس. نُمكّن المجتمعات.',

  'nav.overview': 'نظرة عامة',
  'nav.operators': 'المشغّلون',
  'nav.applications': 'طلبات الانضمام',
  'contact.title': 'حساب دخول المشغّل',
  'contact.none':
    'لا يوجد حساب دخول لهذا المشغّل، فلا أحد من جهته يستطيع رؤية ما له علينا. أنشئ واحداً وأبلغه أنت بكلمة المرور.',
  'contact.create': 'إنشاء حساب دخول',
  'contact.createBody':
    'حساب واحد، لهذا المشغّل وحده. يقرأ كشوفه واستهلاكه ولا شيء سواهما.',
  'contact.replace': 'تغيير الشخص',
  'contact.replaceBody': 'تغيّر الشخص المسؤول في المحل.',
  'contact.replaceHelp':
    'التغيير يُبقي الحساب القديم ويسحب منه صلاحية هذا المشغّل فقط. لا يُحذف، لأن نفس الشخص غالباً عميل لديه كروت.',
  'contact.replaceWarning':
    'حساب الدخول الحالي سيتوقف فوراً. تأكّد أن الشخص الجديد معك على الهاتف قبل أن تضغط.',
  'contact.reset': 'إعادة ضبط كلمة المرور',
  'contact.resetBody':
    'لا توجد استعادة ذاتية بعد، فهذا هو الطريق الوحيد لعودة مشغّل نسي كلمة مروره.',
  'contact.name': 'اسمه',
  'contact.phone': 'رقم الجوال',
  'contact.phoneHint': 'يبدأ بـ + ورمز الدولة. وسيكون اسم المستخدم.',
  'contact.password': 'كلمة المرور الأولى',
  'contact.newPassword': 'كلمة المرور الجديدة',
  'contact.passwordHint':
    '٣ أحرف على الأقل. أبلغه بها شفاهةً — لا تُعرض مرة أخرى ولا تُرسل إلى أي مكان.',
  'contact.isUsername': 'هذا الرقم هو اسم المستخدم',
  'contact.manage': 'حساب الدخول',


  'app.subtitle': 'من طلبوا الانضمام عبر نموذج netlinks.dev. الأقدم أولاً.',
  'app.filterOpen': 'بانتظار الرد',
  'app.filterApproved': 'مقبولة',
  'app.filterRejected': 'مرفوضة',
  'app.emptyOpen': 'لا أحد بانتظار. تمّ البتّ في كل الطلبات.',
  'app.emptyOther': 'لا يوجد شيء هنا بعد.',

  'app.who': 'من',
  'app.where': 'أين',
  'app.size': 'ما يقول إنه يملك',
  'app.waiting': 'الانتظار',
  'app.state': 'الحالة',
  'app.shopsN': '{n} محلات',
  'app.routersN': '{n} أجهزة',
  'app.daysN': '{n} يوم',
  'app.inEnglish': 'مُلئ بالإنجليزية',

  'app.statusNew': 'جديد',
  'app.statusContacted': 'تمّ الاتصال',
  'app.statusApproved': 'مقبول',
  'app.statusRejected': 'مرفوض',

  'app.markCalled': 'اتصلتُ به',
  'app.approve': 'قبول',
  'app.reject': 'رفض',

  'app.approveTitle': 'القبول وإنشاء المشغّل',
  'app.approveBody':
    'تحقّق من الاسم واتفق على السعر أولاً. لا يمكن التراجع عن هذا من هنا.',
  'app.legalName': 'الاسم القانوني',
  'app.legalNameHint':
    'الاسم الذي يظهر على كل فاتورة ندفعها له. المتقدّم كتبه بنفسه، فصحّحه إن كان خطأً.',
  'app.rate': 'سعر الجيجا',
  'app.rateHint': 'بالريال. ١٥٠.٠٠ تعني أننا ندفع ١٥٠ ريالاً عن كل جيجابايت يخدمه.',
  'app.rateEmptyWarning':
    'لا يوجد سعر بعد. سيُنشأ المشغّل ولن يمكن إصدار فاتورة له حتى يُتفق على سعر — وهذا آمن، لكن على أحد أن يعود ويضبطه.',

  'app.loginTitle': 'حساب دخوله',
  'app.loginBody':
    'يُنشأ الآن ليتمكّن من قراءة كشوفه. هذا هو الطريق الوحيد لمنح صلاحية المشغّل. أبلغه أنت بكلمة المرور — لا تُرسل إلى أي مكان.',
  'app.contactName': 'اسم جهة الاتصال',
  'app.phone': 'رقم الجوال',
  'app.phoneHint': 'سيكون اسم المستخدم. يجب أن يبدأ بـ + ورمز الدولة.',
  'app.password': 'كلمة المرور الأولى',
  'app.passwordHint': '٣ أحرف على الأقل، ويُفضّل أن يغيّرها بعد الدخول.',

  'app.willCreate1': 'يُنشئ مشغّلاً بهذا الاسم، وسعراً إن حدّدته.',
  'app.willCreate2': 'يُنشئ حساب دخول واحداً يقرأ كشوف هذا المشغّل ولا شيء سواها.',

  'app.rejectTitle': 'رفض هذا الطلب',
  'app.rejectBody': 'لن يُنشأ شيء. ولن يُبلّغ {name} تلقائياً.',
  'app.rejectWhy': 'لماذا؟',
  'app.rejectWhyHint':
    'مطلوب. الطلب المرفوض بلا سبب لا يستطيع الإجابة عن المكالمة التي يسبّبها.',

  'app.footnote':
    'المحلات والأجهزة لا تُنشأ من هذا النموذج — الأرقام أعلاه هي ما كتبه المتقدّم دون تحقق. أضف محلاته وسجّل أجهزته بالطريقة المعتادة بعد أن تتحدث معه.',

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
  'common.view': 'فتح',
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
  'nav.statements': 'الفواتير',

  'statements.title': 'فواتير المشغّلين',
  'statements.subtitle': 'ما ندفعه لكل مشغّل مقابل البيانات التي استخدمها عملاؤنا.',
  'statements.period': 'الشهر',
  'statements.operator': 'المشغّل',
  'statements.billed': 'المحتسب',
  'statements.amount': 'المبلغ',
  'statements.status': 'الحالة',
  'statements.preview': 'مراجعة شهر',
  'statements.previewNote':
    'يُحسب من جديد في كل مرة ولا يُحفظ. راجعه قبل إصدار أي فاتورة.',
  'statements.issue': 'إصدار',
  'statements.issueWarning':
    'الإصدار يثبّت هذا الرقم نهائيًا. لا يمكن التراجع عنه، ولا يمكن إصدار الشهر ' +
    'أكثر من مرة — حتى إذا وصلت بيانات إضافية له لاحقًا.',
  'statements.issued': 'صادرة',
  'statements.notIssued': 'غير صادرة — مراجعة فقط',
  'statements.covers': 'تغطي',
  'statements.coversHint': 'تاريخ النهاية غير مشمول.',
  'statements.unattributed': 'تعذّر احتسابها',
  'statements.unattributedNote':
    'بيانات وصلت لرمز لم نتمكن من إيجاده. لم يُحتسب على أي عميل، والمشغّل ' +
    'يحاسبنا عليها على أي حال، فهي خسارة صافية. الرقم الصغير طبيعي، أما ' +
    'المتزايد فيعني عادةً أن راوترًا يرسل بيانات الدخول بصيغة لا نعرفها.',
  'statements.breakdown': 'التفصيل اليومي',
  'statements.day': 'اليوم',
  'statements.router': 'الراوتر',
  'statements.perGb': 'لكل غيغابايت',
  'statements.markPaid': 'تحديد كمدفوعة',
  'statements.markDisputed': 'تحديد كمتنازع عليها',
  'statements.disputeNote':
    'المبلغ لا يتغير. إذا كان الرقم خاطئًا فعلًا، صحّحه في فاتورة الشهر القادم ' +
    'مع ملاحظة توضح السبب.',
  'statements.note': 'ملاحظة',
  'statements.whenToRun':
    'ليس في اليوم الأول. ما تزال بيانات متأخرة تصل عن الشهر المنتهي؛ اليوم ' +
    'الثاني أو الثالث يعطي رقمًا مستقرًا.',
  'operators.rate': 'التكلفة لكل غيغابايت',
  'operators.rateHint':
    'ما ندفعه لهذا المشغّل مقابل كل غيغابايت يستخدمه عملاؤنا، بالريال — ' +
    'اكتب 150 لتعني 150 ريالًا لكل غيغابايت، والفلوس بعد الفاصلة العشرية إن لزم الأمر. ' +
    'الغيغابايت هو 1,000,000,000 بايت، وهذا متفق عليه كتابةً مع المشغّل.',
  'operators.rateFrom': 'يبدأ من تاريخ',
  'operators.rateFromHint': 'تاريخ بتوقيت عدن. اتركه فارغًا ليبدأ اليوم.',
  'operators.rateNone': 'لا توجد تكلفة متفق عليها',
  'operators.rateNoneNote':
    'المشغّل الذي لا توجد له تكلفة متفق عليها لكل غيغابايت لا يمكن إصدار فاتورة له في نهاية الشهر.',
  'operators.setRate': 'تحديد التكلفة لكل غيغابايت',
  'operators.rateNote': 'ملاحظة',
  'operators.rateHistory': 'سجل التكاليف',
  'operators.rateChangeNote':
    'التكلفة تبدأ من تاريخ ويتم الاحتفاظ بالتكاليف السابقة، لذلك يبقى كل شهر ماضٍ ' +
    'بالسعر الذي صُدرت به فاتورته. هذا لا يغيّر أي شهر صدرت فاتورته بالفعل.',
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
  'packages.priceHint':
    'بالوحدات الصغرى، بدون فاصلة عشرية. اضرب السعر بالريال في 100: ' +
    '1,500 ريال تعني 150000.',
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

  // ─── قائمة الدعم ─────────────────────────────────────────────────────
  'nav.support': 'الدعم',
  'sup.subtitle': 'ما طلب العملاء المساعدة فيه. الأقدم أولاً.',
  'sup.oldestWaiting': 'أقدم تذكرة مفتوحة تنتظر منذ {n} ساعة.',

  'sup.filterOpen': 'مفتوحة',
  'sup.filterPending': 'بانتظارنا',
  'sup.filterResolved': 'تم حلها',
  'sup.filterAll': 'الكل',
  'sup.searchPlaceholder': 'NL-1000 أو الموضوع أو الرقم',

  'sup.emptyOpen': 'لا يوجد شيء بالانتظار. تمت الإجابة على كل التذاكر.',
  'sup.emptyOther': 'لا توجد تذاكر مطابقة.',

  'sup.reference': 'الرقم المرجعي',
  'sup.who': 'من',
  'sup.about': 'بخصوص',
  'sup.waiting': 'الانتظار',
  'sup.state': 'الحالة',
  'sup.read': 'قراءة',
  'sup.reopen': 'إعادة فتح',

  'sup.hasOrder': 'مرفق طلب',
  'sup.hasCard': 'مرفق رمز',

  'sup.status.open': 'مفتوحة',
  'sup.status.pending': 'بانتظارنا',
  'sup.status.resolved': 'تم حلها',

  'sup.category.account': 'الحساب',
  'sup.category.buying': 'الشراء',
  'sup.category.connecting': 'الاتصال',
  'sup.category.payment': 'الدفع',
  'sup.category.supplier': 'الموزع',

  'sup.justNow': 'الآن',
  'sup.hoursN': '{n} ساعة',
  'sup.daysN': '{n} يوم',

  'sup.from': 'من',
  'sup.theyWrote': 'ما كتبه العميل',
  'sup.screenshot': 'لقطة الشاشة المرفقة',
  'sup.attached': 'ما كان يفعله',
  'sup.order': 'الطلب',
  'sup.card': 'الرمز',
  'sup.lastNote': 'آخر ملاحظة على هذه التذكرة',
  'sup.note': 'ما قمت به',
  'sup.noteHint': 'لمن يتابع هذه التذكرة بعدك. العميل لا يراها أبدًا.',
  'sup.notePlaceholder': 'اتصلت به وأرسلت رمزًا بديلاً',
  'sup.noteRequired': 'اكتب ما قمت به قبل إغلاق التذكرة.',
  'sup.resolve': 'إغلاق كمحلولة',
  'sup.alreadyResolved': 'تم حلها مسبقًا',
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
  'customer.noCode': 'لا تُعرض الرموز هنا أبداً. لا توجد كلمة مرور في نت لينك — الرمز هو بيانات الدخول كاملة، فمن يستطيع قراءته يستطيع استخدام إنترنت العميل.',
  'customer.permissions': 'الصلاحيات',
  'customer.permissionsSubtitle': 'ما يمكن لهذا الموظف رؤيته وفعله.',
  'customer.savePermissions': 'حفظ الصلاحيات',
  'customer.permissionsSaved': 'تم حفظ الصلاحيات.',
  'customer.staffOnly': 'الصلاحيات للموظفين فقط. المدير يستطيع كل شيء، والعميل لا يصل إلى هذه الشاشات.',
  'notify.title': 'الإشعارات',
  'notify.subtitle': 'أرسل رسالة إلى العملاء. تصل إلى هواتف حقيقية ولا يمكن التراجع عنها.',
  'notify.type': 'النوع',
  'notify.typePromo': 'عرض',
  'notify.typeSystem': 'إعلان خدمة',
  'notify.typePromoHint': 'يصل فقط إلى العملاء الذين فعّلوا العروض.',
  'notify.typeSystemHint': 'يصل إلى الجميع. استخدمه للأعطال وتغييرات الخدمة، لا للتسويق.',
  'notify.audience': 'إلى من',
  'notify.audienceAll': 'كل العملاء',
  'notify.audienceActive': 'العملاء الذين لديهم رمز صالح',
  'notify.audienceInactive': 'العملاء بلا رمز صالح',
  'notify.titleAr': 'العنوان (عربي)',
  'notify.titleEn': 'العنوان (إنجليزي)',
  'notify.bodyAr': 'الرسالة (عربي)',
  'notify.bodyEn': 'الرسالة (إنجليزي)',
  'notify.bothLanguages': 'اللغتان مطلوبتان. يعرض التطبيق ما يطابق لغة الهاتف، والناقص يظهر سطراً فارغاً.',
  'notify.deepLink': 'يفتح (اختياري)',
  'notify.check': 'تحقق من عدد المستلمين',
  'notify.recipients': 'سيستلمها {n} عميلاً.',
  'notify.nobody': 'لن يستلمها أحد.',
  'notify.nobodyPromo': 'العروض معطّلة افتراضياً ولم يفعّلها أحد، لذا لن يصل العرض إلى أحد. أما إعلان الخدمة فيصل إلى الجميع.',
  'notify.send': 'إرسال إلى {n} عميلاً',
  'notify.confirm': 'إرسال هذا إلى {n} عميلاً؟',
  'notify.confirmBody': 'لا يمكن التراجع. بعد أن تهتز هواتفهم، الحل الوحيد رسالة ثانية.',
  'notify.sent': 'أُرسلت إلى {n} عميلاً.',
  'notify.sentNote': 'هذا عدد من سيراها في الجرس. أما عدد الهواتف التي ستهتز فيعتمد على من ثبّت التطبيق وسمح بالإشعارات.',
  'perm.title': 'الصلاحيات',
  'perm.subtitle': 'ما يمكن لهذا الشخص رؤيته وتغييره. يسري التغيير عند فتحه للوحة في المرة القادمة.',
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
  'perm.adminWhy': 'المدير لا يملك صلاحيات خاصة به — يتجاوز كل فحص لأنه مدير. هذا مقصود: لو أمكن سحب الصلاحيات من آخر مدير، لما استطاع أحد إعادتها.',
  'perm.staffOnly': 'الصلاحيات للموظفين فقط. العميل لا يصل إلى هذه الشاشات.',
  'team.permissionsHeld': '{n} من {total}',
  'team.allPermissions': 'كل شيء',
  'team.nobody': 'لا توجد حسابات فريق بعد.',
  'team.roleFloor': 'الدور يحدد الحد الأدنى، والصلاحيات تحدد الباقي.',
  'team.roleStaff': 'الموظف لا يصل إلا إلى ما مُنح له أدناه. الحساب الجديد يبدأ بلا شيء.',
  'team.roleAdmin': 'المدير يستطيع كل شيء، ووحده من يستطيع إنشاء الحسابات وتغيير الأدوار ومنح الصلاحيات وقراءة سجل التدقيق.',
  'team.open': 'الصلاحيات',
  'team.member': 'الشخص',
  'team.role': 'الدور',
  'team.granted': 'الممنوح',
  'access.denied': 'ليس لديك صلاحية لهذه الشاشة.',
  'access.deniedBody': 'يمكن للمدير منحك الصلاحية. لا توجد مشكلة في حسابك.',
  'access.needs': 'تحتاج هذه الشاشة إلى: {permission}',
  'access.loadFailed': 'تعذّر تحميل صلاحياتك.',
  'access.loadFailedBody': 'القائمة الجانبية تعرض أقل مما ينبغي. هذا ليس تغييراً في صلاحياتك.',
  'access.retry': 'حاول مرة أخرى',
  'overview.nothingHere': 'لا يوجد شيء في هذه الصفحة لك بعد. القائمة الجانبية تعرض كل شاشة مُنحت لك — إن بدت قصيرة فيمكن للمدير منحك المزيد.',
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
  'finance.byPackageNote': 'التكلفة هي استهلاك بطاقات هذه الباقة، مسعّراً حيث استُهلك. الباقة التي تتجاوز تكلفة الجيجا فيها سعرها تخسر في كل استخدام.',
  'finance.package': 'الباقة',
  'finance.sold': 'المُباع',
  'finance.costPerGb': 'تكلفة الجيجا',
  'finance.byOperator': 'حسب المشغّل',
  'finance.byOperatorNote': 'ما قدّمه كل مشغّل وما له علينا. هذه هي نفس الأرقام التي ستظهر في كشفه.',
  'finance.operator': 'المشغّل',
  'finance.customers': 'الرموز المستخدمة',
  'finance.data': 'البيانات',
  'finance.rate': 'السعر',
  'finance.share': 'النسبة من التكلفة',
  'finance.noRate': 'لا سعر متفق عليه',
  'finance.nothing': 'لم يحدث شيء هذا الشهر.',
  'finance.footnote': '{gb} مُقدَّمة · {cards} رمزاً مستخدماً · {buyers} عميلاً اشتروا. تُسعَّر المبالغ يوماً بيوم بالسعر المتفق عليه لذلك اليوم، تماماً كما تُسعَّر كشوف المشغّلين.',
  'finance.alertLosing': 'خسرت {n} باقة هذا الشهر: {names}. إما أن السعر منخفض أو أن مشغّلاً يقدّمها تكلفته مرتفعة.',
  'finance.alertNoRate': '{n} مشغّل قدّم خدمة بلا سعر متفق عليه. تكلفته غير محتسبة في المجاميع أعلاه، ولا يمكن إصدار كشف شهره حتى يُحدَّد سعر يغطيه.',
  'finance.alertUnbilled': '{gb} قُدِّمت ولم تطابق أي رمز. نُحاسَب عليها ولم يُحاسَب عليها أحد.',
  'operators.aboveRetail': 'هذا السعر أعلى مما نبيع به.',
  'operators.aboveRetailTitle': 'هذا السعر يخسر في كل جيجابايت',
  'operators.aboveRetailBody': '{rate} للجيجا أعلى من {ceiling}، وهو ما تبيع به «{package}» الجيجا عند {price}. كل جيجابايت يقدّمه هذا المشغّل بهذا السعر يكلّفنا أكثر مما دفعه العميل.',
  'operators.aboveRetailAgain': 'اضغط حفظ مرة أخرى للموافقة رغم ذلك. سيُسجَّل في سجل التدقيق أنه سعر اتُّفق عليه عن علم فوق ما نبيع به.',
  'opdetail.subtitle': 'ما قدّمه هذا المشغّل، وما كلّفنا.',
  'opdetail.routers': 'الراوترات',
  'opdetail.router': 'الراوتر',
  'opdetail.site': 'الموقع',
  'opdetail.byHour': 'ساعات اليوم',
  'opdetail.byHourNote': 'متى يكون هذا المشغّل مشغولاً، بتوقيت عدن. شكل اليوم يقول عن الموقع أكثر من أي إجمالي.',
  'opdetail.byRouter': 'حسب الراوتر',
  'opdetail.whoUsed': 'من استخدمه',
  'opdetail.whoUsedNote': 'العملاء الذين ظهرت رموزهم عند هذا المشغّل هذا الشهر، الأكبر أولاً. مجموعهم يساوي فاتورة المشغّل بالضبط.',
  'cususage.title': 'أين ذهبت البيانات',
  'cususage.note': 'أي مشغّل خدم هذا العميل، وكم حاسبَنا كلٌّ منهم. الرمز الواحد يعمل في كل مكان، فقد يخدم العميلَ عدة مشغّلين بأسعار مختلفة في الشهر نفسه.',
  'cususage.paid': 'دفع',
  'cususage.cost': 'كلّفنا',
  'cususage.result': 'النتيجة',
  'cususage.loss': 'كلّف هذا العميل أكثر مما دفع. يحدث ذلك عندما تُستهلك بياناته عند مشغّل سعره أعلى مما تُباع به الباقة.',
  'cususage.none': 'لم يستخدم هذا العميل أي بيانات هذا الشهر.',
  'opdetail.perGb': 'لكل جيجابايت',
  'finance.alertBelowCost': 'تكلفة الجيجا في هذه الباقات أعلى من سعرها: {names}. قد يبدو الهامش أعلاه جيداً لأن البطاقات المباعة لم تُستهلك بعد — لكن كل جيجابايت يُستهلك يخسر.',
  'finance.sellsFor': 'تُباع بـ {price}',
  'custom.title': 'الباقة المخصصة',
  'custom.subtitle': 'ما يدفعه العميل عندما يختار حجمه بنفسه في التطبيق. حتى يُحدَّد سعر هنا، لا تستطيع تلك الشاشة تسعير أي شيء.',
  'custom.cost': 'الجيجا تكلّفك',
  'custom.costUnknown': 'غير محدد',
  'custom.price': 'تبيع الجيجا بـ',
  'custom.priceHint': 'بالريال. يجب أن يكون أعلى من تكلفتها عليك.',
  'custom.pricePlaceholder': 'مثلاً 300',
  'custom.belowCost': 'هذا يساوي تكلفة الجيجا عليك أو أقل منها. كل جيجا تُباع بهذا السعر تخسر.',
  'custom.examples': 'ما سيدفعه العميل',
  'custom.examplesNote': 'يُسعِّرها الخادم بنفس القاعدة التي يُسعَّر بها عرض السعر للعميل، فهذه هي الأرقام الحقيقية.',
  'custom.size': 'الحجم',
  'custom.validity': 'الصلاحية',
  'custom.customerPays': 'يدفع العميل',
  'custom.gb': '{n} جيجا',
  'custom.days': '{n} يوم',
  'custom.factors': 'البطاقات الأطول أغلى',
  'custom.factorsNote': 'معامل لكل مدة. 1.0 يعني بلا تغيير. بطاقة يوم واحد غالباً لا تُستهلك كاملة، وبطاقة تسعين يوماً تُستهلك دائماً تقريباً، فتكلّفك أكثر.',
  'custom.takeOffSale': 'إيقاف البيع',
  'custom.notOnSale': 'غير معروضة للبيع — لا يستطيع التطبيق تسعير باقة مخصصة.',
  'packages.edit': 'تعديل',
  'packages.editNote': 'غيّر أي شيء عدا السعر. البطاقات المُباعة لا تتأثر.',
  'packages.blankKeeps': 'اترك الحقل فارغاً لإبقائه كما هو.',
  'packages.removeLimit': 'إزالة هذا الحد (بلا حدود)',
  'packages.useDefault': 'استخدم الإعداد الافتراضي للخادم',
  'packages.bothGiven': 'كتبت قيمة وطلبت إزالتها في الوقت نفسه',
  'packages.nothingToChange': 'لم يتغيّر شيء.',
  'packages.soldCardsKeep': 'البطاقات المُباعة تحتفظ بما اشتُريت به. تقصير الصلاحية يؤثر على البطاقات التي لم يستخدمها أحد بعد.',
  'packages.sessionHint': 'كم مرة يعيد العميل إدخال الرمز. اتركه فارغاً لاستخدام إعداد الخادم.',
  'packages.editPrice': 'السعر',
  'packages.editPriceNote': 'يغيّر ما يدفعه العملاء الجدد. من اشترى سابقاً يبقى على السعر الذي دفعه — فهو محفوظ في طلبه.',
  'packages.priceInvalid': 'أدخل سعراً أكبر من صفر.',
  'packages.priceRiyals': 'السعر بالريال',
  'packages.priceRiyalsHint': 'بالريال فقط — 200 تعني 200 ريال. لا حاجة للضرب في شيء.',
  'custom.costRange': 'مشغّلوك يتقاضون بين {low} و {high} للجيجا.',
  'custom.costHint': 'ما تنفقه على الباندويدث مقابل كل جيجا تبيعها.',
  'custom.costBelowCheapest': 'هذا أقل من أرخص مشغّل لديك. سيحصل كل عميل، في كل مكان، على بيانات أقل مما تقوله الباقة.',
  'custom.whatTheyGet': 'ما تعطيه بطاقة 1 جيجا عند كل مشغّل',
};

const dicts: Record<Lang, Dict> = { ar, en };

interface I18n {
  lang: Lang;
  dir: 'rtl' | 'ltr';
  setLang: (l: Lang) => void;
  t: (key: keyof typeof en) => string;
  /** Dates, always with Western digits. See the note at the top. */
  date: (iso?: string) => string;
  /**
   * A price, given in minor units and shown in whole currency.
   *
   * Minor units are hundredths. `migrations/0003` says so on the column:
   * "150000 = 1500.00 YER". So this divides by 100, and every caller passes
   * the number the API gave it, untouched.
   */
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

    // Money gets its own formatter, with the two decimals always shown.
    //
    // Always, even on a round 1500.00, for two reasons. A column of prices
    // lines up on the point, which is what `tabular` is for. And a statement
    // line is billing.Amount() rounded to the nearest minor unit, so it is
    // routinely not round — hiding the .45 would make the lines stop adding up
    // to the total printed under them, and somebody would go looking for a bug
    // that was only ever in the formatting.
    const moneys = new Intl.NumberFormat(locale, {
      numberingSystem: 'latn',
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    });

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
      // minor / 100 in floating point is exact enough here and nowhere near
      // the limit: the error only reaches a whole minor unit above 2^53
      // hundredths, which is 90 trillion rials. Arithmetic on money is still
      // the server's job — this divides to print and nothing else.
      money: (minor, currency = 'YER') => `${moneys.format(minor / 100)} ${currency}`,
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
