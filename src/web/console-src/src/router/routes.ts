/**
 * 控制台 Hash 路由定义与同步 Hook：
 * - 兼容现有 `#overview` ~ `#about` 及路径形式 `/console/models` 兜底；
 * - 切换菜单时同步更新 location.hash 与 document.title。
 */
import { useCallback, useEffect, useState } from 'react';
import { ROUTE_KEYS } from '@/constants';

/** 控制台支持的路由键类型。 */
export type RouteKey = (typeof ROUTE_KEYS)[keyof typeof ROUTE_KEYS];

/** 单条路由元信息（键、所属分组、i18n 标签与菜单可见性）。 */
export interface RouteMeta {
  key: RouteKey;
  groupKey: 'monitor' | 'test' | 'config';
  labelKey: string;
  inMenu?: boolean;
}

export const ROUTES: readonly RouteMeta[] = [
  { key: ROUTE_KEYS.OVERVIEW, groupKey: 'monitor', labelKey: 'nav.items.overview' },
  { key: ROUTE_KEYS.HISTORY, groupKey: 'monitor', labelKey: 'nav.items.history' },
  { key: ROUTE_KEYS.PLAYGROUND, groupKey: 'test', labelKey: 'nav.items.playground' },
  { key: ROUTE_KEYS.AUTH, groupKey: 'config', labelKey: 'nav.items.auth' },
  { key: ROUTE_KEYS.MODELS, groupKey: 'config', labelKey: 'nav.items.models' },
  { key: ROUTE_KEYS.TOOLS, groupKey: 'config', labelKey: 'nav.items.tools' },
  { key: ROUTE_KEYS.SETTINGS, groupKey: 'config', labelKey: 'nav.items.settings' },
  { key: ROUTE_KEYS.ABOUT, groupKey: 'config', labelKey: 'nav.items.about', inMenu: false },
  { key: ROUTE_KEYS.USAGE, groupKey: 'config', labelKey: 'nav.items.usage', inMenu: false },
  { key: ROUTE_KEYS.RELEASES, groupKey: 'config', labelKey: 'nav.items.releases', inMenu: false },
];

const ROUTE_SET = new Set<string>(ROUTES.map((r) => r.key));

/** 从当前 hash 或 pathname 解析合法的路由键。 */
export function resolveRouteFromLocation(): RouteKey {
  if (typeof window === 'undefined') return 'overview';
  const hash = window.location.hash.replace(/^#\/?/, '').trim();
  if (ROUTE_SET.has(hash)) return hash as RouteKey;
  const seg = window.location.pathname.replace(/^\/console\/?/, '').replace(/\/+$/, '');
  if (ROUTE_SET.has(seg)) return seg as RouteKey;
  return 'overview';
}

/** 订阅 hashchange 并返回当前路由与导航函数。 */
export function useHashRoute(): [RouteKey, (next: RouteKey) => void] {
  const [route, setRoute] = useState<RouteKey>(resolveRouteFromLocation);

  useEffect(() => {
    const onHash = () => setRoute(resolveRouteFromLocation());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);

  const navigate = useCallback((next: RouteKey) => {
    window.location.hash = `#${next}`;
    setRoute(next);
  }, []);

  return [route, navigate];
}
