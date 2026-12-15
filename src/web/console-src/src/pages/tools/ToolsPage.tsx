/**
 * 接入管理页：模型选择 + 客户端切换 + 一键复制代码 + 双平台安装命令。
 */
import { CopyOutlined } from '@ant-design/icons';
import { App, Button, Card, Col, Row, Segmented, Select, Space, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi, copyToClipboard } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { API_PATHS, FONT_SIZE_SM, SELECT_MIN_WIDTH, SPACING_LG, SPACING_MD, SPACING_XL } from '@/constants';
import type { ModelInfo } from '@/api/generated/models';
import { buildClientSnippet, type ClientKind } from './snippets';

const CLIENT_OPTIONS = [
  { label: 'cURL', value: 'curl' },
  { label: 'Codex', value: 'codex' },
  { label: 'Claude Code', value: 'claude' },
  { label: 'OmO', value: 'omo' },
  { label: 'OpenAI SDK', value: 'openai' },
];
const GUTTER_LG: [number, number] = [SPACING_XL, SPACING_XL];
const COL_HALF = { xs: 24, md: 12 };
const COPY_BUTTON_RESERVE = 88;

/** 一行安装命令 + 右上角复制按钮。 */
function CopyableCommand({ command }: { command: string }) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const handleCopy = async () => {
    const ok = await copyToClipboard(command);
    message[ok ? 'success' : 'warning'](ok ? t('common.copied') : t('common.copyFailed'));
  };
  return (
    <div style={{ position: 'relative', marginTop: SPACING_MD }}>
      <Button size="small" icon={<CopyOutlined />} style={{ position: 'absolute', right: SPACING_MD, top: SPACING_MD, zIndex: 1 }} onClick={() => void handleCopy()}>
        {t('common.copy')}
      </Button>
      <pre className="code-block" style={{ paddingRight: COPY_BUTTON_RESERVE }}>{command}</pre>
    </div>
  );
}

/** 渲染 macOS/Linux 与 Windows 客户端 CLI 安装命令卡片。 */
function InstallCommandsCard({ baseUrl }: { baseUrl: string }) {
  const { t } = useTranslation();
  return (
    <Card title={t('tools.installTitle')}>
      <Row gutter={GUTTER_LG}>
        <Col {...COL_HALF}>
          <Typography.Text strong>{t('tools.macosLinux')}</Typography.Text>
          <CopyableCommand command={`curl -fsSL ${baseUrl}${API_PATHS.SETUP_SH} | bash`} />
        </Col>
        <Col {...COL_HALF}>
          <Typography.Text strong>{t('tools.windows')}</Typography.Text>
          <CopyableCommand command={`irm ${baseUrl}${API_PATHS.SETUP_PS1} | iex`} />
        </Col>
      </Row>
    </Card>
  );
}

/** 接入管理页。 */
export function ToolsPage() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [model, setModel] = useState('');
  const [client, setClient] = useState<ClientKind>('curl');

  useEffect(() => {
    consoleApi.getModels().then((res) => {
      const list = res.data ?? [];
      setModels(list);
      if (list.length > 0 && !model) setModel(list[0].id);
    }).catch(() => {});
  }, [model]);

  const baseUrl = typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:7864';
  const snippet = buildClientSnippet(client, baseUrl, model);
  const handleCopy = async () => {
    const ok = await copyToClipboard(snippet);
    message[ok ? 'success' : 'warning'](ok ? t('common.copied') : t('common.copyFailed'));
  };

  return (
    <Space orientation="vertical" size={SPACING_XL} style={{ width: '100%' }}>
      <Card title={<div><div>{t('tools.title')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('tools.sub')}</Typography.Text></div>}>
        <Space wrap style={{ marginBottom: SPACING_XL }}>
          <Typography.Text>{t('tools.selectModel')}:</Typography.Text>
          <Select showSearch optionFilterProp="value" style={{ minWidth: SELECT_MIN_WIDTH }} value={model || undefined} onChange={setModel} options={models.map((m) => ({ value: m.id, label: <ModelBadge modelId={m.id} /> }))} />
          <Typography.Text type="secondary">{t('tools.endpointLabel')}: <code className="mono">{baseUrl}{API_PATHS.V1_BASE}</code></Typography.Text>
        </Space>
        <div style={{ marginBottom: SPACING_LG }}><Segmented value={client} onChange={(v) => setClient(v as ClientKind)} options={CLIENT_OPTIONS} /></div>
        <div style={{ position: 'relative' }}>
          <Button size="small" icon={<CopyOutlined />} style={{ position: 'absolute', right: SPACING_MD, top: SPACING_MD, zIndex: 1 }} onClick={() => void handleCopy()}>{t('common.copy')}</Button>
          <pre className="code-block">{snippet}</pre>
        </div>
      </Card>
      <InstallCommandsCard baseUrl={baseUrl} />
    </Space>
  );
}
