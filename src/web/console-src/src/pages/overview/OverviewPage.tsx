/**
 * 概览页（OverviewPage）：KPI 卡片（带图标徽章）、上游额度、并发趋势柱状图、最近请求与模型用量占比图。
 */
import { ApiOutlined, ClockCircleOutlined, SafetyCertificateOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Card, Col, Row, Space, Tag, Typography } from 'antd';
import type { TFunction } from 'i18next';
import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import {
  DEFAULT_MAX_CONCURRENT,
  FONT_SIZE_SM,
  LANG_EN_US,
  OVERVIEW_POLL_MS,
  RECENT_RESPONSES_LIMIT,
  SPACING_MD,
  SPACING_XL,
} from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import { ResponseDetailModal } from '@/pages/history/ResponseDetailModal';
import type { HealthzResponse, ModelUsageItem, QuotaResponse, RequestHistoryPoint, ResponseItem } from '@/types/api';
import { formatDurationHuman, formatLocalTime, resolveAuthModeLabelKey, resolveAuthStatusMeta } from '@/utils/format';
import { ModelUsageCard } from './ModelUsageCard';
import { QuotaCard } from './QuotaCard';
import { RecentRequestsCard } from './RecentRequestsCard';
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
const HALF_LG = { xs: 24, lg: 12 };
const ICON_BOX_SIZE = 28;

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

/** 判定留档库是否就绪（优先读取 /healthz.database，兼容旧版 db_ok）。 */
function resolveDbOk(h: HealthzResponse | null): boolean {
  return h?.database !== undefined ? h.database === 'ok' : h?.db_ok !== false;
}

/** 构造网关服务健康状态 KPI 项。 */
function buildGatewayKpi(h: HealthzResponse | null, t: TFunction): KpiItem {
  const ok = h?.status === 'ok' || h?.auth_status === 'authorized';
  const dbOk = resolveDbOk(h);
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
function buildKpiItems(h: HealthzResponse | null, peak5m: number, t: TFunction, isEn: boolean): KpiItem[] {
  return [
    buildGatewayKpi(h, t),
    buildAuthKpi(h, t),
    {
      title: t('overview.inFlight'),
      value: t('overview.inFlightValue', { count: h?.concurrency?.active ?? 0 }),
      badge: { text: t('overview.limitCap', { cap: h?.concurrency?.limit ?? DEFAULT_MAX_CONCURRENT }), color: 'processing' },
      sub: t('overview.peakHint', { peak: peak5m }),
      icon: <ThunderboltOutlined />,
    },
    {
      title: t('overview.retention'),
      value: formatDurationHuman(h?.response_retention || '168h0m0s', isEn),
      badge: { text: t('overview.autoClean'), color: 'default' },
      sub: t('overview.retentionHint'),
      icon: <ClockCircleOutlined />,
    },
  ];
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
  const peak5m = traffic.reduce((max, pt) => Math.max(max, pt.count || 0), 0);

  return (
    <div data-testid="overview-page">
      <Row gutter={GUTTER_LG} align="stretch">{buildKpiItems(healthz, peak5m, t, isEn).map((k) => <Col key={k.title} {...KPI_SPAN}><StatCard {...k} /></Col>)}</Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...HALF_LG}><QuotaCard quota={quota} loading={quotaLoading} onRefresh={refreshQuota} /></Col>
        <Col {...HALF_LG}><TrafficBarCard points={traffic} /></Col>
      </Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...HALF_LG}><RecentRequestsCard recent={recent} onSelect={setDetailId} /></Col>
        <Col {...HALF_LG}><ModelUsageCard usage={usage} /></Col>
      </Row>
      <ResponseDetailModal responseId={detailId} onClose={() => setDetailId(null)} />
    </div>
  );
}
