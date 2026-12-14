/**
 * 双语国际化语料一致性门禁：
 * 校验 zh-CN 与 en-US 的 JSON 键集合完全一致且无空字符串值，防止界面出现缺失翻译。
 */
import fs from 'node:fs';
import path from 'node:path';

const LOCALES_DIR = path.resolve(import.meta.dirname, '..', 'src', 'i18n', 'locales');
const ZH_PATH = path.join(LOCALES_DIR, 'zh-CN', 'common.json');
const EN_PATH = path.join(LOCALES_DIR, 'en-US', 'common.json');

function collectLeafKeys(obj, prefix = '', out = new Map()) {
  for (const [k, v] of Object.entries(obj)) {
    const full = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      collectLeafKeys(v, full, out);
    } else {
      out.set(full, typeof v === 'string' ? v : String(v ?? ''));
    }
  }
  return out;
}

const zhMap = collectLeafKeys(JSON.parse(fs.readFileSync(ZH_PATH, 'utf8')));
const enMap = collectLeafKeys(JSON.parse(fs.readFileSync(EN_PATH, 'utf8')));
const errors = [];

for (const [k, v] of zhMap) {
  if (!enMap.has(k)) errors.push(`en-US 缺失键: ${k}`);
  if (!v.trim()) errors.push(`zh-CN 空值键: ${k}`);
}
for (const [k, v] of enMap) {
  if (!zhMap.has(k)) errors.push(`zh-CN 缺失键: ${k}`);
  if (!v.trim()) errors.push(`en-US 空值键: ${k}`);
}

if (errors.length > 0) {
  console.error(errors.join('\n'));
  process.exit(1);
}
console.log(`✓ i18n 双语校验通过（共 ${zhMap.size} 个键，zh-CN / en-US 完全对齐）`);
