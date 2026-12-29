/**
 * 前端路由键与 Hash 路径常量（Single Source of Truth）：
 * 与 src/router/routes.ts 配合，确保菜单、导航与路由解析共用同一份路径定义。
 */

export const ROUTE_KEYS = {
  OVERVIEW: 'overview',
  HISTORY: 'history',
  PLAYGROUND: 'playground',
  AUTH: 'auth',
  MODELS: 'models',
  TOOLS: 'tools',
  SETTINGS: 'settings',
  ABOUT: 'about',
  USAGE: 'usage',
  RELEASES: 'releases',
} as const;

export const ROUTE_HASHES = {
  OVERVIEW: `#${ROUTE_KEYS.OVERVIEW}`,
  HISTORY: `#${ROUTE_KEYS.HISTORY}`,
  PLAYGROUND: `#${ROUTE_KEYS.PLAYGROUND}`,
  AUTH: `#${ROUTE_KEYS.AUTH}`,
  MODELS: `#${ROUTE_KEYS.MODELS}`,
  TOOLS: `#${ROUTE_KEYS.TOOLS}`,
  SETTINGS: `#${ROUTE_KEYS.SETTINGS}`,
  ABOUT: `#${ROUTE_KEYS.ABOUT}`,
  USAGE: `#${ROUTE_KEYS.USAGE}`,
  RELEASES: `#${ROUTE_KEYS.RELEASES}`,
} as const;
