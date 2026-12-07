import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { fileURLToPath } from 'node:url';

// `npm run dev` runs the page against a daemon; `npm run dev:mock` needs none.
const daemon = process.env.DURABLEBROWSERS_URL ?? 'http://127.0.0.1:4330';

// https://vite.dev
export default defineConfig({
  plugins: [svelte()],
  build: {
    // Two pages: the app, and the embedded picture of a view link (/embed/s_…), which the daemon serves
    // with a policy of its own.
    rollupOptions: {
      input: {
        main: fileURLToPath(new URL('index.html', import.meta.url)),
        embed: fileURLToPath(new URL('embed.html', import.meta.url)),
      },
    },
  },
  server: {
    proxy: {
      // The Host stays the dev server's: the daemon's guard takes any name of this machine.
      '/api': { target: daemon, ws: true, changeOrigin: false },
      '/mcp': { target: daemon, changeOrigin: false },
    },
  },
  test: {
    include: ['src/**/*.test.ts'],
  },
});
