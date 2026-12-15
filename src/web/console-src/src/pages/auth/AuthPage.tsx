/**
 * 授权管理页：展示 OAuth 状态、流程 Steps、浏览器一键登录轮询与手动回调 URL 提交。
 */
import { CheckCircleFilled, LoginOutlined, LogoutOutlined, SendOutlined } from '@ant-design/icons';
import { App, Button, Card, Descriptions, Input, Space, Steps, Tag, Typography, type DescriptionsProps } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { AUTH_POLL_MS, SPACING_XL } from '@/constants';
import type { HealthzResponse } from '@/api/generated/models';
import { formatLocalTime, resolveAuthModeLabelKey, resolveAuthStatusMeta } from '@/utils/format';

interface AuthPageProps {
  healthz: Partial<HealthzResponse> | null;
  onRefreshHealthz: () => void;
}

const AUTH_STEP_COUNT = 3;
const DESCR_COLUMNS = { xs: 1, sm: 2 };

/** 格式化当前账号展示文案（优先展示脱敏账号并附带脱敏 ID）。 */
function formatAccountDisplay(h: Partial<HealthzResponse> | null): string {
  if (h?.auth_account && h?.auth_user_id) return `${h.auth_account} (${h.auth_user_id})`;
  return h?.auth_account || h?.auth_user_id || '—';
}

/** 构造授权状态描述列表项。 */
function buildAuthDescriptions(healthz: Partial<HealthzResponse> | null, t: (k: string) => string): DescriptionsProps['items'] {
  const meta = resolveAuthStatusMeta(healthz?.auth_status);
  return [
    {
      key: 'status',
      label: t('auth.statusLabel'),
      children: <Tag color={meta.color}>{t(meta.labelKey)}</Tag>,
    },
    { key: 'mode', label: t('auth.modeLabel'), children: t(resolveAuthModeLabelKey(healthz?.auth_mode)) },
    { key: 'expire', label: t('auth.expireLabel'), children: <span className="mono">{formatLocalTime(healthz?.auth_expires_at)}</span> },
    { key: 'account', label: t('auth.accountLabel'), children: <span className="mono">{formatAccountDisplay(healthz)}</span> },
  ];
}

/** 手动粘贴回调 URL 卡片（用于远程或无浏览器环境）。 */
function ManualCallbackCard({ activeState, onSuccess }: { activeState: string; onSuccess: () => void }) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [callbackUrl, setCallbackUrl] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const handleComplete = async () => {
    if (!callbackUrl.trim()) return;
    setSubmitting(true);
    try {
      await consoleApi.completeAuth(activeState, callbackUrl.trim());
      setCallbackUrl('');
      message.success(t('auth.loginSuccess'));
      onSuccess();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Card title={t('auth.callbackLabel')}>
      <Space.Compact style={{ width: '100%' }}>
        <Input value={callbackUrl} onChange={(e) => setCallbackUrl(e.target.value)} placeholder={t('auth.callbackPlaceholder')} />
        <Button type="primary" icon={<SendOutlined />} loading={submitting} disabled={!callbackUrl.trim()} onClick={() => void handleComplete()}>
          {t('auth.submitCallback')}
        </Button>
      </Space.Compact>
    </Card>
  );
}

/** 轮询 OAuth 浏览器授权状态并同步刷新健康检查。 */
function useAuthPolling(onRefreshHealthz: () => void) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [starting, setStarting] = useState(false);
  const [polling, setPolling] = useState(false);
  const [activeState, setActiveState] = useState('');
  const timerRef = useRef<number | null>(null);

  const stopPolling = () => {
    if (timerRef.current !== null) window.clearInterval(timerRef.current);
    timerRef.current = null;
    setPolling(false);
  };
  useEffect(() => () => stopPolling(), []);

  const pollOnce = async (state: string) => {
    const st = await consoleApi.getAuthStatus(state);
    if (st.completed) {
      stopPolling();
      message.success(t('auth.loginSuccess'));
      onRefreshHealthz();
    }
  };

  const handleStart = async () => {
    setStarting(true);
    try {
      const res = await consoleApi.startAuth();
      setActiveState(res.state);
      if (res.authorization_url) window.open(res.authorization_url, '_blank', 'noopener,noreferrer');
      setPolling(true);
      timerRef.current = window.setInterval(() => void pollOnce(res.state).catch(stopPolling), AUTH_POLL_MS);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setStarting(false);
    }
  };

  return { starting, polling, activeState, setActiveState, stopPolling, handleStart };
}

/** 授权管理页。 */
export function AuthPage({ healthz, onRefreshHealthz }: AuthPageProps) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const { starting, polling, activeState, setActiveState, stopPolling, handleStart } = useAuthPolling(onRefreshHealthz);
  const handleLogout = async () => {
    try {
      await consoleApi.logoutAuth();
      stopPolling();
      setActiveState('');
      message.success(t('common.saveSuccess'));
      onRefreshHealthz();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const authed = healthz?.auth_status === 'authorized';
  const stepTitles = [t('auth.step1'), t('auth.step2'), t('auth.step3')];
  // 已授权时三步全部完成：步数越过末位让「授权生效」也显示勾，并统一用成功色，
  // 避免它停在蓝色序号上被误读成"还没走完"。
  const stepItems = stepTitles.map((title) => (authed ? { title, icon: <CheckCircleFilled style={{ color: 'var(--ui-success)' }} /> } : { title }));
  return (
    <Space orientation="vertical" size={SPACING_XL} style={{ width: '100%' }}>
      <Card title={t('auth.title')} extra={<Typography.Text type="secondary">{t('auth.sub')}</Typography.Text>}>
        <Descriptions bordered size="small" column={DESCR_COLUMNS} items={buildAuthDescriptions(healthz, t)} />
        <Steps style={{ margin: '20px 0' }} current={authed ? AUTH_STEP_COUNT : polling ? 1 : 0} items={stepItems} />
        <Space wrap>
          <Button type={authed ? 'default' : 'primary'} icon={<LoginOutlined />} loading={starting} onClick={() => void handleStart()}>
            {polling ? t('auth.polling') : authed ? t('auth.relogin') : t('auth.startLogin')}
          </Button>
          {authed && <Button danger icon={<LogoutOutlined />} onClick={() => void handleLogout()}>{t('auth.logout')}</Button>}
        </Space>
      </Card>
      <ManualCallbackCard activeState={activeState} onSuccess={() => { stopPolling(); onRefreshHealthz(); }} />
    </Space>
  );
}
