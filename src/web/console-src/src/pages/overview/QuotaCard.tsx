/**
 * 上游额度卡片组件：对齐 /console/api/quota（available + quota.five_hour / seven_day）真实结构，
 * 展示 5 小时与周额度双圆环与工作时段状态。
 */
import { ArrowUpOutlined, InfoCircleOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Col, Collapse, Progress, Row, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { TableColumnsType } from 'antd';
import type { TFunction } from 'i18next';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { FONT_SIZE_SM, LANG_EN_US, PERCENT_FULL, QUOTA_ERR_PCT, QUOTA_WARN_PCT, SPACING_LG, SPACING_MD, SPACING_SM } from '@/constants';
import { useTheme } from '@/contexts/ThemeContext';
import type { QuotaResponse, QuotaSnapshot, QuotaUpgradeRecord, QuotaUpgradeResponse, QuotaWindow } from '@/api/generated/models';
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
  /** 触发等级升级；由页面注入，未注入时卡片不展示升级入口。 */
  onUpgrade?: () => Promise<QuotaUpgradeResponse>;
  /** 拉取升级历史；由页面注入，未注入时卡片不展示历史折叠面板。 */
  loadUpgradeHistory?: () => Promise<QuotaUpgradeRecord[]>;
}

type WindowKind = 'five_hour' | 'seven_day';

const GUTTER_MD: [number, number] = [SPACING_LG, SPACING_LG];
const COL_HALF = { xs: 24, md: 12 };
const RING_SIZE = 112;
const RING_STROKE = 9;
const WINDOW_PANEL_MIN_HEIGHT = 152;
const QUOTA_CARD_MIN_HEIGHT = 300;

/** 按使用百分比阈值返回进度环语义色。 */
function getStrokeColor(pct: number): string | undefined {
  if (pct >= QUOTA_ERR_PCT) return 'var(--ui-error)';
  if (pct >= QUOTA_WARN_PCT) return 'var(--ui-warning)';
  return undefined;
}

/** 判断单个额度窗口是否已耗尽。 */
function isWindowExhausted(win?: Partial<QuotaWindow>): boolean {
  if (!win) return false;
  return win.status === 'EXHAUSTED' || (typeof win.usage_percent === 'number' && win.usage_percent >= PERCENT_FULL);
}

/** 判断任一额度窗口是否已耗尽。 */
function isQuotaExhausted(q: QuotaCardSnapshot): boolean {
  return isWindowExhausted(q.five_hour) || isWindowExhausted(q.seven_day);
}

/** 解析额度整体状态标签。 */
function resolveStatusTag(q: QuotaCardSnapshot, t: TFunction) {
  if (q.reason === 'OUTSIDE_WORK_TIME') return { color: 'orange', text: t('overview.quotaStatusOffHours') };
  if (q.status === 'BYPASSED') return { color: 'orange', text: t('overview.quotaStatusUnlimited') };
  if (q.status === 'DEGRADED') {
    const text = q.reason === 'REDIS_UNAVAILABLE'
      ? t('overview.quotaStatusDegradedRedis')
      : t('overview.quotaStatusDegraded');
    return { color: 'red', text };
  }
  if (isQuotaExhausted(q)) return { color: 'red', text: t('overview.quotaStatusExhausted') };
  return { color: 'blue', text: t('overview.quotaStatusActive') };
}

/** 解析窗口底部的额度状态提示。 */
function resolveWindowHint(w: Partial<QuotaWindow>, kind: WindowKind, isEn: boolean, t: TFunction): string {
  const shortReset = formatLocalShortTime(w.reset_at, isEn);
  if (isWindowExhausted(w)) {
    return w.reset_at ? t('overview.quotaExhaustedHint', { reset: shortReset }) : t('overview.quotaExhaustedNoResetHint');
  }
  if (w.status !== 'ACTIVE' && w.status !== 'EXHAUSTED') {
    return kind === 'five_hour' ? t('overview.quotaFiveHourIdleHint') : t('overview.quotaWeeklyIdleHint');
  }
  return w.reset_at ? t('overview.quotaResetHint', { reset: shortReset }) : t('overview.quotaActiveHint');
}

