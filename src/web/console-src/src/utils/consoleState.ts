/**
 * 控制台一次性状态（首次引导、升级提示）的本地存储读写工具。
 * 所有 localStorage 访问都做异常兜底，隐私模式或禁用存储时不影响页面使用。
 */
import { normalizeVersion } from '@/utils/releaseNotes';

const ONBOARDING_KEY = 'cf2api:console:onboarding-done';
const LAST_VERSION_KEY = 'cf2api:console:last-seen-version';

/** 是否已经完成或跳过首次引导。 */
export function isOnboardingDismissed(): boolean {
  try {
    return window.localStorage.getItem(ONBOARDING_KEY) === '1';
  } catch {
    return false;
  }
}

/** 标记首次引导已完成，后续不再显示。 */
export function dismissOnboarding(): void {
  try {
    window.localStorage.setItem(ONBOARDING_KEY, '1');
  } catch {
    return;
  }
}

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
