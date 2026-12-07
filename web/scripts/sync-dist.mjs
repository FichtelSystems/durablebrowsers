// Copies web/dist to internal/web/dist, which the Go package embeds.
// go:embed cannot reach outside its package directory, so the build output is copied in.
// internal/web/dist/.gitkeep stays; everything else there is build output and ignored by git.
import { cpSync, existsSync, mkdirSync, readdirSync, rmSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const src = resolve(here, '..', 'dist');
const dst = resolve(here, '..', '..', 'internal', 'web', 'dist');

if (!existsSync(src)) throw new Error(`missing ${src}: run vite build first`);
mkdirSync(dst, { recursive: true });
for (const name of readdirSync(dst)) {
  if (name !== '.gitkeep') rmSync(join(dst, name), { recursive: true, force: true });
}
cpSync(src, dst, { recursive: true });
console.log(`synced ${src} -> ${dst}`);
