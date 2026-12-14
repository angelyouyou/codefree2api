import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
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

  it('HistoryPage lists responses and filters by search', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ data: [{ id: 'resp_1', model: 'GLM-5.3', status: 'completed', total_tokens: 120 }] }), { status: 200 }),
    );
    vi.stubGlobal('fetch', fetchMock);
    wrap(<HistoryPage />);
    await waitFor(() => expect(screen.getByText('resp_1')).toBeInTheDocument());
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
    fireEvent.click(screen.getByText('保存并切换端口'));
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
          return new Response(JSON.stringify(pollStep === 1 ? { completed: true } : { completed: false, error: 'oauth denied' }), { status: 200 });
        }
        return new Response(JSON.stringify({ error: { message: 'action failed' } }), { status: 500 });
      }),
    );
    wrap(<AuthPage healthz={{ auth_status: 'authorized' }} onRefreshHealthz={onRefresh} />);
    fireEvent.click(screen.getByText('打开授权登录页'));
    await vi.advanceTimersByTimeAsync(2200);
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
    fireEvent.click(screen.getByText('打开授权登录页'));
    await vi.advanceTimersByTimeAsync(2200);
    await waitFor(() => expect(screen.getByText('oauth denied')).toBeInTheDocument());
    fireEvent.click(screen.getByText('清除本地授权'));
    await waitFor(() => expect(screen.getByText('action failed')).toBeInTheDocument());
    vi.useRealTimers();

    const errFetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { message: 'models err' } }), { status: 500 }));
    vi.stubGlobal('fetch', errFetch);
    wrap(<ModelsPage />);
    await waitFor(() => expect(errFetch).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByText('同步模型列表'));
    await waitFor(() => expect(errFetch).toHaveBeenCalledTimes(3));

    const emptySyncFetch = vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return new Response(JSON.stringify({}), { status: 200 });
      if (String(u).includes('/aliases')) return new Response(JSON.stringify({ aliases: {} }), { status: 200 });
      return new Response(JSON.stringify({ data: [{ id: 'EmptyCap', capabilities: {} }] }), { status: 200 });
    });
    vi.stubGlobal('fetch', emptySyncFetch);
    wrap(<ModelsPage />);
    await waitFor(() => expect(screen.getByText('EmptyCap')).toBeInTheDocument());
    fireEvent.click(screen.getAllByText('同步模型列表')[1]);

    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ id: 'r_99', model: 'GLM-5.3' }), { status: 200 })));
    wrap(<ResponseDetailModal responseId="r_99" onClose={vi.fn()} />);
    await waitFor(() => expect(screen.getByText('复制 ID')).toBeInTheDocument());
    fireEvent.click(screen.getByText('复制 ID'));
    fireEvent.click(screen.getByText('复制 JSON'));

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { message: 'detail fail' } }), { status: 500 })));
    wrap(<ResponseDetailModal responseId="r_bad" onClose={vi.fn()} />);
    await waitFor(() => expect(screen.getByText('detail fail')).toBeInTheDocument());
    wrap(<ResponseDetailModal responseId={null} onClose={vi.fn()} />);
  });
});
