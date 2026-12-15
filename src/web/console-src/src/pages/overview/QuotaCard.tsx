/**
 * 上游额度卡片组件：对齐 /console/api/quota（available + quota.five_hour / seven_day）真实结构，
 * 展示 5 小时与 7 天双窗口额度进度条与工作时段状态标签。
 */
import { InfoCircleOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, Button, Card, Col, Progress, Row, Space, Tag, Tooltip, Typography } from 'antd';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { FONT_SIZE_SM, LANG_EN_US, PERCENT_FULL, QUOTA_ERR_PCT, QUOTA_WARN_PCT, SPACING_LG, SPACING_MD, SPACING_SM } from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import type { QuotaResponse, QuotaSnapshot, QuotaWindow } from '@/api/generated/models';
import { formatLocalShortTime, formatLocalTime, formatQuotaTokens } from '@/utils/format';

type QuotaCardSnapshot = Omit<Partial<QuotaSnapshot>, 'five_hour' | 'seven_day'> & {
  five_hour?: Partial<QuotaWindow>;
  seven_day?: Partial<QuotaWindow>;
};

type QuotaCardData = Omit<QuotaResponse, 'quota'> & { quota?: QuotaCardSnapshot | null };

interface QuotaCardProps {
  quota: QuotaCardData | null;
  loading: boolean;
  onRefresh: () => void;
}

const GUTTER_MD: [number, number] = [SPACING_LG, SPACING_LG];
const COL_HALF = { xs: 24, md: 12 };
const RING_SIZE = 80;
const RING_STROKE = 8;
const WINDOW_PANEL_MIN_HEIGHT = 132;
const QUOTA_CARD_MIN_HEIGHT = 300;

/** 按使用百分比阈值返回进度环语义色。 */
function getStrokeColor(pct: number): string | undefined {
  if (pct >= QUOTA_ERR_PCT) return 'var(--ui-error)';
  if (pct >= QUOTA_WARN_PCT) return 'var(--ui-warning)';
  return undefined;
}

