/**
 * 上游额度卡片组件：对齐 /console/api/quota（available + quota.five_hour / seven_day）真实结构，
 * 展示 5 小时与 7 天双窗口额度进度条与工作时段状态标签。
 */
import { ReloadOutlined } from '@ant-design/icons';
import { Alert, Button, Card, Col, Progress, Row, Space, Tag, Typography } from 'antd';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { FONT_SIZE_SM, LANG_EN_US, PERCENT_FULL, QUOTA_ERR_PCT, QUOTA_WARN_PCT, SPACING_LG, SPACING_MD, SPACING_SM } from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import type { QuotaResponse, QuotaSnapshot, QuotaWindow } from '@/types/api';
import { formatLocalTime, formatQuotaTokens } from '@/utils/format';

interface QuotaCardProps {
  quota: QuotaResponse | null;
  loading: boolean;
  onRefresh: () => void;
}

const GUTTER_MD: [number, number] = [SPACING_LG, SPACING_LG];
const COL_HALF = { xs: 24, md: 12 };
const RING_SIZE = 72;
const RING_STROKE = 8;

/** 按使用百分比阈值返回进度环语义色。 */
function getStrokeColor(pct: number): string | undefined {
  if (pct >= QUOTA_ERR_PCT) return 'var(--ui-error)';
  if (pct >= QUOTA_WARN_PCT) return 'var(--ui-warning)';
  return undefined;
}

/** 解析当前额度工作时段与 VIP 状态标签。 */
function resolveStatusTag(q: QuotaSnapshot, t: TFunction) {
  if (q.vip) return { color: 'gold', text: t('overview.quotaVipTag') };
  if (q.status === 'BYPASSED') return { color: 'default', text: t('overview.quotaBypassedTag') };
  return { color: 'blue', text: t('overview.quotaActiveTag') };
}

const HIGH_USAGE_PCT = 90;

/** 根据额度窗口状态与占用率计算状态标签颜色。 */
function resolveWindowTagColor(active: boolean, pct: number): string {
  if (!active) return 'default';
  return pct >= HIGH_USAGE_PCT ? 'error' : 'success';
}

/** 渲染单个额度窗口面板。 */
function WindowPanel({ title, win, isEn }: { title: string; win?: QuotaWindow; isEn: boolean }) {
  const { t } = useTranslation();
  const w = win ?? {};
  const active = w.status === 'ACTIVE' || w.status === 'EXHAUSTED';
  const pct = Math.min(PERCENT_FULL, Math.max(0, Math.round(w.usage_percent ?? 0)));
  const exhausted = w.status === 'EXHAUSTED' || (active && pct >= PERCENT_FULL);
  const hint = active ? t('overview.resetHint', { reset: formatLocalTime(w.reset_at) }) : t('overview.notStartedHint');

  return (
    <div style={{ padding: '12px 16px', borderRadius: 'var(--ui-radius-md)', border: '1px solid var(--ui-border)', background: 'var(--ui-bg-subtle)', display: 'flex', alignItems: 'center', gap: SPACING_LG, height: '100%' }}>
      <Progress
        type="circle"
        percent={pct}
        status="normal"
        size={RING_SIZE}
        strokeWidth={RING_STROKE}
        strokeColor={getStrokeColor(pct)}
        format={() => (
          <div style={{ lineHeight: 1.15 }}>
            <div style={{ fontSize: 10, color: 'var(--ui-text-secondary)' }}>{t('overview.usedLabel')}</div>
            <div style={{ fontSize: 16, fontWeight: 600, color: 'var(--ui-text-primary)' }}>{`${pct}%`}</div>
          </div>
        )}
      />
      <div style={{ minWidth: 0, flex: 1 }}>
        <Space size={SPACING_SM} wrap style={{ marginBottom: 4 }}>
          <Typography.Text strong>{title}</Typography.Text>
          <Tag color={resolveWindowTagColor(active, pct)}>{exhausted ? t('overview.exhausted') : active ? t('overview.counting') : t('overview.notStarted')}</Tag>
        </Space>
        <div className="mono" style={{ fontWeight: 600, fontSize: '14px', color: 'var(--ui-text-primary)', marginBottom: 2 }}>
          {formatQuotaTokens(w.used, isEn)} / {formatQuotaTokens(w.limit, isEn)}
        </div>
        <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{hint}</Typography.Text>
      </div>
    </div>
  );
}

/** 上游额度监控卡片。 */
export function QuotaCard({ quota, loading, onRefresh }: QuotaCardProps) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const q: QuotaSnapshot = quota?.quota ?? {};
  const isEn = lang === LANG_EN_US;
  const schedule = q.work_start && q.work_end ? `${q.work_start}–${q.work_end}` : '08:30–17:30';
  const tz = q.work_time_zone || 'Asia/Shanghai';
  const statusTag = resolveStatusTag(q, t);

  return (
    <Card
      style={{ height: '100%', display: 'flex', flexDirection: 'column' }}
      styles={{
        header: { flexWrap: 'wrap', rowGap: SPACING_SM, columnGap: SPACING_MD },
        body: { flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'center' },
      }}
      title={<div style={{ minWidth: 0 }}><div>{t('overview.quotaTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('overview.quotaSub')}</Typography.Text></div>}
      extra={
        <Space size={SPACING_SM} wrap>
          {q.level ? <Tag>{t('overview.quotaTier', { level: q.level })}</Tag> : null}
          <Tag color={statusTag.color}>{statusTag.text}</Tag>
          <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={onRefresh}>{t('common.refresh')}</Button>
        </Space>
      }
    >
      {quota && !quota.available ? (
        <Alert type="warning" showIcon title={quota.message || t('overview.quotaUnavailable')} />
      ) : (
        <>
          <Row gutter={GUTTER_MD}>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window5h')} win={q.five_hour} isEn={isEn} /></Col>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window7d')} win={q.seven_day} isEn={isEn} /></Col>
          </Row>
          <Typography.Text type="secondary" style={{ display: 'block', marginTop: SPACING_MD, fontSize: FONT_SIZE_SM }}>
            {t('overview.quotaNote', { schedule: `${schedule} (${tz})`, time: formatLocalTime(q.fetched_at) })}
          </Typography.Text>
        </>
      )}
    </Card>
  );
}
