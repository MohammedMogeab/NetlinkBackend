/**
 * Every call this dashboard makes to NetLink.
 *
 * ─── Why the paths are relative ──────────────────────────────────────────
 *
 * `/v1/...`, never `https://api.netlinks.dev/v1/...`. nginx on admin.netlinks.dev
 * proxies /v1 to the API, so the browser only ever talks to one origin. The API
 * has no CORS handling at all, and this is why it does not need any.
 *
 * It also means the access token never crosses an origin boundary, so it cannot
 * be leaked by an allowlist somebody widened for a staging host and forgot.
 *
 * ─── Errors ──────────────────────────────────────────────────────────────
 *
 * The API answers a refusal with a shape, not a string:
 *
 *     { "error": { "code": "...", "message": "...", "details": {...},
 *                  "requestId": "..." } }
 *
 * ApiError carries all of it, including the request id — which is the only way
 * somebody with server access can find what actually happened.
 */

export interface ApiErrorBody {
  code: string;
  message: string;
  details?: Record<string, string>;
  requestId?: string;
}

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly details: Record<string, string>;
  readonly requestId?: string;

  constructor(status: number, body: ApiErrorBody) {
    super(body.message || body.code || `HTTP ${status}`);
    this.name = 'ApiError';
    this.status = status;
    this.code = body.code ?? 'UNKNOWN';
    this.details = body.details ?? {};
    this.requestId = body.requestId;
  }

  /** The session is gone or was never there. */
  get isAuth() {
    return this.status === 401;
  }

  /** Signed in, but this account may not do that. */
  get isForbidden() {
    return this.status === 403;
  }
}

// ─── Tokens ────────────────────────────────────────────────────────────────
//
// The access token lives in memory only. It is gone when the tab closes and no
// script can read it out of storage.
//
// The refresh token is in sessionStorage rather than localStorage: closing the
// browser ends the session, and it is not shared with other tabs' history.
//
// Said plainly, because it is a real trade-off and not a solved problem: an XSS
// in this dashboard could read the refresh token. Making it httpOnly needs a
// server to set the cookie, and this is a static build with nginx in front —
// there is no such server. What reduces the risk here is that the dashboard
// loads no third-party scripts at all, and the token is 90 days at worst rather
// than permanent. If that stops being acceptable, the fix is a cookie set by the
// Go API, not a cleverer place to hide it in the browser.

const REFRESH_KEY = 'netlink.refresh';

let accessToken: string | null = null;

export const tokens = {
  get access() {
    return accessToken;
  },

  get refresh(): string | null {
    try {
      return sessionStorage.getItem(REFRESH_KEY);
    } catch {
      // Private browsing modes throw rather than return null.
      return null;
    }
  },

  set(access: string, refresh?: string) {
    accessToken = access;
    if (refresh) {
      try {
        sessionStorage.setItem(REFRESH_KEY, refresh);
      } catch {
        /* nothing we can do; the session is then one access token long */
      }
    }
  },

  clear() {
    accessToken = null;
    try {
      sessionStorage.removeItem(REFRESH_KEY);
    } catch {
      /* ignore */
    }
  },
};

// ─── The request itself ────────────────────────────────────────────────────

interface Options {
  method?: string;
  body?: unknown;
  /** Recorded in audit_log against whoever is signed in. */
  reason?: string;
  /** Set automatically on every write. See newIdempotencyKey. */
  idempotencyKey?: string;
  signal?: AbortSignal;
}

/**
 * newIdempotencyKey makes one key per action a person confirms.
 *
 * Per confirmed action, not per render and not per keystroke. The whole point is
 * that a submit which times out and is pressed again does the work once — a key
 * that changed between the two attempts would guarantee two operators instead of
 * preventing them.
 */
export function newIdempotencyKey(): string {
  return `dash-${crypto.randomUUID()}`;
}

let refreshing: Promise<boolean> | null = null;

/**
 * refreshSession swaps the refresh token for a new access token.
 *
 * Shared, not per-call: a page with four queries on it will get four 401s at the
 * same moment when the fifteen minutes are up. Without this, all four would try
 * to refresh, and three of them would present a token the first had already
 * rotated away.
 */
async function refreshSession(): Promise<boolean> {
  if (refreshing) return refreshing;

  const token = tokens.refresh;
  if (!token) return false;

  refreshing = (async () => {
    try {
      const res = await fetch('/v1/auth/refresh', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refreshToken: token }),
      });
      if (!res.ok) {
        tokens.clear();
        return false;
      }
      const data = (await res.json()) as { accessToken?: string; refreshToken?: string };
      if (!data.accessToken) {
        tokens.clear();
        return false;
      }
      tokens.set(data.accessToken, data.refreshToken);
      return true;
    } catch {
      return false;
    } finally {
      refreshing = null;
    }
  })();

  return refreshing;
}

