import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import path from 'node:path';

// The dashboard is built to static files. nginx serves them and proxies /v1 to
// the API on the same host, so the browser only ever sees one origin.
//
// That is not a deployment detail, it is the security design: the API has no
// CORS handling at all, and rather than add it, the request never becomes
// cross-origin in the first place. An access token that never crosses an origin
// boundary cannot be leaked by a misconfigured allowlist.
export default defineConfig({
  plugins: [react(), tailwindcss()],

  resolve: {
    alias: { '@': path.resolve(__dirname, './src') },
  },

  build: {
    outDir: 'dist',
    // Hashed file names, because nginx caches these hard. A deploy that reused
    // a name would leave browsers running last week's dashboard against this
    // week's API.
    assetsDir: 'assets',

    // 'hidden', not true.
    //
    // Both write the .map files. The difference is the `//# sourceMappingURL=`
    // comment at the end of the bundle, and `true` writes it.
    //
    // We do not ship the maps — app.yml excludes them and the vhost returns 404
    // for them — so that comment points at a file that is not there. Every
    // colleague with devtools open then gets a failed request on every page
    // load, which is the kind of noise that teaches people to ignore the
    // console.
    //
    // 'hidden' keeps the maps on disk, where they are still useful: drop one
    // into devtools by hand and a minified stack trace becomes readable again.
    sourcemap: 'hidden',
  },

  server: {
    port: 5173,
    // In development the API is somewhere else, so Vite pretends to be nginx.
    // Same path, same origin, so the code has no idea which it is talking to
    // and there is no "works in dev, breaks in production" difference.
    proxy: {
      '/v1': {
        target: process.env.NETLINK_API ?? 'https://api-staging.netlinks.dev',
        changeOrigin: true,
        secure: true,
      },
    },
  },
});