/** 解析当前额度工作时段与 VIP 状态标签。 */
function resolveStatusTag(q: QuotaCardSnapshot, t: TFunction) {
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
function WindowPanel({ title, win, isEn }: { title: string; win?: Partial<QuotaWindow>; isEn: boolean }) {
  const { t } = useTranslation();
  const w = win ?? {};
  const active = w.status === 'ACTIVE' || w.status === 'EXHAUSTED';
  const pct = Math.min(PERCENT_FULL, Math.max(0, Math.round(w.usage_percent ?? 0)));
  const exhausted = w.status === 'EXHAUSTED' || (active && pct >= PERCENT_FULL);
  const resetAt = formatLocalTime(w.reset_at);
  const hint = active ? t('overview.resetHint', { reset: formatLocalShortTime(w.reset_at) }) : t('overview.notStartedHint');
  const remaining = typeof w.used === 'number' && typeof w.limit === 'number' ? Math.max(0, w.limit - w.used) : undefined;

  return (
    <div style={{ padding: '16px 16px', borderRadius: 'var(--ui-radius-md)', border: '1px solid var(--ui-border)', background: 'var(--ui-bg-subtle)', display: 'flex', flexDirection: 'column', gap: SPACING_SM, height: '100%', minHeight: WINDOW_PANEL_MIN_HEIGHT }}>
      <Space size={SPACING_SM} wrap>
        <Typography.Text strong>{title}</Typography.Text>
        <WindowStatusTag active={active} exhausted={exhausted} pct={pct} t={t} />
      </Space>
      <div style={{ display: 'flex', alignItems: 'center', gap: SPACING_MD, flex: 1, minWidth: 0 }}>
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
        <div style={{ minWidth: 0, flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 2 }}>
          <div className="mono" style={{ fontWeight: 600, fontSize: '14px', color: 'var(--ui-text-primary)' }}>
            {formatQuotaTokens(w.used, isEn)} / {formatQuotaTokens(w.limit, isEn)}
          </div>
          <RemainingQuota remaining={remaining} isEn={isEn} t={t} />
          <Tooltip title={active ? resetAt : undefined}>
            <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{hint}</Typography.Text>
          </Tooltip>
        </div>
      </div>
    </div>
  );
}

/** 窗口状态标签：根据是否生效、是否耗尽与使用比例选择文案与颜色。 */
function WindowStatusTag({ active, exhausted, pct, t }: { active: boolean; exhausted: boolean; pct: number; t: TFunction }) {
  const text = exhausted ? t('overview.exhausted') : active ? t('overview.counting') : t('overview.notStarted');
  return <Tag color={resolveWindowTagColor(active, pct)}>{text}</Tag>;
}

/** 剩余额度文案；上游未返回剩余量时不渲染，避免显示成 0。 */
function RemainingQuota({ remaining, isEn, t }: { remaining?: number; isEn: boolean; t: TFunction }) {
  if (remaining === undefined) return null;
  return (
    <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>
      {t('overview.remaining', { amount: formatQuotaTokens(remaining, isEn) })}
    </Typography.Text>
  );
}

/** 状态标签：非工作时段附 info 图标，说明放在 hover 提示里，不占卡片空间。 */
function QuotaStatusTag({ q, tag, t }: { q: QuotaCardSnapshot; tag: { color: string; text: string }; t: TFunction }) {
  if (q.reason !== 'OUTSIDE_WORK_TIME') return <Tag color={tag.color}>{tag.text}</Tag>;
  const hint = t('overview.quotaOutsideWorkHint');
  return (
    <Tooltip title={hint}>
      <Tag color={tag.color} icon={<InfoCircleOutlined />} tabIndex={0} aria-label={hint} style={{ cursor: 'help' }}>
        {tag.text}
      </Tag>
    </Tooltip>
  );
}

/** 额度不可用提示：按原因给出处理动作，不展示后端原始报文。 */
function QuotaUnavailableAlert({ quota, t }: { quota: QuotaCardData; t: TFunction }) {
  const needsAuth = quota.reason === 'not_configured' || quota.reason === 'unauthorized';
  return (
    <Alert
      type="warning"
      showIcon
      title={t('overview.quotaUnavailableTitle')}
      description={(
        <Space orientation="vertical" size={SPACING_SM}>
          <span>{quotaUnavailableText(quota.reason, t)}</span>
          {needsAuth && (
            <Button size="small" onClick={() => { window.location.hash = '#auth'; }}>{t('overview.quotaGoAuth')}</Button>
          )}
        </Space>
      )}
    />
  );
}

/** 卡片右上角：额度不可用时只保留刷新按钮，不展示会误导人的等级/限额标签。 */
function QuotaCardExtra({ quota, q, statusTag, loading, onRefresh, t }: {
  quota: QuotaCardData | null;
  q: QuotaCardSnapshot;
  statusTag: { color: string; text: string };
  loading: boolean;
  onRefresh: () => void;
  t: TFunction;
}) {
  const showMeta = quota?.available !== false;
  return (
    <Space size={SPACING_SM} wrap>
      {showMeta && q.level ? <Tag>{t('overview.quotaTier', { level: q.level })}</Tag> : null}
      {showMeta ? <QuotaStatusTag q={q} tag={statusTag} t={t} /> : null}
      <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={onRefresh}>{t('common.refresh')}</Button>
    </Space>
  );
}

/** 上游额度监控卡片。 */
export function QuotaCard({ quota, loading, onRefresh }: QuotaCardProps) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const q: QuotaCardSnapshot = quota?.quota ?? {};
  const isEn = lang === LANG_EN_US;
  const schedule = q.work_start && q.work_end ? `${q.work_start}–${q.work_end}` : '08:30–17:30';
  const statusTag = resolveStatusTag(q, t);

  return (
    <Card
      style={{ height: '100%', minHeight: QUOTA_CARD_MIN_HEIGHT, display: 'flex', flexDirection: 'column' }}
      styles={{
        header: { flexWrap: 'wrap', rowGap: SPACING_SM, columnGap: SPACING_MD, borderBottom: 'none', paddingBottom: 0 },
        body: { flex: 1, display: 'flex', flexDirection: 'column' },
      }}
      title={<div style={{ minWidth: 0 }}><div>{t('overview.quotaTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('overview.quotaSub')}</Typography.Text></div>}
      extra={<QuotaCardExtra quota={quota} q={q} statusTag={statusTag} loading={loading} onRefresh={onRefresh} t={t} />}
    >
      {quota && !quota.available ? (
        <QuotaUnavailableAlert quota={quota} t={t} />
      ) : (
        <>
          <Row gutter={GUTTER_MD} style={{ flex: 1 }}>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window5h')} win={q.five_hour} isEn={isEn} /></Col>
            <Col {...COL_HALF}><WindowPanel title={t('overview.window7d')} win={q.seven_day} isEn={isEn} /></Col>
          </Row>
          <Typography.Text type="secondary" style={{ display: 'block', marginTop: SPACING_MD, fontSize: FONT_SIZE_SM }}>
            {t('overview.quotaNote', { schedule, time: formatLocalTime(q.fetched_at) })}
          </Typography.Text>
        </>
      )}
    </Card>
  );
}

/** 把额度失败原因翻成可执行提示；不展示后端原始报文。 */
function quotaUnavailableText(reason: string | undefined, t: TFunction): string {
  if (reason === 'not_configured') return t('overview.quotaUnavailableNotConfigured');
  if (reason === 'unauthorized') return t('overview.quotaUnavailableUnauthorized');
  return t('overview.quotaUnavailableUpstream');
}
