/**
 * 概览页（OverviewPage）：KPI 卡片（带图标徽章）、上游额度、并发趋势柱状图、最近请求与模型用量占比图。
 */
import { ApiOutlined, ClockCircleOutlined, EyeOutlined, SafetyCertificateOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Badge, Button, Card, Col, Empty, Progress, Row, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { TFunction } from 'i18next';
import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import {
  COLUMN_WIDTH_ACTION,
  COLUMN_WIDTH_INDEX,
  COLUMN_WIDTH_STATUS,
  DEFAULT_MAX_CONCURRENT,
  FONT_SIZE_SM,
  LANG_EN_US,
  OVERVIEW_POLL_MS,
  PERCENT_FULL,
  RECENT_RESPONSES_LIMIT,
  SPACING_BASE,
  SPACING_MD,
  SPACING_XL,
  SPACING_XXS,
} from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import { ResponseDetailModal } from '@/pages/history/ResponseDetailModal';
import type { HealthzResponse, ModelUsageItem, QuotaResponse, RequestHistoryPoint, ResponseItem } from '@/types/api';
import { formatDurationHuman, formatLocalTime, resolveAuthModeLabelKey, resolveAuthStatusMeta, resolveResponseStatusMeta } from '@/utils/format';
import { QuotaCard } from './QuotaCard';
import { TrafficBarCard } from './TrafficBarCard';

interface KpiItem {
  title: string;
  value: string;
  badge: { text: string; color: string };
  sub: string;
  icon: ReactNode;
}

const GUTTER_LG: [number, number] = [SPACING_XL, SPACING_XL];
const KPI_SPAN = { xs: 24, sm: 12, xl: 6 };
const SPLIT_LEFT = { xs: 24, lg: 14 };
const SPLIT_RIGHT = { xs: 24, lg: 10 };
const HALF_LG = { xs: 24, lg: 12 };
const SHARE_BAR_HEIGHT = 10;
const ICON_BOX_SIZE = 28;
const SHARE_COLORS = ['var(--ui-primary)', 'var(--ui-success)', 'var(--ui-warning)', '#8b5cf6'];

/** 渲染单个 KPI 统计卡片。 */
function StatCard({ title, value, badge, sub, icon }: KpiItem) {
  return (
    <Card className="stat-card" size="small" style={{ height: '100%' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <Space size={SPACING_MD}>
          <span style={{ width: ICON_BOX_SIZE, height: ICON_BOX_SIZE, borderRadius: 'var(--ui-radius-sm)', background: 'var(--ui-primary-50)', color: 'var(--ui-primary)', display: 'inline-flex', alignItems: 'center', justifyContent: 'center' }}>
            {icon}
          </span>
          <Typography.Text type="secondary">{title}</Typography.Text>
        </Space>
        <Tag color={badge.color}>{badge.text}</Tag>
      </div>
      <Typography.Title level={3} style={{ margin: '10px 0 4px', fontVariantNumeric: 'tabular-nums' }}>{value}</Typography.Title>
      <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{sub}</Typography.Text>
    </Card>
  );
}

/** 构造网关服务健康状态 KPI 项。 */
function buildGatewayKpi(h: HealthzResponse | null, t: TFunction): KpiItem {
  const ok = h?.status === 'ok' || h?.auth_status === 'authorized';
  const dbOk = h?.db_ok !== false;
  return {
    title: t('overview.gatewayService'),
    value: ok ? t('overview.serviceRunning') : t('overview.serviceStopped'),
    badge: { text: dbOk ? t('overview.dbOk') : t('overview.dbError'), color: dbOk ? 'success' : 'error' },
    sub: h?.gateway_auth_required ? t('overview.authEnabled') : t('overview.authDisabled'),
    icon: <ApiOutlined />,
  };
}

/** 构造账号授权状态 KPI 项。 */
function buildAuthKpi(h: HealthzResponse | null, t: TFunction): KpiItem {
  const meta = resolveAuthStatusMeta(h?.auth_status);
  const badgeColor = h?.auth_status === 'authorized' ? 'blue' : meta.color;
  return {
    title: t('overview.upstreamAuth'),
    value: t(meta.labelKey),
    badge: { text: t(resolveAuthModeLabelKey(h?.auth_mode)), color: badgeColor },
    sub: h?.auth_expires_at ? t('overview.tokenExpireAt', { time: formatLocalTime(h.auth_expires_at) }) : '—',
    icon: <SafetyCertificateOutlined />,
  };
}

/** 聚合概览页顶部四张 KPI 卡片数据。 */
function buildKpiItems(h: HealthzResponse | null, t: TFunction, isEn: boolean): KpiItem[] {
  return [
    buildGatewayKpi(h, t),
    buildAuthKpi(h, t),
    {
      title: t('overview.inFlight'),
      value: t('overview.inFlightValue', { count: h?.in_flight ?? 0 }),
      badge: { text: t('overview.limitCap', { cap: h?.max_concurrent ?? DEFAULT_MAX_CONCURRENT }), color: 'processing' },
      sub: t('overview.peakHint', { peak: h?.peak_5m ?? 0 }),
      icon: <ThunderboltOutlined />,
    },
    {
      title: t('overview.retention'),
      value: formatDurationHuman(h?.retention ?? '168h0m0s', isEn),
      badge: { text: t('overview.autoClean'), color: 'default' },
      sub: t('overview.retentionHint'),
      icon: <ClockCircleOutlined />,
    },
  ];
}

/** 构造最近请求表格列定义。 */
function buildRecentColumns(t: TFunction, onSelect: (id: string) => void): ColumnsType<ResponseItem> {
  return [
    { title: t('common.index'), width: COLUMN_WIDTH_INDEX, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('common.status'),
      dataIndex: 'status',
      width: COLUMN_WIDTH_STATUS,
      render: (s: string) => {
        const meta = resolveResponseStatusMeta(s);
        return <Tag color={meta.color}>{t(meta.labelKey)}</Tag>;
      },
    },
    { title: t('history.id'), dataIndex: 'id', ellipsis: true, render: (id: string) => <Typography.Text className="mono">{id}</Typography.Text> },
    { title: t('history.model'), dataIndex: 'model', ellipsis: true, render: (m: string) => <ModelBadge modelId={m} /> },
    {
      title: t('common.actions'),
      width: COLUMN_WIDTH_ACTION,
      align: 'center',
      render: (_v, row) => (
        <Button size="small" type="link" icon={<EyeOutlined />} onClick={(e) => { e.stopPropagation(); onSelect(row.id); }}>
          {t('common.detail')}
        </Button>
      ),
    },
  ];
}

/** 渲染本机最近请求列表卡片。 */
function RecentRequestsCard({ recent, onSelect }: { recent: ResponseItem[]; onSelect: (id: string) => void }) {
  const { t } = useTranslation();
  return (
    <Card style={{ height: '100%' }} title={t('overview.recentTitle')} extra={<Typography.Text type="secondary">{t('overview.recentSub')}</Typography.Text>}>
      {recent.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('overview.noRecent')} />
      ) : (
        <Table<ResponseItem>
          rowKey="id"
          size="small"
          pagination={false}
          dataSource={recent}
          columns={buildRecentColumns(t, onSelect)}
          onRow={(row) => ({ onClick: () => onSelect(row.id), style: { cursor: 'pointer' } })}
        />
      )}
    </Card>
  );
}

/** 渲染近 24 小时模型调用占比堆叠条。 */
function UsageShareBar({ usage, total }: { usage: ModelUsageItem[]; total: number }) {
  if (total <= 0 || usage.length <= 1) return null;
  return (
    <div style={{ display: 'flex', height: SHARE_BAR_HEIGHT, borderRadius: SHARE_BAR_HEIGHT, overflow: 'hidden', gap: 2, marginBottom: SPACING_XL }}>
      {usage.map((u, idx) => {
        const pct = ((u.count || 0) / total) * PERCENT_FULL;
        return (
          <Tooltip key={u.model} title={`${u.model}: ${pct.toFixed(1)}%`}>
            <div style={{ width: `${pct}%`, background: SHARE_COLORS[idx % SHARE_COLORS.length] }} />
          </Tooltip>
        );
      })}
    </div>
  );
}

/** 渲染近 24 小时模型用量排行卡片。 */
function ModelUsageCard({ usage }: { usage: ModelUsageItem[] }) {
  const { t } = useTranslation();
  const total = usage.reduce((acc, u) => acc + (u.count || 0), 0);

  return (
    <Card style={{ height: '100%' }} title={t('overview.usageTitle')} extra={<Typography.Text type="secondary">{t('overview.usageSub')}</Typography.Text>}>
      {usage.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('overview.noUsage')} />
      ) : (
        <div>
          <UsageShareBar usage={usage} total={total} />
          <Space orientation="vertical" style={{ width: '100%' }} size={SPACING_BASE}>
            {usage.map((u, idx) => {
              const pct = total > 0 ? Math.round((u.count / total) * PERCENT_FULL) : 0;
              const share = total > 0 ? ((u.count / total) * PERCENT_FULL).toFixed(1) : '0.0';
              return (
                <div key={u.model}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: SPACING_XXS }}>
                    <Space size={SPACING_MD}>
                      <Badge count={idx + 1} color={SHARE_COLORS[idx % SHARE_COLORS.length]} />
                      <ModelBadge modelId={u.model} className="mono" />
                    </Space>
                    <Typography.Text strong className="mono">{`${u.count} (${share}%)`}</Typography.Text>
                  </div>
                  <Progress percent={pct} showInfo={false} size="small" strokeColor={SHARE_COLORS[idx % SHARE_COLORS.length]} />
                </div>
              );
            })}
          </Space>
        </div>
      )}
    </Card>
  );
}

