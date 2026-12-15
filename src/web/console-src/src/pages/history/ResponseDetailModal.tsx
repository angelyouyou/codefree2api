/**
 * 响应详情弹窗：展示单条响应的完整 JSON，并提供一键复制 ID 与复制 JSON。
 */
import { CopyOutlined } from '@ant-design/icons';
import { App, Button, Modal, Spin } from 'antd';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi, copyToClipboard } from '@/api/client';
import { MODAL_DETAIL_WIDTH, PREVIEW_HEIGHT_MD } from '@/constants';
import type { ResponseDetail } from '@/api/generated/models';

interface ResponseDetailModalProps {
  responseId: string | null;
  onClose: () => void;
}

const JSON_INDENT = 2;

/** 响应详情弹窗组件。 */
export function ResponseDetailModal({ responseId, onClose }: ResponseDetailModalProps) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const [loading, setLoading] = useState(false);
  const [detail, setDetail] = useState<ResponseDetail | null>(null);

  useEffect(() => {
    if (!responseId) {
      setDetail(null);
      return;
    }
    setLoading(true);
    consoleApi
      .getResponseDetail(responseId)
      .then(setDetail)
      .catch((err: Error) => message.error(err.message))
      .finally(() => setLoading(false));
  }, [responseId, message]);

  const jsonText = detail ? JSON.stringify(detail, null, JSON_INDENT) : '';
  const handleCopy = async (text: string) => {
    const ok = await copyToClipboard(text);
    message[ok ? 'success' : 'warning'](ok ? t('common.copied') : t('common.copyFailed'));
  };
  const footer = [
    <Button key="id" icon={<CopyOutlined />} onClick={() => void handleCopy(responseId ?? '')}>{t('history.copyId')}</Button>,
    <Button key="json" type="primary" icon={<CopyOutlined />} disabled={!jsonText} onClick={() => void handleCopy(jsonText)}>{t('history.copyJson')}</Button>,
  ];

  return (
    <Modal open={Boolean(responseId)} onCancel={onClose} title={`${t('history.detailTitle')} · ${responseId ?? ''}`} width={MODAL_DETAIL_WIDTH} footer={footer}>
      <Spin spinning={loading}>
        <pre className="code-block" style={{ maxHeight: PREVIEW_HEIGHT_MD }}>{jsonText || t('common.loading')}</pre>
      </Spin>
    </Modal>
  );
}
