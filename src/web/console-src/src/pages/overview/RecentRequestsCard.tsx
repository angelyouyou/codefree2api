/**
 * 概览页最近请求列表卡片：展示最近 5 条网关响应记录并支持直达详情弹窗。
 */
import { EyeOutlined } from '@ant-design/icons';
import { Button, Card, Empty, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { ModelBadge } from '@/components/ModelVendorIcon';
import type { ResponseItem } from '@/types/api';
import { resolveResponseStatusMeta } from '@/utils/format';

const WIDTH_INDEX = 48;
const WIDTH_STATUS = 76;
const WIDTH_RESP_ID = 184;
const WIDTH_ACTION = 56;

/** 构造最近请求表格列定义。 */
function buildRecentColumns(t: TFunction, onSelect: (id: string) => void): ColumnsType<ResponseItem> {
  return [
    { title: t('common.index'), width: WIDTH_INDEX, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('common.status'),
      dataIndex: 'status',
      width: WIDTH_STATUS,
      render: (s: string) => {
        const meta = resolveResponseStatusMeta(s);
        return <Tag color={meta.color}>{t(meta.labelKey)}</Tag>;
      },
    },
    {
      title: t('history.id'),
      dataIndex: 'id',
      width: WIDTH_RESP_ID,
      ellipsis: { showTitle: false },
      render: (id: string) => <Tooltip title={id}><Typography.Text className="mono">{id}</Typography.Text></Tooltip>,
    },
    {
      title: t('history.model'),
      dataIndex: 'model',
      ellipsis: { showTitle: false },
      render: (m: string) => <Tooltip title={m}><span style={{ display: 'inline-flex', maxWidth: '100%', minWidth: 0 }}><ModelBadge modelId={m} /></span></Tooltip>,
    },
    {
      title: t('common.actions'),
      width: WIDTH_ACTION,
      align: 'center',
      render: (_v, row) => (
        <Tooltip title={t('common.detail')}>
          <Button
            size="small"
            type="link"
            icon={<EyeOutlined />}
            aria-label={t('common.detail')}
            style={{ paddingInline: 0 }}
            onClick={() => onSelect(row.id)}
          />
        </Tooltip>
      ),
    },
  ];
}

/** 渲染本机最近请求列表卡片。 */
export function RecentRequestsCard({ recent, onSelect }: { recent: ResponseItem[]; onSelect: (id: string) => void }) {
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
        />
      )}
    </Card>
  );
}
