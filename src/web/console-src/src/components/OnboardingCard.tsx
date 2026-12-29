/**
 * 概览页首次使用引导卡：完成授权、接入客户端、发送第一条测试消息；完成或跳过后不再显示。
 */
import { Button, Card, Space, Steps, Typography } from 'antd';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ROUTE_HASHES, SPACING_MD, SPACING_SM } from '@/constants';
import { dismissOnboarding, isOnboardingDismissed } from '@/utils/consoleState';

const STEP_KEYS = ['onboarding.stepAuth', 'onboarding.stepClient', 'onboarding.stepTest'];

/** 概览页首次使用引导卡。 */
export function OnboardingCard() {
  const { t } = useTranslation();
  const [visible, setVisible] = useState(() => !isOnboardingDismissed());
  if (!visible) return null;

  const go = (hash: string) => {
    dismissOnboarding();
    setVisible(false);
    window.location.hash = hash;
  };
  const skip = () => {
    dismissOnboarding();
    setVisible(false);
  };

  return (
    <Card data-testid="onboarding-card" style={{ marginBottom: SPACING_MD }}>
      <Space direction="vertical" size={SPACING_SM} style={{ width: '100%' }}>
        <Typography.Title level={5} style={{ margin: 0 }}>{t('onboarding.title')}</Typography.Title>
        <Typography.Text type="secondary">{t('onboarding.sub')}</Typography.Text>
        <Steps size="small" responsive items={STEP_KEYS.map((key, index) => ({ title: t(key), status: index === 0 ? 'process' : 'wait' }))} />
        <Space wrap>
          <Button type="primary" onClick={() => go(ROUTE_HASHES.AUTH)}>{t('onboarding.goAuth')}</Button>
          <Button onClick={() => go(ROUTE_HASHES.TOOLS)}>{t('onboarding.goClient')}</Button>
          <Button onClick={() => go(ROUTE_HASHES.PLAYGROUND)}>{t('onboarding.goTest')}</Button>
          <Button type="text" onClick={skip}>{t('onboarding.skip')}</Button>
        </Space>
      </Space>
    </Card>
  );
}
