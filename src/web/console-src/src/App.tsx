/**
 * 控制台根应用：集成 Ant Design 6 ConfigProvider（双主题 + 中英文语言包）、
 * App.useApp() 上下文、/healthz 状态轮询以及 8 个业务页面路由分发。
 */
import { App as AntdApp, ConfigProvider } from 'antd';
import enUS from 'antd/locale/en_US';
import zhCN from 'antd/locale/zh_CN';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from './api/client';
import { ThemeProvider, useTheme } from './contexts/ThemeContext';
import { HEALTHZ_POLL_MS } from './constants';
import { usePolling } from './hooks/usePolling';
import { LANG_EN_US } from './constants';
import { ConsoleLayout, type LiveStatus } from './layouts/ConsoleLayout';
import { AboutPage } from './pages/about/AboutPage';
import { UpgradeNoticeModal } from './components/UpgradeNoticeModal';
import { ReleaseNotesPage, UsagePage } from './pages/docs/DocsPage';
import { AuthPage } from './pages/auth/AuthPage';
import { HistoryPage } from './pages/history/HistoryPage';
import { ModelsPage } from './pages/models/ModelsPage';
import { OverviewPage } from './pages/overview/OverviewPage';
import { PlaygroundPage } from './pages/playground/PlaygroundPage';
import { SettingsPage } from './pages/settings/SettingsPage';
import { ToolsPage } from './pages/tools/ToolsPage';
import { ROUTES, useHashRoute, type RouteKey } from './router/routes';
import { buildAntdTheme } from './theme/antdTheme';
import type { HealthzResponse } from './api/generated/models';
import { isAuthReadyStatus } from './utils/format';
import { consumeUpgradeNotice } from './utils/consoleState';

interface PageProps {
  healthz: HealthzResponse | null;
  refreshHealthz: () => void;
  navigate: (next: RouteKey) => void;
}

const PAGE_RENDERERS: Record<RouteKey, (props: PageProps) => React.ReactNode> = {
  overview: ({ healthz }) => <OverviewPage healthz={healthz} />,
  history: () => <HistoryPage />,
  playground: () => <PlaygroundPage />,
  auth: ({ healthz, refreshHealthz }) => <AuthPage healthz={healthz} onRefreshHealthz={refreshHealthz} />,
  models: () => <ModelsPage />,
  tools: () => <ToolsPage />,
  settings: () => <SettingsPage />,
  about: ({ healthz, navigate }) => <AboutPage healthz={healthz} onNavigate={navigate} />,
  usage: () => <UsagePage />,
  releases: () => <ReleaseNotesPage />,
};

/** 按当前路由渲染对应页面。 */
function renderPage(route: RouteKey, props: PageProps) {
  const Page = PAGE_RENDERERS[route];
  return <Page {...props} />;
}

/** 读取版本信息并判断是否需要弹出升级提示。 */
function useBootstrapSettings() {
  const [appVersion, setAppVersion] = useState<string | undefined>(undefined);
  const [upgradeVersion, setUpgradeVersion] = useState<string | null>(null);
  const bootstrapped = useRef(false);
  useEffect(() => {
    if (bootstrapped.current) return;
    bootstrapped.current = true;
    consoleApi
      .getSettings()
      .then((s) => {
        setAppVersion(s.version);
        const notice = consumeUpgradeNotice(s.version);
        if (notice) setUpgradeVersion(notice);
      })
      .catch(() => {});
  }, []);
  return { appVersion, upgradeVersion, clearUpgrade: () => setUpgradeVersion(null) };
}

/** 内部壳层容器：连接主题、语言与页面路由。 */
function AppShell() {
  const { isDark, lang } = useTheme();
  const { t } = useTranslation();
  const [route, navigate] = useHashRoute();
  const [healthz, setHealthz] = useState<HealthzResponse | null>(null);
  const [offline, setOffline] = useState(false);
  const { appVersion, upgradeVersion, clearUpgrade } = useBootstrapSettings();

  const refreshHealthz = useCallback(() => {
    consoleApi
      .getHealthz()
      .then((res) => {
        setHealthz(res);
        setOffline(false);
      })
      .catch(() => setOffline(true));
  }, []);

  usePolling(refreshHealthz, HEALTHZ_POLL_MS);

  useEffect(() => {
    const meta = ROUTES.find((r) => r.key === route);
    document.title = meta ? `${t('app.pageTitle')} · ${t(meta.labelKey)}` : t('app.pageTitle');
  }, [route, t]);

  const liveStatus: LiveStatus = {
    state: offline ? 'offline' : isAuthReadyStatus(healthz?.auth_status) ? 'online' : 'degraded',
    version: appVersion,
  };

  return (
    <ConfigProvider theme={buildAntdTheme(isDark)} locale={lang === LANG_EN_US ? enUS : zhCN}>
      <AntdApp>
        <ConsoleLayout route={route} onNavigate={navigate} liveStatus={liveStatus} healthz={healthz}>
          {renderPage(route, { healthz, refreshHealthz, navigate })}
        </ConsoleLayout>
        <UpgradeNoticeModal
          open={upgradeVersion !== null}
          version={upgradeVersion ?? ''}
          onClose={clearUpgrade}
          onViewAll={() => {
            clearUpgrade();
            navigate('releases');
          }}
        />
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
