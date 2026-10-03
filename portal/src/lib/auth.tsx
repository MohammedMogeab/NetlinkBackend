import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { getToken, logout as clearToken, setUnauthorizedHandler } from './api';

// Who is signed in, as far as this app needs to know.
//
// ─── The role in the token is not a permission ───────────────────────────
//
// Nothing here checks what the token says the user may do, and that is
// deliberate. Every /v1/operator/ route runs RequireAnyRole("operator") on the
// server and then filters every query by a scope resolved from the user id.
// A client-side check would be a second opinion that can only ever be wrong in
// the direction of showing somebody a screen the server will refuse to fill.
//
// So this tracks one thing: is there a token. The server decides the rest.

type Ctx = {
  signedIn: boolean;
  /** signIn is called after api.login has already stored the token. */
  signIn: () => void;
  signOut: () => void;
};

const AuthContext = createContext<Ctx | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [signedIn, setSignedIn] = useState(() => getToken() !== null);

  const signOut = useCallback(() => {
    clearToken();
    setSignedIn(false);
  }, []);

  // One place turns a 401 into a sign-out, rather than seven screens each
  // remembering to. api.ts calls this from inside the fetch wrapper.
  useEffect(() => {
    setUnauthorizedHandler(() => setSignedIn(false));
    return () => setUnauthorizedHandler(null);
  }, []);

  // A shop laptop is shared. Signing out in one tab must sign out in the
  // others, and the storage event is the only thing that crosses them.
  useEffect(() => {
    const onStorage = (e: StorageEvent) => {
      if (e.key === 'netlink.operator.token') setSignedIn(e.newValue !== null);
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  const value = useMemo<Ctx>(
    () => ({ signedIn, signIn: () => setSignedIn(true), signOut }),
    [signedIn, signOut],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): Ctx {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth outside AuthProvider');
  return ctx;
}
