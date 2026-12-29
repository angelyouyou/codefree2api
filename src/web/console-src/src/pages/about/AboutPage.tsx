/**
 * 关于软件页：展示版本、平台、本地构建时间、监听地址、授权模式、运行模式及开源协议。
 */
import { BookOutlined, FileTextOutlined } from '@ant-design/icons';
import { Button, Card, Descriptions, Modal, Space, Tag, Typography, type DescriptionsProps } from 'antd';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi } from '@/api/client';
import { ABOUT_ICON_SIZE, MODAL_DETAIL_WIDTH, SPACING_MD, SPACING_XL, SPACING_XXL } from '@/constants';
import type { HealthzResponse, SettingsResponse } from '@/api/generated/models';
import type { RouteKey } from '@/router/routes';
import { formatLocalTime, resolveAuthModeLabelKey } from '@/utils/format';

interface AboutPageProps {
  healthz: Partial<HealthzResponse> | null;
  onNavigate?: (next: RouteKey) => void;
}

const DESCR_COLUMNS = { xs: 1, sm: 2 };

/** 组装关于软件的描述项列表。 */
function buildAboutItems(
  healthz: Partial<HealthzResponse> | null,
  settings: Partial<SettingsResponse> | null,
  t: (k: string) => string,
): DescriptionsProps['items'] {
  const h: Partial<HealthzResponse> = healthz ?? {};
  const s: Partial<SettingsResponse> = settings ?? {};
  const mono = (val?: string) => <span className="mono">{val || '—'}</span>;
  return [
    { key: 'version', label: t('about.version'), children: <Tag color="blue" className="mono">{s.version || 'v1.0.0'}</Tag> },
    { key: 'platform', label: t('about.platform'), children: mono(s.platform) },
    { key: 'buildTime', label: t('about.buildTime'), children: mono(formatLocalTime(s.build_time)) },
    { key: 'listenAddr', label: t('about.listenAddr'), children: mono(s.listen_addr) },
    { key: 'authMode', label: t('about.authMode'), children: t(resolveAuthModeLabelKey(h.auth_mode)) },
    { key: 'license', label: t('about.license'), children: <Tag>MIT License</Tag> },
  ];
}

/** 关于软件核心内容（供页面与弹窗复用）。 */
function AboutContent({ healthz, onNavigate }: AboutPageProps) {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<SettingsResponse | null>(null);

  useEffect(() => {
    consoleApi.getSettings().then(setSettings).catch(() => {});
  }, []);

  return (
    <>
      <Space size={SPACING_XL} align="center" style={{ marginBottom: SPACING_XXL }}>
        <img
          src="/console/favicon.svg"
          alt="CodeFree 2API"
          style={{ width: ABOUT_ICON_SIZE, height: ABOUT_ICON_SIZE, borderRadius: 'var(--ui-radius-md)' }}
        />
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>{t('app.title')}</Typography.Title>
          <Typography.Text type="secondary">{t('about.sub')}</Typography.Text>
        </div>
      </Space>
      <Descriptions bordered size="small" column={DESCR_COLUMNS} items={buildAboutItems(healthz, settings, t)} style={{ marginTop: SPACING_MD }} />
      <Space wrap style={{ marginTop: SPACING_XL }}>
        <Button icon={<BookOutlined />} onClick={() => onNavigate?.('usage')}>{t('about.usage')}</Button>
        <Button icon={<FileTextOutlined />} onClick={() => onNavigate?.('releases')}>{t('about.releaseNotes')}</Button>
      </Space>
    </>
  );
}

/** 关于软件页。 */
export function AboutPage({ healthz, onNavigate }: AboutPageProps) {
  return (
    <Card>
      <AboutContent healthz={healthz} onNavigate={onNavigate} />
    </Card>
  );
}

/** 关于软件弹窗。 */
export function AboutModal({ open, onClose, healthz, onNavigate }: { open: boolean; onClose: () => void; healthz: Partial<HealthzResponse> | null; onNavigate?: (next: RouteKey) => void }) {
  const { t } = useTranslation();
  const handleNavigate = (next: RouteKey) => {
    onClose();
    onNavigate?.(next);
  };
  return (
    <Modal open={open} onCancel={onClose} footer={null} title={t('about.title')} width={MODAL_DETAIL_WIDTH} destroyOnHidden>
      {open ? <AboutContent healthz={healthz} onNavigate={handleNavigate} /> : null}
    </Modal>
  );
}
