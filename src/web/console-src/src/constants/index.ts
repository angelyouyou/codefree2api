/**
 * 前端全局常量仓库：集中管理语言码、HTTP 头、端口范围、轮询间隔与分页参数，
 * 避免业务代码中散落魔鬼数字与裸字符串。
 */

export { DEFAULT_PORT, PRODUCT_DISPLAY_NAME } from './product';

export const LANG_ZH_CN = 'zh-CN';
export const LANG_EN_US = 'en-US';
export const DEFAULT_LANG = LANG_ZH_CN;

export const HEADER_CONTENT_TYPE = 'Content-Type';
export const CONTENT_TYPE_JSON = 'application/json';
export const CONTENT_TYPE_SSE = 'text/event-stream';

export const MIN_PORT = 1024;
export const MAX_PORT = 65535;
export const PORT_PROBE_MAX_ATTEMPTS = 15;
export const PORT_PROBE_INTERVAL_MS = 400;
export const SWITCH_REDIRECT_DELAY_MS = 800;
export const SWITCH_TOAST_DURATION_SEC = 6;

export const HEALTHZ_POLL_MS = 30000;
export const OVERVIEW_POLL_MS = 60000;
export const HISTORY_POLL_MS = 30000;
export const AUTH_POLL_MS = 2000;
export const RECENT_REQUESTS_LIMIT = 5;
export const HISTORY_PAGE_LIMIT = 50;
export const REQUESTS_PAGE_LIMIT = 200;
export const HISTORY_TABLE_PAGE_SIZE = 15;
export const DEFAULT_MAX_CONCURRENT = 8;
export const DEFAULT_TEMPERATURE = 0.7;
export const TEMPERATURE_STEP = 0.1;
export const MAX_TEMPERATURE = 2;
export const DEFAULT_MAX_TOKENS = 2048;
export const MIN_MAX_TOKENS = 64;
export const MAX_TOKENS_CAP = 65536;
export const MAX_TOKENS_STEP = 256;

export const PERCENT_FULL = 100;
export const QUOTA_WARN_PCT = 75;
export const QUOTA_ERR_PCT = 90;
export const MODAL_DETAIL_WIDTH = 760;
export const SIDER_WIDTH_ZH = 204;
export const SIDER_WIDTH_EN = 232;
export const SIDER_COLLAPSED_WIDTH = 64;
export const DRAWER_WIDTH = 224;

export const SCALE_THOUSAND = 1e3;
export const SCALE_TEN_THOUSAND = 1e4;
export const SCALE_MILLION = 1e6;
export const SCALE_HUNDRED_MILLION = 1e8;
export const SCALE_BILLION = 1e9;
export const TIME_PAD_WIDTH = 2;
export const HOURS_PER_DAY = 24;
export const MINUTES_PER_HOUR = 60;
export const SECONDS_PER_MINUTE = 60;
export const SSE_PREFIX_LEN = 5;

export const COLUMN_WIDTH_INDEX = 64;
export const COLUMN_WIDTH_ACTION = 80;
export const TABLE_SCROLL_X_HISTORY = 1128;
export const TABLE_SCROLL_X_REQUESTS = 1180;

/** HTTP 2xx 区间；请求摘要用它判断成功/失败。 */
export const HTTP_OK_MIN = 200;
export const HTTP_REDIRECT_MIN = 300;
export const TABLE_SCROLL_X_MODELS = 800;
export const SEARCH_MAX_WIDTH = 360;
export const SELECT_MIN_WIDTH = 280;
export const PORT_INPUT_WIDTH = 180;
export const ABOUT_ICON_SIZE = 48;
export const PREVIEW_HEIGHT_SM = 320;
export const PREVIEW_HEIGHT_MD = 460;
export const PREVIEW_HEIGHT_LG = 480;
export const DEFAULT_BADGE_OFFSET: [number, number] = [6, 2];
export const PROMPT_ROWS_SYSTEM = 2;
export const PROMPT_ROWS_INPUT = 5;
export const SPACING_XXS = 2;
export const SPACING_XS = 4;
export const SPACING_SM = 6;
export const SPACING_MD = 8;
export const SPACING_BASE = 10;
export const SPACING_LG = 12;
export const SPACING_XL = 16;
export const SPACING_XXL = 20;
export const FONT_SIZE_XS = 11;
export const FONT_SIZE_SM = 12;
export const FONT_SIZE_BASE = 13;

export { API_PATHS } from './api-paths';
export { ROUTE_HASHES, ROUTE_KEYS } from './routes';
