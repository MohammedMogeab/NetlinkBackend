// Every number the operator reads, formatted in one place.
//
// This file exists because this codebase has been bitten twice by the same
// shape of bug, in both directions:
//
//   * money() printed minor units raw while the hint beside it said what the
//     number meant, so two errors cancelled on screen and every price in the
//     dashboard was a hundred times too big
//   * a gigabyte was 2^30 in six places and 10^9 in the billing package, so a
//     package went in as "1 GB" and came back as "1.00 GB" while the invoice
//     was computed against a different number
//
// Both survived review because the display and the arithmetic were in different
// files and each looked right on its own. So: one conversion, one formatter,
// and the constants written next to the reason.

/** A gigabyte is 10^9. Not 2^30.
 *
 * The same value as internal/billing.BytesPerGB, which is what every statement
 * is computed with. If these two ever disagree the screen and the invoice
 * disagree, and the operator is the one who notices. */
export const BYTES_PER_GB = 1_000_000_000;

/** Minor units per major. 15000 minor is 150.00 YER. */
const MINOR_PER_MAJOR = 100;

// Latin digits in both languages, deliberately.
//
// Arabic-Indic digits are correct Arabic typography. They are wrong here: the
// operator is comparing these figures with what their MikroTik shows, and the
// MikroTik shows 1234. numberingSystem: 'latn' is not an oversight.
function nf(locale: string, min: number, max: number) {
  return new Intl.NumberFormat(locale === 'ar' ? 'ar-YE' : 'en-GB', {
    numberingSystem: 'latn',
    minimumFractionDigits: min,
    maximumFractionDigits: max,
  });
}

// ─── Bidi isolation ──────────────────────────────────────────────────────
//
// Every value below is "digits then a Latin unit": "106,929.24 YER", "0 B",
// "150.00 YER/GB". Digits are bidi-neutral and the unit is strongly
// left-to-right, so dropped into an Arabic sentence the whole run gets
// reordered and "106,929.24 YER" is displayed as "YER 106,929.24". Correct by
// the Unicode algorithm, and wrong for somebody checking it against an invoice.
//
// U+2068 FIRST STRONG ISOLATE … U+2069 POP DIRECTIONAL ISOLATE is the standard
// answer, and it is done HERE rather than at each call site because the call
// sites are forty strings in two languages and one of them will be missed.
// Invisible characters, no markup, works inside a plain string — which matters
// because these go into sentences like "نحو {amount}" through a template.
//
// Found by looking at a screenshot. No test and no type can see it.
const FSI = '⁨';
const PDI = '⁩';

function iso(s: string): string {
  return FSI + s + PDI;
}

/** money takes MINOR units — the same int64 the API sends — and never majors.
 *
 * Taking minor units is the whole protection: there is no call site where
 * somebody can pass 150000 meaning "150,000 rials" and be right by accident. */
export function money(minor: number, locale: string, currency = 'YER'): string {
  return iso(`${nf(locale, 2, 2).format(minor / MINOR_PER_MAJOR)} ${currency}`);
}

/** moneyShort drops the fraction, for stat tiles where two decimals are noise.
 *
 * Never used on a statement line or a total — an operator checking an invoice
 * against their own books needs the whole number. */
export function moneyShort(minor: number, locale: string, currency = 'YER'): string {
  return iso(`${nf(locale, 0, 0).format(Math.round(minor / MINOR_PER_MAJOR))} ${currency}`);
}

/** gb converts bytes for display. Two decimals, because 0.004 GB rounds to
 * nothing and a shop that served something should never read as zero. */
export function gb(bytes: number, locale: string): string {
  return nf(locale, 2, 2).format(bytes / BYTES_PER_GB);
}

/** bytes picks a unit. For tables and axis labels where "0.00 GB" is useless. */
export function bytes(n: number, locale: string): string {
  if (n >= BYTES_PER_GB) return iso(`${nf(locale, 2, 2).format(n / BYTES_PER_GB)} GB`);
  if (n >= 1_000_000) return iso(`${nf(locale, 1, 1).format(n / 1_000_000)} MB`);
  if (n >= 1_000) return iso(`${nf(locale, 0, 0).format(n / 1_000)} KB`);
  return iso(`${nf(locale, 0, 0).format(n)} B`);
}

