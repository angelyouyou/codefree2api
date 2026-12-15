import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { AuthPage } from '@/pages/auth/AuthPage';
import { HistoryPage } from '@/pages/history/HistoryPage';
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

describe('Branch coverage for App routes, Auth, Models, History, Settings', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('App renders offline state and switches across routes', async () => {
    window.location.hash = '#history';
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('network down')));
    render(<App />);
    await waitFor(() => expect(screen.getByText('离线')).toBeInTheDocument());

    const collapseBtn = screen.getByRole('button', { name: /收起侧栏|展开侧栏/ });
    fireEvent.click(collapseBtn);

    for (const hash of ['#playground', '#auth', '#models', '#tools', '#settings']) {
      window.location.hash = hash;
      fireEvent(window, new HashChangeEvent('hashchange'));
    }
    await waitFor(() => expect(screen.getByText('保存')).toBeInTheDocument());
  });

  it('ModelsPage syncs upstream and saves aliases', async () => {
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
      const s = String(u);
      if (s.includes('/refresh')) return new Response(JSON.stringify({ count: 1, last_synced_at: '2026-12-14T11:00:00Z' }), { status: 200 });
      if (s.includes('/aliases') && init?.method === 'PUT') return new Response(JSON.stringify({ aliases: {} }), { status: 200 });
      if (s.includes('/aliases')) return new Response(JSON.stringify({ aliases: { fast: 'GLM-5.3' } }), { status: 200 });
      return new Response(JSON.stringify({ data: [{ id: 'GLM-5.3', capabilities: ['tools'] }], last_synced_at: '2026-12-14T11:00:00Z', auto_sync_interval_seconds: 3600 }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<ModelsPage />);
    await waitFor(() => expect(screen.getAllByText('GLM-5.3').length).toBeGreaterThan(0));
    expect(screen.getByText(/最后同步：/)).toBeInTheDocument();
    expect(screen.getByText('每 1 小时自动同步')).toBeInTheDocument();
    fireEvent.click(screen.getByText('同步模型列表'));
    fireEvent.click(screen.getByText('新增一行'));
    fireEvent.click(screen.getByText('保存'));
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
  });

  it('HistoryPage opens detail modal and AuthPage logs out', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (u: RequestInfo | URL) => {
        if (String(u).includes('/responses/resp_1')) {
          return new Response(JSON.stringify({ id: 'resp_1', status: 'failed' }), { status: 200 });
        }
        return new Response(JSON.stringify({ data: [{ id: 'resp_1', model: 'GLM-5.3', status: 'failed' }] }), { status: 200 });
      }),
    );
    wrap(<HistoryPage />);
    await waitFor(() => expect(screen.getByText('resp_1')).toBeInTheDocument());

    const onRefresh = vi.fn();
    wrap(<AuthPage healthz={{ auth_status: 'authorized', auth_mode: 'auto', auth_user_id: '3***4', auth_account: 'z***n@chinatelecom.cn' }} onRefreshHealthz={onRefresh} />);
    expect(screen.getByText('z***n@chinatelecom.cn (3***4)')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /重新授权登录/ })).toBeInTheDocument();
    fireEvent.click(screen.getByText('清除本地授权'));
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
  });

  it('SettingsPage toggles auto mode and handles port switch', async () => {
    const navigate = vi.fn();
    const fetchMock = vi.fn().mockImplementation(async (u: RequestInfo | URL, init?: RequestInit) => {
      if (String(u).includes('/healthz')) return new Response('', { status: 200 });
      if (init?.method === 'PUT') {
        return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 17864, switched: true, listen_addr: '127.0.0.1:17864' }), { status: 200 });
      }
      return new Response(JSON.stringify({ configurable: true, port_mode: 'auto', port: 7864, listen_addr: '127.0.0.1:7864' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<SettingsPage navigate={navigate} />);
    await waitFor(() => expect(screen.getByText('127.0.0.1:7864')).toBeInTheDocument());
    fireEvent.click(screen.getByText('手动指定固定端口'));
    expect(screen.getByText(/端口号（1024/)).toBeInTheDocument();
    fireEvent.click(screen.getByText('保存'));
    await waitFor(() => expect(screen.getByText(/正在跳转到新地址/)).toBeInTheDocument());
    await waitFor(() => expect(navigate).toHaveBeenCalledWith('http://localhost:17864/console/#settings'));
  });

  it('SettingsPage shows error alert on save failure', async () => {
    const fetchMock = vi.fn().mockImplementation(async (_u: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') return new Response(JSON.stringify({ error: { message: 'port busy' } }), { status: 400 });
      return new Response(JSON.stringify({ configurable: true, port_mode: 'fixed', port: 7864, listen_addr: '127.0.0.1:7864' }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    wrap(<SettingsPage />);
    await waitFor(() => expect(screen.getByText('127.0.0.1:7864')).toBeInTheDocument());
    fireEvent.click(screen.getByText('保存'));
    await waitFor(() => expect(screen.getAllByText('port busy').length).toBeGreaterThan(0));
  });
});
