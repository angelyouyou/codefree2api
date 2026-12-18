/**
 * 上游额度卡片组件：对齐 /console/api/quota（available + quota.five_hour / seven_day）真实结构。
 *
 * 展示方式：进度条表示已用比例，同时给出已用/剩余百分比，避免把长条误读成剩余量；
 * 整体状态收敛成
 * 非工作时间 / 工作时段 / 额度用尽 / 状态异常四态；状态异常时优先展示上次成功记录，
 * 没有历史就不伪造数值。
 */
import { ArrowUpOutlined, InfoCircleOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Collapse, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { TableColumnsType } from 'antd';
import type { TFunction } from 'i18next';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { FONT_SIZE_SM, LANG_EN_US, PERCENT_FULL, SPACING_LG, SPACING_MD, SPACING_SM, SPACING_XL } from '@/constants';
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
type QuotaState = 'offhours' | 'active' | 'exhausted' | 'degraded';

const QUOTA_CARD_MIN_HEIGHT = 300;
const BAR_HEIGHT = 7;
const REMAINING_WARN_PCT = 25;

/** 剩余比例低于告警线时进度条转橙，耗尽转红。 */
function remainingBarColor(pct: number): string {
  if (pct <= 0) return 'var(--ui-error)';
  if (pct < REMAINING_WARN_PCT) return 'var(--ui-warning)';
  return 'var(--ui-primary)';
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

/** 把整体额度收敛成方案 A 的四态。 */
function resolveQuotaState(q: QuotaCardSnapshot): QuotaState {
  if (q.status === 'DEGRADED') return 'degraded';
  if (q.reason === 'OUTSIDE_WORK_TIME') return 'offhours';
  if (isQuotaExhausted(q)) return 'exhausted';
  return 'active';
}

/** 解析额度整体状态标签。 */
function resolveStatusTag(q: QuotaCardSnapshot, t: TFunction) {
  if (q.reason === 'OUTSIDE_WORK_TIME') return { color: 'orange', text: t('overview.quotaStatusOffHours') };
  if (q.status === 'DEGRADED') return { color: 'orange', text: t('overview.quotaStatusDegraded') };
  if (q.status === 'BYPASSED') return { color: 'orange', text: t('overview.quotaStatusUnlimited') };
  if (isQuotaExhausted(q)) return { color: 'red', text: t('overview.quotaStatusExhausted') };
  return { color: 'blue', text: t('overview.quotaStatusActive') };
}

/** 尚未开始计时的窗口提示。 */
function idleHint(kind: WindowKind, t: TFunction): string {
  return kind === 'five_hour' ? t('overview.quotaFiveHourIdleHint') : t('overview.quotaWeeklyIdleHint');
}

/** 有真实窗口数据时的行文案：用尽优先，其次是已用/剩余百分比与恢复时刻。 */
function activeWindowLine(
  w: Partial<QuotaWindow>,
  usedPct: number,
  remainingPct: number,
  kind: WindowKind,
  isEn: boolean,
  t: TFunction,
): string {
  if (isWindowExhausted(w)) {
    return w.reset_at
      ? t('overview.quotaExhaustedHint', { reset: formatLocalShortTime(w.reset_at, isEn) })
      : t('overview.quotaExhaustedNoResetHint');
  }
  if (w.status !== 'ACTIVE' && w.status !== 'EXHAUSTED') return idleHint(kind, t);
  return w.reset_at
    ? t('overview.quotaRowUsageReset', {
      used: usedPct,
      pct: remainingPct,
      reset: formatLocalShortTime(w.reset_at, isEn),
    })
    : t('overview.quotaRowUsage', { used: usedPct, pct: remainingPct });
}

/** 单窗口展示模型：集中处理“降级回填 / 从未获取”两种缺数据路径。 */
function windowView(win: Partial<QuotaWindow> | undefined, kind: WindowKind, q: QuotaCardSnapshot, isEn: boolean, t: TFunction) {
  const w = win ?? {};
  const hasData = Boolean(w.status);
  const usedPct = hasData
    ? Math.max(0, Math.min(PERCENT_FULL, Math.round(w.usage_percent ?? 0)))
    : 0;
  const remainingPct = hasData ? PERCENT_FULL - usedPct : 0;
  const remaining = hasData && typeof w.used === 'number' && typeof w.limit === 'number'
    ? Math.max(0, w.limit - w.used)
    : undefined;
  let line: string;
  if (!hasData) {
    line = t('overview.quotaRowUnavailable');
  } else if (q.stale) {
    line = q.data_at
      ? t('overview.quotaRowStale', { time: formatLocalShortTime(q.data_at, isEn) })
      : t('overview.quotaRowUnavailable');
  } else {
    line = activeWindowLine(w, usedPct, remainingPct, kind, isEn, t);
  }
  return { w, hasData, usedPct, remainingPct, remaining, line };
}

/** 单个额度窗口行：标题 + 状态行 + 已用进度条 + 剩余量。 */
function WindowRow({ title, win, kind, q, isEn }: {
  title: string;
  win?: Partial<QuotaWindow>;
  kind: WindowKind;
  q: QuotaCardSnapshot;
  isEn: boolean;
}) {
  const { t } = useTranslation();
  const { w, hasData, usedPct, remainingPct, remaining, line } = windowView(win, kind, q, isEn, t);
  const info = kind === 'five_hour' ? t('overview.quotaFiveHourInfo') : t('overview.quotaWeeklyInfo');
  const amount = hasData && remaining !== undefined && typeof w.limit === 'number'
    ? t('overview.quotaRemainingAmount', {
      amount: formatQuotaTokens(remaining, isEn),
      limit: formatQuotaTokens(w.limit, isEn),
    })
    : null;

  return (
    <div style={{
      padding: kind === 'five_hour' ? `0 0 ${SPACING_LG}px` : `${SPACING_LG}px 0`,
      borderTop: kind === 'five_hour' ? 'none' : '1px solid var(--ui-border-light)',
    }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: SPACING_LG, minHeight: 24 }}>
        <div style={{ display: 'inline-flex', alignItems: 'center', gap: SPACING_SM }}>
          <Typography.Text strong style={{ fontSize: 13 }}>{title}</Typography.Text>
          <Tooltip title={info}>
            <InfoCircleOutlined tabIndex={0} aria-label={info} style={{ color: 'var(--ui-text-muted)', fontSize: 13, cursor: 'help' }} />
          </Tooltip>
        </div>
        {isWindowExhausted(w) ? <Tag color="error">{t('overview.quotaWindowExhausted')}</Tag> : null}
      </div>
      <div style={{ marginTop: 3, color: 'var(--ui-text-secondary)', fontSize: 12.5 }}>{line}</div>
      {hasData ? (
        <div
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={PERCENT_FULL}
          aria-valuenow={usedPct}
          style={{ height: BAR_HEIGHT, borderRadius: 999, background: 'var(--ui-bg-subtle)', overflow: 'hidden', margin: `${SPACING_MD}px 0 ${SPACING_SM}px` }}
        >
          <span style={{ display: 'block', height: '100%', width: `${usedPct}%`, borderRadius: 'inherit', background: remainingBarColor(remainingPct), transition: 'width 260ms ease, background 260ms ease' }} />
        </div>
      ) : null}
      {amount ? (
        <div className="mono" style={{ color: 'var(--ui-text-muted)', fontSize: 11.5, whiteSpace: 'nowrap' }}>{amount}</div>
      ) : null}
    </div>
  );
}

/** 规则/状态横幅：把“为什么没有数值”或“当前是否受限”集中说明一次。 */
function QuotaBanner({ q, state, t }: { q: QuotaCardSnapshot; state: QuotaState; t: TFunction }) {
  const schedule = q.work_start && q.work_end ? `${q.work_start}–${q.work_end}` : '08:30–17:30';
  if (state === 'degraded') {
    const hasHistory = Boolean(q.data_at);
    return (
      <Alert
        type="warning"
        showIcon
        title={t('overview.quotaBannerDegradedTitle')}
        description={t(hasHistory ? 'overview.quotaBannerDegradedDetail' : 'overview.quotaBannerDegradedNoHistory')}
      />
    );
  }
  if (state === 'exhausted') {
    return (
      <Alert
        type="error"
        showIcon
        title={t('overview.quotaBannerExhaustedTitle')}
        description={t('overview.quotaBannerRecover', { schedule })}
      />
    );
  }
  if (state === 'offhours') {
    return (
      <Alert
        type="warning"
        showIcon
        title={t('overview.quotaBannerOffhoursTitle')}
        description={t('overview.quotaBannerRecover', { schedule })}
      />
    );
  }
  return (
    <Alert
      type="info"
      showIcon
      title={t('overview.quotaBannerActive', { schedule })}
    />
  );
}

/** 卡片页脚：当前等级与数据更新时间。 */
function QuotaFooter({ q, isEn, t }: { q: QuotaCardSnapshot; isEn: boolean; t: TFunction }) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: SPACING_LG, flexWrap: 'wrap', borderTop: '1px solid var(--ui-border-light)', marginTop: SPACING_XL, paddingTop: SPACING_LG }}>
      <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
        {t('overview.quotaFootLevel', { level: q.level ?? '—' })}
      </Typography.Text>
      <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
        {t('overview.quotaFootUpdated', { time: formatLocalShortTime(q.fetched_at, isEn) })}
      </Typography.Text>
    </div>
  );
}