/**
 * restoreSession brings a session back after a page load.
 *
 * ─── Why this exists ─────────────────────────────────────────────────────
 *
 * The access token is a variable in this module, so it is gone the moment the
 * page reloads. The refresh token is in sessionStorage and survives — but
 * nothing used it on boot, so pressing F5, or opening a link to /routers in a
 * new tab, signed you out and sent you back to the login screen with a session
 * that was still perfectly valid.
 *
 * Found by the script that captures the screenshots for the guide: it signed in
 * successfully, navigated to the overview, and was shown the login page.
 *
 * Returns the new access token so the caller can read the role out of it, or
 * null when there is nothing to restore.
 */
export async function restoreSession(): Promise<string | null> {
  if (!tokens.refresh) return null;
  const ok = await refreshSession();
  return ok ? tokens.access : null;
}

async function request<T>(path: string, opts: Options = {}): Promise<T> {
  const method = opts.method ?? 'GET';

  const send = async (): Promise<Response> => {
    const headers: Record<string, string> = {};

    if (accessToken) headers.Authorization = `Bearer ${accessToken}`;
    if (opts.body !== undefined) headers['Content-Type'] = 'application/json';
    if (opts.reason) headers['X-Reason'] = opts.reason;

    // Every write carries one. These commands are run over Yemeni connections,
    // and a retried enrolment must not allocate a second tunnel address.
    if (method !== 'GET' && method !== 'HEAD') {
      headers['Idempotency-Key'] = opts.idempotencyKey ?? newIdempotencyKey();
    }

    return fetch(path, {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      signal: opts.signal,
    });
  };

  let res = await send();

  // One retry, and only after a successful refresh. Retrying a 401 without a
  // new token is just a second 401.
  if (res.status === 401 && tokens.refresh) {
    if (await refreshSession()) {
      res = await send();
    }
  }

  if (res.status === 204) return undefined as T;

  const text = await res.text();
  let parsed: unknown = undefined;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      /* not JSON; handled below */
    }
  }

  if (!res.ok) {
    const body = (parsed as { error?: ApiErrorBody } | undefined)?.error;
    throw new ApiError(
      res.status,
      body ?? { code: `HTTP_${res.status}`, message: text || res.statusText },
    );
  }

  return parsed as T;
}

// ─── What the API returns ──────────────────────────────────────────────────
//
// Written by hand against internal/api/admin_handlers.go. There is no generated
// client, so these can drift — if a field here is always undefined, check the
// handler first.

export interface Operator {
  id: string;
  legalName: string;
  status: 'pending' | 'active' | 'suspended' | 'ended';

  /**
   * What we pay this operator per GB, in minor units per 10^9 bytes.
   * 15000 is 150.00 YER per GB.
   *
   * Absent when no rate has been agreed, which is not the same as zero: an
   * operator with no rate cannot be invoiced, while zero would render as a real
   * price of nothing. Always check for undefined before formatting.
   *
   * It replaced revenueShareBps, which could not express this business — we buy
   * bandwidth per GB rather than share revenue.
   */
  rateMinorPerGb?: number;

  sites: number;
  routers: number;
  onboardedAt?: string;
  createdAt: string;
}

/**
 * What we owe one operator for one month.
 *
 * Frozen once issued: `issued: false` is a preview, computed live and stored
 * nowhere. The two look almost identical in a response, which is exactly why the
 * flag exists — showing a preview as though it were an invoice is how somebody
 * pays a number that was never agreed.
 */
export interface Statement {
  id?: string;
  operatorId: string;
  operatorName: string;

  /** The billing month, YYYY-MM. */
  period: string;
  /** Half-open day range in Asia/Aden: periodEnd is NOT included. */
  periodStart: string;
  periodEnd: string;

  totalBytes: number;
  amountMinor: number;
  currency: string;

  /**
   * Traffic we could not charge to any card. NOT part of amountMinor — we owe
   * the operator for it either way, so adding it would bill it twice.
   */
  unattributedBytes: number;

  issued: boolean;
  status?: 'issued' | 'disputed' | 'paid';
  issuedAt?: string;
  paidAt?: string;
  note?: string;

  lines?: StatementLine[];
}

/** One day of one router. The statement total is exactly the sum of these. */
export interface StatementLine {
  day: string;
  routerId: string;
  routerName: string;
  inBytes: number;
  outBytes: number;
  /** The rate that applied on this day, frozen at issue. */
  minorPerGb: number;
  amountMinor: number;
}

/** What we pay one operator per GB, from a date. Append-only. */
export interface OperatorRate {
  id: string;
  operatorId: string;
  minorPerGb: number;
  currency: string;
  /** A civil date in Asia/Aden, YYYY-MM-DD. */
  effectiveFrom: string;
  note?: string;
  createdAt: string;
}

