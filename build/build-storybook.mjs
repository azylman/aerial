import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';

// Resolve storybook from the consuming package's cwd (set by chdir in build/storybook.bzl),
// not relative to this shared script's package.
const require = createRequire(path.join(process.cwd(), 'package.json'));
const outDir = process.argv[2] ?? 'storybook-static';
const pkgPath = require.resolve('storybook/package.json');
const pkg = JSON.parse(fs.readFileSync(pkgPath, 'utf8'));
const binRel = typeof pkg.bin === 'string' ? pkg.bin : pkg.bin.storybook;
const binPath = path.resolve(path.dirname(pkgPath), binRel);

const res = spawnSync(process.execPath, [binPath, 'build', '-o', outDir], {
  stdio: 'inherit',
});
if (res.status !== 0) {
  process.exit(res.status ?? 1);
}

// Storybook 11 calls fs.cp without dereference: true when copying static assets (such as
// sb-manager/ and favicon.svg), leaving absolute symlinks into node_modules inside the output
// directory that fail Bazel/Blaze tree-artifact validation on remote-cache/sandboxed CI builds.
// Use POSIX cp -RL because aspect_rules_js patches Node fs.readdir/lstat to hide execroot symlinks.
const tmpDir = `${outDir}.deref-tmp`;
fs.rmSync(tmpDir, { recursive: true, force: true });
const cpRes = spawnSync('cp', ['-RL', outDir, tmpDir], { stdio: 'inherit' });
if (cpRes.status !== 0) {
  process.exit(cpRes.status ?? 1);
}
fs.rmSync(outDir, { recursive: true, force: true });
fs.renameSync(tmpDir, outDir);
