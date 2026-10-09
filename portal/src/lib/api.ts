// Talking to the API.
//
// ─── Same origin, always ─────────────────────────────────────────────────
//
// There is no base URL. Every request is a relative path, so the browser never
// makes a cross-origin request and the access token never crosses an origin
// boundary — internal/api has no CORS handling at all, and this is why it has
// never needed any.
//
// nginx proxies exactly three paths on this host (/v1/auth/, /v1/operator/ and
// the join form) and answers 404 for the rest of /v1. So a typo here that aimed
// at an admin route fails as a 404 rather than reaching the API and relying on
// the role check to say no.
//
// ─── There is no mock ────────────────────────────────────────────────────
//
// The phone app shipped with `USE_MOCK_API = extra.useMockApi ?? __DEV__` and
// useMockApi unset, which meant every development build talked to a fixture and
// the real server was first exercised in production. `npm run dev` here proxies
// to a real API; if it is not running, requests fail, which is the correct and
// visible outcome.

const TOKEN_KEY = 'netlink.operator.token';

/** ApiError carries the server's own code and sentence.
 *
 * internal/api writes messages for people — "Please choose a shorter period, at
 * most 92 days" — so they are shown rather than replaced with a generic one. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

export function getToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY);
  } catch {
    // Private browsing, or storage disabled. Signing in still works for the
    // length of the page; it just will not survive a reload.
    return null;
  }
}

export function setToken(token: string | null) {
  try {
    if (token) localStorage.setItem(TOKEN_KEY, token);
    else localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* see above */
  }
}

/** onUnauthorized is set by the auth provider.
 *
 * A module-level hook rather than a thrown error every caller must catch: an
 * expired token can surface on any of seven screens, and six of them would
 * handle it by forgetting. */
let onUnauthorized: (() => void) | null = null;
export function setUnauthorizedHandler(fn: (() => void) | null) {
  onUnauthorized = fn;
}

type Options = {
  method?: string;
  body?: unknown;
  /** reason goes in X-Reason and ends up in the audit log beside the write. */
  reason?: string;
  /** idempotencyKey makes a retried write safe. Generated per attempt by the
   * caller, not per request, so a retry carries the SAME key — which is the
   * only arrangement that does anything. */
  idempotencyKey?: string;
  signal?: AbortSignal;
};

export async function api<T>(path: string, opts: Options = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };

  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json';
  if (opts.reason) headers['X-Reason'] = opts.reason;
  if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey;

  const res = await fetch(path, {
    method: opts.method ?? 'GET',
    headers,
    body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    signal: opts.signal,
  });

  if (res.status === 204) return undefined as T;

  const requestId = res.headers.get('X-Request-Id') ?? undefined;

  let payload: unknown = null;
  const text = await res.text();
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      // A proxy error page, or nginx's own 404 for a path this host does not
      // serve. Not JSON, and pretending otherwise hides which it was.
      throw new ApiError(res.status, 'BAD_RESPONSE', text.slice(0, 200), requestId);
    }
  }

  if (!res.ok) {
    const err = (payload as { error?: { code?: string; message?: string } })?.error;
    const code = err?.code ?? 'UNKNOWN';

    // 401 is the token, not the request. TOKEN_EXPIRED and UNAUTHORIZED both
    // mean "sign in again" to this app: there is no refresh flow here, because
    // an operator opens this once a month and a silent refresh is machinery
    // that would be exercised too rarely to trust.
    if (res.status === 401) {
      setToken(null);
      onUnauthorized?.();
    }

    throw new ApiError(res.status, code, err?.message ?? `Request failed (${res.status})`, requestId);
  }

  return payload as T;
}

// ─── Signing in ──────────────────────────────────────────────────────────

type LoginResponse = {
  accessToken: string;
  expiresIn: number;
  user: { id: string; fullName: string; role: string };
};

export async function login(phone: string, password: string): Promise<LoginResponse> {
  // audience: 'operator' — see internal/auth/audience.go. Only a token minted
  // here reaches /v1/operator/, so an operator who signs into the phone app
  // gets a session that cannot read their own statements, which is the point:
  // money screens are read at the portal and nowhere else.
  const out = await api<LoginResponse>('/v1/auth/login', {
    method: 'POST',
    body: { phone, password, audience: 'operator' },
  });
  setToken(out.accessToken);
  return out;
}

export function logout() {
  setToken(null);
}

// ─── What the screens read ───────────────────────────────────────────────
//
// These mirror internal/api/operator_handlers.go. Written out rather than
// `any`, because the one thing a type catches here is a field renamed on the
// server — which otherwise shows up as a blank number on a page about money.

