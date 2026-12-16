/**
 * 历史详情弹窗：同一处展示请求摘要与（可用的）完整响应 JSON。
 *
 * 请求摘要来自 requests 表，响应正文来自 responses 表；两者通过 response_id
 * 关联。Anthropic、失败请求或未留档的请求只有摘要，此时明确提示“没有响应正文”，
 * 不把空 JSON 伪装成响应。
 */
import { CopyOutlined } from '@ant-design/icons';
import { App, Button, Descriptions, Modal, Spin, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { consoleApi, copyToClipboard } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { RequestStatusTag } from '@/components/RequestStatusTag';
import { FONT_SIZE_SM, MODAL_DETAIL_WIDTH, PREVIEW_HEIGHT_MD } from '@/constants';
import type { RequestItem, ResponseDetail } from '@/api/generated/models';
import { formatInt, formatLocalTime } from '@/utils/format';
import { requestUsageUnavailable } from '@/utils/request';

interface ResponseDetailModalProps {
  /** 旧的单响应查看入口；与 request 二选一。 */
  responseId?: string | null;
  /** 请求摘要；有 response_id 时同时加载响应正文。 */
  request?: RequestItem | null;
  onClose: () => void;
}

const JSON_INDENT = 2;

/** 协议标签的配色与历史表保持一致。 */
function apiColor(api?: string) {
  return api === 'chat' ? 'blue' : api === 'responses' ? 'purple' : 'gold';
}

/** 请求摘要区：状态、协议、模型、Token、耗时与错误。 */
function RequestSummary({ request }: { request: RequestItem }) {
  const { t } = useTranslation();
  const usage = [request.prompt_tokens, request.completion_tokens, request.total_tokens]
    .map((v) => (requestUsageUnavailable(request) ? '—' : formatInt(v)));
  const items = [
    { key: 'id', label: t('history.requestId'), children: <Typography.Text className="mono" copyable={{ text: request.id }}>{request.id}</Typography.Text> },
    { key: 'status', label: t('common.responseStatus'), children: <RequestStatusTag row={request} t={t} /> },
    { key: 'api', label: t('history.api'), children: <Tag color={apiColor(request.api)}>{request.api}</Tag> },
    { key: 'model', label: t('history.model'), children: <ModelBadge modelId={request.model} className="mono" /> },
    { key: 'input', label: t('history.inputTokens'), children: <span className="mono">{usage[0]}</span> },
    { key: 'output', label: t('history.outputTokens'), children: <span className="mono">{usage[1]}</span> },
    { key: 'total', label: t('history.tokensShort'), children: <span className="mono">{usage[2]}</span> },
    { key: 'latency', label: t('history.latency'), children: <span className="mono">{request.latency_ms} ms</span> },
    { key: 'time', label: t('common.time'), children: <span className="mono">{formatLocalTime(request.created_at)}</span> },
    ...(request.error
      ? [{ key: 'error', label: t('history.error'), span: 2, children: <Typography.Text type="danger" style={{ fontSize: FONT_SIZE_SM }}>{request.error}</Typography.Text> }]
      : []),
  ];
  return (
    <>
      <Typography.Title level={5} style={{ marginTop: 0 }}>{t('history.requestSummary')}</Typography.Title>
      <Descriptions size="small" bordered column={{ xs: 1, sm: 2 }} items={items} />
    </>
  );
}

/** 响应正文区：有留档时渲染 JSON，没有留档时给出明确说明。 */
function ResponseBody({ archiveId, loading, detail }: { archiveId?: string | null; loading: boolean; detail: ResponseDetail | null }) {
  const { t } = useTranslation();
  if (!archiveId) {
    return <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('history.noResponse')}</Typography.Text>;
  }
  return (
    <Spin spinning={loading}>
      <pre className="code-block" style={{ maxHeight: PREVIEW_HEIGHT_MD }}>{detail ? JSON.stringify(detail, null, JSON_INDENT) : t('common.loading')}</pre>
    </Spin>
  );
}

interface DetailState {
  archiveId: string;
  detail: ResponseDetail | null;
}

/** 按留档 ID 加载响应正文；无 ID 或组件关闭时不展示旧详情。 */
function useResponseDetail(archiveId?: string | null) {
  const { message } = App.useApp();
  const [state, setState] = useState<DetailState | null>(null);

  useEffect(() => {
    if (!archiveId) return;
    let cancelled = false;
    consoleApi
      .getResponseDetail(archiveId)
      .then((value) => {
        if (!cancelled) setState({ archiveId, detail: value });
      })
      .catch((err: Error) => {
        if (cancelled) return;
        setState({ archiveId, detail: null });
        message.error(err.message);
      });
    return () => {
      cancelled = true;
    };
  }, [archiveId, message]);

  const detail = state && state.archiveId === archiveId ? state.detail : null;
  const loading = Boolean(archiveId) && detail === null && state?.archiveId !== archiveId;

  return { loading, detail };
}

/** 复制文本并统一提示成功/失败。 */
function useClipboardCopy() {
  const { t } = useTranslation();
  const { message } = App.useApp();
  return async (text: string) => {
    const ok = await copyToClipboard(text);
    message[ok ? 'success' : 'warning'](ok ? t('common.copied') : t('common.copyFailed'));
  };
}

/** 弹窗底部：复制请求 ID 与响应 JSON。 */
function DetailFooter({ copyID, jsonText, onCopy }: { copyID: string; jsonText: string; onCopy: (text: string) => Promise<void> }) {
  const { t } = useTranslation();
  return (
    <>
      <Button key="id" icon={<CopyOutlined />} onClick={() => void onCopy(copyID)}>{t('history.copyId')}</Button>
      <Button key="json" type="primary" icon={<CopyOutlined />} disabled={!jsonText} onClick={() => void onCopy(jsonText)}>{t('history.copyJson')}</Button>
    </>
  );
}

/** 统一推导留档 ID、打开状态与标题用的 ID。 */
function useDetailLinks(responseId: string | null, request: RequestItem | null) {
  const archiveId = request?.response_id || responseId;
  return {
    archiveId,
    open: Boolean(request || responseId),
    copyID: request?.id ?? archiveId ?? '',
  };
}

/** 把详情序列化成缩进 JSON；无详情时返回空串供按钮禁用。 */
function stringifyDetail(detail: ResponseDetail | null) {
  return detail ? JSON.stringify(detail, null, JSON_INDENT) : '';
}

/** 历史详情弹窗组件。 */
export function ResponseDetailModal({ responseId = null, request = null, onClose }: ResponseDetailModalProps) {
  const { t } = useTranslation();
  const { archiveId, open, copyID } = useDetailLinks(responseId, request);
  const { loading, detail } = useResponseDetail(archiveId);
  const handleCopy = useClipboardCopy();

  const jsonText = stringifyDetail(detail);
  return (
    <Modal
      open={open}
      onCancel={onClose}
      title={`${t('history.detailTitle')} · ${copyID}`}
      width={MODAL_DETAIL_WIDTH}
      footer={<DetailFooter copyID={copyID} jsonText={jsonText} onCopy={handleCopy} />}
    >
      {request && <RequestSummary request={request} />}
      <Typography.Title level={5}>{t('history.responseBody')}</Typography.Title>
      <ResponseBody archiveId={archiveId} loading={loading} detail={detail} />
    </Modal>
  );
}
