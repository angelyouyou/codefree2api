/**
 * 响应历史页：支持关键词搜索、序号列、长 ID 省略 + Tooltip、Popconfirm 删除与详情弹窗。
 */
import { DeleteOutlined, EyeOutlined, ReloadOutlined } from '@ant-design/icons';
import { App, Button, Card, Input, Popconfirm, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import {
  COLUMN_WIDTH_ACTION_WIDE,
  COLUMN_WIDTH_INDEX_WIDE,
  COLUMN_WIDTH_STATUS,
  COLUMN_WIDTH_TIME,
  COLUMN_WIDTH_TOKENS,
  HISTORY_PAGE_LIMIT,
  HISTORY_TABLE_PAGE_SIZE,
  SEARCH_MAX_WIDTH,
  SPACING_XS,
  TABLE_SCROLL_X_HISTORY,
} from '@/constants';
import type { ResponseItem } from '@/types/api';
import { formatInt, formatLocalTime, resolveResponseStatusMeta } from '@/utils/format';
import { ResponseDetailModal } from './ResponseDetailModal';

/** 渲染响应状态彩色标签。 */
function renderStatusTag(status: string, t: (k: string) => string) {
  const meta = resolveResponseStatusMeta(status);
  return <Tag color={meta.color}>{t(meta.labelKey)}</Tag>;
}

/** 构造响应历史表格列定义。 */
function buildColumns(t: (k: string) => string, onInspect: (id: string) => void, onDelete: (id: string) => void): ColumnsType<ResponseItem> {
  return [
    { title: t('common.index'), width: COLUMN_WIDTH_INDEX_WIDE, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('history.id'),
      dataIndex: 'id',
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
      ellipsis: { showTitle: false },
      render: (m: string) => (
        <Tooltip title={m}>
          <span style={{ display: 'inline-flex', maxWidth: '100%' }}>
            <ModelBadge modelId={m} className="mono" />
          </span>
        </Tooltip>
      ),
    },
    { title: t('common.status'), dataIndex: 'status', width: COLUMN_WIDTH_STATUS, render: (s: string) => renderStatusTag(s, t) },
    { title: t('history.tokens'), dataIndex: 'total_tokens', width: COLUMN_WIDTH_TOKENS, align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('common.time'), dataIndex: 'created_at', width: COLUMN_WIDTH_TIME, render: (v?: string) => <span className="mono">{formatLocalTime(v)}</span> },
    {
      title: t('common.actions'),
      width: COLUMN_WIDTH_ACTION_WIDE,
      render: (_v, row) => (
        <Space size={SPACING_XS} onClick={(e) => e.stopPropagation()}>
          <Button size="small" type="text" icon={<EyeOutlined />} onClick={() => onInspect(row.id)} />
          <Popconfirm title={t('history.deleteTip')} onConfirm={() => onDelete(row.id)} okText={t('common.delete')} cancelText={t('common.cancel')}>
            <Button size="small" type="text" danger icon={<DeleteOutlined />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];
}

/** 管理响应历史列表加载、搜索与删除状态。 */
function useHistoryData() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [rows, setRows] = useState<ResponseItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [query, setQuery] = useState('');

  const loadRows = useCallback(async (q = query) => {
    setLoading(true);
    try {
      const res = await consoleApi.getResponses(HISTORY_PAGE_LIMIT, q.trim());
      setRows(res.data ?? []);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [query, message]);

  useEffect(() => {
    void loadRows('');
  }, [loadRows]);

  const handleDelete = async (id: string) => {
    try {
      await consoleApi.deleteResponse(id);
      message.success(t('history.deleted'));
      void loadRows(query);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  return { rows, loading, query, setQuery, loadRows, handleDelete };
}

/** 响应历史页。 */
export function HistoryPage() {
  const { t } = useTranslation();
  const { rows, loading, query, setQuery, loadRows, handleDelete } = useHistoryData();
  const [detailId, setDetailId] = useState<string | null>(null);

  return (
    <Card title={t('history.title')} extra={<Button icon={<ReloadOutlined />} onClick={() => void loadRows(query)} loading={loading}>{t('common.refresh')}</Button>}>
      <div className="filter-bar">
        <Input.Search allowClear style={{ maxWidth: SEARCH_MAX_WIDTH }} placeholder={t('history.searchPlaceholder')} value={query} onChange={(e) => setQuery(e.target.value)} onSearch={(val) => void loadRows(val)} />
      </div>
      <Table<ResponseItem>
        rowKey="id"
        size="middle"
        loading={loading}
        dataSource={rows}
        columns={buildColumns(t, setDetailId, (id) => void handleDelete(id))}
        onRow={(row) => ({ onClick: () => setDetailId(row.id), style: { cursor: 'pointer' } })}
        pagination={{ pageSize: HISTORY_TABLE_PAGE_SIZE, showSizeChanger: false }}
        scroll={{ x: TABLE_SCROLL_X_HISTORY }}
      />
      <ResponseDetailModal responseId={detailId} onClose={() => setDetailId(null)} />
    </Card>
  );
}