export type Money = { minor: number; currency: string };

export type Summary = {
  operatorName: string;
  unpaid: Money;
  unpaidStatements: number;
  awaitingClaim: number;
  monthStart: string;
  monthBytes: number;
  /** null when no rate has been agreed — which is NOT the same as zero, and
   * the screen says so rather than showing a confident 0 YER. */
  monthEstimate: Money | null;
  monthMinorPerGb: number | null;
  yesterdayBytes: number;
  unbilledBytes: number;
  sessionsLive: number;
  routersLive: number;
  routersTotal: number;
  sites: number;
};

export type Day = {
  day: string;
  inBytes: number;
  outBytes: number;
  seconds: number;
  cards: number;
};

export type RouterUsage = {
  routerId: string;
  name: string;
  site: string;
  city: string;
  inBytes: number;
  outBytes: number;
  cards: number;
};

export type Hour = { hour: number; bytes: number };

export type Claim = {
  bytes: number;
  amount: Money;
  recordedAt: string;
  note?: string;
  byteDrift: number;
  driftPercent: number;
  amountDrift: number;
};

export type Line = {
  day: string;
  routerId: string;
  routerName: string;
  inBytes: number;
  outBytes: number;
  minorPerGb: number;
  amountMinor: number;
};

export type Statement = {
  id: string;
  period: { start: string; end: string; label: string };
  totalBytes: number;
  amount: Money;
  unbilledBytes: number;
  status: 'issued' | 'disputed' | 'paid';
  issuedAt: string;
  paidAt: string | null;
  note?: string;
  claim: Claim | null;
  lines?: Line[];
};

export type Overview = {
  summary: Summary;
  days: Day[];
  routers: RouterUsage[];
  hours: Hour[];
  statements: Statement[];
  window: { from: string; to: string };
};

export type UsageWindow = {
  days: Day[];
  routers: RouterUsage[];
  hours: Hour[];
  window: { from: string; to: string };
};

export type PortalRouter = {
  id: string;
  name: string;
  site: string;
  city: string;
  status: 'enrolling' | 'live' | 'suspended' | 'offline' | 'removed';
  model: string;
  version: string;
  lastSeenAt?: string;
  last24Bytes: number;
  sessionsNow: number;
};

export type Account = {
  operatorId: string;
  legalName: string;
  status: string;
  createdAt: string;
  onboardedAt?: string;
  contactName: string;
  contactPhone: string;
  rates: { minorPerGb: number; currency: string; effectiveFrom: string; note: string }[];
  sites: { id: string; name: string; city: string; status: string; routers: number }[];
  bytesPerGb: number;
};

export const Portal = {
  overview: (signal?: AbortSignal) => api<Overview>('/v1/operator/overview', { signal }),

  usage: (from: string, to: string, signal?: AbortSignal) =>
    api<UsageWindow>(`/v1/operator/usage?from=${from}&to=${to}`, { signal }),

  statements: (signal?: AbortSignal) =>
    api<{ statements: Statement[] }>('/v1/operator/statements', { signal }),

  statement: (id: string, signal?: AbortSignal) =>
    api<Statement>(`/v1/operator/statements/${id}`, { signal }),

  routers: (signal?: AbortSignal) =>
    api<{ routers: PortalRouter[] }>('/v1/operator/routers', { signal }),

  account: (signal?: AbortSignal) => api<Account>('/v1/operator/account', { signal }),

  /** agree submits our own figures as the operator's claim. Status is unchanged
   * — agreement is a record, not a state change. */
  agree: (id: string, key: string) =>
    api<Statement>(`/v1/operator/statements/${id}/claim`, {
      method: 'PUT',
      body: { agree: true },
      reason: 'operator confirmed the statement',
      idempotencyKey: key,
    }),

  /** dispute submits the operator's own figures and moves the statement to
   * disputed. A note is required by the server, not just by the form. */
  dispute: (id: string, body: { bytes: number; amountMinor: number; note: string }, key: string) =>
    api<Statement>(`/v1/operator/statements/${id}/claim`, {
      method: 'PUT',
      body: { ...body, agree: false },
      reason: 'operator disputed the statement',
      idempotencyKey: key,
    }),
};

/** newKey is an Idempotency-Key for one user intention.
 *
 * Generated when a form is opened, not when it is submitted, so pressing the
 * button twice because the first press seemed to do nothing sends the same key
 * and writes once. */
export function newKey(): string {
  return crypto.randomUUID();
}