/** gbToBytes is the other direction: what the operator typed, in bytes.
 *
 * Used by the dispute form, where they enter gigabytes because that is what
 * their router shows. The server is sent bytes, so the conversion happens once
 * and the API never has to guess which unit arrived. */
export function gbToBytes(value: number): number {
  return Math.round(value * BYTES_PER_GB);
}

/** majorToMinor is the same for money: rials in, minor units out. */
export function majorToMinor(value: number): number {
  return Math.round(value * MINOR_PER_MAJOR);
}

/** rate is a price per gigabyte. Its own function because "150.00 YER per GB"
 * and "150.00 YER" are different sentences and mixing them is how a rate gets
 * read as a total. */
export function rate(minorPerGb: number, locale: string, currency = 'YER'): string {
  return iso(`${nf(locale, 2, 2).format(minorPerGb / MINOR_PER_MAJOR)} ${currency}/GB`);
}

export function percent(value: number, locale: string): string {
  return iso(`${nf(locale, 1, 1).format(value)}%`);
}

export function count(n: number, locale: string): string {
  return nf(locale, 0, 0).format(n);
}

// ─── Dates ───────────────────────────────────────────────────────────────
//
// Every civil date in this system is Asia/Aden, and the server already sends
// dates as plain YYYY-MM-DD strings for exactly that reason — so they are
// parsed as calendar dates and never passed through a Date that would shift
// them by three hours and move a statement into the wrong month.

const MONTHS_AR = [
  'يناير', 'فبراير', 'مارس', 'أبريل', 'مايو', 'يونيو',
  'يوليو', 'أغسطس', 'سبتمبر', 'أكتوبر', 'نوفمبر', 'ديسمبر',
];

const MONTHS_EN = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

/** monthName turns 2026-09-01 into "September 2026" / "سبتمبر 2026".
 *
 * Reads the string, never a Date. `new Date('2026-09-01')` is midnight UTC,
 * which in Asia/Aden is 3am on the 1st — harmless — but `new Date('2026-10-01')`
 * rendered in a browser set to a negative offset is the 30th of September, and
 * the statement for October would be titled September. */
export function monthName(isoDate: string, locale: string): string {
  const [y, m] = isoDate.split('-');
  const index = Number(m) - 1;
  const names = locale === 'ar' ? MONTHS_AR : MONTHS_EN;
  return `${names[index] ?? m} ${y}`;
}

/** dayShort is "14 Sep" for an axis or a table row. */
export function dayShort(isoDate: string, locale: string): string {
  const [, m, d] = isoDate.split('-');
  const index = Number(m) - 1;
  const names = locale === 'ar' ? MONTHS_AR : MONTHS_EN;
  return `${Number(d)} ${(names[index] ?? m ?? '').slice(0, locale === 'ar' ? 6 : 3)}`;
}

/** dayFull is "14 September 2026". */
export function dayFull(isoDate: string, locale: string): string {
  const [y, m, d] = isoDate.split('-');
  const index = Number(m) - 1;
  const names = locale === 'ar' ? MONTHS_AR : MONTHS_EN;
  return `${Number(d)} ${names[index] ?? m} ${y}`;
}

/** hour labels an hour bucket: 14 becomes "14:00". */
export function hourLabel(h: number): string {
  return `${String(h).padStart(2, '0')}:00`;
}

/** ago is "3 minutes ago", for a router's last contact.
 *
 * A timestamp on its own does not answer the question an operator is asking,
 * which is "is my box working right now". */
export function ago(iso: string | undefined, locale: string): string {
  if (!iso) return locale === 'ar' ? 'لم يتصل بعد' : 'never';
  const seconds = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);

  const units: [number, string, string][] = [
    [60, 'ثانية', 'seconds'],
    [3600, 'دقيقة', 'minutes'],
    [86400, 'ساعة', 'hours'],
    [Infinity, 'يوم', 'days'],
  ];
  const divisors = [1, 60, 3600, 86400];

  for (let i = 0; i < units.length; i++) {
    const [limit, ar, en] = units[i]!;
    if (seconds < limit) {
      const n = Math.floor(seconds / divisors[i]!);
      return locale === 'ar' ? `قبل ${n} ${ar}` : `${n} ${en} ago`;
    }
  }
  return iso;
}

/** today and daysAgo produce the YYYY-MM-DD the API expects for a range. */
export function today(): string {
  return new Date().toISOString().slice(0, 10);
}

export function daysAgo(n: number): string {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return d.toISOString().slice(0, 10);
}
