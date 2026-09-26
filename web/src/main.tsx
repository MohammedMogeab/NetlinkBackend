import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { App } from './App';
import { AuthProvider } from './lib/auth';
import { I18nProvider } from './lib/i18n';
import { ApiError } from './lib/api';
import './styles/theme.css';

const queries = new QueryClient({
  defaultOptions: {
    queries: {
      // Lists here are small and change when somebody on the team changes them,
      // which is rarely and deliberately. Ten seconds is enough to stop a tab
      // switch refetching everything while still showing a colleague's change
      // quickly.
      staleTime: 10_000,

      // A 403 means this account may not do that, and a 401 has already been
      // through one refresh attempt inside the client. Retrying either just
      // makes the same wrong request three more times.
      retry: (count, error) => {
        if (error instanceof ApiError && (error.isAuth || error.isForbidden)) return false;
        return count < 2;
      },

      refetchOnWindowFocus: false,
    },
    mutations: {
      // Never automatically. Every write here carries an idempotency key, so a
      // retry is safe — but a silent one would mean nobody sees that the first
      // attempt failed, and "did that work?" is the question this dashboard
      // exists to answer.
      retry: false,
    },
  },
});

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <I18nProvider>
      <QueryClientProvider client={queries}>
        <AuthProvider>
          <BrowserRouter>
            <App />
          </BrowserRouter>
        </AuthProvider>
      </QueryClientProvider>
    </I18nProvider>
  </StrictMode>,
);
