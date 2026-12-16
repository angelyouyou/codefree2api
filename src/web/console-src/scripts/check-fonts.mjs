/**
 * 字体回退门禁：所有字体栈必须显式覆盖中文，或引用统一的 --ui-font-* 令牌。
 * 防止等宽字体只声明拉丁字体时，中文缺字回退成系统衬线/仿宋字体。
 */
import fs from 'node:fs';
import path from 'node:path';

const ROOT = path.resolve(import.meta.dirname, '..', 'src');
const SKIP_DIRS = new Set(['test', 'api', 'locales']);
const CJK_FAMILIES = ['PingFang SC', 'Microsoft YaHei', 'Noto Sans SC', 'Noto Sans Mono CJK SC', 'Hiragino Sans GB', 'SimHei'];
const FORBIDDEN_FONTS = /FangSong|仿宋|STFangsong|FangSong_GB2312|SimSun|宋体|Songti/i;
const FONT_VALUE = /(?:font-family|--ui-font-(?:sans|mono))\s*:\s*([^;]+);/g;
const THEME_FONT = /(?:fontFamily|FONT_FAMILY)\s*[:=]\s*(['"`])([^'"`]+)\1/g;

function walk(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name) || entry.name === 'generated') continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(full, out);
    } else if (/\.(css|ts|tsx)$/.test(entry.name)) {
      out.push(full);
    }
  }
  return out;
}

function valuesOf(file, source) {
  const values = [];
  if (file.endsWith('.css')) {
    for (const match of source.matchAll(FONT_VALUE)) values.push(match[1]);
  } else {
    for (const match of source.matchAll(THEME_FONT)) values.push(match[2]);
  }
  return values.map((value) => value.trim());
}

function validate(file, value, errors) {
  if (value.includes('var(--ui-font-') || /^(inherit|initial|unset|revert)$/.test(value)) return;
  const rel = path.relative(ROOT, file);
  if (FORBIDDEN_FONTS.test(value)) {
    errors.push(`${rel}: 禁止使用衬线中文字体 ${value}`);
    return;
  }
  const hasCjk = CJK_FAMILIES.some((family) => value.includes(family));
  if (!hasCjk && !/sans-serif/.test(value)) {
    errors.push(`${rel}: 字体栈缺少中文无衬线回退 ${value}`);
  }
}

const errors = [];
for (const file of walk(ROOT)) {
  const source = fs.readFileSync(file, 'utf8');
  for (const value of valuesOf(file, source)) validate(file, value, errors);
}

if (errors.length > 0) {
  console.error(errors.join('\n'));
  process.exit(1);
}
console.log('✓ 字体回退检查通过（所有字体栈均覆盖中文或引用 --ui-font-* 令牌）');
