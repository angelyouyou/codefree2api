/**
 * 控制台一次性状态（升级提示）的本地存储读写工具。
 * 所有 localStorage 访问都做异常兜底，隐私模式或禁用存储时不影响页面使用。
 */
import { normalizeVersion } from '@/utils/releaseNotes';

const LAST_VERSION_KEY = 'cf2api:console:last-seen-version';

/**
 * 记录当前版本并判断是否应弹出升级提示。
 * 首次记录只保存不提示；同版本不提示；版本变化时返回规范化后的当前版本号。
 */
export function consumeUpgradeNotice(version: string | undefined): string | null {
  const current = normalizeVersion(version ?? '');
  if (!current) return null;
  try {
    const previous = window.localStorage.getItem(LAST_VERSION_KEY);
    window.localStorage.setItem(LAST_VERSION_KEY, current);
    if (!previous || normalizeVersion(previous) === current) return null;
    return current;
  } catch {
    return null;
  }
}
