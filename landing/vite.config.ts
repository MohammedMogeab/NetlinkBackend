import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import path from 'node:path';

// The public site. Static files, and exactly one endpoint.
//
// This file used to say "deliberately NOT a client of the API … if a form ever
// needs to post somewhere, it gets its own endpoint and its own review." That
// happened, so here is the review.
//
// /join posts to ONE path: POST /v1/public/operator-applications. It takes no
// token, returns no data, and creates nothing but a row in a queue that grants
// nothing (migration 0020). nginx proxies that exact path and nothing else
// under /v1/public/, rate-limits it to one a minute per address, and answers
// 404 for the rest of /v1 on this hostname — so a typo aimed at /v1/admin/ is
// refused by the web server rather than by the role check behind it.
//
// The original worry stands and is unchanged: this page is served to the whole
// internet and must never hold a token. It still does not. There is no sign-in
// here — the operator portal is a separate bundle under /operator/.
export default defineConfig({
  plugins: [react(), tailwindcss()],

  resolve: {
    alias: { '@': path.resolve(__dirname, './src') },
  },

  build: {
    outDir: 'dist',
    assetsDir: 'assets',

    // 'hidden' for the same reason as the dashboard: the maps are written but
    // the `//# sourceMappingURL=` comment is not, so nobody gets a failed
    // request on every page load for a file we do not ship.
    sourcemap: 'hidden',
  },

  server: {
    port: 5174,
    // Development only. In production nginx does this, and only for the one
    // path above — see nginx-site.conf.j2. Pointed at a real API rather than a
    // mock, because a form whose only job is to post somewhere should be
    // exercised against the thing it posts to.
    proxy: {
      '/v1/public': {
        target: process.env.VITE_API ?? 'http://127.0.0.1:4000',
        changeOrigin: true,
      },
    },
  },
});
