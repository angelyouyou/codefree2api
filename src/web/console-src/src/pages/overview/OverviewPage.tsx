/**
 * 概览页（OverviewPage）：KPI 卡片（带图标徽章）、上游额度、并发趋势柱状图、最近请求与模型用量占比图。
 */
import { ApiOutlined, ClockCircleOutlined, SafetyCertificateOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Card, Col, Row, Space, Tag, Typography } from 'antd';
import type { TFunction } from 'i18next';
import { useCallback, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import {
  DEFAULT_MAX_CONCURRENT,
  FONT_SIZE_SM,
  LANG_EN_US,
  OVERVIEW_POLL_MS,
  RECENT_REQUESTS_LIMIT,
  SPACING_MD,
  SPACING_XL,
} from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import type { HealthzResponse, ModelUsageItem, QuotaResponse, RequestHistoryPoint, RequestItem } from '@/api/generated/models';
import { usePolling } from '@/hooks/usePolling';
import { formatDurationHuman, formatLocalTime, isAuthReadyStatus, resolveAuthModeLabelKey, resolveAuthStatusMeta } from '@/utils/format';
import { OnboardingCard } from '@/components/OnboardingCard';
import { ModelUsageCard } from './ModelUsageCard';
import { QuotaCard } from './QuotaCard';
import { RecentRequestsCard } from './RecentRequestsCard';
import { TrafficBarCard } from './TrafficBarCard';

interface KpiItem {
  title: string;
  value: string;
  badge: { text: string; color: string };
  sub: string;
  subAction?: { text: string; onClick: () => void };
  icon: ReactNode;
}

const GUTTER_LG: [number, number] = [SPACING_XL, SPACING_XL];
const KPI_SPAN = { xs: 24, sm: 12, xl: 6 };
/** 两列内容行统一用 12/12 栅格，让竖直分界与顶部四张 KPI 卡的中缝对齐。 */
const PRIMARY_LG = { xs: 24, lg: 12 };
const SECONDARY_LG = { xs: 24, lg: 12 };
const ICON_BOX_SIZE = 28;
/** 概览页升级历史一次拉取的条数。 */
const UPGRADE_HISTORY_LIMIT = 10;

/** 渲染单个 KPI 统计卡片。 */
function StatCard({ title, value, badge, sub, subAction, icon }: KpiItem) {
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
      {subAction ? (
        <div><Typography.Link onClick={subAction.onClick}>{subAction.text}</Typography.Link></div>
      ) : null}
    </Card>
  );
}

/** 构造网关服务健康状态 KPI 项。 */
function buildGatewayKpi(h: Partial<HealthzResponse> | null, t: TFunction): KpiItem {
  const ok = h?.status === 'ok' || isAuthReady(h);
  const dbOk = h?.database === 'ok';
  return {
    title: t('overview.gatewayService'),
    value: ok ? t('overview.serviceRunning') : t('overview.serviceStopped'),
    badge: { text: dbOk ? t('overview.dbOk') : t('overview.dbError'), color: dbOk ? 'success' : 'error' },
    sub: h?.gateway_auth_required ? t('overview.authEnabled') : t('overview.authDisabled'),
    icon: <ApiOutlined />,
  };
}

/** 授权是否已就绪：已授权或使用环境变量凭据均视为可用。 */
function isAuthReady(h: Partial<HealthzResponse> | null): boolean {
  return isAuthReadyStatus(h?.auth_status);
}

/** 是否需要在授权 KPI 卡上给出授权入口（未知态、就绪态或额度卡已给出入口时不重复）。 */
function shouldShowAuthAction(h: Partial<HealthzResponse> | null, quotaShowsAuth: boolean): boolean {
  return !!h && !isAuthReady(h) && !quotaShowsAuth;
}

/** 构造账号授权状态 KPI 项。 */
function buildAuthKpi(h: Partial<HealthzResponse> | null, t: TFunction, quotaShowsAuth: boolean): KpiItem {
  const meta = resolveAuthStatusMeta(h?.auth_status);
  const badgeColor = isAuthReady(h) ? 'blue' : meta.color;
  return {
    title: t('overview.upstreamAuth'),
    value: t(meta.labelKey),
    badge: { text: t(resolveAuthModeLabelKey(h?.auth_mode)), color: badgeColor },
    sub: h?.auth_expires_at ? t('overview.tokenExpireAt', { time: formatLocalTime(h.auth_expires_at) }) : '—',
    subAction: shouldShowAuthAction(h, quotaShowsAuth)
      ? { text: t('overview.quotaGoAuth'), onClick: () => { window.location.hash = '#auth'; } }
      : undefined,
    icon: <SafetyCertificateOutlined />,
  };
}