/** 环内文案：无窗口数据时用占位符，避免把上游降级显示成 0%。 */
function WindowRingLabel({ hasData, pct, t }: { hasData: boolean; pct: number; t: TFunction }) {
  if (!hasData) return <div style={{ fontSize: 19, fontWeight: 600, color: 'var(--ui-text-muted)' }}>—</div>;
  return (
    <div style={{ lineHeight: 1.1 }}>
      <div style={{ fontSize: 10, color: 'var(--ui-text-secondary)' }}>{t('overview.usedLabel')}</div>
      <div style={{ fontSize: 19, fontWeight: 600, color: 'var(--ui-text-primary)' }}>{`${pct}%`}</div>
    </div>
  );
}

/** 已用 / 额度文本：无窗口数据时用占位符。 */
function windowAmountText(w: Partial<QuotaWindow>, hasData: boolean, isEn: boolean): string {
  if (!hasData) return '— / —';
  return `${formatQuotaTokens(w.used, isEn)} / ${formatQuotaTokens(w.limit, isEn)}`;
}

/** 单窗口的展示状态，集中处理"上游未返回窗口"的占位逻辑。 */
function windowView(win: Partial<QuotaWindow> | undefined, kind: WindowKind, isEn: boolean, t: TFunction) {
  const w = win ?? {};
  const hasData = Boolean(w.status);
  return {
    w,
    hasData,
    pct: hasData ? Math.min(PERCENT_FULL, Math.max(0, Math.round(w.usage_percent ?? 0))) : 0,
    resetAt: formatLocalTime(w.reset_at),
    remaining: hasData && typeof w.used === 'number' && typeof w.limit === 'number'
      ? Math.max(0, w.limit - w.used)
      : undefined,
    hint: hasData ? resolveWindowHint(w, kind, isEn, t) : t('overview.quotaWindowUnavailableHint'),
  };
}

/** 渲染单个额度窗口面板。 */
function WindowPanel({ title, win, kind, isEn }: { title: string; win?: Partial<QuotaWindow>; kind: WindowKind; isEn: boolean }) {
  const { t } = useTranslation();
  const { w, hasData, pct, resetAt, remaining, hint } = windowView(win, kind, isEn, t);
  const info = kind === 'five_hour' ? t('overview.quotaFiveHourInfo') : t('overview.quotaWeeklyInfo');

  return (
    <div style={{ padding: '16px', borderRadius: 'var(--ui-radius-md)', border: '1px solid var(--ui-border)', background: 'var(--ui-bg-subtle)', display: 'flex', flexDirection: 'column', gap: SPACING_MD, height: '100%', minHeight: WINDOW_PANEL_MIN_HEIGHT }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: SPACING_SM }}>
        <Typography.Text strong style={{ fontSize: 15 }}>{title}</Typography.Text>
        <Tooltip title={info}>
          <InfoCircleOutlined tabIndex={0} aria-label={info} style={{ color: 'var(--ui-text-muted)', fontSize: 13, cursor: 'help' }} />
        </Tooltip>
      </div>
      <div style={{ display: 'flex', alignItems: 'center', gap: SPACING_MD, flex: 1, minWidth: 0 }}>
        <Progress
          type="circle"
          percent={pct}
          status="normal"
          size={RING_SIZE}
          strokeWidth={RING_STROKE}
          strokeColor={hasData ? getStrokeColor(pct) : undefined}
          format={() => <WindowRingLabel hasData={hasData} pct={pct} t={t} />}
        />
        <div style={{ minWidth: 0, flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 2 }}>
          <div className="mono" style={{ fontWeight: 600, fontSize: 'clamp(14px, 1.1vw, 17px)', letterSpacing: '-0.01em', whiteSpace: 'nowrap', color: 'var(--ui-text-primary)' }}>
            {windowAmountText(w, hasData, isEn)}
          </div>
          <RemainingQuota remaining={remaining} isEn={isEn} t={t} />
          <Tooltip title={hasData && w.reset_at ? resetAt : undefined}>
            <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{hint}</Typography.Text>
          </Tooltip>
        </div>
      </div>
    </div>
  );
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

