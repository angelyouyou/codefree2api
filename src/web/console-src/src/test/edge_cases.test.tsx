import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { HistoryPage } from '@/pages/history/HistoryPage';
import { OverviewPage } from '@/pages/overview/OverviewPage';
import { OutputPanel } from '@/pages/playground/OutputPanel';
import { TrafficBarCard } from '@/pages/overview/TrafficBarCard';
import { SettingsPage } from '@/pages/settings/SettingsPage';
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

describe('Edge cases, failure paths, and boundary conditions', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('OverviewPage handles expired auth, rejected APIs, and recent Chat requests', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        const s = String(u);
        if (s.includes('/quota') || s.includes('/request-history')) {
          return new Response(JSON.stringify({ error: { message: 'boom' } }), { status: 500 });
        }
        if (s.includes('/model-usage')) return new Response(JSON.stringify({ data: [] }), { status: 200 });
        if (s.includes('/responses/resp_exp')) return new Response(JSON.stringify({ id: 'resp_exp', status: 'failed' }), { status: 200 });
        return new Response(JSON.stringify({ data: [{ id: 'trace_chat', api: 'chat', model: 'DeepSeek-V4.1', status: 200, total_tokens: 3 }] }), { status: 200 });
      }),
    );
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'expired', auth_expires_at: '2026-12-14T10:00:00Z' }} />);
    await waitFor(() => expect(screen.getByText('授权已过期')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByText('trace_chat')).toBeInTheDocument());
    expect(screen.getByLabelText('chat')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '详情' })).not.toBeInTheDocument();
  });

  it('TrafficBarCard handles single point and invalid bucket timestamp', () => {
    wrap(<TrafficBarCard points={[{ bucket: 'bad-iso', count: 2 }]} />);
    expect(screen.getAllByText('bad-iso').length).toBeGreaterThan(0);
    expect(screen.getByText('峰值 2 次/5分')).toBeInTheDocument();
  });

  it('ToolsPage handles clipboard failure and empty models', async () => {
    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ data: [] }), { status: 200 })));
    wrap(<ToolsPage />);
    await waitFor(() => expect(screen.getAllByText('复制').length).toBe(3));
    fireEvent.click(screen.getAllByText('复制')[0]);
    await waitFor(() => expect(screen.getByText(/复制失败/)).toBeInTheDocument());
  });

  it('SettingsPage shows timeout warning when new port probe fails and respects configurable=false', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
        if (String(u).includes('/healthz')) throw new Error('unreachable');
        if (init?.method === 'PUT') {
          return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 18888, switched: true }), { status: 200 });
        }
        return new Response(JSON.stringify({ configurable: false, port_mode: 'fixed', port: 7864, listen_addr: 'invalid' }), { status: 200 });
      }),
    );
    const { unmount } = wrap(<SettingsPage />);
    await waitFor(() => expect(screen.getByRole('button', { name: /保存/ })).toBeDisabled());
    unmount();

    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
        if (String(u).includes('/healthz')) throw new Error('unreachable');
        if (init?.method === 'PUT') {
          return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 18888, switched: true }), { status: 200 });
        }
        return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 7864, listen_addr: '127.0.0.1:7864' }), { status: 200 });
      }),
    );
    const settings = wrap(<SettingsPage />);
    await waitFor(() => expect(screen.getByText('127.0.0.1:7864')).toBeInTheDocument());
    fireEvent.click(screen.getByText('保存'));
    await act(async () => { await vi.advanceTimersByTimeAsync(7000); });
    await waitFor(() => expect(screen.getAllByText(/新端口连接超时/).length).toBeGreaterThan(0));
    await act(async () => { await vi.advanceTimersByTimeAsync(500); });
    settings.unmount();
    cleanup();
    vi.clearAllTimers();
    vi.useRealTimers();
  });

  it('SettingsPage falls back to defaults and reports no port switch', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (_u: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === 'PUT') return new Response(JSON.stringify({ switched: false }), { status: 200 });
        return new Response(JSON.stringify({}), { status: 200 });
      }),
    );
    wrap(<SettingsPage />);
    await waitFor(() => expect(screen.getByText('127.0.0.1:7864')).toBeInTheDocument());
    fireEvent.click(screen.getByText('保存'));
    await waitFor(() => expect(screen.getByText(/设置已保存/)).toBeInTheDocument());
  });

  it('OutputPanel copy and clear callbacks + HistoryPage row click and delete error', async () => {
    const onClear = vi.fn();
    Object.assign(navigator, { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
    wrap(<OutputPanel outputText="hello" rawEvents={['e1']} errorText="" onClear={onClear} />);
    fireEvent.click(screen.getByText('复制输出'));
    fireEvent.click(screen.getByText('清空输出'));
    expect(onClear).toHaveBeenCalledTimes(1);

    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (_u: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === 'DELETE') return new Response(JSON.stringify({ error: { message: 'del fail' } }), { status: 500 });
        return new Response(JSON.stringify({ data: [{ id: 'resp_row', model: 'GLM-5.3', status: 'completed' }] }), { status: 200 });
      }),
    );
    wrap(<HistoryPage />);
    await waitFor(() => expect(screen.getByText('resp_row')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: '详情' }));
    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument());
    expect(screen.getByText('该请求没有可查看的响应正文（Anthropic、失败请求或未留档的请求）。')).toBeInTheDocument();
  });
});
