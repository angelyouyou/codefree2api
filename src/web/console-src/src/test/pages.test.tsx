import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { AuthPage } from '@/pages/auth/AuthPage';
import { HistoryPage } from '@/pages/history/HistoryPage';
import { ResponseDetailModal } from '@/pages/history/ResponseDetailModal';
import { ModelsPage } from '@/pages/models/ModelsPage';
import { SettingsPage } from '@/pages/settings/SettingsPage';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

describe('Console business pages', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('HistoryPage lists all-protocol requests', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ data: [{ id: 'trace_1', api: 'responses', model: 'GLM-5.3', status: 200, total_tokens: 120, response_id: 'resp_1' }] }), { status: 200 }),
    );
    vi.stubGlobal('fetch', fetchMock);
    wrap(<HistoryPage />);
    await waitFor(() => expect(screen.getByText('trace_1')).toBeInTheDocument());
    expect(screen.queryByRole('columnheader', { name: '协议' })).not.toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: '模型' })).toBeInTheDocument();
  });

  it('ModelsPage reports an up-to-date catalog instead of syncing zero models', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') {
        return new Response(JSON.stringify({ count: 0, synced: true, last_synced_at: '2026-12-15T11:00:00Z' }), { status: 200 });
      }
      if (String(u).includes('/aliases')) return new Response(JSON.stringify({ aliases: {} }), { status: 200 });
      return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3', capabilities: {} }], last_synced_at: '2026-12-15T11:00:00Z' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<ModelsPage />);
    await waitFor(() => expect(screen.getByText('GLM-5.3')).toBeInTheDocument());
    fireEvent.click(screen.getByText('同步模型列表'));
    await waitFor(() => expect(screen.getByText('模型目录已是最新，没有新增模型')).toBeInTheDocument());
    expect(screen.queryByText('已同步 0 个模型')).not.toBeInTheDocument();
  });

  it('HistoryPage shows request and response in one detail modal', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      if (String(u).includes('/console/api/requests')) {
        return new Response(
          JSON.stringify({
            data: [
              { id: 'trace_chat', api: 'chat', model: 'GLM-5.3', status: 200, total_tokens: 12, response_id: 'resp_chat' },
              { id: 'trace_resp', api: 'responses', model: 'Qwen-3', status: 502, total_tokens: 1 },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ id: 'resp_chat', status: 'completed' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<HistoryPage />);

    await waitFor(() => expect(screen.getByText('trace_chat')).toBeInTheDocument());
    expect(screen.getByText('Qwen-3')).toBeInTheDocument();
    const callsBeforeSearch = fetchMock.mock.calls.length;
    fireEvent.change(screen.getByPlaceholderText('搜索请求 ID / 模型 / 协议...'), { target: { value: 'chat' } });
    await waitFor(() => expect(screen.queryByText('trace_resp')).not.toBeInTheDocument());
    expect(screen.getByText('trace_chat')).toBeInTheDocument();
    // 搜索是本地过滤，不能因为输入再发一次请求（审计 M4 的空查询覆盖回归）。
    expect(fetchMock).toHaveBeenCalledTimes(callsBeforeSearch);

    fireEvent.click(screen.getByRole('button', { name: '详情' }));
    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument());
    expect(screen.getByText('请求摘要')).toBeInTheDocument();
    expect(screen.getByText('响应正文')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText(/"id": "resp_chat"/)).toBeInTheDocument());
  });

  it('HistoryPage marks interrupted 2xx requests and hides unknown usage', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            data: [{
              id: 'trace_cut',
              api: 'chat',
              model: 'GLM-5.3',
              status: 200,
              prompt_tokens: 0,
              completion_tokens: 0,
              total_tokens: 0,
              error: 'context canceled',
            }],
          }),
          { status: 200 },
        ),
      ),
    );
    wrap(<HistoryPage />);

    await waitFor(() => expect(screen.getByText('trace_cut')).toBeInTheDocument());
    expect(screen.getByText('已中断')).toBeInTheDocument();
    expect(screen.getAllByText('—').length).toBeGreaterThanOrEqual(3);
  });

  it('ModelsPage displays models and aliases', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        const s = String(u);
        const payload = s.includes('/aliases')
          ? { aliases: { fast: 'GLM-5.3' } }
          : {
              data: [
                { id: 'GLM-5.3', display_name: 'GLM 5.3', context_window: 200000, max_input_tokens: 184000, max_output_tokens: 16000, capabilities: { image: true, reasoning: true, tools: true } },
                { id: 'Qwen-3', capabilities: ['vision'] },
                { id: 'Legacy', capabilities: [] },
              ],
            };
        return new Response(JSON.stringify(payload), { status: 200 });
      }),
    );
    wrap(<ModelsPage />);
    await waitFor(() => expect(screen.getAllByText('GLM-5.3').length).toBeGreaterThan(0));
    expect(screen.getByText('GLM 5.3')).toBeInTheDocument();
    expect(screen.getByText('200,000')).toBeInTheDocument();
    expect(screen.getByText('推理')).toBeInTheDocument();
    expect(screen.getByDisplayValue('fast')).toBeInTheDocument();
  });

  it('SettingsPage loads port settings and saves', async () => {
    const fetchMock = vi.fn().mockImplementation(async (_u: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 7864, switched: false }), { status: 200 });
      }
      return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 7864, listen_addr: '127.0.0.1:7864' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<SettingsPage />);
    await waitFor(() => expect(screen.getByText('127.0.0.1:7864')).toBeInTheDocument());
    fireEvent.click(screen.getByText('保存'));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  });

  it('AuthPage opens authorization_url and submits manual callback URL', async () => {
    const onRefresh = vi.fn();
    const openSpy = vi.fn();
    vi.stubGlobal('open', openSpy);
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
      if (String(u).includes('/start')) {
        return new Response(JSON.stringify({ authorization_url: 'https://auth.example/login', state: 'st-1' }), { status: 200 });
      }
      return new Response(JSON.stringify({ completed: false }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<AuthPage healthz={{ auth_status: 'missing' }} onRefreshHealthz={onRefresh} />);
    fireEvent.click(screen.getByText('打开授权登录页'));
    await waitFor(() => expect(openSpy).toHaveBeenCalledWith('https://auth.example/login', '_blank', 'noopener,noreferrer'));

    const input = screen.getByPlaceholderText(/粘贴登录成功后跳转的页面地址或授权码/);
    fireEvent.change(input, { target: { value: 'http://127.0.0.1:7864/oauth2callback?code=1&state=2' } });
    fireEvent.click(screen.getByText('提交授权'));
    await waitFor(() => expect(onRefresh).toHaveBeenCalledTimes(1));
  });

  it('AuthPage marks every step finished with a check once authorized', () => {
    wrap(<AuthPage healthz={{ auth_status: 'authorized' }} onRefreshHealthz={vi.fn()} />);
    const finished = document.querySelectorAll('.ant-steps-item-finish');
    expect(finished).toHaveLength(3);
    finished.forEach((item) => {
      expect(item.querySelector('.ant-steps-item-icon .anticon-check-circle')).toBeInTheDocument();
    });
  });

  it('AuthPage treats environment credentials as authorized', () => {
    wrap(<AuthPage healthz={{ auth_status: 'environment', auth_mode: 'environment' }} onRefreshHealthz={vi.fn()} />);
    expect(screen.getByText('已授权')).toBeInTheDocument();
    expect(document.querySelectorAll('.ant-steps-item-finish')).toHaveLength(3);
  });

  it('AuthPage handles polling completion/error and ModelsPage/ResponseDetailModal handle errors & copy', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.stubGlobal('open', vi.fn());
    const onRefresh = vi.fn();
    let pollStep = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        const s = String(u);
        if (s.includes('/start')) return new Response(JSON.stringify({ authorization_url: 'https://a.test', state: 's1' }), { status: 200 });
        if (s.includes('/status')) {
          pollStep += 1;
          return new Response(JSON.stringify({ completed: pollStep === 1 }), { status: 200 });
        }
        return new Response(JSON.stringify({ error: { message: 'action failed' } }), { status: 500 });
      }),
    );
    const authPage = wrap(<AuthPage healthz={{ auth_status: 'authorized' }} onRefreshHealthz={onRefresh} />);
    fireEvent.click(screen.getByText('重新授权登录'));
    await act(async () => { await vi.advanceTimersByTimeAsync(2200); });
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
    fireEvent.click(screen.getByText('重新授权登录'));
    await act(async () => { await vi.advanceTimersByTimeAsync(2200); });
    // 第二轮轮询返回未完成：不应再触发一次健康检查刷新。
    expect(onRefresh).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText('清除本地授权'));
    await waitFor(() => expect(screen.getByText('action failed')).toBeInTheDocument());
    authPage.unmount();
    cleanup();
    vi.clearAllTimers();
    vi.useRealTimers();

    const errFetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { message: 'models err' } }), { status: 500 }));
    vi.stubGlobal('fetch', errFetch);
    wrap(<ModelsPage />);
    await waitFor(() => expect(errFetch).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByText('同步模型列表'));
    await waitFor(() => expect(errFetch).toHaveBeenCalledTimes(3));
    await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    cleanup();

    const emptySyncFetch = vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return new Response(JSON.stringify({}), { status: 200 });
      if (String(u).includes('/aliases')) return new Response(JSON.stringify({ aliases: {} }), { status: 200 });
      return new Response(JSON.stringify({ data: [{ id: 'EmptyCap', capabilities: {} }] }), { status: 200 });
    });
    vi.stubGlobal('fetch', emptySyncFetch);
    wrap(<ModelsPage />);
    await waitFor(() => expect(screen.getByText('EmptyCap')).toBeInTheDocument());
    fireEvent.click(screen.getByText('同步模型列表'));
    await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    cleanup();

    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ id: 'r_99', model: 'GLM-5.3' }), { status: 200 })));
    wrap(<ResponseDetailModal responseId="r_99" onClose={vi.fn()} />);
    await waitFor(() => expect(screen.getByText('复制 ID')).toBeInTheDocument());
    fireEvent.click(screen.getByText('复制 ID'));
    fireEvent.click(screen.getByText('复制 JSON'));
    await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    cleanup();

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { message: 'detail fail' } }), { status: 500 })));
    wrap(<ResponseDetailModal responseId="r_bad" onClose={vi.fn()} />);
    await waitFor(() => expect(screen.getByText('detail fail')).toBeInTheDocument());
    wrap(<ResponseDetailModal responseId={null} onClose={vi.fn()} />);
  });
});