export interface Site {
  id: string;
  operatorId: string;
  operatorName: string;
  name: string;
  city: string;
  district?: string;
  status: string;
  routers: number;
  createdAt: string;
}

export interface Router {
  id: string;
  siteId: string;
  siteName: string;
  operatorId: string;
  operatorName: string;
  name: string;
  nasIdentifier: string;
  status: 'enrolling' | 'live' | 'suspended' | 'offline';
  routerosVersion?: string;
  boardModel?: string;
  tunnelIp?: string;
  hasPublicKey: boolean;
  revision: number;
  lastSeenAt?: string;
  createdAt: string;
}

export interface Enrolment {
  routerId: string;
  tunnelIp: string;
  revision: number;
  /** The RouterOS script. Holds the RADIUS secret and preshared key in clear. */
  config: string;
}

export interface Package {
  id: string;
  nameAr: string;
  nameEn?: string;
  priceMinor: number;
  currency: string;
  region?: string;
  dataLimitBytes: number | null;
  timeLimitSeconds: number | null;
  validityDays: number;
  uploadBps: number;
  downloadBps: number;
  limit: string;
  isActive: boolean;
  createdAt: string;
}

export interface AuditEntry {
  id: string;
  at: string;
  actorId?: string;
  actorType: string;
  actorName?: string;
  action: string;
  targetType?: string;
  targetId?: string;
  before?: unknown;
  after?: unknown;
  reason?: string;
}

export interface AuditCheck {
  intact: boolean;
  id?: string;
  action?: string;
  position?: number;
  reason?: string;
}

export interface Session {
  accessToken: string;
  refreshToken?: string;
  challengeId?: string;
}

function query(params: Record<string, string | number | boolean | undefined>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '') q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

// ─── The seventeen endpoints ───────────────────────────────────────────────

/**
 * A request to join, from the public form on netlinks.dev.
 *
 * Nothing in here is trusted. Every string was typed by a stranger on the open
 * internet and the counts are claims — see migration 0020. A row grants
 * nothing: no operator, no login, no role. Approving is what creates those.
 */
export type Application = {
  id: string;
  legalName: string;
  contactName: string;
  phone: string;
  email?: string;
  city: string;
  district?: string;
  shops: number;
  routers: number;
  upstream?: string;
  note?: string;
  locale: 'ar' | 'en';
  status: 'new' | 'contacted' | 'approved' | 'rejected';
  operatorId: string | null;
  reviewedAt: string | null;
  reviewNote?: string;
  createdAt: string;
  /** How long they have been waiting for a call. The column that sorts the
   *  queue into the order it should actually be worked. */
  waitingDays: number;
};

/** The one login that may read an operator's money. */
export type OperatorContact = {
  userId: string;
  fullName: string;
  phone: string;
  status: string;
  role: string;
};

// ─── Support ───────────────────────────────────────────────────────────────

/**
 * One complaint, as the queue shows it.
 *
 * The customer's phone number is on the LIST and not one click away, because
 * support's first action is almost always to call them back. That is personal
 * data in front of every staff member, and the justification is narrow: the
 * person whose number it is sent us a message asking to be contacted.
 */
export interface Ticket {
  id: string;
  /** NL-1000. What the customer reads down a crackly phone line. */
  reference: string;
  subject: string;
  category: 'account' | 'buying' | 'connecting' | 'payment' | 'supplier';
  status: 'open' | 'pending' | 'resolved';

  userId: string;
  fullName: string;
  phone: string;
  userRole: string;

  hasOrder: boolean;
  hasCard: boolean;

  /**
   * Computed by the server, not from createdAt here. A browser with a wrong
   * clock would otherwise get this wrong, and it is the number deciding which
   * customer has been ignored longest.
   */
  waitingHours: number;

  createdAt: string;
  updatedAt: string;
}

export interface TicketDetail extends Ticket {
  body: string;

  orderId?: string;
  orderStatus?: string;
  cardId?: string;
  cardStatus?: string;

  /** For the next agent. The phone app has no field that can carry it. */
  internalNote?: string;

  /**
   * The screenshot the customer attached, as a data URI.
   *
   * The server has sent this since the attachment feature shipped and this
   * type did not have the field, so the dashboard dropped it: a customer
   * could attach a picture of the error, the app could upload it, the API
   * could serve 140 KB of it, and support saw nothing at all.
   */
  screenshotUrl?: string;
}

/**
 * The badge.
 *
 * oldestOpenHours matters more than the count: a queue of five can sit at
 * five for a month with the same five tickets in it and look healthy.
 */
export interface TicketQueue {
  open: number;
  pending: number;
  resolved: number;
  oldestOpenAt?: string;
  oldestOpenHours?: number;
}

