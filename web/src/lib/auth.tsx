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
  /** True for admin. The line is money: operators, packages, logins, audit. */
  isAdmin: boolean;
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

  const value = useMemo<Auth>(
    () => ({
      account,
      signedIn: account !== null,
      restoring,
      isAdmin: account?.role === 'admin',
      signIn,
      signOut,
    }),
    [account, restoring, signIn, signOut],
  );

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useAuth(): Auth {
  const v = useContext(Ctx);
  if (!v) throw new Error('useAuth outside AuthProvider');
  return v;
}
