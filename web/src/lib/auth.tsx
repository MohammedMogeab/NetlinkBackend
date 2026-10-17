import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { api, tokens, ApiError, restoreSession } from './api';

/**
 * Who is signed in, and what they may do.
 *
 * ─── The role comes from the token ───────────────────────────────────────
 *
 * It is read out of the JWT payload rather than asked for, because the server
 * is the one that decided it. Reading it here is only so the UI can hide what
 * would be refused anyway — it is not the check. Every admin-only route is
 * enforced by RequireAnyRole on the server, and a hidden button is a courtesy,
 * not a permission.
 *
 * That distinction matters: it means a bug in this file can make the dashboard
 * confusing, but it cannot make it insecure.
 *
 * ─── The permissions come from the server ────────────────────────────────
 *
 * The role is not enough any more. Since migration 30 a staff member holds a
 * set of grants, and two people with the same role may see different screens.
 * Those grants are NOT in the token — deliberately. A token lives for its
 * whole lifetime, so a permission revoked at nine would still be in the
 * pocket of a token issued at eight.
 *
 * So they are fetched, once, from GET /v1/admin/me. Same rule as the role:
 * this is what the UI hides by, never what the server trusts.
 */

export type Role = 'customer' | 'supplier' | 'staff' | 'admin';

interface Account {
  userId: string;
  role: Role;
}

interface Auth {
  account: Account | null;
  signedIn: boolean;
  /**
   * False until the stored session has been checked.
   *
   * Without it, the first render after a reload has no account and the router
   * sends the person to /login — before the refresh that would have restored
   * them has finished. They would see a login screen flash and then be signed
   * in, or worse, type their password into it.
   */
  restoring: boolean;
  /**
   * True for admin. Admin is now a narrow line — who may grant permissions,
   * create logins, change a role, and read the audit log. Everything else a
   * staff member may be granted.
   */
  isAdmin: boolean;

  /**
   * May the signed-in person do this?
   *
   * Always true for an admin: the server returns them the whole catalogue,
   * because they pass every check by role and hold no rows.
   *
   * False while the permissions are still loading, which is why `ready`
   * exists — rendering a sidebar from a not-yet-loaded set would show an
   * empty one for a moment and then fill it in, and somebody would read the
   * flash as "my access was taken away".
   */
  can: (permission: string) => boolean;

  /** Every permission held, for screens that show the whole set. */
  permissions: ReadonlySet<string>;

  /** False until GET /v1/admin/me has answered. */
  ready: boolean;

  /**
   * Set when the permissions could not be fetched.
   *
   * It is shown rather than swallowed. Failing quietly would hide every
   * screen from somebody whose access is perfectly fine, and the only clue
   * would be a sidebar with one item in it.
   */
  permissionsError: Error | null;

  /** Ask again, for the retry button that error puts on screen. */
  reloadPermissions: () => void;

  signIn: (phone: string, password: string) => Promise<void>;
  signOut: () => void;
}

const Ctx = createContext<Auth | null>(null);

/** NeedsOneTimeCode is thrown when login answers with a challenge, not tokens. */
export class NeedsOneTimeCode extends Error {
  constructor(readonly challengeId?: string) {
    super('this account needs a one-time code');
    this.name = 'NeedsOneTimeCode';
  }
}

/**
 * readToken pulls the claims out of an access token without verifying it.
 *
 * ─── This is not a JWT ───────────────────────────────────────────────────
 *
 * internal/auth/token.go uses its own format, on purpose. Its comment says why:
 * a JWT carries an algorithm field the caller chooses, which is the source of
 * the whole "alg: none" and RS256-to-HS256 family of attacks. Here there is one
 * algorithm and nothing to confuse.
 *
 * So the shape is:
 *
 *     base64url(payload) "." base64url(signature)
 *
 * Payload FIRST, not second — a JWT's middle segment. And the claims are short:
 * u (user id), r (role), e (expiry), i (issued at). Written that way because an
 * access token travels through logs and proxies, and every field is one that
 * leaks.
 *
 * Verification is the server's job and cannot happen here: the key is on the
 * server, which is the entire point of a signature. This reads only, so the
 * sidebar knows whether to draw the audit link. Forging a payload gets somebody
 * a dashboard whose buttons all return 403.
 */
