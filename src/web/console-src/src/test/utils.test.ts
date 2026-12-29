import { describe, expect, it, vi } from 'vitest';
import { apiFetch, consoleApi, copyToClipboard } from '@/api/client';
import { customFetch } from '@/api/mutator';
import { resolveRouteFromLocation } from '@/router/routes';
import { formatDurationHuman, formatInt, formatLocalShortTime, formatLocalTime, formatQuotaTokens, isAuthReadyStatus, resolveAuthModeLabelKey, resolveAuthStatusMeta } from '@/utils/format';
import { renderSafeMarkdown } from '@/utils/markdown';
import { streamSseRequest } from '@/utils/sse';

describe('utils/markdown', () => {
  it('renders markdown and strips XSS vectors', () => {
    const html = renderSafeMarkdown('# Hello\n<script>alert(1)</script><img src=x onerror=alert(2)>');
    expect(html).toContain('<h1>Hello</h1>');
    expect(html).not.toContain('<script');
    expect(html).not.toContain('onerror');
  });
});

describe('utils/format', () => {
  it('formats numbers, quota tokens (zh/en), durations, and timestamps', () => {
    expect(formatInt(200000)).toBe('200,000');
    expect(formatInt(null)).toBe('—');
    expect(formatQuotaTokens(null, false)).toBe('0');
    expect(formatQuotaTokens(165000000, false)).toBe('1.65 亿');
    expect(formatQuotaTokens(25000, false)).toBe('2.5 万');
    expect(formatQuotaTokens(500, false)).toBe('500');
    expect(formatQuotaTokens(2e9, true)).toBe('2.00B');
    expect(formatQuotaTokens(165000000, true)).toBe('165.00M');
    expect(formatQuotaTokens(2500, true)).toBe('2.5K');
    expect(formatQuotaTokens(500, true)).toBe('500');
    expect(formatDurationHuman('168h0m0s', false)).toBe('7 天');
    expect(formatDurationHuman('168h0m0s', true)).toBe('7d');
    expect(formatDurationHuman('2h30m0s', false)).toBe('2.5 小时');
    expect(formatDurationHuman('3h0m0s', true)).toBe('3h');
    expect(formatDurationHuman('30m0s', false)).toBe('30 分钟');
    expect(formatDurationHuman('30m0s', true)).toBe('30m');
    expect(formatDurationHuman('invalid', false)).toBe('invalid');
    expect(formatDurationHuman(null, false)).toBe('—');
    expect(formatLocalTime('')).toBe('—');
    expect(formatLocalTime('not-a-date')).toBe('not-a-date');
    expect(formatLocalTime('2026-12-14T01:02:03Z')).toMatch(/^2026-12-14/);
    expect(formatLocalShortTime('2026-12-14T01:02:03Z')).toMatch(/^\d{1,2}月\d{1,2}日 \d{2}:\d{2}$/);
    expect(formatLocalShortTime('2026-12-14T01:02:03Z', true)).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{2}:\d{2}$/);
    expect(formatLocalShortTime('not-a-date')).toBe('not-a-date');
    expect(resolveAuthModeLabelKey('auto')).toBe('auth.modeAuto');
    expect(resolveAuthModeLabelKey('oauth')).toBe('auth.modeOauth');
    expect(resolveAuthModeLabelKey('environment')).toBe('auth.modeEnv');
    expect(resolveAuthModeLabelKey('codefree-o')).toBe('auth.modeImport');
    expect(resolveAuthModeLabelKey(undefined)).toBe('auth.modeAuto');
    expect(resolveAuthStatusMeta('authorized').labelKey).toBe('overview.authorized');
    expect(resolveAuthStatusMeta('environment').labelKey).toBe('overview.authorized');
    expect(resolveAuthStatusMeta('expired').labelKey).toBe('overview.expiredAuth');
    expect(resolveAuthStatusMeta('missing').labelKey).toBe('overview.missingAuth');
    expect(resolveAuthStatusMeta('unauthenticated').labelKey).toBe('overview.missingAuth');
    expect(resolveAuthStatusMeta(undefined).labelKey).toBe('overview.missingAuth');
    expect(isAuthReadyStatus('authorized')).toBe(true);
    expect(isAuthReadyStatus('environment')).toBe(true);
    expect(isAuthReadyStatus('missing')).toBe(false);
    expect(isAuthReadyStatus(undefined)).toBe(false);
  });

  it('throws on non-ok SSE response', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 500, text: async () => 'boom' }));
    await expect(
      streamSseRequest('/console/api/chat/completions', {}, new AbortController().signal, { onData: () => {} }),
    ).rejects.toThrow('boom');
    vi.unstubAllGlobals();
  });

  it('apiFetch extracts JSON/plain errors and copyToClipboard handles missing/failing clipboard', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 502, text: async () => 'bad gateway' }));
    await expect(apiFetch('/healthz')).rejects.toThrow('bad gateway');
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 400, text: async () => '{"error":{"message":"bad req"}}' }));
    await expect(apiFetch('/healthz')).rejects.toThrow('bad req');
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 204, text: async () => '' }));
    await expect(apiFetch('/empty')).resolves.toEqual({});
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 200, text: async () => '{"data":[]}' }));
    await consoleApi.getResponses(10, 'glm');
    window.location.hash = '';
    window.history.replaceState({}, '', '/console/models');
    expect(resolveRouteFromLocation()).toBe('models');
    window.history.replaceState({}, '', '/console/');
    vi.unstubAllGlobals();

    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
    expect(await copyToClipboard('abc')).toBe(false);
    Object.assign(navigator, { clipboard: undefined });
    expect(await copyToClipboard('abc')).toBe(false);

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })));
    const r204 = await customFetch<{ data: unknown; status: number }>('/console/api/responses/r1', { method: 'DELETE' });
    expect(r204.status).toBe(204);
    expect(r204.data).toEqual({});

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('plain-ok', { status: 200 })));
    const rText = await customFetch<{ data: string }>('/healthz');
    expect(rText.data).toBe('plain-ok');

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 503 })));
    await expect(customFetch('/healthz')).rejects.toThrow('HTTP 503');
  });
});

