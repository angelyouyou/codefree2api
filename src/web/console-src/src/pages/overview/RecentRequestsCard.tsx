/**
 * 概览页最近请求列表卡片：展示最近 5 条网关请求摘要（全部协议）。
 *
 * 这里读 /console/api/requests 而不是 responses 留档：摘要表才有状态、耗时和协议，
 * 响应归档只负责正文详情，二者用途不同。
 */
import { Card, Empty, Table, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { RequestStatusTag } from '@/components/RequestStatusTag';
import type { RequestItem } from '@/api/generated/models';
import { formatInt, formatLocalTime } from '@/utils/format';
import { requestUsageUnavailable } from '@/utils/request';

/**
 * 与历史表同样的思路：百分比列宽 + fixed 布局。
 * 写死像素 + 单个自适应模型列时，宽屏会把模型列拉得极宽，Token 列反而被挤在右侧。
 */
const WIDTHS = {
  status: '10%',
  id: '26%',
  model: '51%',
  tokens: '13%',
} as const;

/** 协议族圆点：窄卡片里用颜色 + tooltip 表达，避免再占一列。 */
function ApiDot({ api }: { api: RequestItem['api'] }) {
  const color = api === 'chat' ? '#1677ff' : api === 'responses' ? '#722ed1' : '#d48806';
  return (
    <Tooltip title={api}>
      <span aria-label={api} style={{ display: 'inline-block', flex: 'none', width: 6, height: 6, borderRadius: '50%', background: color }} />
    </Tooltip>
  );
}

/** 请求 ID + 时间/协议双行单元格：不单独占一列，把宽度留给模型名。 */
function RecentIdCell({ row }: { row: RequestItem }) {
  const createdAt = formatLocalTime(row.created_at);
  return (
    <div style={{ display: 'flex', flexDirection: 'column', lineHeight: 1.35, minWidth: 0 }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 2, minWidth: 0 }}>
        <ApiDot api={row.api} />
        <Tooltip title={row.id}><span className="mono" style={{ fontSize: 12, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{row.id}</span></Tooltip>
      </div>
      <Tooltip title={createdAt}>
        <span className="mono" style={{ minWidth: 0, fontSize: 11, color: 'var(--ui-text-muted)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{createdAt}</span>
      </Tooltip>
    </div>
  );
}

/** 构造最近请求表格列定义。 */
function buildRecentColumns(t: TFunction): ColumnsType<RequestItem> {
  return [
    {
      title: t('common.responseStatus'),
      dataIndex: 'status',
      width: WIDTHS.status,
      render: (_status: number, row) => <RequestStatusTag row={row} t={t} />,
    },
    {
      title: t('history.requestId'),
      dataIndex: 'id',
      width: WIDTHS.id,
      render: (_id, row) => <RecentIdCell row={row} />,
    },
    {
      title: t('history.model'),
      dataIndex: 'model',
      width: WIDTHS.model,
      ellipsis: { showTitle: false },
      render: (m: string) => <Tooltip title={m}><span style={{ display: 'inline-flex', maxWidth: '100%', minWidth: 0, fontSize: 12 }}><ModelBadge modelId={m} className="mono" /></span></Tooltip>,
    },
    {
      title: t('history.tokensShort'),
      dataIndex: 'total_tokens',
      width: WIDTHS.tokens,
      align: 'right',
      render: (v: number, row) => <span className="mono">{requestUsageUnavailable(row) ? '—' : formatInt(v)}</span>,
    },
  ];
}

/** 渲染本机最近请求列表卡片。 */
export function RecentRequestsCard({ recent }: { recent: RequestItem[] }) {
  const { t } = useTranslation();
  return (
    <Card style={{ height: '100%' }} title={t('overview.recentTitle')} extra={<Typography.Text type="secondary">{t('overview.recentSub')}</Typography.Text>}>
      {recent.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('overview.noRecent')} />
      ) : (
        <Table<RequestItem>
          rowKey="id"
          size="small"
          pagination={false}
          dataSource={recent}
          columns={buildRecentColumns(t)}
          tableLayout="fixed"
        />
      )}
    </Card>
  );
}