/* ── Customers ────────────────────────────────────────────────────────── */

export interface CustomerRow {
  id: string;
  fullName: string;
  phone: string;
  email?: string;
  role: string;
  status: string;
  createdAt: string;

  /** Cards that can still be used. A replaced or expired one is not counted. */
  liveCards: number;

  /**
   * null means at least one card is UNLIMITED, not zero.
   *
   * Summing a limit with "no limit" gives a number smaller than the truth, so
   * the server refuses to guess. Render it as "unlimited", never as 0 B.
   */
  dataRemainingBytes: number | null;

  spent: { amount: number; currency: string };

  /**
   * Permissions this person has been granted.
   *
   * Always 0 for an admin, who holds no rows and passes every check by role.
   * The team screen prints "everything" for them rather than this number,
   * which would otherwise read as "may do nothing".
   */
  permissions: number;
}

export interface CustomerCard {
  id: string;
  packageName: string;
  status: string;
  dataEntitledBytes: number | null;
  dataUsedBytes: number;
  dataRemainingBytes: number | null;
  activatedAt: string | null;
  expiresAt: string | null;
  createdAt: string;
  /** Bought as a gift, so support can tell it from the customer's own. */
  forSomeoneElse: boolean;
}

export interface CustomerDetail extends CustomerRow {
  cards: CustomerCard[];
  ordersFulfilled: number;
  ordersPending: number;
  devices: number;
  openTickets: number;
}

/* ── Permissions ──────────────────────────────────────────────────────── */

/** Which column of the grid a permission sits in. */
export type PermissionTier = 'read' | 'write' | 'danger';

export interface PermissionInfo {
  key: string;
  /**
   * The screen it governs — also what the sidebar is hidden by.
   *
   * It comes from the server rather than being split out of the key here. A
   * dashboard splitting on the dot would file `notifications.send` under an
   * area called "notifications" and `operators.credentials` under
   * "credentials", and the grid would grow a row every time a key was named
   * slightly differently.
   */
  area: string;
  tier: PermissionTier;
  /** What this actually exposes. Shown beside the checkbox, not hidden. */
  description: string;
}

/** What the signed-in person may do. */
export interface Me {
  id: string;
  role: string;
  permissions: string[];
}

/* ── Money ────────────────────────────────────────────────────────────── */

/**
 * An amount, always a whole number of minor units plus its currency.
 *
 * Never a float, matching the server: migration 0005 opens with "Money is a
 * whole number of minor units plus a currency code. Never a float." The shape
 * was already being written inline all over this file; naming it stops the
 * next screen inventing a fifth spelling of it.
 */
export interface Money {
  amount: number;
  currency: string;
}

/* ── What a gigabyte costs us ─────────────────────────────────────────── */

export interface OperatorWeight {
  id: string;
  name: string;
  /** Basis points. 10000 = 1.0 = this operator charges the standard rate. */
  weightBps: number;
  ratePerGb: Money | null;
  /** Real data a 1 GB balance buys here, in bytes. */
  dataForOneGb: number;
}

export interface BillingPolicy {
  /** What a gigabyte of card balance is worth. Null = weighting is off. */
  standardPerGb: Money | null;
  enabled: boolean;
  updatedAt: string;
  operators: OperatorWeight[];
}

/* ── What a custom package sells for ──────────────────────────────────── */

export interface ValidityFactor {
  days: number;
  /** Basis points. 10000 = 1.0, 11500 = 1.15. */
  factorBps: number;
}

export interface CustomExample {
  gb: number;
  days: number;
  price: Money;
  cost: Money;
  keep: Money;
}

export interface CustomPricing {
  /** Null when custom packages are not on sale. */
  pricePerGb: Money | null;
  onSale: boolean;

  /** What a gigabyte costs to serve, shown beside the price. */
  costPerGb: Money | null;

  validity: ValidityFactor[];

  /**
   * Real quotes at the current price, computed by the server with the same
   * function the customer's quote will use — so what this screen promises
   * and what they are charged cannot drift.
   */
  examples: CustomExample[];
}

/* ── Finance ──────────────────────────────────────────────────────────── */

export interface FinanceSummary {
  month: string;
  revenue: Money;
  cost: Money;
  margin: Money;

  /**
   * Margin as a share of revenue, in basis points. 3070 is 30.7%.
   *
   * Basis points rather than a float so the number is the same in every
   * browser, and null — not zero — when there was no revenue. "Zero margin"
   * and "nothing was sold" are different facts.
   */
  marginBps: number | null;

  /** What a gigabyte actually cost across every operator. */
  blendedCostPerGb: Money;

  bytes: number;
  orders: number;
  buyers: number;
  activeCards: number;

