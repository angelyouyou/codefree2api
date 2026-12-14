/**
 * 后端 API 路径常量（Single Source of Truth）：
 * 集中管理控制台前端调用的所有服务端路径，禁止在业务页面或 API 客户端散落硬编码路径字符串。
 */

export const API_PATHS = {
  HEALTHZ: '/healthz',
  QUOTA: '/console/api/quota',
  REQUEST_HISTORY: '/console/api/request-history',
  RESPONSES: '/console/api/responses',
  MODEL_USAGE: '/console/api/model-usage',
  MODELS: '/console/api/models',
  MODELS_REFRESH: '/console/api/models/refresh',
  ALIASES: '/console/api/aliases',
  SETTINGS: '/console/api/settings',
  PLAYGROUND_CHAT: '/console/api/chat/completions',
  PLAYGROUND_RESPONSES: '/console/api/responses',
  AUTH_START: '/auth/codefree/start',
  AUTH_COMPLETE: '/auth/codefree/complete',
  AUTH_STATUS: '/auth/codefree/status',
  AUTH_LOGOUT: '/auth/codefree/logout',
  V1_BASE: '/v1',
  V1_CHAT_COMPLETIONS: '/v1/chat/completions',
  SETUP_SH: '/setup.sh',
  SETUP_PS1: '/setup.ps1',
} as const;
