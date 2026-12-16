/**
 * 模型管理页：展示上游模型目录（含序号列与 tokens 单位对齐）及模型别名配置。
 */
import { SyncOutlined } from '@ant-design/icons';
import { App, Button, Card, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { COLUMN_WIDTH_INDEX, FONT_SIZE_SM, SPACING_MD, SPACING_XL, SPACING_XS, TABLE_SCROLL_X_MODELS } from '@/constants';
import type { ModelCapabilities, ModelInfo } from '@/api/generated/models';
import { formatInt, formatLocalTime } from '@/utils/format';
import { AliasEditorCard } from './AliasEditorCard';
import { ModelBadge } from '@/components/ModelVendorIcon';

const SECONDS_PER_HOUR = 3600;
const DEFAULT_AUTO_SYNC_HOURS = 1;

const CAP_ITEMS: Array<{ key: keyof ModelCapabilities; labelKey: string; color: string }> = [
  { key: 'reasoning', labelKey: 'models.capReasoning', color: 'purple' },
  { key: 'tools', labelKey: 'models.capTools', color: 'blue' },
  { key: 'image', labelKey: 'models.capImage', color: 'cyan' },
];

/** 渲染模型能力标签列表。 */
function renderCapabilities(caps: ModelInfo['capabilities'], t: (k: string) => string) {
  if (!caps) return '—';
  const tags = CAP_ITEMS.filter((item) => caps[item.key]);
  return tags.length ? <Space size={SPACING_XS} wrap>{tags.map((item) => <Tag key={item.key} color={item.color}>{t(item.labelKey)}</Tag>)}</Space> : '—';
}

/** 构造模型目录表格列定义。 */
function buildModelColumns(t: (k: string) => string): ColumnsType<ModelInfo> {
  return [
    { title: t('common.index'), width: COLUMN_WIDTH_INDEX, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('models.id'),
      dataIndex: 'id',
      render: (id: string) => <ModelBadge modelId={id} className="mono" />,
    },
    { title: t('models.name'), render: (_v, r) => r.display_name || '—' },
    { title: t('models.context'), align: 'right', render: (_v, r) => <span className="mono">{formatInt(r.context_window)}</span> },
    { title: t('models.maxInput'), dataIndex: 'max_input_tokens', align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('models.maxOutput'), dataIndex: 'max_output_tokens', align: 'right', render: (v?: number) => <span className="mono">{formatInt(v)}</span> },
    { title: t('models.capabilities'), dataIndex: 'capabilities', render: (caps: ModelInfo['capabilities']) => renderCapabilities(caps, t) },
  ];
}

/** 管理上游模型目录加载与手动同步状态。 */
function useModelsData() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [lastSyncedAt, setLastSyncedAt] = useState<string | null>(null);
  const [autoSyncHours, setAutoSyncHours] = useState<number>(DEFAULT_AUTO_SYNC_HOURS);
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);

  const fetchModels = useCallback(async () => {
    try {
      const res = await consoleApi.getModels();
      setModels(res.data ?? []);
      setLastSyncedAt(res.last_synced_at ?? null);
      if (res.auto_sync_interval_seconds && res.auto_sync_interval_seconds > 0) {
        setAutoSyncHours(Math.max(DEFAULT_AUTO_SYNC_HOURS, Math.round(res.auto_sync_interval_seconds / SECONDS_PER_HOUR)));
      }
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    // 首次进入需要同步外部模型目录；数据到达后才写状态，不是渲染期派生。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void fetchModels();
  }, [fetchModels]);

  const loadModels = useCallback(async () => {
    setLoading(true);
    await fetchModels();
  }, [fetchModels]);

  const handleSync = async () => {
    setSyncing(true);
    try {
      const res = await consoleApi.refreshModels();
      if (res.last_synced_at) setLastSyncedAt(res.last_synced_at);
      const count = res.count ?? 0;
      if (count > 0) {
        message.success(t('models.synced', { count }));
      } else {
        message.info(t('models.syncedNone'));
      }
      await loadModels();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSyncing(false);
    }
  };
  return { models, lastSyncedAt, autoSyncHours, loading, syncing, handleSync };
}

/** 模型管理页。 */
export function ModelsPage() {
  const { t } = useTranslation();
  const { models, lastSyncedAt, autoSyncHours, loading, syncing, handleSync } = useModelsData();
  const lastSyncDisplay = lastSyncedAt ? formatLocalTime(lastSyncedAt) : t('models.neverSynced');

  return (
    <Space orientation="vertical" size={SPACING_XL} style={{ width: '100%' }}>
      <Card
        title={<div><div>{t('models.title')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('models.sub')}</Typography.Text></div>}
        extra={
          <Space size={SPACING_MD} align="center" wrap>
            <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('models.lastSynced', { time: lastSyncDisplay })}</Typography.Text>
            <Tooltip title={t('models.autoSyncDesc', { hours: autoSyncHours })}><Tag color="blue">{t('models.autoSyncBadge', { hours: autoSyncHours })}</Tag></Tooltip>
            <Button icon={<SyncOutlined />} loading={syncing} onClick={() => void handleSync()}>{t('models.syncUpstream')}</Button>
          </Space>
        }
      >
        <Table<ModelInfo> rowKey="id" size="middle" loading={loading} dataSource={models} columns={buildModelColumns(t)} pagination={false} scroll={{ x: TABLE_SCROLL_X_MODELS }} />
      </Card>
      <AliasEditorCard supportedModels={models.map((m) => m.id)} />
    </Space>
  );
}
