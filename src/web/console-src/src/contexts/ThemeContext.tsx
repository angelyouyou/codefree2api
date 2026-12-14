/**
 * 主题与语言上下文：
 * - 维护深/浅色模式（同步 html.dark 类与 console-theme cookie）；
 * - 维护语言状态（同步 i18next 与 Ant Design ConfigProvider locale）。
 */
import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { LANG_EN_US, LANG_ZH_CN } from '@/i18n';

interface ThemeContextValue {
  isDark: boolean;
  toggleTheme: () => void;
  lang: string;
  setLang: (next: string) => void;
  toggleLang: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

/** 读取 cookie 中的主题偏好。 */
function readInitialDark(): boolean {
  if (typeof document === 'undefined') return false;
  const match = document.cookie.match(/(?:^|;\s*)console-theme=(dark|light)/);
  return match ? match[1] === 'dark' : document.documentElement.classList.contains('dark');
}

/** 将当前主题同步到 DOM 与 cookie。 */
function applyThemeToDocument(dark: boolean): void {
  if (typeof document === 'undefined') return;
  document.documentElement.classList.toggle('dark', dark);
  document.cookie = `console-theme=${dark ? 'dark' : 'light'}; path=/; max-age=31536000; SameSite=Lax`;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', dark ? '#0b0d12' : '#f6f7f9');
  }
}

/** 主题与多语言 Provider。 */
export function ThemeProvider({ children }: { children: ReactNode }) {
  const [isDark, setIsDark] = useState<boolean>(readInitialDark);
  const { i18n } = useTranslation();

  useEffect(() => {
    applyThemeToDocument(isDark);
  }, [isDark]);

  const toggleTheme = useCallback(() => {
    setIsDark((prev) => !prev);
  }, []);

  const lang = i18n.language?.startsWith('en') ? LANG_EN_US : LANG_ZH_CN;

  const setLang = useCallback((next: string) => {
    void i18n.changeLanguage(next);
  }, [i18n]);

  const toggleLang = useCallback(() => {
    const next = lang === LANG_EN_US ? LANG_ZH_CN : LANG_EN_US;
    void i18n.changeLanguage(next);
  }, [i18n, lang]);

  return (
    <ThemeContext.Provider value={{ isDark, toggleTheme, lang, setLang, toggleLang }}>
      {children}
    </ThemeContext.Provider>
  );
}

/** 获取当前主题与语言切换器。 */
export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) {
    throw new Error('useTheme must be used inside ThemeProvider');
  }
  return ctx;
}
