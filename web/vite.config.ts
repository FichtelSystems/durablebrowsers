import { svelte } from '@sveltejs/vite-plugin-svelte';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';

// What @fichtelsystems/ui needs: with Vite's own targets the CSS minifier rewrites light-dark().
const targets = ['chrome123', 'edge123', 'firefox129', 'safari17.5'];

// Marks of the library whose licence does not allow them in this program.
const marksLeftOut = ['tauri'];

function leaveMarksOut(): Plugin {
  return {
    name: 'leave-marks-out',
    enforce: 'pre',
    transform(code, id) {
      if (!/shared[\\/]icon[\\/]brands\.data\.ts$/.test(id.split('?')[0]!)) return null;
      let left = code;
      for (const mark of marksLeftOut) {
        const without = left.replace(new RegExp(`^  ${mark}: \\{\\r?\\n[^]*?^  \\},\\r?\\n`, 'm'), '');
        if (without === left) this.error(`the library's marks no longer hold ${mark}: take it off marksLeftOut`);
        left = without;
      }
      return { code: left, map: null };
    },
  };
}

export default defineConfig({
  plugins: [leaveMarksOut(), svelte()],
  // The library ships source, which the pre-bundler cannot read.
  optimizeDeps: { exclude: ['@fichtelsystems/ui'] },
  resolve: process.env.VITEST ? { conditions: ['browser'] } : undefined,
  server: { host: 'localhost', port: 5178, strictPort: true },
  build: {
    target: targets,
    cssTarget: targets,
    outDir: 'dist',
    emptyOutDir: true,
    // The window allows no script inside the page.
    modulePreload: { polyfill: false },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
    server: { deps: { inline: ['@fichtelsystems/ui'] } },
    setupFiles: ['src/test-setup.ts'],
  },
});