function readToken(token: string): Account | null {
  try {
    const payload = token.split('.')[0];
    if (!payload) return null;

    // base64url with no padding (Go's RawURLEncoding). atob wants the standard
    // alphabet and a length that is a multiple of four.
    let b64 = payload.replace(/-/g, '+').replace(/_/g, '/');
    b64 += '='.repeat((4 - (b64.length % 4)) % 4);

    const claims = JSON.parse(atob(b64)) as { u?: string; r?: string; e?: number };

    if (!claims.u || !claims.r) return null;
    return { userId: claims.u, role: claims.r as Role };
  } catch {
    return null;
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [account, setAccount] = useState<Account | null>(null);
  const [restoring, setRestoring] = useState(true);

  // null means "not asked yet", which is different from "asked, and holds
  // nothing". A new staff member genuinely holds nothing, and their sidebar
  // should say so rather than spin forever.
  const [permissions, setPermissions] = useState<ReadonlySet<string> | null>(null);
  const [permissionsError, setPermissionsError] = useState<Error | null>(null);
  const [reloadToken, setReloadToken] = useState(0);

  // The access token lives in a variable in api.ts, so a page reload loses it.
  // The refresh token is in sessionStorage and survives — this is what turns
  // that into a session again. Before it existed, F5 signed you out.
  useEffect(() => {
    let live = true;

    restoreSession()
      .then((token) => {
        if (!live) return;
        const who = token ? readToken(token) : null;
        // Same rule as signing in: a customer's token must not open the team
        // dashboard, however it arrived.
        if (who && (who.role === 'staff' || who.role === 'admin')) {
          setAccount(who);
        } else if (who) {
          tokens.clear();
        }
      })
      .finally(() => {
        if (live) setRestoring(false);
      });

    return () => {
      live = false;
    };
  }, []);

  // Fetched whenever the account changes, and again when the retry button
  // asks. Not folded into `restoring`: signing in resolves as soon as the
  // token is good, and the person should see the shell while this lands
  // rather than staring at the login form a second longer.
  useEffect(() => {
    if (!account) {
      setPermissions(null);
      setPermissionsError(null);
      return;
    }

    let live = true;
    setPermissionsError(null);

    api
      .me()
      .then((me) => {
        if (live) setPermissions(new Set(me.permissions));
      })
      .catch((err: unknown) => {
        if (!live) return;
        // An empty set, so the UI is at least consistent, plus the error so
        // the shell can say what happened and offer to try again.
        setPermissions(new Set());
        setPermissionsError(err instanceof Error ? err : new Error(String(err)));
      });

    return () => {
      live = false;
    };
  }, [account, reloadToken]);

  const reloadPermissions = useCallback(() => {
    setPermissions(null);
    setReloadToken((n) => n + 1);
  }, []);

  const signIn = useCallback(async (phone: string, password: string) => {
    const session = await api.auth.login(phone.trim(), password);

    // The customer app's login can answer with a challenge instead of tokens.
    // A staff account should not, so say what happened rather than storing an
    // empty token and failing confusingly on the next request.
    if (!session.accessToken) {
      throw new NeedsOneTimeCode(session.challengeId);
    }

    tokens.set(session.accessToken, session.refreshToken);

    const who = readToken(session.accessToken);
    if (!who) {
      tokens.clear();
      throw new ApiError(401, {
        code: 'BAD_TOKEN',
        message: 'The server returned a token this dashboard cannot read.',
      });
    }

    // Refused here rather than after a tour of 403s. A customer signing into the
    // staff dashboard should be told plainly, not shown an empty shell.
    if (who.role !== 'staff' && who.role !== 'admin') {
      tokens.clear();
      throw new ApiError(403, {
        code: 'NOT_STAFF',
        message: 'This is the team dashboard. That account is not a team account.',
      });
    }

    setAccount(who);
  }, []);

  const signOut = useCallback(() => {
    api.auth.logout();
    setAccount(null);
  }, []);

  const value = useMemo<Auth>(() => {
    const held = permissions ?? new Set<string>();
    return {
      account,
      signedIn: account !== null,
      restoring,
      isAdmin: account?.role === 'admin',
      // The admin bypass, mirroring RequirePermission on the server: an
      // admin passes by role, without consulting the set. /v1/admin/me does
      // return them the whole catalogue, so held.has() would also say yes —
      // but only once it has answered, and until then every button on every
      // screen would be hidden from them for a moment.
      can: (permission: string) =>
        account?.role === 'admin' || held.has(permission),
      permissions: held,
      ready: permissions !== null,
      permissionsError,
      reloadPermissions,
      signIn,
      signOut,
    };
  }, [account, restoring, permissions, permissionsError, reloadPermissions, signIn, signOut]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useAuth(): Auth {
  const v = useContext(Ctx);
  if (!v) throw new Error('useAuth outside AuthProvider');
  return v;
}
