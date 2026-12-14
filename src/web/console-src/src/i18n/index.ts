/**
 * 国际化入口（对齐 ZhiYu-Backend/frontend/src/i18n/index.ts）：
 * - 默认中文（zh-CN），支持英文（en-US）切换；
 * - 语言检测顺序：querystring (?lang=) -> cookie (lang) -> localStorage (lang) -> navigator -> htmlTag。
 */
import i18n from 'i18next';
import LanguageDetector from 'i18next-browser-languagedetector';
import { initReactI18next } from 'react-i18next';
import { DEFAULT_LANG, LANG_EN_US, LANG_ZH_CN } from '@/constants';
import enCommon from './locales/en-US/common.json';
import zhCommon from './locales/zh-CN/common.json';

export { DEFAULT_LANG, LANG_EN_US, LANG_ZH_CN };

const resources = {
  [LANG_ZH_CN]: { translation: zhCommon },
  zh: { translation: zhCommon },
  [LANG_EN_US]: { translation: enCommon },
  en: { translation: enCommon },
};

i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    fallbackLng: DEFAULT_LANG,
    debug: false,
    interpolation: {
      escapeValue: false,
    },
    detection: {
      order: ['querystring', 'cookie', 'localStorage', 'navigator', 'htmlTag'],
      caches: ['localStorage', 'cookie'],
      lookupQuerystring: 'lang',
      lookupCookie: 'lang',
      lookupLocalStorage: 'lang',
    },
  });

export default i18n;
