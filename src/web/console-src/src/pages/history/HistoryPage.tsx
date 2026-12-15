/**
 * 历史页：
 * - 「请求历史」展示全部协议（Chat / Responses / Anthropic）的轻量摘要，默认页签；
 * - 「响应历史」保留 Responses API 的完整留档，支持详情与删除。
 *
 * 两个页签分开的原因：Chat 请求只落摘要、不落正文，"最近请求"必须能看见它；
 * 但详情弹窗依赖完整 response_json，不能把摘要伪装成可展开的响应。
 */
import { DeleteOutlined, EyeOutlined, ReloadOutlined } from '@ant-design/icons';
import { App, Button, Card, Input, Popconfirm, Space, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { TFunction } from 'i18next';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { RequestStatusTag } from '@/components/RequestStatusTag';
import {
  FONT_SIZE_SM,
  HISTORY_PAGE_LIMIT,
  HISTORY_POLL_MS,
  HISTORY_TABLE_PAGE_SIZE,
  REQUESTS_PAGE_LIMIT,
  SEARCH_MAX_WIDTH,
  SPACING_XS,
  TABLE_SCROLL_X_HISTORY,
  TABLE_SCROLL_X_REQUESTS,
} from '@/constants';
import type { RequestItem, ResponseItem } from '@/api/generated/models';
import { formatInt, formatLocalTime, resolveResponseStatusMeta } from '@/utils/format';
import { requestUsageUnavailable } from '@/utils/request';
import { ResponseDetailModal } from './ResponseDetailModal';

/**
 * 列宽用百分比而不是固定像素：历史表在宽屏上曾把剩余空间全塞给模型列，
 * 结果模型列巨大、Token 与时间列被挤窄。固定布局 + 百分比让各列随容器等比伸缩。
 */
const HISTORY_WIDTHS = {
  index: '3.5%',
  id: '17%',
  model: '27.5%',
  status: '6%',
  input: '8.25%',
  output: '8.25%',
  total: '7.25%',
  time: '16%',
  actions: '6.25%',
} as const;

const REQUEST_WIDTHS = {
  index: '3%',
  status: '6.5%',
  id: '14%',
  api: '7%',
  model: '25%',
  input: '7.5%',
  output: '7.5%',
  total: '7%',
  latency: '7%',
  time: '15.5%',
} as const;

/** 渲染响应状态彩色标签。 */
function renderStatusTag(status: string, t: (k: string) => string) {
  const meta = resolveResponseStatusMeta(status);
  return <Tag color={meta.color}>{t(meta.labelKey)}</Tag>;
}

/** 协议族标签。 */
function ApiTag({ api }: { api: RequestItem['api'] }) {
  const color = api === 'chat' ? 'blue' : api === 'responses' ? 'purple' : 'gold';
  return <Tag color={color}>{api}</Tag>;
}

/** 响应历史表格列定义。 */
function buildArchiveColumns(t: (k: string) => string, onInspect: (id: string) => void, onDelete: (id: string) => void): ColumnsType<ResponseItem> {
  return [
    { title: t('common.index'), width: HISTORY_WIDTHS.index, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('history.id'),
      dataIndex: 'id',
      width: HISTORY_WIDTHS.id,
      ellipsis: { showTitle: false },
      render: (id: string) => (
        <Tooltip title={id}>
          <Typography.Text className="mono" copyable={{ text: id }}>{id}</Typography.Text>
        </Tooltip>
      ),
    },
    {
      title: t('history.model'),
      dataIndex: 'model',
      width: HISTORY_WIDTHS.model,
      ellipsis: { showTitle: false },
      render: (m: string) => (
        <Tooltip title={m}>
          <span style={{ display: 'inline-flex', maxWidth: '100%' }}>
            <ModelBadge modelId={m} className="mono" />
          </span>
        </Tooltip>
      ),
    },
    { title: t('common.responseStatus'), dataIndex: 'status', width: HISTORY_WIDTHS.status, render: (s: string) => renderStatusTag(s, t) },
    { title: t('history.inputTokens'), dataIndex: 'input_tokens', width: HISTORY_WIDTHS.input, align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('history.outputTokens'), dataIndex: 'output_tokens', width: HISTORY_WIDTHS.output, align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('history.tokens'), dataIndex: 'total_tokens', width: HISTORY_WIDTHS.total, align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('common.time'), dataIndex: 'created_at', width: HISTORY_WIDTHS.time, render: (v?: string) => <span className="mono">{formatLocalTime(v)}</span> },
    {
      title: t('common.actions'),
      width: HISTORY_WIDTHS.actions,
      render: (_v, row) => (
        <Space size={SPACING_XS}>
          <Button size="small" type="text" icon={<EyeOutlined />} aria-label={t('common.detail')} onClick={() => onInspect(row.id)} />
          <Popconfirm title={t('history.deleteTip')} onConfirm={() => onDelete(row.id)} okText={t('common.delete')} cancelText={t('common.cancel')}>
            <Button size="small" type="text" danger icon={<DeleteOutlined />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];
}

/** 请求摘要表格列定义。 */
function buildRequestColumns(t: TFunction): ColumnsType<RequestItem> {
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
  ];
}

/** 管理响应历史的加载、搜索、轮询与删除状态。 */
function useArchiveData() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [rows, setRows] = useState<ResponseItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [query, setQuery] = useState('');
  const queryRef = useRef('');

  useEffect(() => {
    queryRef.current = query;
  }, [query]);

  const loadRows = useCallback(async (q: string) => {
    setLoading(true);
    try {
      const res = await consoleApi.getResponses(HISTORY_PAGE_LIMIT, q.trim());
      setRows(res.data ?? []);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void loadRows('');
    const timer = window.setInterval(() => void loadRows(queryRef.current), HISTORY_POLL_MS);
    return () => window.clearInterval(timer);
  }, [loadRows]);

  const handleDelete = async (id: string) => {
    try {
      await consoleApi.deleteResponse(id);
      message.success(t('history.deleted'));
      void loadRows(queryRef.current);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  return {
    rows,
    loading,
    query,
    setQuery,
    search: (q: string) => {
      setQuery(q);
      void loadRows(q);
    },
    reload: () => void loadRows(queryRef.current),
    handleDelete,
  };
}

/** 管理全部协议请求摘要的加载、轮询与客户端过滤。 */
function useRequestData() {
  const { message } = App.useApp();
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

  return { rows: filtered, loading, query, setQuery, reload: () => void load() };
}

/** 请求历史页签。 */
function RequestsPane({ data }: { data: ReturnType<typeof useRequestData> }) {
  const { t } = useTranslation();
  const { rows, loading, query, setQuery, reload } = data;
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
        columns={buildRequestColumns(t)}
        pagination={{ pageSize: HISTORY_TABLE_PAGE_SIZE, showSizeChanger: false, showTotal: (total) => t('common.total', { count: total }) }}
        scroll={{ x: TABLE_SCROLL_X_REQUESTS }}
        tableLayout="fixed"
      />
    </>
  );
}

/** 响应历史页签。 */
function ArchivePane({ data, onInspect }: { data: ReturnType<typeof useArchiveData>; onInspect: (id: string) => void }) {
  const { t } = useTranslation();
  const { rows, loading, query, setQuery, search, reload, handleDelete } = data;
  return (
    <>
      <div className="filter-bar" style={{ display: 'flex', justifyContent: 'space-between', gap: 12, alignItems: 'center' }}>
        <Input.Search allowClear style={{ maxWidth: SEARCH_MAX_WIDTH }} placeholder={t('history.searchPlaceholder')} value={query} onChange={(e) => setQuery(e.target.value)} onSearch={search} />
        <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>{t('common.refresh')}</Button>
      </div>
      <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 12, fontSize: FONT_SIZE_SM }}>{t('history.archiveSub')}</Typography.Text>
      <Table<ResponseItem>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={buildArchiveColumns(t, onInspect, (id) => void handleDelete(id))}
        pagination={{ pageSize: HISTORY_TABLE_PAGE_SIZE, showSizeChanger: false, showTotal: (total) => t('common.total', { count: total }) }}
        scroll={{ x: TABLE_SCROLL_X_HISTORY }}
        tableLayout="fixed"
      />
    </>
  );
}

/** 历史页。 */
export function HistoryPage() {
  const { t } = useTranslation();
  const requestData = useRequestData();
  const archiveData = useArchiveData();
  const [detailId, setDetailId] = useState<string | null>(null);

  return (
    <Card
      title={<div><div>{t('history.title')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('history.sub')}</Typography.Text></div>}
    >
      <Tabs
        defaultActiveKey="requests"
        items={[
          { key: 'requests', label: t('history.tabRequests'), children: <RequestsPane data={requestData} /> },
          { key: 'archive', label: t('history.tabArchive'), children: <ArchivePane data={archiveData} onInspect={setDetailId} /> },
        ]}
      />
      <ResponseDetailModal responseId={detailId} onClose={() => setDetailId(null)} />
    </Card>
  );
}
