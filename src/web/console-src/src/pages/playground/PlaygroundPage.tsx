/**
 * 调试台（PlaygroundPage）：对话补全与任务调用调试。
 */
import { DeleteOutlined, PictureOutlined, SendOutlined, StopOutlined } from '@ant-design/icons';
import { Button, Card, Col, Collapse, Form, Input, InputNumber, Row, Segmented, Select, Space, Switch, Typography, Upload } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { apiFetch, consoleApi } from '@/api/client';
import { ModelBadge } from '@/components/ModelVendorIcon';
import {
  API_PATHS,
  DEFAULT_MAX_TOKENS,
  DEFAULT_TEMPERATURE,
  FONT_SIZE_SM,
  MAX_TEMPERATURE,
  MAX_TOKENS_CAP,
  MAX_TOKENS_STEP,
  MIN_MAX_TOKENS,
  PROMPT_ROWS_INPUT,
  PROMPT_ROWS_SYSTEM,
  SPACING_LG,
  SPACING_SM,
  SPACING_XL,
  TEMPERATURE_STEP,
} from '@/constants';
import type { ModelInfo } from '@/api/generated/models';
import { streamSseRequest } from '@/utils/sse';
import { OutputPanel } from './OutputPanel';

type PlaygroundMode = 'chat' | 'responses';
const JSON_INDENT = 2;
const GUTTER_LG: [number, number] = [SPACING_XL, SPACING_XL];
const COL_FORM = { xs: 24, lg: 10 };
const COL_OUT = { xs: 24, lg: 14 };

/** 从 Chat Completions 响应或流式分片中提取文本增量。 */
function extractChatText(obj: Record<string, unknown>): string {
  const choices = obj.choices as Array<{ delta?: { content?: string }; message?: { content?: string } }> | undefined;
  const first = choices?.[0] ?? {};
  return first.delta?.content || first.message?.content || '';
}

/** 按调试模式统一提取流式或非流式响应文本。 */
function extractDeltaText(payload: unknown, mode: PlaygroundMode): string {
  if (!payload || typeof payload !== 'object') return '';
  const obj = payload as Record<string, unknown>;
  if (mode === 'chat') return extractChatText(obj);
  return String(obj.delta ?? obj.output_text ?? '');
}

/** 协议选择：同一套输入区在 Chat Completions / Responses 两套协议间切换。 */
function ProtocolField({ mode, onChange }: { mode: PlaygroundMode; onChange: (next: PlaygroundMode) => void }) {
  const { t } = useTranslation();
  return (
    <Form.Item label={t('playground.protocol')}>
      <Space orientation="vertical" size={SPACING_SM} style={{ width: '100%' }}>
        <Segmented block value={mode} onChange={(v) => onChange(v as PlaygroundMode)} options={[{ label: t('playground.chatMode'), value: 'chat' }, { label: t('playground.responsesMode'), value: 'responses' }]} />
        <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>
          {t(mode === 'chat' ? 'playground.chatHint' : 'playground.responsesHint')}
        </Typography.Text>
      </Space>
    </Form.Item>
  );
}

/** 根据当前模式、参数与可选图片附件组装 API 请求体。 */
function buildPayload(mode: PlaygroundMode, model: string, stream: boolean, temperature: number, maxTokens: number, systemPrompt: string, prompt: string, prevRespId: string, imageUrl: string) {
  const text = prompt.trim();
  if (mode !== 'chat') {
    const input = imageUrl ? [{ role: 'user', content: [{ type: 'input_text', text }, { type: 'input_image', image_url: imageUrl }] }] : text;
    return { model, stream, instructions: systemPrompt.trim() || undefined, input, previous_response_id: prevRespId.trim() || undefined };
  }
  const sys = systemPrompt.trim() ? [{ role: 'system', content: systemPrompt.trim() }] : [];
  const userContent = imageUrl ? [{ type: 'text', text }, { type: 'image_url', image_url: { url: imageUrl } }] : text;
  return { model, stream, temperature, max_tokens: maxTokens, messages: [...sys, { role: 'user', content: userContent }] };
}

