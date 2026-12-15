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
const TOOLS_JSON_ERROR = 'tools_json_invalid';
const GUTTER_LG: [number, number] = [SPACING_XL, SPACING_XL];
const COL_FORM = { xs: 24, lg: 10 };
const COL_OUT = { xs: 24, lg: 14 };

/** 一次调试请求的全部可变输入。 */
interface PlaygroundRequest {
  mode: PlaygroundMode;
  model: string;
  stream: boolean;
  temperature: number;
  maxTokens: number;
  systemPrompt: string;
  prompt: string;
  prevRespId: string;
  imageUrl: string;
  reasoningEffort: string;
  toolsJSON: string;
  storeResponses: boolean;
}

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

/** 解析工具定义 JSON；空串表示未配置，非数组或语法错误抛统一哨兵。 */
function parseToolsJSON(raw: string): unknown[] | undefined {
  if (!raw.trim()) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    throw new Error(TOOLS_JSON_ERROR);
  }
  if (!Array.isArray(parsed)) throw new Error(TOOLS_JSON_ERROR);
  return parsed;
}

/** 根据当前模式、参数与可选图片附件组装 API 请求体。 */
function buildPayload(req: PlaygroundRequest): Record<string, unknown> {
  const text = req.prompt.trim();
  if (req.mode === 'responses') {
    const input = req.imageUrl ? [{ role: 'user', content: [{ type: 'input_text', text }, { type: 'input_image', image_url: req.imageUrl }] }] : text;
    const tools = parseToolsJSON(req.toolsJSON);
    return {
      model: req.model,
      stream: req.stream,
      store: req.storeResponses,
      instructions: req.systemPrompt.trim() || undefined,
      input,
      previous_response_id: req.prevRespId.trim() || undefined,
      reasoning: req.reasoningEffort ? { effort: req.reasoningEffort } : undefined,
      tools,
    };
  }
  const sys = req.systemPrompt.trim() ? [{ role: 'system', content: req.systemPrompt.trim() }] : [];
  const userContent = req.imageUrl ? [{ type: 'text', text }, { type: 'image_url', image_url: { url: req.imageUrl } }] : text;
  return { model: req.model, stream: req.stream, temperature: req.temperature, max_tokens: req.maxTokens, messages: [...sys, { role: 'user', content: userContent }] };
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

interface AdvancedFieldsProps {
  mode: PlaygroundMode;
  stream: boolean;
  temperature: number;
  maxTokens: number;
  prevRespId: string;
  reasoningEffort: string;
  toolsJSON: string;
  toolsError: string;
  storeResponses: boolean;
  onStream: (v: boolean) => void;
  onTemperature: (v: number) => void;
  onMaxTokens: (v: number) => void;
  onPrevRespId: (v: string) => void;
  onReasoningEffort: (v: string) => void;
  onToolsJSON: (v: string) => void;
  onStoreResponses: (v: boolean) => void;
}

/** Responses 专属的高级参数：推理强度、关联响应、工具定义与留档。 */
function ResponsesAdvancedFields(props: AdvancedFieldsProps) {
  const { t } = useTranslation();
  return (
    <>
      <Form.Item label={t('playground.reasoningEffort')} style={{ marginBottom: 0 }}>
        <Select
          value={props.reasoningEffort}
          onChange={props.onReasoningEffort}
          options={[
            { value: '', label: t('playground.reasoningDefault') },
            { value: 'low', label: t('playground.reasoningLow') },
            { value: 'medium', label: t('playground.reasoningMedium') },
            { value: 'high', label: t('playground.reasoningHigh') },
          ]}
        />
      </Form.Item>
      <Form.Item label={t('playground.previousResponseId')} style={{ marginBottom: 0 }}>
        <Input value={props.prevRespId} onChange={(e) => props.onPrevRespId(e.target.value)} />
      </Form.Item>
      <Form.Item
        label={t('playground.tools')}
        extra={t('playground.toolsHint')}
        validateStatus={props.toolsError ? 'error' : undefined}
        help={props.toolsError || undefined}
        style={{ marginBottom: 0 }}
      >
        <Input.TextArea
          rows={4}
          spellCheck={false}
          value={props.toolsJSON}
          onChange={(e) => props.onToolsJSON(e.target.value)}
          placeholder={t('playground.toolsPlaceholder')}
        />
      </Form.Item>
      <Space align="center">
        <Switch aria-label={t('playground.storeResponse')} checked={props.storeResponses} onChange={props.onStoreResponses} />
        <Typography.Text strong>{t('playground.storeResponse')}</Typography.Text>
      </Space>
      <Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM }}>{t('playground.storeHint')}</Typography.Text>
    </>
  );
}

