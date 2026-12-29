/**
 * 内嵌版本发布说明：由 scripts/build/sync-user-docs.py 同步生成，
 * 供控制台离线展示，不依赖网络请求。
 */
import changelogEn from './CHANGELOG.en.md?raw';
import changelogZh from './CHANGELOG.md?raw';
import { LANG_EN_US } from '@/constants';

/** 按界面语言取完整版本发布说明。 */
export function getReleaseNotes(lang: string): string {
  return lang === LANG_EN_US ? changelogEn : changelogZh;
}
