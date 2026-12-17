/**
 * 控制台统一 HTTP 客户端与剪贴板工具：
 * - 基于 Orval 生成的强类型 API 客户端（src/api/generated）与统一 Mutator；
 * - 统一处理 JSON 解析与服务端错误消息提取。
 */
import { completeAuth, getAuthStatus, logoutAuth, startAuth } from '@/api/generated/auth/auth';
import { deleteRequest, deleteResponse, getResponseDetail, listRequests, listResponses } from '@/api/generated/history/history';
import { getAliases, getModels, refreshModels, saveAliases } from '@/api/generated/models/models';
import {
  getModelUsage,
  getQuota,
  getQuotaUpgrades,
  getRequestHistory,
  upgradeQuota,
} from '@/api/generated/overview/overview';
import { getSettings, saveSettings } from '@/api/generated/settings/settings';
import { getHealthz } from '@/api/generated/system/system';
import { customFetch } from '@/api/mutator';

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
  getHealthz: async () => (await getHealthz()).data,
  getQuota: async (force = false) => (await getQuota(force ? { force: '1' } : undefined)).data,
  upgradeQuota: async () => (await upgradeQuota()).data,
  getQuotaUpgrades: async (limit = 10) => (await getQuotaUpgrades({ limit })).data.items ?? [],
  getRequestHistory: async () => (await getRequestHistory()).data,
  getResponses: async (limit = DEFAULT_RESPONSE_LIMIT, query = '') =>
    (await listResponses(query ? { limit, q: query } : { limit })).data,
  getRequests: async (limit = DEFAULT_RESPONSE_LIMIT) => (await listRequests({ limit })).data,
  getResponseDetail: async (id: string) => (await getResponseDetail(id)).data,
  deleteResponse: async (id: string) => (await deleteResponse(id)).data,
  deleteRequest: async (id: string) => (await deleteRequest(id)).data,
  getModelUsage: async () => (await getModelUsage()).data,
  getModels: async () => (await getModels()).data,
  refreshModels: async () => (await refreshModels()).data,
  getAliases: async () => (await getAliases()).data,
  saveAliases: async (aliases: Record<string, string>) =>
    (await saveAliases({ aliases })).data,
  startAuth: async () => (await startAuth()).data,
  completeAuth: async (state: string, input: string) => (await completeAuth({ state, input })).data,
  getAuthStatus: async (state: string) => (await getAuthStatus({ state })).data,
  logoutAuth: async () => (await logoutAuth()).data,
  getSettings: async () => (await getSettings()).data,
  saveSettings: async (portMode: 'auto' | 'fixed', port: number) =>
    (await saveSettings({ port_mode: portMode, port })).data,
};