/** 调试台高级参数折叠面板（流式、采样，以及 Responses 专属参数）。 */
function AdvancedFields(props: AdvancedFieldsProps) {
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
        <ResponsesAdvancedFields {...props} />
      )}
    </Space>
  );
}

/** 管理调试台请求发送、SSE 流式接收与 AbortController 中止逻辑。 */
function usePlaygroundRunner(request: PlaygroundRequest) {
  const { t } = useTranslation();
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
    if (!request.prompt.trim() || sending) return;
    clearOutput();
    let body: Record<string, unknown>;
    try {
      body = buildPayload(request);
    } catch (err) {
      setErrorText((err as Error).message === TOOLS_JSON_ERROR ? t('playground.invalidTools') : (err as Error).message);
      return;
    }
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setSending(true);
    const url = request.mode === 'chat' ? API_PATHS.PLAYGROUND_CHAT : API_PATHS.PLAYGROUND_RESPONSES;
    try {
      if (request.stream) {
        await streamSseRequest(url, body, ctrl.signal, {
          onData: (p, raw) => { setRawEvents((prev) => [...prev, raw]); const d = extractDeltaText(p, request.mode); if (d) setOutputText((prev) => prev + d); },
        });
      } else {
        const res = await apiFetch<Record<string, unknown>>(url, { method: 'POST', body, signal: ctrl.signal });
        setRawEvents([JSON.stringify(res, null, JSON_INDENT)]);
        setOutputText(extractDeltaText(res, request.mode) || JSON.stringify(res, null, JSON_INDENT));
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

/** 管理调试台表单的全部输入状态，并派生一次请求所需的参数。 */
function usePlaygroundForm() {
  const [mode, setMode] = useState<PlaygroundMode>('chat');
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [model, setModel] = useState('');
  const [systemPrompt, setSystemPrompt] = useState('');
  const [prompt, setPrompt] = useState('');
  const [stream, setStream] = useState(true);
  const [temperature, setTemperature] = useState(DEFAULT_TEMPERATURE);
  const [maxTokens, setMaxTokens] = useState(DEFAULT_MAX_TOKENS);
  const [prevRespId, setPrevRespId] = useState('');
  const [reasoningEffort, setReasoningEffort] = useState('');
  const [toolsJSON, setToolsJSON] = useState('');
  const [toolsError, setToolsError] = useState('');
  const [storeResponses, setStoreResponses] = useState(true);
  const [imageUrl, setImageUrl] = useState('');
  const supportsImage = supportsModelImage(models.find((m) => m.id === model));
  const request: PlaygroundRequest = {
    mode,
    model,
    stream,
    temperature,
    maxTokens,
    systemPrompt,
    prompt,
    prevRespId,
    imageUrl: supportsImage ? imageUrl : '',
    reasoningEffort,
    toolsJSON,
    storeResponses,
  };

  useEffect(() => {
    consoleApi.getModels().then((res) => { const l = res.data ?? []; setModels(l); if (l.length && !model) setModel(l[0].id); }).catch(() => {});
  }, [model]);

  return {
    mode, setMode, models, model, setModel, systemPrompt, setSystemPrompt, prompt, setPrompt,
    stream, setStream, temperature, setTemperature, maxTokens, setMaxTokens, prevRespId, setPrevRespId,
    reasoningEffort, setReasoningEffort, toolsJSON, setToolsJSON, toolsError, setToolsError,
    storeResponses, setStoreResponses, imageUrl, setImageUrl, supportsImage, request,
  };
}

type PlaygroundFormState = ReturnType<typeof usePlaygroundForm>;
type PlaygroundRunner = ReturnType<typeof usePlaygroundRunner>;

/** 左侧请求表单：协议、内容、高级参数与操作按钮。 */
function RequestCard({ form, runner, onMode, onToolsJSON, onFillSample, onClear }: {
  form: PlaygroundFormState;
  runner: PlaygroundRunner;
  onMode: (next: PlaygroundMode) => void;
  onToolsJSON: (value: string) => void;
  onFillSample: () => void;
  onClear: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Card style={{ height: '100%' }} title={t('playground.requestTitle')}>
      <Form layout="vertical">
        <ProtocolField mode={form.mode} onChange={onMode} />
        <Form.Item label={t('playground.model')}><Select showSearch optionFilterProp="value" value={form.model || undefined} onChange={form.setModel} options={form.models.map((m) => ({ value: m.id, label: <ModelBadge modelId={m.id} /> }))} /></Form.Item>
        <Form.Item label={t('playground.systemPrompt')}><Input.TextArea rows={PROMPT_ROWS_SYSTEM} value={form.systemPrompt} onChange={(e) => form.setSystemPrompt(e.target.value)} placeholder={t('playground.systemPlaceholder')} /></Form.Item>
        <Form.Item label={t('playground.prompt')}><Input.TextArea rows={PROMPT_ROWS_INPUT} value={form.prompt} onChange={(e) => form.setPrompt(e.target.value)} placeholder={t('playground.promptPlaceholder')} onKeyDown={(e) => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); void runner.handleSend(); } }} /></Form.Item>
        <Form.Item label={t('playground.imageLabel')}><ImageAttachmentField imageUrl={form.imageUrl} supported={form.supportsImage} onChange={form.setImageUrl} /></Form.Item>
        <Collapse ghost size="small" items={[{ key: 'adv', label: <Typography.Text strong>{t('playground.advanced')}</Typography.Text>, children: <AdvancedFields mode={form.mode} stream={form.stream} temperature={form.temperature} maxTokens={form.maxTokens} prevRespId={form.prevRespId} reasoningEffort={form.reasoningEffort} toolsJSON={form.toolsJSON} toolsError={form.toolsError} storeResponses={form.storeResponses} onStream={form.setStream} onTemperature={form.setTemperature} onMaxTokens={form.setMaxTokens} onPrevRespId={form.setPrevRespId} onReasoningEffort={form.setReasoningEffort} onToolsJSON={onToolsJSON} onStoreResponses={form.setStoreResponses} /> }]} />
        <Space style={{ width: '100%', marginTop: SPACING_LG, paddingTop: SPACING_LG, borderTop: '1px solid var(--ui-border)' }} wrap>
          <Button type="primary" icon={<SendOutlined />} loading={runner.sending} disabled={!form.prompt.trim()} onClick={() => void runner.handleSend()}>{runner.sending ? t('playground.sending') : t('playground.send')}</Button>
          <Button onClick={onFillSample}>{t('playground.fillSample')}</Button>
          <Button onClick={onClear}>{t('common.clear')}</Button>
          {runner.sending && <Button danger icon={<StopOutlined />} onClick={runner.abort}>{t('playground.stop')}</Button>}
        </Space>
      </Form>
    </Card>
  );
}

