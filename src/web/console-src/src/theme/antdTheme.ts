/**
 * Ant Design 6 ConfigProvider 双主题令牌映射（严格对齐 ZhiYu-Backend/frontend/src/main.tsx）。
 */
import { theme, type ThemeConfig } from 'antd';
import { FONT_SIZE_BASE } from '@/constants';

const RADIUS_BASE = 8;
const RADIUS_LG = 12;
const RADIUS_SM = 6;
const PADDING_LG = 16;
const CONTROL_HEIGHT = 32;
const TABLE_CELL_PAD_Y = 10;
const TABLE_CELL_PAD_X = 14;
const MENU_ITEM_HEIGHT = 34;
const MENU_ICON_SIZE = 15;
const BRAND_PRIMARY = '#2563eb';
const BRAND_PRIMARY_DARK = '#3b82f6';
const UI_FONT_FAMILY =
  "'PingFang SC', 'Microsoft YaHei', 'Noto Sans SC', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif";

/** 构造对齐 ZhiYu-Backend 的 Ant Design 6 组件级紧凑令牌。 */
function buildComponentTokens(isDark: boolean): ThemeConfig['components'] {
  return {
    Card: { borderRadiusLG: RADIUS_LG, paddingLG: PADDING_LG },
    Button: { borderRadius: RADIUS_BASE, controlHeight: CONTROL_HEIGHT },
    Input: { borderRadius: RADIUS_BASE, controlHeight: CONTROL_HEIGHT },
    Select: { borderRadius: RADIUS_BASE },
    Table: {
      borderRadius: RADIUS_BASE,
      headerBg: 'transparent',
      cellPaddingBlock: TABLE_CELL_PAD_Y,
      cellPaddingInline: TABLE_CELL_PAD_X,
    },
    Tag: { borderRadiusSM: RADIUS_SM },
    Tabs: {
      itemSelectedColor: isDark ? '#f1f5f9' : BRAND_PRIMARY,
      inkBarColor: isDark ? BRAND_PRIMARY_DARK : BRAND_PRIMARY,
    },
    Menu: {
      itemBorderRadius: RADIUS_BASE,
      itemHeight: MENU_ITEM_HEIGHT,
      iconSize: MENU_ICON_SIZE,
      itemBg: 'transparent',
      subMenuItemBg: 'transparent',
      itemSelectedBg: 'rgba(37, 99, 235, 0.08)',
      itemHoverBg: 'rgba(15, 23, 42, 0.04)',
      itemSelectedColor: BRAND_PRIMARY,
      itemHoverColor: '#0f172a',
      darkItemBg: 'transparent',
      darkSubMenuItemBg: 'transparent',
      darkItemSelectedBg: 'rgba(59, 130, 246, 0.16)',
      darkItemHoverBg: 'rgba(255, 255, 255, 0.05)',
      darkItemSelectedColor: '#93c5fd',
    },
  };
}

/** 根据深浅色模式返回对应的 Ant Design 6 ThemeConfig。 */
export function buildAntdTheme(isDark: boolean): ThemeConfig {
  const components = buildComponentTokens(isDark);
  if (isDark) {
    return {
      algorithm: theme.darkAlgorithm,
      token: {
        colorPrimary: BRAND_PRIMARY_DARK,
        colorBgBase: '#0b0d12',
        colorBgContainer: '#151922',
        colorBgElevated: '#1b202c',
        colorBgLayout: '#0b0d12',
        colorBorder: 'rgba(255, 255, 255, 0.07)',
        colorBorderSecondary: 'rgba(255, 255, 255, 0.04)',
        borderRadius: RADIUS_BASE,
        fontSize: FONT_SIZE_BASE,
        fontFamily: UI_FONT_FAMILY,
      },
      components,
    };
  }

  return {
    algorithm: theme.defaultAlgorithm,
    token: {
      colorPrimary: BRAND_PRIMARY,
      colorBgLayout: '#f6f7f9',
      colorBgContainer: '#ffffff',
      colorBorder: 'rgba(15, 23, 42, 0.08)',
      colorBorderSecondary: 'rgba(15, 23, 42, 0.05)',
      borderRadius: RADIUS_BASE,
      fontSize: FONT_SIZE_BASE,
      fontFamily: UI_FONT_FAMILY,
    },
    components,
  };
}
