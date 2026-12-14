/**
 * 系统设置页：桌面端监听端口配置（自动 / 固定）、目标地址实时预览与保存后热切换探活跳转。
 */
import { LoadingOutlined, SaveOutlined } from '@ant-design/icons';
import { App, Button, Card, Col, InputNumber, Radio, Row, Space, Tag, Typography, Alert } from 'antd';
import type { TFunction } from 'i18next';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import {
  DEFAULT_PORT,
  FONT_SIZE_SM,
  MAX_PORT,
  MIN_PORT,
  PORT_INPUT_WIDTH,
  PORT_PROBE_INTERVAL_MS,
  PORT_PROBE_MAX_ATTEMPTS,
  SPACING_LG,
  SPACING_MD,
  SPACING_XL,
  SWITCH_REDIRECT_DELAY_MS,
  SWITCH_TOAST_DURATION_SEC,
} from '@/constants';

interface NoticeState {
  type: 'info' | 'success' | 'warning' | 'error';
  text: string;
  link?: string;
}

const GUTTER_MD: [number, number] = [SPACING_LG, SPACING_LG];
const COL_HALF = { xs: 24, sm: 12 };

/** 轮询检测切换后的新端口是否就绪。 */
async function probeNewOrigin(nextOrigin: string): Promise<boolean> {
  for (let i = 0; i < PORT_PROBE_MAX_ATTEMPTS; i += 1) {
    try {
      await fetch(`${nextOrigin}/healthz`, { mode: 'no-cors', cache: 'no-store' });
      return true;
    } catch {
      await new Promise((r) => setTimeout(r, PORT_PROBE_INTERVAL_MS));
    }
  }
  return false;
}

interface PortModeCardsProps {
  portMode: 'auto' | 'fixed';
  port: number;
  configurable: boolean;
  onChange: (mode: 'auto' | 'fixed') => void;
  onPortChange: (port: number) => void;
}

/** 端口模式选择卡片（自动挑选 / 手动固定并内嵌端口输入框）。 */
function PortModeCards({ portMode, port, configurable, onChange, onPortChange }: PortModeCardsProps) {
  const { t } = useTranslation();
  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: SPACING_MD }}>{t('settings.portMode')}</Typography.Text>
      <Radio.Group value={portMode} disabled={!configurable} onChange={(e) => onChange(e.target.value as 'auto' | 'fixed')} style={{ width: '100%' }}>
        <Row gutter={GUTTER_MD}>
          {(['auto', 'fixed'] as const).map((mode) => (
            <Col {...COL_HALF} key={mode}>
              <Card
                size="small"
                style={{ cursor: 'pointer', height: '100%', borderColor: portMode === mode ? 'var(--ui-primary)' : undefined }}
                onClick={() => configurable && onChange(mode)}
              >
                <Radio value={mode}>{t(mode === 'auto' ? 'settings.modeAuto' : 'settings.modeFixed')}</Radio>
                <Typography.Text type="secondary" style={{ display: 'block', marginTop: 4, fontSize: FONT_SIZE_SM }}>
                  {t(mode === 'auto' ? 'settings.modeAutoDesc' : 'settings.modeFixedDesc')}
                </Typography.Text>
                {mode === 'fixed' && portMode === 'fixed' && (
                  <Space size={SPACING_MD} align="center" wrap style={{ marginTop: SPACING_MD }} onClick={(e) => e.stopPropagation()}>
                    <Typography.Text strong>{t('settings.portLabel')}:</Typography.Text>
                    <InputNumber controls={false} min={MIN_PORT} max={MAX_PORT} value={port} disabled={!configurable} onChange={(v) => onPortChange(v ?? DEFAULT_PORT)} style={{ width: PORT_INPUT_WIDTH }} />
                  </Space>
                )}
              </Card>
            </Col>
          ))}
        </Row>
      </Radio.Group>
    </div>
  );
}

