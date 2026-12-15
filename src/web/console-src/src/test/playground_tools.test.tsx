import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { ResponseDetailModal } from '@/pages/history/ResponseDetailModal';
import { OverviewPage } from '@/pages/overview/OverviewPage';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import { TrafficBarCard } from '@/pages/overview/TrafficBarCard';
import { OutputPanel } from '@/pages/playground/OutputPanel';
import { PlaygroundPage } from '@/pages/playground/PlaygroundPage';
import { ToolsPage } from '@/pages/tools/ToolsPage';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

describe('Playground, Tools, TrafficBarCard, and Modal coverage', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('PlaygroundPage fills sample, sends non-stream chat & responses, and clears', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      const url = String(u);
      if (url.includes('/models')) {
        return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 });
      }
      if (url.includes('/responses')) {
        return new Response(JSON.stringify({ output_text: 'Resp reply' }), { status: 200 });
      }
      return new Response(JSON.stringify({ choices: [{ message: { content: 'Chat reply' } }] }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<PlaygroundPage />);

    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('高级参数'));
    const switches = screen.getAllByRole('switch');
    fireEvent.click(switches[0]); // toggle stream off
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText('Chat reply')).toBeInTheDocument());

    // 重复点击当前协议不应清空输出。
    fireEvent.click(screen.getByText('对话补全'));
    expect(screen.getByText('Chat reply')).toBeInTheDocument();

    // 无系统提示词的对话请求不应拼出 system 消息。
    fireEvent.change(screen.getByPlaceholderText(/可选：设定角色或回复要求/), { target: { value: '' } });
    fireEvent.change(screen.getByPlaceholderText(/输入消息内容/), { target: { value: 'hello' } });
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(fetchMock).toHaveBeenLastCalledWith('/console/api/chat/completions', expect.objectContaining({ body: expect.not.stringContaining('"role":"system"') })));

    // 空输入时快捷发送应被忽略，不产生新请求。
    fireEvent.change(screen.getByPlaceholderText(/输入消息内容/), { target: { value: '' } });
    const callsBeforeEmptySend = fetchMock.mock.calls.length;
    fireEvent.keyDown(screen.getByPlaceholderText(/输入消息内容/), { key: 'Enter', ctrlKey: true });
    expect(fetchMock.mock.calls.length).toBe(callsBeforeEmptySend);
    fireEvent.click(screen.getByText('填充示例'));

    fireEvent.click(screen.getByText('任务调用'));
    // 切换协议应清空上一协议的输出，并隐藏 Responses 不支持的采样参数。
    expect(screen.queryByText('Chat reply')).not.toBeInTheDocument();
    expect(screen.queryByText('随机性 (Temperature)')).not.toBeInTheDocument();
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText('Resp reply')).toBeInTheDocument());

    fireEvent.click(screen.getByText('清空输出'));
    expect(screen.getByText('发送请求后将在此展示回复内容')).toBeInTheDocument();

    // 异常分支：服务端返回 500 时应展示错误内容而不是静默失败
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { message: 'upstream boom' } }), { status: 500 })),
    );
    fireEvent.click(screen.getByText('填充示例'));
    const promptInput = screen.getByPlaceholderText(/输入消息内容/);
    fireEvent.keyDown(promptInput, { key: 'Enter', ctrlKey: true });
    fireEvent.click(screen.getByText('错误信息'));
    await waitFor(() => expect(screen.getByText(/upstream boom/)).toBeInTheDocument());

    // 切换流式输出并验证 SSE 流式分支
    const enc = new TextEncoder();
    const sseChunk = enc.encode('data: {"choices":[{"delta":{"content":"Streamed"}}]}\n\ndata: [DONE]\n');
    let readOnce = false;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        body: { getReader: () => ({ read: async () => (!readOnce ? ((readOnce = true), { done: false, value: sseChunk }) : { done: true, value: undefined }) }) },
      }),
    );
    fireEvent.click(screen.getByText('对话补全'));
    fireEvent.click(screen.getAllByRole('switch')[0]);
    fireEvent.click(screen.getByText('发送'));
    fireEvent.click(screen.getByText('输出内容'));
    await waitFor(() => expect(screen.getByText('Streamed')).toBeInTheDocument());
  });

  it('PlaygroundPage attaches image for chat & responses payloads and removes it', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      if (String(u).includes('/models')) return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 });
      return new Response(JSON.stringify({ choices: [{ message: { content: 'ok' } }], output_text: 'ok' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<PlaygroundPage />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());

    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    const imgFile = new File(['png-bytes'], 'demo.png', { type: 'image/png' });
    fireEvent.change(fileInput, { target: { files: [imgFile] } });
    await waitFor(() => expect(screen.getByAltText('attachment')).toBeInTheDocument());

    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('高级参数'));
    fireEvent.click(screen.getAllByRole('switch')[0]);
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledWith('/console/api/chat/completions', expect.objectContaining({ body: expect.stringContaining('"type":"image_url"') })));

    fireEvent.click(screen.getByText('任务调用'));
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledWith('/console/api/responses', expect.objectContaining({ body: expect.stringContaining('"type":"input_image"') })));

    fireEvent.click(screen.getByLabelText('移除图片'));
    expect(screen.queryByAltText('attachment')).not.toBeInTheDocument();
  });

  it('PlaygroundPage sends Responses reasoning, tools and store flag', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      if (String(u).includes('/models')) return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 });
      return new Response(JSON.stringify({ output_text: 'Resp reply' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<PlaygroundPage />);

    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('任务调用'));
    fireEvent.click(screen.getByText('高级参数'));
    fireEvent.click(screen.getAllByRole('switch')[0]); // 关闭流式，走非流式分支

    const combos = screen.getAllByRole('combobox');
    fireEvent.mouseDown(combos[combos.length - 1]);
    fireEvent.click(await screen.findByText('高'));

    const toolsInput = screen.getByPlaceholderText(/lookup/);
    fireEvent.change(toolsInput, { target: { value: '[{"type":"function","name":"lookup"}]' } });
    expect(screen.getByRole('switch', { name: '保存响应' })).toBeChecked();

    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText('Resp reply')).toBeInTheDocument());
    const first = fetchMock.mock.calls.find(([u]) => String(u).includes('/responses'));
    const firstBody = JSON.parse((first?.[1] as RequestInit).body as string);
    expect(firstBody.reasoning).toEqual({ effort: 'high' });
    expect(firstBody.tools).toEqual([{ type: 'function', name: 'lookup' }]);
    expect(firstBody.store).toBe(true);

    fireEvent.click(screen.getByRole('switch', { name: '保存响应' }));
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => {
      const calls = fetchMock.mock.calls.filter(([u]) => String(u).includes('/responses'));
      expect(calls).toHaveLength(2);
    });
    const second = fetchMock.mock.calls.filter(([u]) => String(u).includes('/responses'))[1];
    expect(JSON.parse((second[1] as RequestInit).body as string).store).toBe(false);
  });

  it('PlaygroundPage rejects invalid Responses tools JSON before sending', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      if (String(u).includes('/models')) return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 });
      return new Response(JSON.stringify({ output_text: 'Resp reply' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<PlaygroundPage />);

    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('任务调用'));
    fireEvent.click(screen.getByText('高级参数'));
    fireEvent.change(screen.getByPlaceholderText(/lookup/), { target: { value: '{bad' } });
    expect(screen.getByText('工具定义必须是合法 JSON 数组')).toBeInTheDocument();

    fireEvent.click(screen.getByText('发送'));
    fireEvent.click(screen.getByText('错误信息'));
    await waitFor(() => expect(screen.getAllByText('工具定义必须是合法 JSON 数组').length).toBeGreaterThan(1));
    expect(fetchMock.mock.calls.filter(([u]) => String(u).includes('/responses'))).toHaveLength(0);
  });

  it('ToolsPage switches client snippets and copies code', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 })),
    );
    wrap(<ToolsPage />);
    await waitFor(() => expect(screen.getByText(/curl .*\/v1\/chat\/completions/)).toBeInTheDocument());
    fireEvent.click(screen.getByText('Codex'));
    expect(screen.getByText(/wire_api = "responses"/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('Claude Code'));
    expect(screen.getByText(/ANTHROPIC_BASE_URL/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('OmO'));
    expect(screen.getByText(/ai-sdk\/openai-compatible/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('OpenAI SDK'));
    expect(screen.getByText(/new OpenAI/)).toBeInTheDocument();
    const copyButtons = screen.getAllByRole('button', { name: /复\s*制/ });
    expect(copyButtons).toHaveLength(3);
    fireEvent.click(copyButtons[0]);
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    writeText.mockClear();
    fireEvent.click(copyButtons[1]);
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(expect.stringContaining('/setup.sh')));
  });

  it('TrafficBarCard and OverviewPage render charts, quota, recent requests, and usage', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        const s = String(u);
        if (s.includes('/quota')) {
          return new Response(
            JSON.stringify({
              available: true,
              quota: {
                level: 'L4',
                status: 'ACTIVE',
                work_start: '08:30',
                work_end: '17:30',
                work_time_zone: 'Asia/Shanghai',
                fetched_at: '2026-12-14T01:30:00Z',
                five_hour: { status: 'ACTIVE', used: 1000, limit: 10000, usage_percent: 80 },
                seven_day: { status: 'NOT_STARTED', used: 0, limit: 600000000, usage_percent: 95 },
              },
            }),
            { status: 200 },
          );
        }
        if (s.includes('/request-history')) {
          return new Response(JSON.stringify({ data: [{ bucket: '2026-12-14T01:00:00Z', count: 3 }, { bucket: '2026-12-14T01:05:00Z', count: 0 }] }), { status: 200 });
        }
        if (s.includes('/model-usage')) {
          return new Response(JSON.stringify({ data: [{ model: 'GLM-5.3', count: 3 }, { model: 'DeepSeek-V4.1', count: 1 }] }), { status: 200 });
        }
        if (s.includes('/requests')) {
          return new Response(
            JSON.stringify({ data: [{ id: 'resp_9', api: 'chat', model: 'GLM-5.3', status: 200, total_tokens: 3 }] }),
            { status: 200 },
          );
        }
        return new Response(
          JSON.stringify({ data: [{ id: 'resp_9', model: 'GLM-5.3', status: 'completed' }, { id: 'resp_10', model: 'GLM-5.3', status: 'in_progress' }] }),
          { status: 200 },
        );
      }),
    );
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'authorized', response_retention: '48h0m0s', database: 'uninitialized', concurrency: { active: 2, limit: 16 }, gateway_auth_required: true }} />);
    await waitFor(() => expect(screen.getByText('resp_9')).toBeInTheDocument());
    expect(screen.getByText('2 天')).toBeInTheDocument();
    expect(screen.getByText('2 个')).toBeInTheDocument();
    expect(screen.getByText('最多同时 16 个')).toBeInTheDocument();
    expect(screen.getByText(/峰值 3 次 \/ 5 分钟/)).toBeInTheDocument();
    expect(screen.getByText('峰值 3 次/5分')).toBeInTheDocument();
    expect(screen.getByText('已完成')).toBeInTheDocument();
    expect(screen.getByText('3 (75.0%)')).toBeInTheDocument();

    wrap(<TrafficBarCard points={[]} />);
    expect(screen.getByText('暂无数据')).toBeInTheDocument();

    const unavailableQuota = wrap(<QuotaCard quota={{ available: false, reason: 'unauthorized', message: '额度查询未授权：上游返回 HTTP 401' }} loading={false} onRefresh={() => { }} />);
    await waitFor(() => expect(screen.getByText('额度信息暂不可用')).toBeInTheDocument());
    expect(screen.getByText('授权已失效或额度权限不足，请重新登录后再试。')).toBeInTheDocument();
    expect(within(unavailableQuota.container).queryByText('限额生效中')).not.toBeInTheDocument();
    expect(screen.queryByText(/HTTP 401/)).not.toBeInTheDocument();
    window.location.hash = '';
    fireEvent.click(screen.getByText('去授权管理'));
    expect(window.location.hash).toBe('#auth');
    wrap(<QuotaCard quota={{ available: true, quota: { status: 'BYPASSED', reason: 'OUTSIDE_WORK_TIME', work_start: '08:30', work_end: '17:30' } }} loading={false} onRefresh={() => { }} />);
    expect(screen.getByText(/非工作时段/)).toBeInTheDocument();
    fireEvent.mouseEnter(screen.getByText(/非工作时段/));
    await waitFor(() => expect(screen.getByText(/Token 仅在工作日 08:30–17:30 累计/)).toBeInTheDocument());
    wrap(<QuotaCard quota={{ available: true, quota: { vip: true } }} loading={false} onRefresh={() => { }} />);
    expect(screen.getByText(/VIP/)).toBeInTheDocument();
    wrap(
      <QuotaCard
        quota={{
          available: true,
          quota: { status: 'ACTIVE', seven_day: { status: 'EXHAUSTED', usage_percent: 100, used: 600, limit: 600 } },
        }}
        loading={false}
        onRefresh={() => { }}
      />,
    );
    expect(screen.getByText('已用尽')).toBeInTheDocument();
    expect(screen.getByText('100%')).toBeInTheDocument();
  });

  it('ResponseDetailModal loads and copies response JSON', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ id: 'resp_1', status: 'completed' }), { status: 200 })),
    );
    wrap(<ResponseDetailModal responseId="resp_1" onClose={() => { }} />);
    await waitFor(() => expect(screen.getByText(/"id": "resp_1"/)).toBeInTheDocument());
    fireEvent.click(screen.getByText('复制 ID'));
    fireEvent.click(screen.getByText('复制 JSON'));
    await waitFor(() => expect(writeText).toHaveBeenCalledTimes(2));
  });

  it('PlaygroundPage clears prompt and OutputPanel reports clipboard failure', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ data: [{ id: 'GLM-5.3' }] }), { status: 200 })));
    const { unmount } = wrap(<PlaygroundPage />);
    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getAllByRole('button', { name: /清\s*空/ })[0]);
    expect((screen.getByPlaceholderText(/输入消息内容/) as HTMLTextAreaElement).value).toBe('');
    unmount();

    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('no clip')) } });
    const onClearOut = vi.fn();
    wrap(<OutputPanel outputText="out" rawEvents={[]} errorText="err-msg" onClear={onClearOut} />);
    fireEvent.click(screen.getByText('复制输出'));
    await waitFor(() => expect(screen.getByText(/复制失败/)).toBeInTheDocument());
    fireEvent.click(screen.getByText('清空输出'));
    expect(onClearOut).toHaveBeenCalled();
  });

  it('OverviewPage shows expired auth, TrafficBarCard formats invalid timestamps, and ToolsPage tolerates fetch error', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        const s = String(u);
        if (s.includes('/quota') || s.includes('/request-history')) return new Response(JSON.stringify({ error: { message: 'boom' } }), { status: 500 });
        if (s.includes('/model-usage')) return new Response(JSON.stringify({ data: [{ model: 'GLM-5.3', count: 0 }] }), { status: 200 });
        return new Response(JSON.stringify({ data: [{ id: 'resp_exp', model: 'DeepSeek-V4.1', status: 'failed' }] }), { status: 200 });
      }),
    );
    const overview = wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'expired', auth_expires_at: '2026-12-14T10:00:00Z' }} />);
    await waitFor(() => expect(screen.getByText('授权已过期')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByText('0 (0.0%)')).toBeInTheDocument());
    expect(screen.getByText('额度信息暂不可用')).toBeInTheDocument();
    expect(screen.queryByText('boom')).not.toBeInTheDocument();
    overview.unmount();

    const traffic = wrap(<TrafficBarCard points={[{ bucket: 'bad-iso', count: 2 }, { bucket: '2026-12-14T01:00:00Z', count: undefined as unknown as number }]} />);
    expect(screen.getAllByText('bad-iso').length).toBeGreaterThan(0);
    traffic.unmount();

    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('net err')));
    wrap(<ToolsPage />);
  });

  it('PlaygroundPage aborts in-flight stream when Stop is clicked', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: RequestInfo | URL, init?: RequestInit) => {
        if (String(url).includes('/models')) {
          return Promise.resolve(new Response(JSON.stringify({ data: [{ id: 'DeepSeek-V4.1' }] }), { status: 200 }));
        }
        return new Promise((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => {
            reject(new DOMException('Aborted', 'AbortError'));
          });
        });
      }),
    );
    wrap(<PlaygroundPage />);
    fireEvent.click(screen.getByText('任务调用'));
    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText('停止')).toBeInTheDocument());
    fireEvent.click(screen.getByText('停止'));
    await waitFor(() => expect(screen.getByText('发送')).toBeInTheDocument());
  });

  it('PlaygroundPage sends responses request with advanced parameters and handles non-text/error responses', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: RequestInfo | URL) => {
        if (String(url).includes('/models')) {
          return Promise.resolve(new Response(JSON.stringify({}), { status: 200 }));
        }
        return Promise.resolve(new Response(JSON.stringify({ raw_field: 'json-fallback' }), { status: 200 }));
      }),
    );
    wrap(<PlaygroundPage />);
    fireEvent.click(screen.getByText('任务调用'));
    fireEvent.click(screen.getByText('填充示例'));
    fireEvent.click(screen.getByText('高级参数'));
    await waitFor(() => expect(document.querySelector('[role="switch"]')).toBeTruthy());
    fireEvent.click(document.querySelector('[role="switch"]') as HTMLElement);
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText(/json-fallback/)).toBeInTheDocument());

    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('upstream failed')));
    fireEvent.click(screen.getByText('发送'));
    await waitFor(() => expect(screen.getByText(/upstream failed/)).toBeInTheDocument());
  });

  it('TrafficBarCard handles empty and single-point series, ToolsPage & ResponseDetailModal handle copy failure', async () => {
    const emptyCard = wrap(<TrafficBarCard points={[]} />);
    expect(screen.getByText(/暂无/)).toBeInTheDocument();
    emptyCard.unmount();

    const singleCard = wrap(<TrafficBarCard points={[{ bucket: undefined as unknown as string, count: 5 }]} />);
    expect(screen.getByText(/峰值 5/)).toBeInTheDocument();
    singleCard.unmount();

    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({}), { status: 200 })));
    const tools = wrap(<ToolsPage />);
    fireEvent.click(screen.getAllByRole('button', { name: /复\s*制/ })[0]);
    await waitFor(() => expect(screen.getByText(/复制失败/)).toBeInTheDocument());
    tools.unmount();

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ id: 'resp_2' }), { status: 200 })));
    wrap(<ResponseDetailModal responseId="resp_2" onClose={vi.fn()} />);
    await waitFor(() => expect(screen.getByText(/resp_2/)).toBeInTheDocument());
    fireEvent.click(screen.getByText('复制 JSON'));
    await waitFor(() => expect(screen.getByText(/复制失败/)).toBeInTheDocument());
  });

  it('PlaygroundPage disables image attachment for non-multimodal models', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({
      data: [{ id: 'Xing4.1-Preview', capabilities: { tools: true, reasoning: true, image: false } }],
    }), { status: 200 })));
    wrap(<PlaygroundPage />);
    await waitFor(() => expect(screen.getByText('当前模型不支持图片输入')).toBeInTheDocument());
    expect(screen.getByRole('button', { name: /上传图片/ })).toBeDisabled();
  });

  it('PlaygroundPage treats image capability arrays as multimodal', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({
      data: [{ id: 'Vision-Array', capabilities: ['image', 'reasoning'] }],
    }), { status: 200 })));
    wrap(<PlaygroundPage />);
    await waitFor(() => expect(screen.getByRole('button', { name: /上传图片/ })).toBeEnabled());
  });
});
