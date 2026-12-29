/**
 * 内嵌版本发布说明页：按界面语言展示 CHANGELOG，支持安全 Markdown 渲染。
 */
import { Card, Typography } from 'antd';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { getReleaseNotes } from '@/content';
import { useTheme } from '@/contexts/ThemeContext';
import { renderSafeMarkdown } from '@/utils/markdown';

/** 版本发布说明页：按当前界面语言展示内嵌 CHANGELOG。 */
export function ReleaseNotesPage() {
  const { t } = useTranslation();
  const { lang } = useTheme();
  const html = useMemo(() => renderSafeMarkdown(getReleaseNotes(lang)), [lang]);
  return (
    <Card data-testid="release-notes-page">
      <Typography.Title level={4} style={{ marginTop: 0 }}>{t('docs.releaseNotesTitle')}</Typography.Title>
      <Typography.Paragraph type="secondary">{t('docs.releaseNotesSub')}</Typography.Paragraph>
      <div className="docs-markdown" dangerouslySetInnerHTML={{ __html: html }} />
    </Card>
  );
}
