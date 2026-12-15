/**
 * 模型别名编辑卡片：支持新增、删除、AutoComplete 目标模型补全与保存。
 */
import { DeleteOutlined, PlusOutlined, SaveOutlined } from '@ant-design/icons';
import { App, AutoComplete, Button, Card, Empty, Input, Space, Table, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { COLUMN_WIDTH_ACTION, COLUMN_WIDTH_INDEX, FONT_SIZE_SM } from '@/constants';

/** 模型别名表格单行编辑项。 */
export interface AliasRow {
  key: string;
  alias: string;
  target: string;
}

/** 构造别名编辑表格列定义。 */
function buildAliasColumns(
  t: (k: string) => string,
  supportedModels: string[],
  onUpdate: (key: string, field: 'alias' | 'target', value: string) => void,
  onRemove: (key: string) => void,
): ColumnsType<AliasRow> {
  return [
    { title: t('common.index'), width: COLUMN_WIDTH_INDEX, align: 'center', render: (_v, _r, idx) => idx + 1 },
    {
      title: t('models.aliasName'),
      dataIndex: 'alias',
      render: (_v, row) => <Input value={row.alias} onChange={(e) => onUpdate(row.key, 'alias', e.target.value)} placeholder="gpt-4o" />,
    },
    {
      title: t('models.targetModel'),
      dataIndex: 'target',
      render: (_v, row) => <AutoComplete style={{ width: '100%' }} value={row.target} options={supportedModels.map((id) => ({ value: id, label: <ModelBadge modelId={id} /> }))} onChange={(val) => onUpdate(row.key, 'target', val)} />,
    },
    {
      title: t('models.aliasConfigStatus'),
      width: 100,
      align: 'center',
      render: (_v, row) => {
        const complete = Boolean(row.alias.trim() && row.target.trim());
        return <Tag color={complete ? 'success' : 'warning'}>{t(complete ? 'models.aliasConfigured' : 'models.aliasIncomplete')}</Tag>;
      },
    },
    {
      title: t('common.actions'),
      width: COLUMN_WIDTH_ACTION,
      render: (_v, row) => <Button size="small" type="text" danger icon={<DeleteOutlined />} onClick={() => onRemove(row.key)} />,
    },
  ];
}

/** 管理别名列表加载、增删改与保存请求。 */
function useAliasEditorState() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [rows, setRows] = useState<AliasRow[]>([]);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    consoleApi.getAliases().then((res) => {
      setRows(Object.entries(res.aliases ?? {}).map(([alias, target], idx) => ({ key: `row-${idx}-${alias}`, alias, target })));
    }).catch(() => {});
  }, []);

  const updateRow = (key: string, field: 'alias' | 'target', value: string) => {
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, [field]: value } : r)));
  };
  const handleSave = async () => {
    const map = Object.fromEntries(rows.filter((r) => r.alias.trim() && r.target.trim()).map((r) => [r.alias.trim(), r.target.trim()]));
    setSaving(true);
    try {
      await consoleApi.saveAliases(map);
      message.success(t('models.aliasSaved'));
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSaving(false);
    }
  };
  return { rows, setRows, saving, updateRow, handleSave };
}

/** 别名配置可编辑表格。 */
export function AliasEditorCard({ supportedModels }: { supportedModels: string[] }) {
  const { t } = useTranslation();
  const { rows, setRows, saving, updateRow, handleSave } = useAliasEditorState();
  const columns = buildAliasColumns(t, supportedModels, updateRow, (key) => setRows((p) => p.filter((r) => r.key !== key)));
  const addRow = () => setRows((p) => [...p, { key: `new-${Date.now()}`, alias: '', target: '' }]);
  const extra = (
    <Space size={12} wrap>
      <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('models.aliasesCount', { count: rows.length })}</Typography.Text>
      <Button icon={<PlusOutlined />} onClick={addRow}>{t('models.addAlias')}</Button>
      <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={() => void handleSave()}>{t('common.save')}</Button>
    </Space>
  );
  const emptyPanel = (
    <div className="empty-panel">
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={<div><div>{t('models.aliasesEmpty')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('models.aliasesEmptyHint')}</Typography.Text></div>}
      >
        <Button icon={<PlusOutlined />} onClick={addRow}>{t('models.addAlias')}</Button>
      </Empty>
    </div>
  );

  return (
    <Card title={<div><div>{t('models.aliasesTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('models.aliasesSub')}</Typography.Text></div>} extra={extra}>
      {rows.length === 0 ? emptyPanel : <Table<AliasRow> rowKey="key" size="small" pagination={false} dataSource={rows} columns={columns} />}
    </Card>
  );
}