/** 调试台页面：左侧请求表单，右侧输出面板。 */
export function PlaygroundPage() {
  const { t } = useTranslation();
  const form = usePlaygroundForm();
  const runner = usePlaygroundRunner(form.request);
  const switchMode = (next: PlaygroundMode) => {
    runner.abort();
    form.setMode(next);
    form.setPrevRespId('');
    runner.clearOutput();
  };
  const changeToolsJSON = (value: string) => {
    form.setToolsJSON(value);
    if (!value.trim()) {
      form.setToolsError('');
      return;
    }
    try {
      parseToolsJSON(value);
      form.setToolsError('');
    } catch {
      form.setToolsError(t('playground.invalidTools'));
    }
  };
  const fillSample = () => {
    form.setSystemPrompt(t('playground.sampleSystem'));
    form.setPrompt(t('playground.samplePrompt'));
  };
  const clearAll = () => {
    form.setSystemPrompt('');
    form.setPrompt('');
    form.setPrevRespId('');
    form.setReasoningEffort('');
    form.setToolsJSON('');
    form.setToolsError('');
    form.setStoreResponses(true);
    form.setImageUrl('');
    runner.clearOutput();
  };
  return (
    <Row gutter={GUTTER_LG} align="stretch">
      <Col {...COL_FORM}><RequestCard form={form} runner={runner} onMode={switchMode} onToolsJSON={changeToolsJSON} onFillSample={fillSample} onClear={clearAll} /></Col>
      <Col {...COL_OUT}><OutputPanel outputText={runner.outputText} rawEvents={runner.rawEvents} errorText={runner.errorText} onClear={runner.clearOutput} /></Col>
    </Row>
  );
}
