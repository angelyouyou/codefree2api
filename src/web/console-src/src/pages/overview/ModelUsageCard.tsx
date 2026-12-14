/**
 * 概览页近 24 小时模型用量排行卡片：按模型展示调用次数、占比与进度条。
 */
import { Badge, Card, Empty, Progress, Space, Typography } from 'antd';
import { useTranslation } from 'react-i18next';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { PERCENT_FULL, SPACING_BASE, SPACING_MD, SPACING_XXS } from '@/constants';
import type { ModelUsageItem } from '@/types/api';

const SHARE_COLORS = ['var(--ui-primary)', 'var(--ui-success)', 'var(--ui-warning)', '#8b5cf6'];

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
      )}
    </Card>
  );
}