/** 构造在途并发 KPI 项。 */
function buildInFlightKpi(h: Partial<HealthzResponse> | null, peak5m: number, t: TFunction): KpiItem {
  return {
    title: t('overview.inFlight'),
    value: t('overview.inFlightValue', { count: h?.concurrency?.active ?? 0 }),
    badge: { text: t('overview.limitCap', { cap: h?.concurrency?.limit ?? DEFAULT_MAX_CONCURRENT }), color: 'processing' },
    sub: t('overview.peakHint', { peak: peak5m }),
    icon: <ThunderboltOutlined />,
  };
}

/** 构造响应留存 KPI 项。 */
function buildRetentionKpi(h: Partial<HealthzResponse> | null, t: TFunction, isEn: boolean): KpiItem {
  return {
    title: t('overview.retention'),
    value: formatDurationHuman(h?.response_retention || '168h0m0s', isEn),
    badge: { text: t('overview.autoClean'), color: 'default' },
    sub: t('overview.retentionHint'),
    icon: <ClockCircleOutlined />,
  };
}

/** 额度卡自身是否会给出授权入口，用于 KPI 卡去重。 */
function quotaShowsAuthEntry(quota: QuotaResponse | null): boolean {
  if (!quota || quota.available !== false) return false;
  return quota.reason === 'not_configured' || quota.reason === 'unauthorized';
}

/** 聚合概览页顶部四张 KPI 卡片数据。 */
function buildKpiItems(h: Partial<HealthzResponse> | null, peak5m: number, t: TFunction, isEn: boolean, quota: QuotaResponse | null): KpiItem[] {
  return [
    buildGatewayKpi(h, t),
    buildAuthKpi(h, t, quotaShowsAuthEntry(quota)),
    buildInFlightKpi(h, peak5m, t),
    buildRetentionKpi(h, t, isEn),
  ];
}

/** 定期轮询并聚合概览页额度、流量分布、最近请求与模型用量。 */
function useOverviewData() {
  const [quota, setQuota] = useState<QuotaResponse | null>(null);
  const [quotaLoading, setQuotaLoading] = useState(false);
  const [traffic, setTraffic] = useState<RequestHistoryPoint[]>([]);
  const [recent, setRecent] = useState<RequestItem[]>([]);
  const [usage, setUsage] = useState<ModelUsageItem[]>([]);

  const loadAll = useCallback(async (forceQuota = false) => {
    setQuotaLoading(forceQuota);
    const [q, h, r, u] = await Promise.allSettled([
      consoleApi.getQuota(forceQuota),
      consoleApi.getRequestHistory(),
      consoleApi.getRequests(RECENT_REQUESTS_LIMIT),
      consoleApi.getModelUsage(),
    ]);
    if (q.status === 'fulfilled') {
      setQuota(q.value);
    } else {
      // 首次请求就失败时也给出可操作提示；已有快照则保留，避免一次网络抖动清空额度。
      setQuota((prev) => prev ?? { available: false, reason: 'upstream_error' });
    }
    if (h.status === 'fulfilled') setTraffic(h.value.data ?? []);
    if (r.status === 'fulfilled') setRecent(r.value.data ?? []);
    if (u.status === 'fulfilled') setUsage(u.value.data ?? []);
    setQuotaLoading(false);
  }, []);

  const upgradeQuota = useCallback(async () => consoleApi.upgradeQuota(), []);
  const loadUpgradeHistory = useCallback(async () => (await consoleApi.getQuotaUpgrades(UPGRADE_HISTORY_LIMIT)) ?? [], []);

  usePolling(() => void loadAll(false), OVERVIEW_POLL_MS);

  return { quota, quotaLoading, traffic, recent, usage, refreshQuota: () => void loadAll(true), upgradeQuota, loadUpgradeHistory };
}

/** 控制台概览页。 */
export function OverviewPage({ healthz }: { healthz: Partial<HealthzResponse> | null }) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const { quota, quotaLoading, traffic, recent, usage, refreshQuota, upgradeQuota, loadUpgradeHistory } = useOverviewData();
  const isEn = lang === LANG_EN_US;
  const peak5m = traffic.reduce((max, pt) => Math.max(max, pt.count || 0), 0);

  return (
    <div data-testid="overview-page">
      <OnboardingCard />
      <Row gutter={GUTTER_LG} align="stretch">{buildKpiItems(healthz, peak5m, t, isEn, quota).map((k) => <Col key={k.title} {...KPI_SPAN}><StatCard {...k} /></Col>)}</Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...PRIMARY_LG}><QuotaCard quota={quota} loading={quotaLoading} onRefresh={refreshQuota} onUpgrade={upgradeQuota} loadUpgradeHistory={loadUpgradeHistory} /></Col>
        <Col {...SECONDARY_LG}><TrafficBarCard points={traffic} /></Col>
      </Row>
      <Row gutter={GUTTER_LG} align="stretch" style={{ marginTop: SPACING_XL }}>
        <Col {...PRIMARY_LG}><RecentRequestsCard recent={recent} /></Col>
        <Col {...SECONDARY_LG}><ModelUsageCard usage={usage} /></Col>
      </Row>
    </div>
  );
}
