import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { Languages } from 'lucide-react';

import { useAuth, NeedsOneTimeCode } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Button, Field, Input, ErrorNote } from '../components/ui';

export function Login() {
  const { t, lang, setLang } = useI18n();
  const { signIn } = useAuth();
  const navigate = useNavigate();

  const [phone, setPhone] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await signIn(phone, password);
      navigate('/', { replace: true });
    } catch (err) {
      setError(err instanceof NeedsOneTimeCode ? new Error(t('login.needsCode')) : err);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-base px-6">
      {/* The brand glow behind the card. The app's theme note says it plainly:
          a dark theme has no grey shadows, so depth is the brand colour or it
          is nothing. */}
      <div className="pointer-events-none fixed inset-0 flex items-center justify-center">
        <div className="size-[28rem] rounded-full bg-flame/10 blur-[120px]" />
      </div>

      <div className="relative w-full max-w-sm">
        <div className="mb-10 text-center">
          <img src="/brand/mark.png" alt="" className="mx-auto mb-5 size-20" />
          <h1 className="text-h1 font-bold">
            <span className="text-ink">Net</span>
            <span className="text-flame">Link</span>
          </h1>
          <p className="mt-2 text-caption text-ink-muted">{t('app.tagline')}</p>
        </div>

        <form onSubmit={submit} className="space-y-5">
          <Field label={t('login.phone')} required>
            <Input
              type="tel"
              // dir="ltr" even in Arabic: a phone number is Latin digits with a
              // leading +, and rendering it right-to-left puts the + on the
              // wrong end and makes it unreadable.
              dir="ltr"
              inputMode="tel"
              autoComplete="username"
              placeholder="+967771234567"
              value={phone}
              onChange={(e) => setPhone(e.target.value)}
              required
            />
          </Field>

          <Field label={t('login.password')} required>
            <Input
              type="password"
              dir="ltr"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
            />
          </Field>

          {error != null && <ErrorNote error={error} />}

          <Button type="submit" variant="primary" loading={busy} className="w-full">
            {busy ? t('login.working') : t('login.submit')}
          </Button>
        </form>

        <button
          type="button"
          onClick={() => setLang(lang === 'ar' ? 'en' : 'ar')}
          className="mx-auto mt-8 flex items-center gap-2 text-micro text-ink-faint transition-colors hover:text-flame"
        >
          <Languages className="size-3.5" />
          {lang === 'ar' ? 'English' : 'العربية'}
        </button>
      </div>
    </div>
  );
}
