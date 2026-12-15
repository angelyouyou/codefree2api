/**
 * 历史页：一张表展示全部协议（Chat / Responses / Anthropic）的请求摘要。
 *
 * 请求摘要与响应留档通过 request.response_id 关联：有留档时「查看」同时展示
 * 请求信息和响应正文，没有留档时只展示请求摘要。删除一条记录会连同其响应
 * 正文一起删除，避免留下打不开详情的“半条记录”。
 */
import { DeleteOutlined, EyeOutlined, ReloadOutlined } from '@ant-design/icons';
import { App, Button, Card, Input, Popconfirm, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { TFunction } from 'i18next';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { RequestStatusTag } from '@/components/RequestStatusTag';
import {
  FONT_SIZE_SM,
  HISTORY_POLL_MS,
  HISTORY_TABLE_PAGE_SIZE,
  REQUESTS_PAGE_LIMIT,
  SEARCH_MAX_WIDTH,
  SPACING_XS,
  TABLE_SCROLL_X_REQUESTS,
} from '@/constants';
import type { RequestItem } from '@/api/generated/models';
import { formatInt, formatLocalTime } from '@/utils/format';
import { requestUsageUnavailable } from '@/utils/request';
import { ResponseDetailModal } from './ResponseDetailModal';

/**
 * 列宽用百分比而不是固定像素：历史表在宽屏上曾把剩余空间全塞给模型列，
 * 结果模型列巨大、Token 与时间列被挤窄。固定布局 + 百分比让各列随容器等比伸缩。
 */
const REQUEST_WIDTHS = {
  index: '3%',
  status: '6%',
  id: '13.5%',
  api: '6.5%',
  model: '19%',
  input: '7%',
  output: '7%',
  total: '6.5%',
  latency: '7.5%',
  time: '15%',
  actions: '9%',
} as const;

/** 协议族标签。 */
function ApiTag({ api }: { api: RequestItem['api'] }) {
  const color = api === 'chat' ? 'blue' : api === 'responses' ? 'purple' : 'gold';
  return <Tag color={color}>{api}</Tag>;
}

/** 请求摘要表格列定义。 */
function buildRequestColumns(t: TFunction, onInspect: (row: RequestItem) => void, onDelete: (id: string) => void): ColumnsType<RequestItem> {
  return [
    { title: t('common.index'), width: REQUEST_WIDTHS.index, align: 'center', render: (_v, _r, idx) => idx + 1 },
    { title: t('common.responseStatus'), dataIndex: 'status', width: REQUEST_WIDTHS.status, render: (_v, row) => <RequestStatusTag row={row} t={t} /> },
    {
      title: t('history.requestId'),
      dataIndex: 'id',
      width: REQUEST_WIDTHS.id,
      ellipsis: { showTitle: false },
      render: (id: string) => <Tooltip title={id}><Typography.Text className="mono" copyable={{ text: id }}>{id}</Typography.Text></Tooltip>,
    },
    { title: t('history.api'), dataIndex: 'api', width: REQUEST_WIDTHS.api, render: (api: RequestItem['api']) => <ApiTag api={api} /> },
    {
      title: t('history.model'),
      dataIndex: 'model',
      width: REQUEST_WIDTHS.model,
      ellipsis: { showTitle: false },
      render: (m: string) => <Tooltip title={m}><span style={{ display: 'inline-flex', maxWidth: '100%' }}><ModelBadge modelId={m} className="mono" /></span></Tooltip>,
    },
    { title: t('history.inputTokens'), dataIndex: 'prompt_tokens', width: REQUEST_WIDTHS.input, align: 'right', render: (v: number, row) => <span className="mono">{requestUsageUnavailable(row) ? '—' : formatInt(v)}</span> },
    { title: t('history.outputTokens'), dataIndex: 'completion_tokens', width: REQUEST_WIDTHS.output, align: 'right', render: (v: number, row) => <span className="mono">{requestUsageUnavailable(row) ? '—' : formatInt(v)}</span> },
    { title: t('history.tokensShort'), dataIndex: 'total_tokens', width: REQUEST_WIDTHS.total, align: 'right', render: (v: number, row) => <span className="mono">{requestUsageUnavailable(row) ? '—' : formatInt(v)}</span> },
    { title: t('history.latency'), dataIndex: 'latency_ms', width: REQUEST_WIDTHS.latency, align: 'right', render: (v: number) => <span className="mono">{v} ms</span> },
    { title: t('common.time'), dataIndex: 'created_at', width: REQUEST_WIDTHS.time, render: (v: string) => <span className="mono">{formatLocalTime(v)}</span> },
    {
      title: t('common.actions'),
      width: REQUEST_WIDTHS.actions,
      render: (_v, row) => (
        <Space size={SPACING_XS}>
          <Button size="small" type="text" icon={<EyeOutlined />} aria-label={t('common.detail')} onClick={() => onInspect(row)} />
          <Popconfirm title={t('history.deleteTip')} onConfirm={() => onDelete(row.id)} okText={t('common.delete')} cancelText={t('common.cancel')}>
            <Button size="small" type="text" danger icon={<DeleteOutlined />} aria-label={t('common.delete')} />
          </Popconfirm>
        </Space>
      ),
    },
  ];
}

/** 管理全部协议请求摘要的加载、轮询、客户端过滤与删除。 */
function useRequestData() {
  const { message } = App.useApp();
  const { t } = useTranslation();
  const [rows, setRows] = useState<RequestItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [query, setQuery] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await consoleApi.getRequests(REQUESTS_PAGE_LIMIT);
      setRows(res.data ?? []);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), HISTORY_POLL_MS);
    return () => window.clearInterval(timer);
  }, [load]);

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return rows;
    return rows.filter((row) =>
      [row.id, row.model, row.api, String(row.status)].some((v) => v.toLowerCase().includes(needle)),
    );
  }, [rows, query]);

  const handleDelete = async (id: string) => {
    try {
      await consoleApi.deleteRequest(id);
      message.success(t('history.deleted'));
      await load();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  return { rows: filtered, loading, query, setQuery, reload: () => void load(), handleDelete };
}

/** 单个历史表：请求摘要 + 行尾查看/删除。 */
function RequestsPane({ data, onInspect }: { data: ReturnType<typeof useRequestData>; onInspect: (row: RequestItem) => void }) {
  const { t } = useTranslation();
  const { rows, loading, query, setQuery, reload, handleDelete } = data;
  return (
    <>
      <div className="filter-bar" style={{ display: 'flex', justifyContent: 'space-between', gap: 12, alignItems: 'center' }}>
        <Input.Search allowClear style={{ maxWidth: SEARCH_MAX_WIDTH }} placeholder={t('history.requestSearchPlaceholder')} value={query} onChange={(e) => setQuery(e.target.value)} />
        <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>{t('common.refresh')}</Button>
      </div>
      <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 12, fontSize: FONT_SIZE_SM }}>{t('history.requestsSub')}</Typography.Text>
      <Table<RequestItem>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={buildRequestColumns(t, onInspect, (id) => void handleDelete(id))}
        pagination={{ pageSize: HISTORY_TABLE_PAGE_SIZE, showSizeChanger: false, showTotal: (total) => t('common.total', { count: total }) }}
        scroll={{ x: TABLE_SCROLL_X_REQUESTS }}
        tableLayout="fixed"
      />
    </>
  );
}

/** 历史页。 */
export function HistoryPage() {
  const { t } = useTranslation();
  const requestData = useRequestData();
  const [selected, setSelected] = useState<RequestItem | null>(null);

  return (
    <Card
      title={<div><div>{t('history.title')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('history.sub')}</Typography.Text></div>}
    >
      <RequestsPane data={requestData} onInspect={setSelected} />
      <ResponseDetailModal request={selected} onClose={() => setSelected(null)} />
    </Card>
  );
}
