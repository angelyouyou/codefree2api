/**
 * 调试台输出面板：提供「输出内容（安全 Markdown）」「原始事件」「错误信息」三栏切换与复制。
 */
import { ClearOutlined, CopyOutlined } from '@ant-design/icons';
import { App, Badge, Button, Card, Empty, Space, Tabs, type TabsProps } from 'antd';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { copyToClipboard } from '@/api/client';
import { DEFAULT_BADGE_OFFSET, PREVIEW_HEIGHT_LG, PREVIEW_HEIGHT_SM, SPACING_SM } from '@/constants';
import { renderSafeMarkdown } from '@/utils/markdown';

interface OutputPanelProps {
  outputText: string;
  rawEvents: string[];
  errorText: string;
  onClear: () => void;
}

/** 构造输出内容、原始事件与错误信息三栏 Tab。 */
function buildTabItems(
  safeHtml: string,
  hasOutput: boolean,
  rawEvents: string[],
  errorText: string,
  t: (k: string) => string,
): TabsProps['items'] {
  return [
    {
      key: 'output',
      label: t('playground.outputTab'),
      children: hasOutput ? (
        <div style={{ minHeight: PREVIEW_HEIGHT_SM, lineHeight: 1.7 }} dangerouslySetInnerHTML={{ __html: safeHtml }} />
      ) : (
        <div style={{ minHeight: PREVIEW_HEIGHT_SM, display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('playground.emptyOutput')} />
        </div>
      ),
    },
    {
      key: 'raw',
      label: <Badge dot={rawEvents.length > 0} offset={DEFAULT_BADGE_OFFSET}>{t('playground.rawTab')}</Badge>,
      children: <pre className="code-block" style={{ minHeight: PREVIEW_HEIGHT_SM, maxHeight: PREVIEW_HEIGHT_LG }}>{rawEvents.join('\n') || t('common.empty')}</pre>,
    },
    {
      key: 'error',
      label: <Badge dot={Boolean(errorText)} status="error" offset={DEFAULT_BADGE_OFFSET}>{t('playground.errorTab')}</Badge>,
      children: <pre className="code-block" style={{ minHeight: PREVIEW_HEIGHT_SM, color: 'var(--ui-error)' }}>{errorText || t('common.empty')}</pre>,
    },
  ];
}

interface OutputTabsProps extends OutputPanelProps {
  safeHtml: string;
}

/** 页签本体：由外层用 key 在错误出现/内容清空时重置默认页签。 */
function OutputTabs({ outputText, rawEvents, errorText, onClear, safeHtml }: OutputTabsProps) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [activeKey, setActiveKey] = useState<string>(errorText ? 'error' : 'output');

  const handleCopy = async () => {
    const ok = await copyToClipboard(outputText || rawEvents.join('\n'));
    message[ok ? 'success' : 'warning'](ok ? t('common.copied') : t('common.copyFailed'));
  };

  return (
    <Card style={{ height: '100%' }}>
      <Tabs
        activeKey={activeKey}
        onChange={setActiveKey}
        items={buildTabItems(safeHtml, Boolean(outputText), rawEvents, errorText, t)}
        tabBarExtraContent={
          <Space size={SPACING_SM}>
            <Button size="small" icon={<CopyOutlined />} onClick={() => void handleCopy()}>{t('playground.copyOutput')}</Button>
            <Button size="small" icon={<ClearOutlined />} onClick={onClear}>{t('playground.clearOutput')}</Button>
          </Space>
        }
      />
    </Card>
  );
}

/** 调试台输出展示面板。 */
export function OutputPanel({ outputText, rawEvents, errorText, onClear }: OutputPanelProps) {
  const safeHtml = useMemo(() => renderSafeMarkdown(outputText), [outputText]);
  const mode = errorText ? 'error' : (!outputText && rawEvents.length === 0 ? 'empty' : 'normal');
  return <OutputTabs key={mode} outputText={outputText} rawEvents={rawEvents} errorText={errorText} onClear={onClear} safeHtml={safeHtml} />;
}
