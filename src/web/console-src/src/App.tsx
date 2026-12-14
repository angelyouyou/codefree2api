/**
 * 控制台根应用：集成 Ant Design 6 ConfigProvider（双主题 + 中英文语言包）、
 * App.useApp() 上下文、/healthz 状态轮询以及 8 个业务页面路由分发。
 */
import { App as AntdApp, ConfigProvider } from 'antd';
import enUS from 'antd/locale/en_US';
import zhCN from 'antd/locale/zh_CN';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from './api/client';
import { ThemeProvider, useTheme } from './contexts/ThemeContext';
import { HEALTHZ_POLL_MS } from './constants';
import { LANG_EN_US } from './constants';
import { ConsoleLayout, type LiveStatus } from './layouts/ConsoleLayout';
import { AboutPage } from './pages/about/AboutPage';
import { AuthPage } from './pages/auth/AuthPage';
import { HistoryPage } from './pages/history/HistoryPage';
import { ModelsPage } from './pages/models/ModelsPage';
import { OverviewPage } from './pages/overview/OverviewPage';
import { PlaygroundPage } from './pages/playground/PlaygroundPage';
import { SettingsPage } from './pages/settings/SettingsPage';
import { ToolsPage } from './pages/tools/ToolsPage';
import { ROUTES, useHashRoute, type RouteKey } from './router/routes';
import { buildAntdTheme } from './theme/antdTheme';
import type { HealthzResponse } from './types/api';

/** 按当前路由渲染对应页面。 */
function renderPage(
  route: RouteKey,
  healthz: HealthzResponse | null,
  refreshHealthz: () => void,
) {
  switch (route) {
    case 'overview':
      return <OverviewPage healthz={healthz} />;
    case 'history':
      return <HistoryPage />;
    case 'playground':
      return <PlaygroundPage />;
    case 'auth':
      return <AuthPage healthz={healthz} onRefreshHealthz={refreshHealthz} />;
    case 'models':
      return <ModelsPage />;
    case 'tools':
      return <ToolsPage />;
    case 'settings':
      return <SettingsPage />;
    case 'about':
      return <AboutPage healthz={healthz} />;
  }
}

/** 内部壳层容器：连接主题、语言与页面路由。 */
function AppShell() {
  const { isDark, lang } = useTheme();
  const { t } = useTranslation();
  const [route, navigate] = useHashRoute();
  const [healthz, setHealthz] = useState<HealthzResponse | null>(null);
  const [appVersion, setAppVersion] = useState<string | undefined>(undefined);
  const [offline, setOffline] = useState(false);

  const refreshHealthz = useCallback(() => {
    consoleApi
      .getHealthz()
      .then((res) => {
        setHealthz(res);
        setOffline(false);
      })
      .catch(() => setOffline(true));
  }, []);

  useEffect(() => {
    refreshHealthz();
    consoleApi.getSettings().then((s) => setAppVersion(s.version)).catch(() => {});
    const timer = window.setInterval(refreshHealthz, HEALTHZ_POLL_MS);
    return () => window.clearInterval(timer);
  }, [refreshHealthz]);

  useEffect(() => {
    const meta = ROUTES.find((r) => r.key === route);
    document.title = meta ? `${t('app.pageTitle')} · ${t(meta.labelKey)}` : t('app.pageTitle');
  }, [route, t]);

  const liveStatus: LiveStatus = {
    state: offline ? 'offline' : healthz?.auth_status === 'authorized' ? 'online' : 'degraded',
    version: appVersion || healthz?.version,
  };

  return (
    <ConfigProvider theme={buildAntdTheme(isDark)} locale={lang === LANG_EN_US ? enUS : zhCN}>
      <AntdApp>
        <ConsoleLayout route={route} onNavigate={navigate} liveStatus={liveStatus} healthz={healthz}>
          {renderPage(route, healthz, refreshHealthz)}
        </ConsoleLayout>
      </AntdApp>
    </ConfigProvider>
  );
}

/** 应用根组件。 */
export function App() {
  return (
    <ThemeProvider>
      <AppShell />
    </ThemeProvider>
  );
}

export default App;