/** 可选图片附件上传与缩略图预览移除控件（非多模态模型自动禁用）。 */
function ImageAttachmentField({ imageUrl, supported, onChange }: { imageUrl: string; supported: boolean; onChange: (url: string) => void }) {
  const { t } = useTranslation();
  const handleFile = (file: File) => {
    const reader = new FileReader();
    reader.onload = () => { if (typeof reader.result === 'string') onChange(reader.result); };
    reader.readAsDataURL(file);
    return false;
  };
  return (
    <Space align="center" wrap>
      <Upload accept="image/*" showUploadList={false} disabled={!supported} beforeUpload={handleFile}>
        <Button icon={<PictureOutlined />} disabled={!supported}>{t('playground.attachImage')}</Button>
      </Upload>
      {!supported && <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('playground.imageUnsupported')}</Typography.Text>}
      {supported && imageUrl && (
        <Space size={6} align="center">
          <img src={imageUrl} alt="attachment" style={{ width: 32, height: 32, objectFit: 'cover', borderRadius: 'var(--ui-radius-sm)', border: '1px solid var(--ui-border)' }} />
          <Button size="small" type="text" danger icon={<DeleteOutlined />} aria-label={t('playground.removeImage')} onClick={() => onChange('')} />
        </Space>
      )}
    </Space>
  );
}

