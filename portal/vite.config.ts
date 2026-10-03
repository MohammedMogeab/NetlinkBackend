import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// The portal is served from a sub-path, not a sub-domain.
//
// base must match the nginx location in nginx-site.conf.j2 and the router's
// basename in App.tsx. Get it wrong and the page loads, then every asset 404s
// against the marketing site's router and the screen is blank with no error —
// so all three are written down next to each other here.
export default defineConfig({
  base: '/operator/',
  plugins: [react(), tailwindcss()],
  build: {
    // Shipped separately from the brochure and served with no-store, so the
    // maps would be downloaded by anybody who opened devtools on a shop's
    // laptop. They are also five times the size of the code.
    sourcemap: false,
    outDir: 'dist',
  },
  server: {
    // `npm run dev` talks to the real API on the staging server rather than a
    // mock. The phone app shipped a build where USE_MOCK_API defaulted to true
    // in development and the dev build therefore never once touched the real
    // server; a proxy with no mock behind it cannot do that.
    proxy: {
      '/v1': {
        target: process.env.VITE_API ?? 'http://127.0.0.1:4000',
        changeOrigin: true,
      },
    },
  },
});
