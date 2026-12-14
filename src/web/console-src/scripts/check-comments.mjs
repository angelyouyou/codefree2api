/**
 * 前端注释规范检查（对齐 Go 侧 docaudit R1~R4 精神）：
 * 1. src/ 下非测试模块顶部必须有文件用途注释（/** ... * / 或 // ...）；
 * 2. export function / export const 组件或函数前必须有简要职责注释。
 */
import fs from 'node:fs';
import path from 'node:path';

const ROOT = path.resolve(import.meta.dirname, '..', 'src');
const SKIP_DIRS = new Set(['test', 'locales', 'dist', 'generated']);

function walk(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(full, out);
    } else if (/\.(ts|tsx)$/.test(entry.name) && !entry.name.endsWith('.d.ts')) {
      out.push(full);
    }
  }
  return out;
}

const errors = [];
for (const file of walk(ROOT)) {
  const rel = path.relative(ROOT, file);
  const src = fs.readFileSync(file, 'utf8');
  const trimmed = src.trimStart();
  if (!trimmed.startsWith('/**') && !trimmed.startsWith('//')) {
    errors.push(`${rel}: 缺少文件顶部用途注释`);
  }
  const lines = src.split(/\r?\n/);
  for (let i = 0; i < lines.length; i += 1) {
    const ln = lines[i];
    const isFunc = /^(export\s+)?(async\s+)?function\s+[A-Za-z0-9_]+/.test(ln);
    const isType = /^export\s+(interface|type)\s+[A-Za-z0-9_]+/.test(ln);
    if (isFunc || isType) {
      const prev = lines.slice(Math.max(0, i - 3), i).join('\n');
      if (!prev.includes('*/') && !prev.trim().startsWith('//')) {
        errors.push(`${rel}:${i + 1}: 缺少职责/类型注释 (${ln.trim().slice(0, 48)})`);
      }
    }
  }
}

if (errors.length > 0) {
  console.error(errors.join('\n'));
  process.exit(1);
}
console.log('✓ 前端注释规范检查通过');