/** 定期轮询并聚合概览页额度、流量分布、最近请求与模型用量。 */
function useOverviewData() {
  const [quota, setQuota] = useState<QuotaResponse | null>(null);
  const [quotaLoading, setQuotaLoading] = useState(false);
  const [traffic, setTraffic] = useState<RequestHistoryPoint[]>([]);
  const [recent, setRecent] = useState<ResponseItem[]>([]);
  const [usage, setUsage] = useState<ModelUsageItem[]>([]);

  const loadAll = useCallback(async (forceQuota = false) => {
    setQuotaLoading(forceQuota);
    const [q, h, r, u] = await Promise.allSettled([
      consoleApi.getQuota(forceQuota),
      consoleApi.getRequestHistory(),
      consoleApi.getResponses(RECENT_RESPONSES_LIMIT),
      consoleApi.getModelUsage(),
    ]);
    if (q.status === 'fulfilled') setQuota(q.value);
    if (h.status === 'fulfilled') setTraffic(h.value.data ?? []);
    if (r.status === 'fulfilled') setRecent(r.value.data ?? []);
    if (u.status === 'fulfilled') setUsage(u.value.data ?? []);
    setQuotaLoading(false);
  }, []);

  useEffect(() => {
    void loadAll(false);
    const timer = window.setInterval(() => void loadAll(false), OVERVIEW_POLL_MS);
    return () => window.clearInterval(timer);
  }, [loadAll]);

  return { quota, quotaLoading, traffic, recent, usage, refreshQuota: () => void loadAll(true) };
}

/** 控制台概览页。 */
export function OverviewPage({ healthz }: { healthz: HealthzResponse | null }) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const { quota, quotaLoading, traffic, recent, usage, refreshQuota } = useOverviewData();
  const [detailId, setDetailId] = useState<string | null>(null);
  const isEn = lang === LANG_EN_US;

  return (
    <div data-testid="overview-page">
      <Row gutter={GUTTER_LG} align="stretch">{buildKpiItems(healthz, t, isEn).map((k) => <Col key={k.title} {...KPI_SPAN}><StatCard {...k} /></Col>)}</Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...SPLIT_LEFT}><QuotaCard quota={quota} loading={quotaLoading} onRefresh={refreshQuota} /></Col>
        <Col {...SPLIT_RIGHT}><TrafficBarCard points={traffic} /></Col>
      </Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...HALF_LG}><RecentRequestsCard recent={recent} onSelect={setDetailId} /></Col>
        <Col {...HALF_LG}><ModelUsageCard usage={usage} /></Col>
      </Row>
      <ResponseDetailModal responseId={detailId} onClose={() => setDetailId(null)} />
    </div>
  );
}