describe('utils/sse', () => {
  it('parses chunked SSE frames and stops at [DONE]', async () => {
    const enc = new TextEncoder();
    const chunks = [
      enc.encode('data: {"choices":[{"delta":{"content":"Hi"}}]}\n'),
      enc.encode('data: {bad-json\n'),
      enc.encode('\ndata: {"choices":[{"delta":{"content":"!"}}]}\ndata: [DONE]\n'),
      enc.encode('data: {"tail":1}'),
    ];
    let idx = 0;
    const mockFetch = vi.fn().mockResolvedValue({
      ok: true,
      body: {
        getReader: () => ({
          read: async () => (idx < chunks.length ? { done: false, value: chunks[idx++] } : { done: true, value: undefined }),
        }),
      },
    });
    vi.stubGlobal('fetch', mockFetch);

    const seen: unknown[] = [];
    const done = vi.fn();
    await streamSseRequest('/console/api/chat/completions', {}, new AbortController().signal, {
      onData: (p) => seen.push(p),
      onDone: done,
    });
    expect(seen).toHaveLength(4);
    expect(done).toHaveBeenCalledTimes(1);

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 502 })));
    await expect(streamSseRequest('/console/api/chat/completions', {}, new AbortController().signal, { onData: () => {} })).rejects.toThrow('HTTP 502');
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, body: null }));
    await expect(streamSseRequest('/console/api/chat/completions', {}, new AbortController().signal, { onData: () => {} })).rejects.toThrow('Empty response stream');
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(Object.assign(new Error('aborted'), { name: 'AbortError' })));
    await expect(streamSseRequest('/console/api/chat/completions', {}, new AbortController().signal, { onData: () => {} })).rejects.toThrow('aborted');
    vi.unstubAllGlobals();
  });
});

describe('router/routes', () => {
  it('resolves hash routes and falls back to overview', () => {
    window.location.hash = '#models';
    expect(resolveRouteFromLocation()).toBe('models');
    window.location.hash = '#unknown';
    expect(resolveRouteFromLocation()).toBe('overview');
  });
});
