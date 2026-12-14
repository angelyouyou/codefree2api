/**
 * 控制台统一 HTTP 客户端与剪贴板工具：
 * - 基于 Orval 生成的强类型 API 客户端（src/api/generated）与统一 Mutator；
 * - 统一处理 JSON 解析与服务端错误消息提取。
 */
import { completeAuth, getAuthStatus, logoutAuth, startAuth } from '@/api/generated/auth/auth';
import { deleteResponse, getResponseDetail, listResponses } from '@/api/generated/history/history';
import { getAliases, getModels, refreshModels, saveAliases } from '@/api/generated/models/models';
import { getModelUsage, getQuota, getRequestHistory } from '@/api/generated/overview/overview';
import { getSettings, saveSettings } from '@/api/generated/settings/settings';
import { getHealthz } from '@/api/generated/system/system';
import { customFetch } from '@/api/mutator';
import type {
  AliasesResponse,
  AuthStartResponse,
  AuthStatusResponse,
  HealthzResponse,
  ModelInfo,
  ModelUsageItem,
  QuotaResponse,
  RequestHistoryPoint,
  ResponseItem,
  SettingsResponse,
} from '@/types/api';

interface ApiFetchOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'DELETE';
  body?: unknown;
  signal?: AbortSignal;
}

const DEFAULT_RESPONSE_LIMIT = 50;

/** 通用 JSON 请求封装，非 2xx 自动解包服务端错误消息。 */
export async function apiFetch<T>(url: string, opts: ApiFetchOptions = {}): Promise<T> {
  const init: RequestInit = { method: opts.method ?? 'GET', signal: opts.signal };
  if (opts.body !== undefined) {
    init.body = JSON.stringify(opts.body);
  }
  const res = await customFetch<{ data: T }>(url, init);
  return res.data;
}

/** 复制文本到剪贴板，返回是否成功。 */
export async function copyToClipboard(text: string): Promise<boolean> {
  if (!navigator.clipboard?.writeText) return false;
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export const consoleApi = {
  getHealthz: async () => (await getHealthz()).data as HealthzResponse,
  getQuota: async (force = false) =>
    (await getQuota(force ? { force: '1' } : undefined)).data as QuotaResponse,
  getRequestHistory: async () =>
    (await getRequestHistory()).data as { data?: RequestHistoryPoint[] },
  getResponses: async (limit = DEFAULT_RESPONSE_LIMIT, query = '') =>
    (await listResponses(query ? { limit, q: query } : { limit })).data as { data?: ResponseItem[] },
  getResponseDetail: async (id: string) => (await getResponseDetail(id)).data as ResponseItem,
  deleteResponse: async (id: string) =>
    (await deleteResponse(id)).data as Record<string, unknown>,
  getModelUsage: async () => (await getModelUsage()).data as { data?: ModelUsageItem[] },
  getModels: async () =>
    (await getModels()).data as {
      data?: ModelInfo[];
      last_synced_at?: string | null;
      auto_sync_interval_seconds?: number;
    },
  refreshModels: async () =>
    (await refreshModels()).data as { count?: number; last_synced_at?: string | null },
  getAliases: async () => (await getAliases()).data as AliasesResponse,
  saveAliases: async (aliases: Record<string, string>) =>
    (await saveAliases({ aliases })).data as AliasesResponse,
  startAuth: async () => (await startAuth()).data as AuthStartResponse,
  completeAuth: async (state: string, input: string) =>
    (await completeAuth({ state, input })).data as Record<string, unknown>,
  getAuthStatus: async (state: string) =>
    (await getAuthStatus({ state })).data as AuthStatusResponse,
  logoutAuth: async () => (await logoutAuth()).data as Record<string, unknown>,
  getSettings: async () => (await getSettings()).data as SettingsResponse,
  saveSettings: async (portMode: 'auto' | 'fixed', port: number) =>
    (await saveSettings({ port_mode: portMode, port })).data as SettingsResponse,
};
