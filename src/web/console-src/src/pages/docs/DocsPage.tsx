/**
 * 内嵌文档页：使用说明与版本发布说明，支持中英文切换与安全 Markdown 渲染。
 */
import { Card, Typography } from 'antd';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { getReleaseNotes, getUserManual } from '@/content';
import { useTheme } from '@/contexts/ThemeContext';
import { renderSafeMarkdown } from '@/utils/markdown';

interface DocsPageProps {
  titleKey: string;
  subtitleKey: string;
  content: string;
  testId: string;
}

/** 文档正文通用渲染组件。 */
export function DocsPage({ titleKey, subtitleKey, content, testId }: DocsPageProps) {
  const { t } = useTranslation();
  const html = useMemo(() => renderSafeMarkdown(content), [content]);
  return (
    <Card data-testid={testId}>
      <Typography.Title level={4} style={{ marginTop: 0 }}>{t(titleKey)}</Typography.Title>
      <Typography.Paragraph type="secondary">{t(subtitleKey)}</Typography.Paragraph>
      <div className="docs-markdown" dangerouslySetInnerHTML={{ __html: html }} />
    </Card>
  );
}

/** 使用说明页：按当前界面语言展示内嵌用户手册。 */
export function UsagePage() {
  const { lang } = useTheme();
  return (
    <DocsPage
      titleKey="docs.usageTitle"
      subtitleKey="docs.usageSub"
      content={getUserManual(lang)}
      testId="usage-page"
    />
  );
}

/** 版本发布说明页：按当前界面语言展示内嵌 CHANGELOG。 */
export function ReleaseNotesPage() {
  const { lang } = useTheme();
  return (
    <DocsPage
      titleKey="docs.releaseNotesTitle"
      subtitleKey="docs.releaseNotesSub"
      content={getReleaseNotes(lang)}
      testId="release-notes-page"
    />
  );
}
