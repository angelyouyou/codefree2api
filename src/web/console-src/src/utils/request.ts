/**
 * @file 请求摘要的展示辅助：区分“未消耗 Token”和“上游未返回 usage”。
 */
import type { RequestItem } from '@/api/generated/models';

/** 中途断开的请求没有拿到上游 usage，避免把“未知”显示成 0。 */
export function requestUsageUnavailable(row: RequestItem): boolean {
  return Boolean(row.error) && row.total_tokens === 0;
}
