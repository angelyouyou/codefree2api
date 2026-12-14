/**
 * 控制台后端 API 契约类型定义（与 /healthz 及 /console/api/* 一一对应）。
 */

export interface HealthzResponse {
  status?: string;
  version?: string;
  build_time?: string;
  platform?: string;
  listen_addr?: string;
  auth_status?: 'authorized' | 'missing' | 'expired' | string;
  auth_mode?: string;
  auth_expires_at?: string;
  auth_user_id?: string;
  auth_account?: string;
  database?: string;
  db_ok?: boolean;
  gateway_auth_required?: boolean;
  concurrency?: { active?: number; limit?: number };
  in_flight?: number;
  max_concurrent?: number;
  peak_5m?: number;
  response_retention?: string;
  retention?: string;
}

/** 单个上游额度统计窗口（5 小时 / 7 天）。 */
export interface QuotaWindow {
  period?: string;
  status?: 'NOT_STARTED' | 'ACTIVE' | 'EXHAUSTED' | string;
  used?: number;
  limit?: number;
  usage_percent?: number;
  warning_percent?: number;
  started_at?: string;
  reset_at?: string;
}

/** 上游额度实时快照。 */
export interface QuotaSnapshot {
  level?: string;
  vip?: boolean;
  status?: 'ACTIVE' | 'BYPASSED' | 'DEGRADED' | string;
  reason?: string;
  five_hour?: QuotaWindow;
  seven_day?: QuotaWindow;
  work_time_zone?: string;
  work_start?: string;
  work_end?: string;
  fetched_at?: string;
}

/** /console/api/quota 接口响应。 */
export interface QuotaResponse {
  available: boolean;
  reason?: string;
  message?: string;
  quota?: QuotaSnapshot;
}

/** /console/api/request-history 单桶统计点。 */
export interface RequestHistoryPoint {
  bucket: string;
  count: number;
}

/** 响应历史记录条目（摘要与详情共用）。 */
export interface ResponseItem {
  id: string;
  model: string;
  status: string;
  created_at?: string;
  total_tokens?: number;
  input_tokens?: number;
  output_tokens?: number;
  request_body?: unknown;
  response_body?: unknown;
  error?: unknown;
}

/** 近 24 小时单模型调用统计项。 */
export interface ModelUsageItem {
  model: string;
  count: number;
}

/** 模型支持的能力开关集合。 */
export interface ModelCapabilities {
  image?: boolean;
  reasoning?: boolean;
  tools?: boolean;
}

/** /v1/models 模型目录条目。 */
export interface ModelInfo {
  id: string;
  display_name?: string;
  name?: string;
  context_window?: number;
  context_length?: number;
  max_input_tokens?: number;
  max_output_tokens?: number;
  capabilities?: string[] | ModelCapabilities;
}

/** /console/api/aliases 接口响应。 */
export interface AliasesResponse {
  aliases: Record<string, string>;
  supported?: string[];
}

/** /console/api/settings 接口响应。 */
export interface SettingsResponse {
  configurable: boolean;
  port_mode: 'auto' | 'fixed';
  port: number;
  listen_addr?: string;
  switched?: boolean;
  restart_required?: boolean;
  default_port?: number;
  min_port?: number;
  max_port?: number;
  version?: string;
  build_time?: string;
  platform?: string;
}

/** /auth/codefree/start 接口响应。 */
export interface AuthStartResponse {
  authorization_url: string;
  state: string;
  callback_url?: string;
}

/** /auth/codefree/status 接口响应。 */
export interface AuthStatusResponse {
  completed: boolean;
  error?: string;
}