/** 状态标签：非工作时间与状态异常附 info 图标，说明放在 hover 提示里。 */
function QuotaStatusTag({ q, tag, t }: { q: QuotaCardSnapshot; tag: { color: string; text: string }; t: TFunction }) {
  const hint = q.reason === 'OUTSIDE_WORK_TIME'
    ? t('overview.quotaOutsideWorkHint')
    : q.status === 'DEGRADED' ? t('overview.quotaDegradedHint') : '';
  if (!hint) return <Tag color={tag.color}>{tag.text}</Tag>;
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

/** 卡片右上角：状态标签、升级入口与刷新。 */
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

/** 可用状态下的额度主体：双窗口 + 状态横幅 + 页脚 + 历史折叠。 */
function QuotaContent({ q, isEn, records, historyLoading, onOpenHistory, t }: {
  q: QuotaCardSnapshot;
  isEn: boolean;
  records: QuotaUpgradeRecord[];
  historyLoading: boolean;
  onOpenHistory?: () => Promise<void>;
  t: TFunction;
}) {
  const state = resolveQuotaState(q);
  return (
    <>
      <WindowRow title={t('overview.window5h')} win={q.five_hour} kind="five_hour" q={q} isEn={isEn} />
      <WindowRow title={t('overview.window7d')} win={q.seven_day} kind="seven_day" q={q} isEn={isEn} />
      <div style={{ marginTop: SPACING_SM }}>
        <QuotaBanner q={q} state={state} t={t} />
      </div>
      <QuotaFooter q={q} isEn={isEn} t={t} />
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
