/**
 * 版本发布说明解析：从完整 CHANGELOG 中截取指定版本的章节，用于升级提示弹窗。
 */

/** 去掉版本号前缀 v/V 与首尾空白，便于比较与定位章节。 */
export function normalizeVersion(version: string): string {
  return version.trim().replace(/^[vV]/, '');
}

/** 从 Markdown 发布说明中提取指定版本章节（含标题）；找不到返回空字符串。 */
export function extractVersionSection(markdown: string, version: string): string {
  const normalized = normalizeVersion(version);
  if (!normalized || !markdown) return '';
  const lines = markdown.split(/\r?\n/);
  const escaped = normalized.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const heading = new RegExp(`^##\\s+\\[?[vV]?${escaped}\\]?(?:\\s|$)`);
  const start = lines.findIndex((line) => heading.test(line));
  if (start < 0) return '';
  const next = lines.findIndex((line, index) => index > start && /^##\s+/.test(line));
  const section = lines.slice(start, next < 0 ? lines.length : next).join('\n').trim();
  return `${section}\n`;
}
