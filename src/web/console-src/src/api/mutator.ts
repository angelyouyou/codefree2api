/**
 * Orval 自定义 Fetch Mutator：
 * 复用统一响应解包与错误提取逻辑，供 Orval 生成代码与 apiFetch 共享调用。
 */
import { CONTENT_TYPE_JSON, HEADER_CONTENT_TYPE } from '@/constants';

const STATUS_NO_CONTENT = 204;

/** 尝试将响应文本解析为 JSON，失败时回退为原始文本。 */
function parsePayload(text: string): unknown {
  if (!text) return null;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

/** 从非 2xx 响应体中提取可读错误描述。 */
function extractErrorMessage(data: unknown, text: string, status: number): string {
  const errObj = data as { error?: { message?: string }; message?: string } | null;
  return errObj?.error?.message || errObj?.message || text || `HTTP ${status}`;
}

/** 统一解析 Fetch 响应并在非 2xx 时抛出可读错误消息，返回 Orval 标准响应信封。 */
export async function customFetch<T>(url: string, options?: RequestInit): Promise<T> {
  const headers = new Headers(options?.headers);
  if (options?.body && !headers.has(HEADER_CONTENT_TYPE)) {
    headers.set(HEADER_CONTENT_TYPE, CONTENT_TYPE_JSON);
  }
  const res = await fetch(url, { ...options, headers });
  const text = await res.text();
  const data = parsePayload(text);
  if (!res.ok) {
    throw new Error(extractErrorMessage(data, text, res.status));
  }
  const payload = res.status === STATUS_NO_CONTENT ? {} : data;
  return { data: payload, status: res.status, headers: res.headers } as T;
}