/** 从 host:port 字符串中解析监听端口号。 */
function parsePortFromListenAddr(listenAddr?: string): number {
  if (!listenAddr) return 0;
  const idx = listenAddr.lastIndexOf(':');
  if (idx < 0) return 0;
  const n = Number(listenAddr.slice(idx + 1));
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/** 执行端口切换探活并在就绪后平滑跳转至新控制台地址。 */
async function performPortSwitch(
  nextAddr: string,
  setNotice: (n: NoticeState | null) => void,
  message: ReturnType<typeof App.useApp>['message'],
  t: TFunction,
) {
  const nextOrigin = `${window.location.protocol}//${nextAddr}`;
  const nextUrl = `${nextOrigin}/console/#settings`;
  setNotice({ type: 'info', text: t('settings.switching'), link: nextUrl });
  message.loading({ content: t('settings.switching'), duration: 0, key: 'port-switch' });
  const ready = await probeNewOrigin(nextOrigin);
  message.destroy('port-switch');
  if (!ready) {
    setNotice({ type: 'warning', text: t('settings.switchTimeout'), link: nextUrl });
    return void message.warning({ content: t('settings.switchTimeout'), duration: SWITCH_TOAST_DURATION_SEC });
  }
  const okMsg = t('settings.switchedRedirecting', { addr: nextAddr });
  setNotice({ type: 'success', text: okMsg, link: nextUrl });
  message.success({ content: okMsg, duration: SWITCH_TOAST_DURATION_SEC });
  await new Promise((r) => setTimeout(r, SWITCH_REDIRECT_DELAY_MS));
  window.location.replace(nextUrl);
}

/** 管理监听端口配置读取、保存与切换过渡提示状态。 */
function useSettingsState() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [portMode, setPortMode] = useState<'auto' | 'fixed'>('fixed');
  const [port, setPort] = useState<number>(DEFAULT_PORT);
  const [activePort, setActivePort] = useState<number>(DEFAULT_PORT);
  const [configurable, setConfigurable] = useState<boolean>(true);
  const [saving, setSaving] = useState<boolean>(false);
  const [notice, setNotice] = useState<NoticeState | null>(null);

  useEffect(() => {
    consoleApi.getSettings().then((res) => {
      setPortMode(res.port_mode ?? 'fixed');
      setPort(res.port || DEFAULT_PORT);
      setActivePort(parsePortFromListenAddr(res.listen_addr) || Number(window.location.port) || DEFAULT_PORT);
      setConfigurable(res.configurable !== false);
    }).catch((err: Error) => message.error(err.message));
  }, [message]);

  const handleSave = async () => {
    setSaving(true);
    setNotice(null);
    try {
      const res = await consoleApi.saveSettings(portMode, port);
      const nextPort = parsePortFromListenAddr(res.listen_addr) || res.port;
      const nextAddr = `${window.location.hostname}:${nextPort || activePort}`;
      if (!res.switched || !nextPort || nextPort === activePort) {
        const msg = t('settings.savedNoSwitch', { addr: `${window.location.hostname}:${activePort}` });
        setNotice({ type: 'success', text: msg });
        return void message.success({ content: msg, duration: SWITCH_TOAST_DURATION_SEC });
      }
      await performPortSwitch(nextAddr, setNotice, message, t);
    } catch (err) {
      const errMsg = (err as Error).message;
      setNotice({ type: 'error', text: errMsg });
      message.error({ content: errMsg, duration: SWITCH_TOAST_DURATION_SEC });
    } finally {
      setSaving(false);
    }
  };

  return { portMode, setPortMode, port, setPort, activePort, configurable, saving, notice, handleSave };
}

/** 系统设置页。 */
export function SettingsPage() {
  const { t } = useTranslation();
  const { portMode, setPortMode, port, setPort, activePort, configurable, saving, notice, handleSave } = useSettingsState();

  const previewPort = portMode === 'fixed' ? port : activePort;
  return (
    <Card title={<div><div>{t('settings.title')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('settings.sub')}</Typography.Text></div>}>
      <Space orientation="vertical" size={SPACING_XL} style={{ width: '100%' }}>
        <div style={{ padding: '10px 14px', borderRadius: 'var(--ui-radius-md)', border: '1px solid var(--ui-border)', background: 'var(--ui-bg-subtle)', display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: SPACING_MD }}>
          <Space><Tag color="success">{t('settings.currentPort')}</Tag><Typography.Text strong className="mono">127.0.0.1:{activePort}</Typography.Text></Space>
          <Typography.Text type="secondary">{t('settings.defaultHint')}</Typography.Text>
        </div>
        <PortModeCards portMode={portMode} port={port} configurable={configurable} onChange={setPortMode} onPortChange={setPort} />
        <Typography.Text type="secondary">{t('settings.targetPreview')}: <code className="mono">{`http://127.0.0.1:${previewPort}/console/#settings`}</code></Typography.Text>
        {notice && (
          <Alert
            showIcon
            type={notice.type}
            icon={notice.type === 'info' ? <LoadingOutlined /> : undefined}
            title={notice.text}
            description={notice.link ? <a href={notice.link}>{notice.link}</a> : undefined}
          />
        )}
        <Button type="primary" icon={<SaveOutlined />} loading={saving} disabled={!configurable} onClick={() => void handleSave()}>{t('settings.saveSwitch')}</Button>
      </Space>
    </Card>
  );
}