/** 调试台高级参数折叠面板（流式开关、温度、Max Tokens、关联响应 ID）。 */
function AdvancedFields(props: {
  mode: PlaygroundMode;
  stream: boolean;
  temperature: number;
  maxTokens: number;
  prevRespId: string;
  onStream: (v: boolean) => void;
  onTemperature: (v: number) => void;
  onMaxTokens: (v: number) => void;
  onPrevRespId: (v: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <Space orientation="vertical" style={{ width: '100%' }}>
      <Space><Typography.Text strong>{t('playground.stream')}</Typography.Text><Switch checked={props.stream} onChange={props.onStream} /></Space>
      {/* Responses 协议不接收 temperature / max_tokens，避免展示无效控件。 */}
      {props.mode === 'chat' && (
        <Space wrap>
          <Form.Item label={t('playground.temperature')} style={{ marginBottom: 0 }}>
            <InputNumber min={0} max={MAX_TEMPERATURE} step={TEMPERATURE_STEP} value={props.temperature} onChange={(v) => props.onTemperature(v ?? DEFAULT_TEMPERATURE)} />
          </Form.Item>
          <Form.Item label={t('playground.maxTokens')} style={{ marginBottom: 0 }}>
            <InputNumber min={MIN_MAX_TOKENS} max={MAX_TOKENS_CAP} step={MAX_TOKENS_STEP} value={props.maxTokens} onChange={(v) => props.onMaxTokens(v ?? DEFAULT_MAX_TOKENS)} />
          </Form.Item>
        </Space>
      )}
      {props.mode === 'responses' && (
        <Form.Item label={t('playground.previousResponseId')} style={{ marginBottom: 0 }}>
          <Input value={props.prevRespId} onChange={(e) => props.onPrevRespId(e.target.value)} />
        </Form.Item>
      )}
    </Space>
  );
}

/** 管理调试台请求发送、SSE 流式接收与 AbortController 中止逻辑。 */
function usePlaygroundRunner(mode: PlaygroundMode, model: string, stream: boolean, temperature: number, maxTokens: number, systemPrompt: string, prompt: string, prevRespId: string, imageUrl: string) {
  const [sending, setSending] = useState(false);
  const [outputText, setOutputText] = useState('');
  const [rawEvents, setRawEvents] = useState<string[]>([]);
  const [errorText, setErrorText] = useState('');
  const abortRef = useRef<AbortController | null>(null);

  const clearOutput = () => {
    setOutputText('');
    setRawEvents([]);
    setErrorText('');
  };

  const handleSend = async () => {
    if (!prompt.trim() || sending) return;
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setSending(true);
    clearOutput();
    const url = mode === 'chat' ? API_PATHS.PLAYGROUND_CHAT : API_PATHS.PLAYGROUND_RESPONSES;
    const body = buildPayload(mode, model, stream, temperature, maxTokens, systemPrompt, prompt, prevRespId, imageUrl);
    try {
      if (stream) {
        await streamSseRequest(url, body, ctrl.signal, {
          onData: (p, raw) => { setRawEvents((prev) => [...prev, raw]); const d = extractDeltaText(p, mode); if (d) setOutputText((prev) => prev + d); },
        });
      } else {
        const res = await apiFetch<Record<string, unknown>>(url, { method: 'POST', body, signal: ctrl.signal });
        setRawEvents([JSON.stringify(res, null, JSON_INDENT)]);
        setOutputText(extractDeltaText(res, mode) || JSON.stringify(res, null, JSON_INDENT));
      }
    } catch (err) {
      if ((err as Error).name !== 'AbortError') setErrorText((err as Error).message);
    } finally {
      abortRef.current = null;
      setSending(false);
    }
  };
  return { sending, outputText, rawEvents, errorText, clearOutput, handleSend, abort: () => abortRef.current?.abort() };
}

/** 判断模型是否支持图片输入（未声明能力时默认放行，避免影响兼容性）。 */
function supportsModelImage(m?: ModelInfo): boolean {
  const caps = m?.capabilities;
  if (!caps) return true;
  if (Array.isArray(caps)) return caps.includes('image');
  return caps.image !== false;
}

/** 调试台页面。 */
export function PlaygroundPage() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<PlaygroundMode>('chat');
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [model, setModel] = useState('');
  const [systemPrompt, setSystemPrompt] = useState('');
  const [prompt, setPrompt] = useState('');
  const [stream, setStream] = useState(true);
  const [temperature, setTemperature] = useState(DEFAULT_TEMPERATURE);
  const [maxTokens, setMaxTokens] = useState(DEFAULT_MAX_TOKENS);
  const [prevRespId, setPrevRespId] = useState('');
  const [imageUrl, setImageUrl] = useState('');
  const supportsImage = supportsModelImage(models.find((m) => m.id === model));
  const runner = usePlaygroundRunner(mode, model, stream, temperature, maxTokens, systemPrompt, prompt, prevRespId, supportsImage ? imageUrl : '');
  const switchMode = (next: PlaygroundMode) => {
    runner.abort();
    setMode(next);
    setPrevRespId('');
    runner.clearOutput();
  };

  useEffect(() => {
    consoleApi.getModels().then((res) => { const l = res.data ?? []; setModels(l); if (l.length && !model) setModel(l[0].id); }).catch(() => {});
  }, [model]);

  return (
    <Row gutter={GUTTER_LG} align="stretch">
      <Col {...COL_FORM}>
        <Card
          style={{ height: '100%' }}
          title={t('playground.requestTitle')}
        >
          <Form layout="vertical">
            <ProtocolField mode={mode} onChange={switchMode} />
            <Form.Item label={t('playground.model')}><Select showSearch optionFilterProp="value" value={model || undefined} onChange={setModel} options={models.map((m) => ({ value: m.id, label: <ModelBadge modelId={m.id} /> }))} /></Form.Item>
            <Form.Item label={t('playground.systemPrompt')}><Input.TextArea rows={PROMPT_ROWS_SYSTEM} value={systemPrompt} onChange={(e) => setSystemPrompt(e.target.value)} placeholder={t('playground.systemPlaceholder')} /></Form.Item>
            <Form.Item label={t('playground.prompt')}><Input.TextArea rows={PROMPT_ROWS_INPUT} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder={t('playground.promptPlaceholder')} onKeyDown={(e) => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); void runner.handleSend(); } }} /></Form.Item>
            <Form.Item label={t('playground.imageLabel')}><ImageAttachmentField imageUrl={imageUrl} supported={supportsImage} onChange={setImageUrl} /></Form.Item>
            <Collapse ghost size="small" items={[{ key: 'adv', label: <Typography.Text strong>{t('playground.advanced')}</Typography.Text>, children: <AdvancedFields mode={mode} stream={stream} temperature={temperature} maxTokens={maxTokens} prevRespId={prevRespId} onStream={setStream} onTemperature={setTemperature} onMaxTokens={setMaxTokens} onPrevRespId={setPrevRespId} /> }]} />
            <Space style={{ width: '100%', marginTop: SPACING_LG, paddingTop: SPACING_LG, borderTop: '1px solid var(--ui-border)' }} wrap>
              <Button type="primary" icon={<SendOutlined />} loading={runner.sending} disabled={!prompt.trim()} onClick={() => void runner.handleSend()}>{runner.sending ? t('playground.sending') : t('playground.send')}</Button>
              <Button onClick={() => { setSystemPrompt(t('playground.sampleSystem')); setPrompt(t('playground.samplePrompt')); }}>{t('playground.fillSample')}</Button>
              <Button onClick={() => { setSystemPrompt(''); setPrompt(''); setPrevRespId(''); setImageUrl(''); runner.clearOutput(); }}>{t('common.clear')}</Button>
              {runner.sending && <Button danger icon={<StopOutlined />} onClick={runner.abort}>{t('playground.stop')}</Button>}
            </Space>
          </Form>
        </Card>
      </Col>
      <Col {...COL_OUT}><OutputPanel outputText={runner.outputText} rawEvents={runner.rawEvents} errorText={runner.errorText} onClear={runner.clearOutput} /></Col>
    </Row>
  );
}
