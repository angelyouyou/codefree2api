/**
 * 供 TC 覆盖率脚本调用的控制台前端测试入口：在 src/web/console-src 下执行 Vitest 全套单测。
 */
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const CONSOLE_ROOT = path.resolve(SCRIPT_DIR, '..');
const VITEST_BIN = path.join(CONSOLE_ROOT, 'node_modules', 'vitest', 'vitest.mjs');

execFileSync(process.execPath, [VITEST_BIN, 'run'], {
  cwd: CONSOLE_ROOT,
  stdio: 'inherit',
});
