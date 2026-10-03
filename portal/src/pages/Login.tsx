import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ApiError, login } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Button } from '../components/ui';

export function Login() {
  const { t, toggle, dir } = useI18n();
  const { signIn } = useAuth();
  const navigate = useNavigate();

  const [phone, setPhone] = useState('+967');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await login(phone.trim(), password);
      signIn();
      navigate('/', { replace: true });
    } catch (err) {
      // The server's own sentence when it wrote one for a person — "This
      // account is not linked to a network yet" is actionable and a generic
      // failure message is not. INVALID_CREDENTIALS is the exception: the
      // server deliberately does not say which half was wrong, and neither
      // does this.
      if (err instanceof ApiError) {
        setError(
          err.code === 'INVALID_CREDENTIALS' || err.status === 401
            ? t('login.failed')
            : err.code === 'FORBIDDEN'
              ? t('login.notOperator')
              : err.message,
        );
      } else {
        setError(t('common.error'));
      }
    } finally {
      setBusy(false);
    }
  }

  const field =
    'w-full rounded-xl border border-line bg-raised px-4 py-2.5 text-sm text-ink placeholder:text-ink-faint outline-none focus:border-flame';

  return (
    <div className="flex min-h-screen flex-col bg-base" dir={dir}>
      <div className="flex items-center justify-between px-5 py-4">
        <a href="https://netlinks.dev" className="flex items-center gap-2.5">
          <img src={`${import.meta.env.BASE_URL}brand/mark.png`} alt="" className="size-7" />
          <span className="text-[15px] font-semibold text-ink">NetLink</span>
        </a>
        <button onClick={toggle} className="text-xs text-ink-muted hover:text-ink">
          {t('nav.lang')}
        </button>
      </div>

      <div className="flex flex-1 items-center justify-center px-5 pb-20">
        <div className="w-full max-w-sm">
          <h1 className="text-2xl font-semibold tracking-tight text-ink">{t('login.title')}</h1>
          <p className="mt-2 text-sm text-ink-muted">{t('login.subtitle')}</p>

          <form onSubmit={submit} className="mt-7 space-y-4">
            <div>
              <label htmlFor="phone" className="mb-1.5 block text-xs text-ink-muted">
                {t('login.phone')}
              </label>
              <input
                id="phone"
                name="phone"
                type="tel"
                inputMode="tel"
                autoComplete="username"
                required
                dir="ltr"
                value={phone}
                onChange={(e) => setPhone(e.target.value)}
                className={`${field} tnum text-start`}
              />
              <p className="mt-1.5 text-[11px] text-ink-faint">{t('login.phoneHint')}</p>
            </div>

            <div>
              <label htmlFor="password" className="mb-1.5 block text-xs text-ink-muted">
                {t('login.password')}
              </label>
              <input
                id="password"
                name="password"
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className={field}
              />
            </div>

            {error && (
              <p
                role="alert"
                className="rounded-xl border border-danger/30 bg-danger/5 px-4 py-3 text-sm text-ink"
              >
                {error}
              </p>
            )}

            <Button type="submit" variant="primary" className="w-full" disabled={busy}>
              {busy ? t('login.working') : t('login.submit')}
            </Button>
          </form>

          {/* There is no self-service reset: it would need the SMS provider,
              which is not in use yet. Saying so is better than a link that
              sends a message nobody receives. */}
          <p className="mt-6 text-xs leading-relaxed text-ink-faint">{t('login.forgot')}</p>

          <div className="mt-8 border-t border-line pt-5 text-sm">
            <span className="text-ink-muted">{t('login.noAccount')} </span>
            <a href="https://netlinks.dev/join" className="font-semibold text-flame hover:text-gold">
              {t('login.apply')}
            </a>
          </div>
        </div>
      </div>
    </div>
  );
}