  /** Traffic that matched no card. Should be zero; a number here is a leak. */
  unbilledBytes: number;

  /**
   * Operators whose traffic could not be priced because no rate covers it.
   * Their cost is NOT in the total, so the screen must say the total is short.
   */
  ratelessOperators: number;
}

export interface FinanceDay {
  day: string;
  revenue: Money;
  cost: Money;
  bytes: number;
}

export interface FinanceOperator {
  id: string;
  name: string;
  bytes: number;
  cost: Money;
  /** This operator's share of the month's cost, in basis points. */
  shareBps: number;
  customers: number;
  ratePerGb: Money | null;
  rateless: boolean;
}

export interface FinancePackage {
  id: string;
  name: string;
  price: Money;
  sold: number;
  revenue: Money;
  cost: Money;
  margin: Money;
  marginBps: number | null;
  bytes: number;

  /** What a gigabyte of this package's traffic cost, and what it sells for. */
  costPerGb: Money;
  pricePerGb: Money;

  /**
   * A served gigabyte costs more than this package charges for one.
   *
   * NOT the same as a negative margin, and that is why it exists. A package
   * can show a healthy margin purely because the cards sold have not been
   * used yet, while every gigabyte that eventually IS used loses money. The
   * margin says the month went well; this says the next one will not.
   */
  belowCost: boolean;
}

export interface Finance {
  summary: FinanceSummary;
  days: FinanceDay[];
  operators: FinanceOperator[];
  packages: FinancePackage[];
}

/* ── One operator, in depth ───────────────────────────────────────────── */

export interface OperatorDayUsage {
  day: string;
  bytes: number;
  cards: number;
}

export interface OperatorHourUsage {
  hour: number;
  bytes: number;
}

export interface OperatorRouterUsage {
  id: string;
  name: string;
  site: string;
  city: string;
  bytes: number;
  cards: number;
}

export interface OperatorUsage {
  operatorId: string;
  month: string;
  bytes: number;
  cost: Money;
  days: OperatorDayUsage[];
  /** All twenty-four, including the quiet ones. */
  hours: OperatorHourUsage[];
  routers: OperatorRouterUsage[];
}

export interface CustomerAtOperator {
  userId: string;
  fullName: string;
  phone: string;
  cards: number;
  bytes: number;
  cost: Money;
}

/* ── One customer, in depth ───────────────────────────────────────────── */

export interface OperatorUsedByCustomer {
  id: string;
  name: string;
  bytes: number;
  cost: Money;
  rateless: boolean;
}

export interface CustomerUsage {
  month: string;
  paid: Money;
  cost: Money;
  bytes: number;
  /** Negative means this customer cost more to serve than they paid. */
  margin: Money;
  operators: OperatorUsedByCustomer[];
}

/* ── Broadcasts ───────────────────────────────────────────────────────── */

export interface BroadcastInput {
  type: 'promo' | 'system';
  audience: 'all' | 'active' | 'inactive';
  titleAr: string;
  titleEn: string;
  bodyAr: string;
  bodyEn: string;
  deepLink?: string;
}

