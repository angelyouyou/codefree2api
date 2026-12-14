/**
 * SSE 流式读取器：
 * 正确处理 UTF-8 分包与跨 chunk 断行，逐条回调解析后的 JSON 或 [DONE]。
 */

import { CONTENT_TYPE_JSON, CONTENT_TYPE_SSE, HEADER_CONTENT_TYPE, SSE_PREFIX_LEN } from '@/constants';

/** SSE 流式读取回调集合。 */
export interface SseCallbacks {
  onData: (payload: unknown, rawLine: string) => void;
  onDone?: () => void;
}

/** 从 ReadableStream 中提取完整行并保留未闭合尾部缓冲。 */
function drainLines(buffer: string, onLine: (line: string) => void): string {
  const lines = buffer.split(/\r?\n/);
  const remainder = lines.pop() ?? '';
  for (const line of lines) {
    onLine(line);
  }
  return remainder;
}

/** 发起 POST SSE 请求并持续分发事件。 */
export async function streamSseRequest(
  url: string,
  body: unknown,
  signal: AbortSignal,
  callbacks: SseCallbacks,
): Promise<void> {
  const res = await fetch(url, {
    method: 'POST',
    headers: { [HEADER_CONTENT_TYPE]: CONTENT_TYPE_JSON, Accept: CONTENT_TYPE_SSE },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `HTTP ${res.status}`);
  }
  if (!res.body) {
    throw new Error('Empty response stream');
  }
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  const handleLine = (line: string) => {
    if (!line.startsWith('data:')) return;
    const raw = line.slice(SSE_PREFIX_LEN).trim();
    if (!raw || raw === '[DONE]') return;
    try {
      callbacks.onData(JSON.parse(raw), raw);
    } catch {
      callbacks.onData(raw, raw);
    }
  };
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buf = drainLines(buf + decoder.decode(value, { stream: true }), handleLine);
  }
  if (buf.trim()) handleLine(buf.trim());
  callbacks.onDone?.();
}
