/**
 * 概览页近 24 小时模型用量排行卡片：按模型展示调用次数、占比与进度条。
 */
import { Badge, Card, Empty, Progress, Space, Tooltip, Typography } from 'antd';
import { useTranslation } from 'react-i18next';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { PERCENT_FULL, SPACING_BASE, SPACING_MD, SPACING_SM, SPACING_XXS } from '@/constants';
import type { ModelUsageItem } from '@/api/generated/models';
import { formatInt } from '@/utils/format';

const SHARE_COLORS = ['var(--ui-primary)', 'var(--ui-success)', 'var(--ui-warning)', '#8b5cf6'];
const TOKEN_UNITS = { K: 1_000, M: 1_000_000, B: 1_000_000_000 } as const;

/** 卡片右侧空间有限，用量用紧凑单位展示；精确值放进 Tooltip。 */
function formatCompactTokens(value: number): string {
  if (value >= TOKEN_UNITS.B) return `${(value / TOKEN_UNITS.B).toFixed(1)}B`;
  if (value >= TOKEN_UNITS.M) return `${(value / TOKEN_UNITS.M).toFixed(1)}M`;
  if (value >= TOKEN_UNITS.K) return `${(value / TOKEN_UNITS.K).toFixed(1)}K`;
  return String(value);
}

/** 渲染近 24 小时模型用量排行卡片。 */
export function ModelUsageCard({ usage }: { usage: ModelUsageItem[] }) {
  const { t } = useTranslation();
  const total = usage.reduce((acc, u) => acc + (u.count || 0), 0);

  return (
    <Card style={{ height: '100%' }} title={t('overview.usageTitle')} extra={<Typography.Text type="secondary">{t('overview.usageSub')}</Typography.Text>}>
      {usage.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('overview.noUsage')} />
      ) : (
        <Space orientation="vertical" style={{ width: '100%' }} size={SPACING_BASE}>
            {usage.map((u, idx) => {
              const pct = total > 0 ? Math.round((u.count / total) * PERCENT_FULL) : 0;
              const share = total > 0 ? ((u.count / total) * PERCENT_FULL).toFixed(1) : '0.0';
              const tokens = (u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0);
              return (
                <div key={u.model}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: SPACING_SM, marginBottom: SPACING_XXS }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: SPACING_MD, flex: 1, minWidth: 0 }}>
                      <Badge count={idx + 1} color={SHARE_COLORS[idx % SHARE_COLORS.length]} />
                      <span style={{ display: 'flex', flex: 1, minWidth: 0 }}><ModelBadge modelId={u.model} className="mono" /></span>
                    </div>
                    <div style={{ flexShrink: 0, textAlign: 'right', whiteSpace: 'nowrap' }}>
                      <Typography.Text strong className="mono" style={{ display: 'block' }}>{`${u.count} (${share}%)`}</Typography.Text>
                      {tokens > 0 && (
                        <Tooltip title={t('overview.usageTokens', { count: formatInt(tokens) })}>
                          <Typography.Text type="secondary" className="mono" style={{ fontSize: 12 }}>{t('overview.usageTokens', { count: formatCompactTokens(tokens) })}</Typography.Text>
                        </Tooltip>
                      )}
                    </div>
                  </div>
                  <Progress percent={pct} showInfo={false} size="small" strokeColor={SHARE_COLORS[idx % SHARE_COLORS.length]} />
                </div>
              );
            })}
        </Space>
      )}
    </Card>
  );
}