export const api = {

  /**
   * The other side of the help button.
   *
   * Customers have been able to file tickets since migration 0023 and nobody
   * could read them — the only way to find one was a database shell. A help
   * button whose complaints go nowhere is worse than no help button, because
   * the customer believes somebody is reading.
   *
   * Staff, not admin. Answering support is the most ordinary work there is.
   */
  support: {
    queue: () => request<TicketQueue>('/v1/admin/support/queue'),

    list: (filter: {
      status?: Ticket['status'];
      category?: Ticket['category'];
      search?: string;
      cursor?: string;
    } = {}) =>
      request<{ items: Ticket[]; nextCursor?: string }>(
        `/v1/admin/support/tickets${query(filter)}`,
      ),

    get: (id: string) => request<TicketDetail>(`/v1/admin/support/tickets/${id}`),

    /**
     * `note` is required to resolve and ignored when empty otherwise.
     *
     * Resolving is the transition that makes a ticket vanish from the queue,
     * and "resolved" with no words is indistinguishable from "closed because
     * the list was long".
     */
    setStatus: (
      id: string,
      input: { status: Ticket['status']; note?: string },
      reason?: string,
    ) =>
      request<TicketDetail>(`/v1/admin/support/tickets/${id}`, {
        method: 'PATCH',
        body: { status: input.status, note: input.note ?? '' },
        reason,
      }),
  },
  /**
   * Requests to join.
   *
   * Reading and ringing them is staff work. Deciding is admin, because approve
   * creates an operator, agrees a price and creates a login in one transaction
   * — the largest single thing one button does anywhere in this system.
   */
  applications: {
    list: (status?: Application['status']) =>
      request<{ applications: Application[] }>(
        `/v1/admin/applications${query({ status })}`,
      ),

    contacted: (id: string, note?: string, reason?: string) =>
      request<{ status: string }>(`/v1/admin/applications/${id}/contacted`, {
        method: 'POST',
        body: { note: note ?? '' },
        reason,
      }),

    approve: (
      id: string,
      input: {
        legalName: string;
        rateMinorPerGb?: number;
        contactName: string;
        phone: string;
        password: string;
        note?: string;
      },
      reason?: string,
    ) =>
      request<{ operatorId: string; userId: string }>(
        `/v1/admin/applications/${id}/approve`,
        { method: 'POST', body: input, reason },
      ),

    reject: (id: string, rejectReason: string, reason?: string) =>
      request<{ status: string }>(`/v1/admin/applications/${id}/reject`, {
        method: 'POST',
        body: { reason: rejectReason },
        reason,
      }),
  },

  /**
   * An operator's own login.
   *
   * This is the ONLY path to the 'operator' role: registration clamps to
   * customer and SetUserRole cannot reach it. What it grants is the right to
   * read what we owe somebody, which is why creating one is admin and reading
   * who it is is staff.
   */
  operatorContacts: {
    get: (operatorId: string) =>
      request<{ contact: OperatorContact | null }>(
        `/v1/admin/operators/${operatorId}/contact`,
      ),

    create: (
      operatorId: string,
      input: { phone: string; fullName: string; password: string },
      reason?: string,
    ) =>
      request<{ userId: string; fullName: string }>(
        `/v1/admin/operators/${operatorId}/contact`,
        { method: 'POST', body: input, reason },
      ),

    /** The person at the shop changed. The old account keeps its cards and is
     *  demoted to customer; it is not deleted. */
    replace: (
      operatorId: string,
      input: { phone: string; fullName: string; password: string },
      reason?: string,
    ) =>
      request<{ userId: string; fullName: string }>(
        `/v1/admin/operators/${operatorId}/contact`,
        { method: 'PUT', body: input, reason },
      ),

    /** Needed because there is no SMS provider yet, so an operator who forgets
     *  their password has no self-service way back in. */
    resetPassword: (operatorId: string, password: string, reason?: string) =>
      request<{ reset: boolean }>(
        `/v1/admin/operators/${operatorId}/contact/password`,
        { method: 'POST', body: { password }, reason },
      ),
  },

  auth: {
    async login(phone: string, password: string): Promise<Session> {
      // audience: 'console' is what makes this a dashboard session rather than
      // just a session. The server mints the audience into the token and keeps
      // it on the refresh row, so a token issued here can reach /v1/admin/ and
      // a token issued in the phone app never can — whatever role is on it.
      // See internal/auth/audience.go.
      const res = await fetch('/v1/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ phone, password, audience: 'console' }),
      });

      const text = await res.text();
      const parsed = text ? JSON.parse(text) : {};

      if (!res.ok) {
        throw new ApiError(res.status, parsed.error ?? { code: 'LOGIN_FAILED', message: text });
      }
      return parsed as Session;
    },

    logout() {
      tokens.clear();
    },
  },

  operators: {
    list: () => request<{ operators: Operator[] }>('/v1/admin/operators'),
    get: (id: string) => request<Operator>(`/v1/admin/operators/${id}`),

    create: (
      input: { legalName: string; rateMinorPerGb?: number; rateFrom?: string },
      reason?: string,
    ) => request<Operator>('/v1/admin/operators', { method: 'POST', body: input, reason }),

    // The rate is deliberately not patchable here. It applies from a date, so
    // changing it is a new dated row rather than an edit — see setRate.
    update: (
      id: string,
      patch: { legalName?: string; status?: string },
      reason?: string,
    ) => request<Operator>(`/v1/admin/operators/${id}`, { method: 'PATCH', body: patch, reason }),

    /** Usage by day, by hour and by router, for one civil month. */
    usage: (id: string, month?: string) =>
      request<OperatorUsage>(
        `/v1/admin/operators/${id}/usage${month ? `?month=${month}` : ''}`,
      ),

    /** Who drove this operator's bill. Exact, not apportioned. */
    customers: (id: string, month?: string) =>
      request<CustomerAtOperator[]>(
        `/v1/admin/operators/${id}/customers${month ? `?month=${month}` : ''}`,
      ),

    rates: (id: string) =>
      request<{ rates: OperatorRate[] }>(`/v1/admin/operators/${id}/rates`),

    setRate: (
      id: string,
      input: { minorPerGb: number; effectiveFrom?: string; note?: string },
      reason?: string,
    ) =>
      request<OperatorRate>(`/v1/admin/operators/${id}/rates`, {
        method: 'POST',
        body: input,
        reason,
      }),
  },

  statements: {
    list: (operatorId?: string) =>
      request<{ statements: Statement[] }>(`/v1/admin/statements${query({ operatorId })}`),

    get: (id: string) => request<Statement>(`/v1/admin/statements/${id}`),

    // Live every time and stored nowhere, so it can be called as often as you
    // like. `period` is YYYY-MM; omitted means the month that just finished.
    preview: (operatorId: string, period?: string) =>
      request<Statement>(
        `/v1/admin/operators/${operatorId}/statements/preview${query({ period })}`,
      ),

    // Freezes the number for good. There is no undo and a month can only be
    // issued once.
    issue: (operatorId: string, input: { period?: string; note?: string }, reason?: string) =>
      request<Statement>(`/v1/admin/operators/${operatorId}/statements`, {
        method: 'POST',
        body: input,
        reason,
      }),

    setStatus: (id: string, status: 'issued' | 'disputed' | 'paid', reason?: string) =>
      request<Statement>(`/v1/admin/statements/${id}`, {
        method: 'PATCH',
        body: { status },
        reason,
      }),
  },

  sites: {
    list: (operatorId?: string) =>
      request<{ sites: Site[] }>(`/v1/admin/sites${query({ operatorId })}`),

    create: (
      input: { operatorId: string; name: string; city: string; district?: string },
      reason?: string,
    ) => request<Site>('/v1/admin/sites', { method: 'POST', body: input, reason }),
  },

  routers: {
    list: (filter: { operatorId?: string; siteId?: string; status?: string } = {}) =>
      request<{ routers: Router[] }>(`/v1/admin/routers${query(filter)}`),

    get: (id: string) => request<Router>(`/v1/admin/routers/${id}`),

    /**
     * Returns the RouterOS script in the response body.
     *
     * It contains the RADIUS shared secret and the WireGuard preshared key in
     * the clear. It is never logged and never stored — see RouterScript in the
     * UI, which offers it as a download and warns about where it ends up.
     */
    enrol: (
      input: {
        siteId: string;
        name: string;
        nasIdentifier: string;
        routerosVersion: string;
        boardModel?: string;
        listenPort?: number;
        hotspotProfile?: string;
      },
      reason?: string,
    ) => request<Enrolment>('/v1/admin/routers', { method: 'POST', body: input, reason }),

    confirm: (id: string, publicKey: string, reason?: string) =>
      request<{ status: string; next: string }>(`/v1/admin/routers/${id}/confirm`, {
        method: 'POST',
        body: { publicKey },
        reason,
      }),

    goLive: (id: string, reason?: string) =>
      request<{ status: string }>(`/v1/admin/routers/${id}/golive`, {
        method: 'POST',
        body: {},
        reason,
      }),
  },

  packages: {
    list: (includeRetired = false) =>
      request<{ packages: Package[] }>(`/v1/admin/packages${query({ all: includeRetired })}`),

    create: (
      input: {
        nameAr: string;
        nameEn?: string;
        priceMinor: number;
        validityDays: number;
        uploadBps: number;
        downloadBps: number;
        region?: string;
        dataLimitBytes?: number;
        timeLimitSeconds?: number;
        sessionTimeoutSeconds?: number;
        idleTimeoutSeconds?: number;
      },
      reason?: string,
    ) => request<Package>('/v1/admin/packages', { method: 'POST', body: input, reason }),

    /**
     * Correct a price. Nothing could do this before — packages had create
     * and retire and nothing between, so a mistyped price could only be
     * retired and replaced, losing the history every card on it points to.
     */
    setPrice: (
      id: string,
      input: { priceMinor: number; acknowledgeBelowCost?: boolean },
      reason?: string,
    ) =>
      request<void>(`/v1/admin/packages/${id}/price`, {
        method: 'PATCH',
        body: input,
        reason,
      }),

    /**
     * Change a package after it exists.
     *
     * Only the keys present are sent, and the server leaves everything else
     * alone — so this is a partial update in the honest sense, not a form
     * that posts eleven fields and overwrites the ten nobody touched.
     *
     * null means unlimited. undefined means leave it alone. That difference
     * is the whole reason the server takes these four specially: a data cap
     * of null is "no cap", and a data cap that was never mentioned must stay
     * exactly as it was.
     *
     * Cards already sold keep what they were sold.
     */
    update: (
      id: string,
      input: {
        nameAr?: string;
        nameEn?: string;
        region?: string;
        validityDays?: number;
        uploadBps?: number;
        downloadBps?: number;
        dataLimitBytes?: number | null;
        timeLimitSeconds?: number | null;
        sessionTimeoutSeconds?: number | null;
        idleTimeoutSeconds?: number | null;
      },
      reason?: string,
    ) =>
      request<Package>(`/v1/admin/packages/${id}`, { method: 'PATCH', body: input, reason }),

    retire: (id: string, reason?: string) =>
      request<void>(`/v1/admin/packages/${id}/retire`, { method: 'POST', body: {}, reason }),
  },

  customers: {
    list: (filter: { q?: string; role?: string; limit?: number; offset?: number } = {}) =>
      request<{ items: CustomerRow[]; total: number }>(
        `/v1/admin/users${query(filter)}`,
      ),

    get: (id: string) => request<CustomerDetail>(`/v1/admin/users/${id}`),

    /**
     * Where this customer's data went, and what it cost against what they
     * paid. The one view that makes a single customer's margin visible.
     */
    usage: (id: string, month?: string) =>
      request<CustomerUsage>(
        `/v1/admin/users/${id}/usage${month ? `?month=${month}` : ''}`,
      ),

    permissions: (id: string) =>
      request<{ permissions: string[] }>(`/v1/admin/users/${id}/permissions`),

    /**
     * The WHOLE set, not a change to it.
     *
     * Two admins with the screen open must not resurrect each other's
     * removals: the second save wins completely, which is what "these are the
     * boxes I ticked" means.
     */
    setPermissions: (id: string, permissions: string[], reason?: string) =>
      request<{ permissions: string[] }>(`/v1/admin/users/${id}/permissions`, {
        method: 'PUT',
        body: { permissions },
        reason,
      }),
  },

  permissions: {
    catalogue: () => request<PermissionInfo[]>('/v1/admin/permissions'),
  },

  /**
   * Revenue, cost and margin for one civil month in Asia/Aden.
   *
   * One request, not four: the four tables on that screen are four ways of
   * adding up the same rows, and fetching them separately would scan the
   * usage table four times and let the totals disagree.
   */
  /**
   * What a gigabyte of card balance is worth, and what each operator's
   * coverage therefore spends.
   */
  billingPolicy: () => request<BillingPolicy>('/v1/admin/billing-policy'),

  setBillingPolicy: (standardPerGb: number | null, reason?: string) =>
    request<BillingPolicy>('/v1/admin/billing-policy', {
      method: 'PUT',
      body: { standardPerGb },
      reason,
    }),

  /** What a build-your-own package sells for, and what it costs us. */
  customPricing: () => request<CustomPricing>('/v1/admin/custom-pricing'),

  setCustomPricing: (
    input: { pricePerGb: number | null; validity: ValidityFactor[] },
    reason?: string,
  ) =>
    request<CustomPricing>('/v1/admin/custom-pricing', {
      method: 'PUT',
      body: input,
      reason,
    }),

  finance: (month?: string) =>
    request<Finance>(`/v1/admin/finance${month ? `?month=${month}` : ''}`),

  /**
   * What the signed-in person may do.
   *
   * Asked once at sign-in so the sidebar can hide what would be refused. An
   * admin gets the whole catalogue back — they hold no rows and pass every
   * check by role, so returning their grants would hide every screen from the
   * one person allowed all of them.
   */
  me: () => request<Me>('/v1/admin/me'),

  notifications: {
    /**
     * How many customers would receive this. Call it before sending, always:
     * a broadcast cannot be recalled, and this number is what the person
     * pressing the button is approving.
     */
    preview: (input: BroadcastInput) =>
      request<{ recipients: number }>('/v1/admin/notifications/preview', {
        method: 'POST',
        body: input,
      }),

    /**
     * `recipients` is how many will see it in the bell — NOT how many phones
     * will buzz. Those differ by everyone who has not installed the app.
     */
    send: (input: BroadcastInput, reason?: string) =>
      request<{ recipients: number }>('/v1/admin/notifications', {
        method: 'POST',
        body: input,
        reason,
      }),
  },

  staff: {
    create: (
      input: { phone: string; fullName: string; password: string; role: 'staff' | 'admin' },
      reason?: string,
    ) => request<{ id: string; role: string }>('/v1/admin/staff', { method: 'POST', body: input, reason }),
  },

  audit: {
    /**
     * `before` is a keyset cursor, not an offset — pass back the `nextBefore`
     * from the previous page. The server does it this way deliberately: this
     * table only grows, and an OFFSET deep into it gets slower the further back
     * somebody looks, which is backwards for a table whose oldest rows are the
     * ones a dispute is about.
     */
    list: (
      filter: {
        targetId?: string;
        actorId?: string;
        action?: string;
        since?: string;
        until?: string;
        before?: string;
        limit?: number;
      } = {},
    ) =>
      request<{ entries: AuditEntry[]; nextBefore?: string }>(
        `/v1/admin/audit${query(filter)}`,
      ),

    /** Walks the whole hash chain. Slow on a large log, and that is expected. */
    verify: () => request<AuditCheck>('/v1/admin/audit/verify'),
  },
};
