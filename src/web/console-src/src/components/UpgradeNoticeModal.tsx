/**
 * 升级后首次打开控制台的「本次更新」提示弹窗，展示当前版本发布说明并引导查看完整记录。
 */
import { Button, Modal, Space } from 'antd';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { getReleaseNotes } from '@/content';
import { useTheme } from '@/contexts/ThemeContext';
import { MODAL_DETAIL_WIDTH } from '@/constants';
import { renderSafeMarkdown } from '@/utils/markdown';
import { extractVersionSection } from '@/utils/releaseNotes';

interface UpgradeNoticeModalProps {
  open: boolean;
  version: string;
  onClose: () => void;
  onViewAll: () => void;
}

/** 升级提示弹窗。 */
export function UpgradeNoticeModal({ open, version, onClose, onViewAll }: UpgradeNoticeModalProps) {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const notes = useMemo(() => extractVersionSection(getReleaseNotes(lang), version), [lang, version]);
  const html = useMemo(() => renderSafeMarkdown(notes || t('upgrade.empty')), [notes, t]);
  return (
    <Modal
      open={open}
      onCancel={onClose}
      title={t('upgrade.title', { version })}
      width={MODAL_DETAIL_WIDTH}
      destroyOnHidden
      footer={(
        <Space>
          <Button onClick={onClose}>{t('upgrade.gotIt')}</Button>
          <Button type="primary" onClick={onViewAll}>{t('upgrade.viewAll')}</Button>
        </Space>
      )}
    >
      <div className="docs-markdown" data-testid="upgrade-notes" dangerouslySetInnerHTML={{ __html: html }} />
    </Modal>
  );
}