/** 状态标签：非工作时间与上游降级附 info 图标，说明放在 hover 提示里，不占卡片空间。 */
function QuotaStatusTag({ q, tag, t }: { q: QuotaCardSnapshot; tag: { color: string; text: string }; t: TFunction }) {
  if (q.reason === 'OUTSIDE_WORK_TIME') {
    const hint = t('overview.quotaOutsideWorkHint');
    return (
      <Tooltip title={hint}>
        <Tag color={tag.color} icon={<InfoCircleOutlined />} tabIndex={0} aria-label={hint} style={{ cursor: 'help' }}>
          {tag.text}
        </Tag>
      </Tooltip>
    );
  }
  if (q.status === 'DEGRADED') {
    const hint = q.reason === 'REDIS_UNAVAILABLE'
      ? t('overview.quotaDegradedRedisHint')
      : t('overview.quotaDegradedHint');
    return (
      <Tooltip title={hint}>
        <Tag color={tag.color} icon={<InfoCircleOutlined />} tabIndex={0} aria-label={hint} style={{ cursor: 'help' }}>
          {tag.text}
        </Tag>
      </Tooltip>
    );
  }
  return <Tag color={tag.color}>{tag.text}</Tag>;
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

/** 卡片右上角：额度不可用时只保留刷新按钮，不展示会误导人的等级/额度标签。 */
function QuotaCardExtra({ quota, q, statusTag, loading, onRefresh, upgrading, onUpgradeClick, t }: {
  quota: QuotaCardData | null;
  q: QuotaCardSnapshot;
  statusTag: { color: string; text: string };
  loading: boolean;
  onRefresh: () => void;
  upgrading: boolean;
  onUpgradeClick?: () => void;
  t: TFunction;
}) {
  const showMeta = quota?.available !== false;
  return (
    <Space size={SPACING_SM} wrap>
      {showMeta && q.level ? <Tag>{t('overview.quotaTier', { level: q.level })}</Tag> : null}
      {showMeta ? <QuotaStatusTag q={q} tag={statusTag} t={t} /> : null}
      {showMeta && q.can_upgrade && onUpgradeClick ? (
        <Button
          size="small"
          loading={upgrading}
          onClick={onUpgradeClick}
          icon={<ArrowUpOutlined style={{ color: '#16a34a' }} />}
        >
          {t('overview.quotaUpgradeButton', { level: q.next_level ?? '' })}
        </Button>
      ) : null}
      <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={onRefresh}>{t('common.refresh')}</Button>
    </Space>
  );
}

/** 升级动作：二次确认后调用 onUpgrade，并按结果提示、刷新与回填历史。 */
function useUpgradeAction({ q, t, onUpgrade, onRefresh, loadHistory }: {
  q: QuotaCardSnapshot;
  t: TFunction;
  onUpgrade?: () => Promise<QuotaUpgradeResponse>;
  onRefresh: () => void;
  loadHistory: () => Promise<void>;
}) {
  const { message, modal } = App.useApp();
  const [upgrading, setUpgrading] = useState(false);
  const handleUpgrade = useCallback(() => {
    if (!onUpgrade) return;
    const from = q.level ?? '';
    const to = q.next_level ?? '';
    modal.confirm({
      title: t('overview.quotaUpgradeConfirmTitle'),
      content: t('overview.quotaUpgradeConfirmBody', { from, to }),
      onOk: async () => {
        setUpgrading(true);
        try {
          const res = await onUpgrade();
          // APPLIED 表示上游已切档；其余状态视为受理待同步，但都刷新以尽早拿到新等级。
          if (res.status === 'APPLIED') message.success(t('overview.quotaUpgradeSuccess', { level: res.quota?.level ?? to }));
          else message.info(t('overview.quotaUpgradePending'));
          onRefresh();
          void loadHistory();
        } catch (err) {
          message.error(err instanceof Error ? err.message : String(err));
        } finally {
          setUpgrading(false);
        }
      },
    });
  }, [onUpgrade, modal, message, q.level, q.next_level, t, onRefresh, loadHistory]);
  return { upgrading, handleUpgrade };
}

/** 升级历史状态：展开时按需加载，升级成功后也可主动刷新。 */
function useUpgradeHistory(loadUpgradeHistory?: () => Promise<QuotaUpgradeRecord[]>) {
  const { message } = App.useApp();
  const [records, setRecords] = useState<QuotaUpgradeRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const load = useCallback(async () => {
    if (!loadUpgradeHistory) return;
    setLoading(true);
    try {
      setRecords(await loadUpgradeHistory());
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [loadUpgradeHistory, message]);
  return { records, loading, load };
}

/** 历史记录主体：加载中 / 空态 / 表格三态。 */
function UpgradeHistoryList({ records, loading, t }: { records: QuotaUpgradeRecord[]; loading: boolean; t: TFunction }) {
  if (loading) return <Typography.Text type="secondary">{t('common.loading')}</Typography.Text>;
  if (records.length === 0) return <Typography.Text type="secondary">{t('overview.quotaUpgradeHistoryEmpty')}</Typography.Text>;
  const columns: TableColumnsType<QuotaUpgradeRecord> = [
    {
      title: t('overview.quotaUpgradeHistoryColChange'),
      key: 'change',
      render: (_, h) => `${h.from_level} → ${h.to_level}`,
    },
    {
      title: t('overview.quotaUpgradeHistoryColStatus'),
      key: 'status',
      width: 96,
      render: (_, h) => <Tag color={upgradeStatusColor(h.status)}>{upgradeStatusText(h.status, t)}</Tag>,
    },
    {
      title: t('overview.quotaUpgradeHistoryColNote'),
      key: 'note',
      render: (_, h) => h.message ?? '—',
    },
    {
      title: t('overview.quotaUpgradeHistoryColTime'),
      key: 'time',
      width: 180,
      render: (_, h) => formatLocalTime(h.created_at),
    },
  ];
  return (
    <Table
      size="small"
      pagination={false}
      dataSource={records}
      columns={columns}
      rowKey={(h) => `${h.created_at}-${h.from_level}-${h.to_level}`}
    />
  );
}

/** 升级历史折叠面板：展开时才触发加载，避免无谓请求。 */
function UpgradeHistorySection({ records, loading, onOpen, t }: {
  records: QuotaUpgradeRecord[];
  loading: boolean;
  onOpen: () => Promise<void>;
  t: TFunction;
}) {
  return (
    <Collapse
      ghost
      style={{ marginTop: SPACING_SM }}
      onChange={(keys) => { if (keys.length > 0) void onOpen(); }}
      items={[{
        key: 'history',
        label: t('overview.quotaUpgradeHistoryTitle'),
        children: <UpgradeHistoryList records={records} loading={loading} t={t} />,
      }]}
    />
  );
}

/** 可用状态下的额度主体：双窗口 + 规则说明 + 历史折叠。 */
function QuotaContent({ q, isEn, records, historyLoading, onOpenHistory, t }: {
  q: QuotaCardSnapshot;
  isEn: boolean;
  records: QuotaUpgradeRecord[];
  historyLoading: boolean;
  onOpenHistory?: () => Promise<void>;
  t: TFunction;
}) {
  const ruleInfo = t('overview.quotaRuleInfo');
  const schedule = q.work_start && q.work_end ? `${q.work_start}–${q.work_end}` : '08:30–17:30';
  return (
    <>
      <Row gutter={GUTTER_MD} style={{ flex: 1 }}>
        <Col {...COL_HALF}><WindowPanel title={t('overview.window5h')} win={q.five_hour} kind="five_hour" isEn={isEn} /></Col>
        <Col {...COL_HALF}><WindowPanel title={t('overview.window7d')} win={q.seven_day} kind="seven_day" isEn={isEn} /></Col>
      </Row>
      <div style={{ display: 'flex', alignItems: 'flex-start', gap: SPACING_SM, marginTop: SPACING_MD }}>
        <Tooltip title={ruleInfo}>
          <InfoCircleOutlined tabIndex={0} aria-label={ruleInfo} style={{ color: 'var(--ui-text-muted)', fontSize: 12, marginTop: 3, cursor: 'help' }} />
        </Tooltip>
        <Typography.Text type="secondary" style={{ display: 'block', fontSize: FONT_SIZE_SM }}>
          {t('overview.quotaNote', { schedule, time: formatLocalShortTime(q.fetched_at, isEn) })}
        </Typography.Text>
      </div>
      {onOpenHistory ? (
        <UpgradeHistorySection records={records} loading={historyLoading} onOpen={onOpenHistory} t={t} />
      ) : null}
    </>
  );
}

/** 上游额度监控卡片。 */
export function QuotaCard({ quota, loading, onRefresh, onUpgrade, loadUpgradeHistory }: QuotaCardProps) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const q: QuotaCardSnapshot = quota?.quota ?? {};
  const isEn = lang === LANG_EN_US;
  const statusTag = resolveStatusTag(q, t);
  const { records, loading: historyLoading, load: loadHistory } = useUpgradeHistory(loadUpgradeHistory);
  const { upgrading, handleUpgrade } = useUpgradeAction({ q, t, onUpgrade, onRefresh, loadHistory });

  return (
    <Card
      style={{ height: '100%', minHeight: QUOTA_CARD_MIN_HEIGHT, display: 'flex', flexDirection: 'column' }}
      styles={{
        header: { flexWrap: 'wrap', rowGap: SPACING_SM, columnGap: SPACING_MD, borderBottom: 'none', paddingBottom: 0 },
        body: { flex: 1, display: 'flex', flexDirection: 'column' },
      }}
      title={<div style={{ minWidth: 0 }}><div>{t('overview.quotaTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('overview.quotaSub')}</Typography.Text></div>}
      extra={(
        <QuotaCardExtra
          quota={quota}
          q={q}
          statusTag={statusTag}
          loading={loading}
          onRefresh={onRefresh}
          upgrading={upgrading}
          onUpgradeClick={q.can_upgrade && onUpgrade ? handleUpgrade : undefined}
          t={t}
        />
      )}
    >
      {quota && !quota.available ? (
        <QuotaUnavailableAlert quota={quota} t={t} />
      ) : (
        <QuotaContent
          q={q}
          isEn={isEn}
          records={records}
          historyLoading={historyLoading}
          onOpenHistory={loadUpgradeHistory ? loadHistory : undefined}
          t={t}
        />
      )}
    </Card>
  );
}

/** 历史记录状态对应的标签色：仅成功为绿，同步中为蓝，其余按失败处理。 */
function upgradeStatusColor(status: string): string {
  if (status === 'APPLIED') return 'success';
  if (status === 'PENDING_SYNC') return 'processing';
  return 'error';
}

/** 历史记录状态文案复用升级结果的三态键。 */
function upgradeStatusText(status: string, t: TFunction): string {
  if (status === 'APPLIED') return t('overview.quotaUpgradeStatusApplied');
  if (status === 'PENDING_SYNC') return t('overview.quotaUpgradeStatusPending');
  return t('overview.quotaUpgradeStatusFailed');
}

/** 把额度失败原因翻成可执行提示；不展示后端原始报文。 */
function quotaUnavailableText(reason: string | undefined, t: TFunction): string {
  if (reason === 'not_configured') return t('overview.quotaUnavailableNotConfigured');
  if (reason === 'unauthorized') return t('overview.quotaUnavailableUnauthorized');
  return t('overview.quotaUnavailableUpstream');
}
