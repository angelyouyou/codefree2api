/**
 * 控制台主壳层（对齐 ZhiYu-Backend/frontend/src/layouts/components/ConsoleSider.tsx）：
 * - 左侧可折叠 Sider（监控 / 测试 / 配置三组带父级图标的可展开 SubMenu + 底部状态）
 * - 顶部毛玻璃 Header（面包屑、在线状态胶囊、中英文切换、深浅色切换）
 * - 移动端 Drawer 菜单兜底
 */
import {
  ApiOutlined,
  CheckOutlined,
  CodeOutlined,
  ControlOutlined,
  DashboardOutlined,
  DeploymentUnitOutlined,
  ExperimentOutlined,
  GlobalOutlined,
  HistoryOutlined,
  InfoCircleOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  MonitorOutlined,
  MoonOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  SunOutlined,
} from '@ant-design/icons';
import { Breadcrumb, Button, Drawer, Dropdown, Grid, Layout, Menu, Tooltip, type MenuProps } from 'antd';
import { useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { DRAWER_WIDTH, LANG_EN_US, LANG_ZH_CN, SIDER_COLLAPSED_WIDTH, SIDER_WIDTH_EN, SIDER_WIDTH_ZH } from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import { AboutModal } from '@/pages/about/AboutPage';
import { ROUTES, type RouteKey } from '@/router/routes';
import type { HealthzResponse } from '@/types/api';
import styles from './ConsoleLayout.module.css';

const { Sider, Header, Content, Footer } = Layout;

/** 顶栏在线状态与版本信息。 */
export interface LiveStatus {
  state: 'online' | 'degraded' | 'offline';
  version?: string;
}

interface ConsoleLayoutProps {
  route: RouteKey;
  onNavigate: (next: RouteKey) => void;
  liveStatus: LiveStatus;
  healthz?: HealthzResponse | null;
  children: ReactNode;
}

const GROUP_ICONS: Record<'monitor' | 'test' | 'config', ReactNode> = {
  monitor: <MonitorOutlined />,
  test: <ExperimentOutlined />,
  config: <ControlOutlined />,
};

const ICON_MAP: Record<RouteKey, ReactNode> = {
  overview: <DashboardOutlined />,
  history: <HistoryOutlined />,
  playground: <CodeOutlined />,
  auth: <SafetyCertificateOutlined />,
  models: <DeploymentUnitOutlined />,
  tools: <ApiOutlined />,
  settings: <SettingOutlined />,
  about: <InfoCircleOutlined />,
};

const DOT_CLASS_MAP: Record<LiveStatus['state'], string> = {
  online: styles.liveDot,
  degraded: `${styles.liveDot} ${styles.liveDotWarn}`,
  offline: `${styles.liveDot} ${styles.liveDotErr}`,
};

/** 构造带父级图标的 SubMenu 树形菜单。 */
function useMenuItems(t: (key: string) => string): MenuProps['items'] {
  return useMemo(() => {
    const groups: Array<'monitor' | 'test' | 'config'> = ['monitor', 'test', 'config'];
    return groups.map((g) => ({
      key: g,
      icon: GROUP_ICONS[g],
      label: t(`nav.groups.${g}`),
      children: ROUTES.filter((r) => r.groupKey === g && r.inMenu !== false).map((r) => ({
        key: r.key,
        icon: ICON_MAP[r.key],
        label: t(r.labelKey),
      })),
    }));
  }, [t]);
}

interface SiderBodyProps {
  collapsed: boolean;
  isDark: boolean;
  route: RouteKey;
  openKeys: string[];
  onOpenChange: (keys: string[]) => void;
  menuItems: MenuProps['items'];
  onSelect: (key: RouteKey) => void;
}

/** 渲染侧栏内部结构（桌面 Sider 与移动端 Drawer 共用）。 */
function SiderBody({ collapsed, isDark, route, openKeys, onOpenChange, menuItems, onSelect }: SiderBodyProps) {
  const { t } = useTranslation();
  return (
    <div className={styles.siderInner}>
      <div className={`${styles.brand} ${collapsed ? styles.brandCollapsed : ''}`}>
        <img className={styles.brandIcon} src="/console/favicon.svg" alt="CodeFree 2API" />
        {!collapsed && (
          <div className={styles.brandText}>
            <span className={styles.brandTitle}>{t('app.title')}</span>
          </div>
        )}
      </div>
      <div className={styles.menuWrap}>
        <Menu
          theme={isDark ? 'dark' : 'light'}
          mode="inline"
          inlineIndent={20}
          selectedKeys={[route]}
          openKeys={collapsed ? [] : openKeys}
          onOpenChange={onOpenChange}
          items={menuItems}
          style={{ borderInlineEnd: 'none', background: 'transparent', padding: '4px 6px' }}
          onClick={({ key }) => onSelect(key as RouteKey)}
        />
      </div>
    </div>
  );
}

/** 构造语言切换下拉菜单配置。 */
function buildLangMenu(lang: string, setLang: (next: string) => void, t: (k: string) => string): MenuProps {
  return {
    selectedKeys: [lang],
    items: [
      { key: LANG_ZH_CN, label: t('header.langZh'), icon: lang === LANG_ZH_CN ? <CheckOutlined /> : undefined },
      { key: LANG_EN_US, label: t('header.langEn'), icon: lang === LANG_EN_US ? <CheckOutlined /> : undefined },
    ],
    onClick: ({ key }) => setLang(key),
  };
}

/** 顶部毛玻璃导航栏。 */
function HeaderBar({ collapsed, isMobile, route, liveStatus, onToggleSider, onOpenAbout }: {
  collapsed: boolean; isMobile: boolean; route: RouteKey; liveStatus: LiveStatus; onToggleSider: () => void; onOpenAbout: () => void;
}) {
  const { t } = useTranslation();
  const { isDark, toggleTheme, lang, setLang, toggleLang } = useTheme();
  const meta = ROUTES.find((r) => r.key === route) ?? ROUTES[0];
  const tip = collapsed ? t('header.expandSider') : t('header.collapseSider');
  const themeTip = isDark ? t('header.themeLight') : t('header.themeDark');
  const aboutTip = liveStatus.version ? `${t('nav.items.about')} (${liveStatus.version})` : t('nav.items.about');
  const icon = collapsed || isMobile ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />;
  const langMenu = buildLangMenu(lang, setLang, t);

  return (
    <Header className={styles.header}>
      <div className={styles.headerLeft}>
        <Tooltip title={tip}><Button type="text" aria-label={tip} icon={icon} onClick={onToggleSider} /></Tooltip>
        <Breadcrumb items={[{ title: t(`nav.groups.${meta.groupKey}`) }, { title: t(meta.labelKey) }]} />
      </div>
      <div className={styles.headerRight}>
        <span className={styles.livePill} data-testid="live-pill">
          <span className={DOT_CLASS_MAP[liveStatus.state]} />
          <span>{t(`header.${liveStatus.state}`)}</span>
        </span>
        <Tooltip title={themeTip}>
          <Button type="text" icon={isDark ? <SunOutlined /> : <MoonOutlined />} onClick={toggleTheme} aria-label={themeTip} data-testid="theme-toggle" />
        </Tooltip>
        <Dropdown menu={langMenu} placement="bottomRight" trigger={['hover']}>
          <Button type="text" icon={<GlobalOutlined />} onClick={toggleLang} aria-label={t('header.switchLang')} data-testid="lang-toggle" />
        </Dropdown>
        <Tooltip title={aboutTip}>
          <Button type="text" icon={<InfoCircleOutlined />} onClick={onOpenAbout} aria-label={t('nav.items.about')} data-testid="about-toggle" />
        </Tooltip>
      </div>
    </Header>
  );
}

/** 控制台应用主壳层。 */
export function ConsoleLayout({ route, onNavigate, liveStatus, healthz, children }: ConsoleLayoutProps) {
  const { t } = useTranslation();
  const { isDark, lang } = useTheme();
  const screens = Grid.useBreakpoint();
  const isMobile = screens.md === false;
  const [collapsed, setCollapsed] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [aboutOpen, setAboutOpen] = useState(false);
  const [openKeys, setOpenKeys] = useState<string[]>(['monitor', 'test', 'config']);
  const menuItems = useMenuItems(t);
  const siderWidth = lang === LANG_EN_US ? SIDER_WIDTH_EN : SIDER_WIDTH_ZH;

  const siderProps = {
    isDark,
    route,
    openKeys,
    onOpenChange: setOpenKeys,
    menuItems,
    onSelect: (key: RouteKey) => {
      onNavigate(key);
      setDrawerOpen(false);
    },
  };

  return (
    <Layout className={styles.shell}>
      {!isMobile && (
        <Sider width={siderWidth} collapsedWidth={SIDER_COLLAPSED_WIDTH} collapsed={collapsed} theme={isDark ? 'dark' : 'light'} className={styles.sider} trigger={null}>
          <SiderBody collapsed={collapsed} {...siderProps} />
        </Sider>
      )}
      <Drawer placement="left" open={isMobile && drawerOpen} onClose={() => setDrawerOpen(false)} styles={{ body: { padding: 0 }, wrapper: { width: DRAWER_WIDTH } }} closable={false}>
        <SiderBody collapsed={false} {...siderProps} />
      </Drawer>
      <Layout>
        <HeaderBar collapsed={collapsed} isMobile={isMobile} route={route} liveStatus={liveStatus} onToggleSider={() => (isMobile ? setDrawerOpen(true) : setCollapsed((v) => !v))} onOpenAbout={() => setAboutOpen(true)} />
        <Content className={styles.content}>{children}</Content>
        <Footer className={styles.footer}>{t('app.copyright', { year: new Date().getFullYear() })}</Footer>
      </Layout>
      <AboutModal open={aboutOpen} onClose={() => setAboutOpen(false)} healthz={healthz ?? null} />
    </Layout>
  );
}
