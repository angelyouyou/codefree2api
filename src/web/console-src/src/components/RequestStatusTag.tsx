/**
 * 请求摘要状态标签：HTTP 2xx 只代表响应头已发出，不代表流完整结束。
 *
 * 客户端在上游返回 usage 前断开时，网关已经写出 200 和部分事件，
 * trace 里会留下非空 error。若只看 HTTP 状态，这类请求会被误显示为“已完成”，
 * Token 列也会出现误导性的 0，因此这里单独标记为“已中断”。
 */
import { Tag, Tooltip } from 'antd';
import type { TFunction } from 'i18next';
import { HTTP_OK_MIN, HTTP_REDIRECT_MIN } from '@/constants';
import type { RequestItem } from '@/api/generated/models';

/** 渲染请求状态；2xx 且带 error 视为中途中断，而非成功。 */
export function RequestStatusTag({ row, t }: { row: RequestItem; t: TFunction }) {
  const httpOK = row.status >= HTTP_OK_MIN && row.status < HTTP_REDIRECT_MIN;
  if (httpOK && row.error) {
    return (
      <Tooltip title={row.error}>
        <Tag color="warning">{t('history.statusInterrupted')}</Tag>
      </Tooltip>
    );
  }
  const tag = <Tag color={httpOK ? 'success' : 'error'}>{httpOK ? t('history.statusCompleted') : t('history.statusFailed')}</Tag>;
  return row.error ? <Tooltip title={row.error}>{tag}</Tooltip> : tag;
}
