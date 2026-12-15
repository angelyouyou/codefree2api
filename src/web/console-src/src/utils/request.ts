import type { RequestItem } from '@/api/generated/models';

/** 中途断开的请求没有拿到上游 usage，避免把“未知”显示成 0。 */
export function requestUsageUnavailable(row: RequestItem): boolean {
  return Boolean(row.error) && row.total_tokens === 0;
}
