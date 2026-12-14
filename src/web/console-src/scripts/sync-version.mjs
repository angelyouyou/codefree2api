import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const dir = path.dirname(fileURLToPath(import.meta.url));
const consoleRoot = path.resolve(dir, '..');
const repoRoot = path.resolve(consoleRoot, '..', '..', '..');
const versionFile = path.join(repoRoot, 'VERSION');

if (!fs.existsSync(versionFile)) {
  process.exit(0);
}

const raw = fs.readFileSync(versionFile, 'utf8').trim().replace(/^v/, '');
const semver3 = raw.split('.').slice(0, 3).join('.');
if (!/^\d+\.\d+\.\d+$/.test(semver3)) {
  console.error(`Invalid VERSION format: ${raw}`);
  process.exit(1);
}

const pkgPath = path.join(consoleRoot, 'package.json');
const pkgRaw = fs.readFileSync(pkgPath, 'utf8');
const pkg = JSON.parse(pkgRaw);
if (pkg.version !== semver3) {
  pkg.version = semver3;
  fs.writeFileSync(pkgPath, `${JSON.stringify(pkg, null, 2)}\n`, 'utf8');
}

const lockPath = path.join(consoleRoot, 'package-lock.json');
if (fs.existsSync(lockPath)) {
  const lock = JSON.parse(fs.readFileSync(lockPath, 'utf8'));
  let changed = false;
  if (lock.version !== semver3) {
    lock.version = semver3;
    changed = true;
  }
  if (lock.packages?.[''] && lock.packages[''].version !== semver3) {
    lock.packages[''].version = semver3;
    changed = true;
  }
  if (changed) {
    fs.writeFileSync(lockPath, `${JSON.stringify(lock, null, 2)}\n`, 'utf8');
  }
}
