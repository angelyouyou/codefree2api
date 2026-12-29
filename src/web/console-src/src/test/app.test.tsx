import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider, Grid } from 'antd';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { ThemeProvider, useTheme } from '@/contexts/ThemeContext';
import { ConsoleLayout } from '@/layouts/ConsoleLayout';

function mockApiFetch() {
  return vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    const body = url.includes('/healthz')
      ? { status: 'ok', auth_status: 'authorized', version: 'v1.0.0', platform: 'darwin/arm64', database: 'ok' }
      : url.includes('/settings')
        ? { configurable: true, port_mode: 'fixed', port: 7864, listen_addr: '127.0.0.1:7864', version: 'v1.0.50', platform: 'darwin/arm64' }
        : { data: [], aliases: {} };
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
  });
}

describe('App shell, i18n, and theme', () => {
  beforeEach(() => {
    window.location.hash = '#overview';
    vi.stubGlobal('fetch', mockApiFetch());
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    document.documentElement.classList.remove('dark');
  });

  it('renders shell and switches theme + language', async () => {
    render(<App />);
    await waitFor(() => expect(screen.getByTestId('overview-page')).toBeInTheDocument());

    fireEvent.click(screen.getByTestId('theme-toggle'));
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(document.cookie).toContain('console-theme=dark');

    fireEvent.click(screen.getByTestId('lang-toggle'));
    await waitFor(() => expect(screen.getByText('Online')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('lang-toggle'));
    await waitFor(() => expect(screen.getByText('在线')).toBeInTheDocument());

    fireEvent.click(screen.getByTestId('about-toggle'));
    await waitFor(() => expect(screen.getByText('MIT License')).toBeInTheDocument());
    const closeBtn = document.querySelector('.ant-modal-close') as HTMLButtonElement;
    if (closeBtn) fireEvent.click(closeBtn);

    fireEvent.click(screen.getByRole('button', { name: '收起侧栏' }));
    fireEvent.click(screen.getByText('模型管理'));
    await waitFor(() => expect(window.location.hash).toBe('#models'));
  });

  it('ThemeContext reads dark cookie, updates meta tag, and throws outside provider', () => {
    function Broken() {
      useTheme();
      return null;
    }
    expect(() => render(<Broken />)).toThrow(/ThemeProvider/);
    const meta = document.createElement('meta');
    meta.name = 'theme-color';
    document.head.appendChild(meta);
    document.cookie = 'console-theme=dark; path=/';
    function Probe() {
      const { setLang, isDark, toggleTheme } = useTheme();
      return (
        <button onClick={() => { setLang('en-US'); toggleTheme(); }}>{isDark ? 'dark-ok' : 'light-ok'}</button>
      );
    }
    render(<ThemeProvider><Probe /></ThemeProvider>);
    expect(screen.getByText('dark-ok')).toBeInTheDocument();
    fireEvent.click(screen.getByText('dark-ok'));
    expect(screen.getByText('light-ok')).toBeInTheDocument();
    expect(meta.getAttribute('content')).toBe('#f6f7f9');
    meta.remove();
    document.cookie = 'console-theme=; max-age=0; path=/';
  });

  it('ConsoleLayout supports mobile drawer open, navigation, and close', async () => {
    const bpSpy = vi.spyOn(Grid, 'useBreakpoint').mockReturnValue({ md: false });
    const onNav = vi.fn();
    const mobile = render(
      <ThemeProvider>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <ConsoleLayout route="overview" onNavigate={onNav} liveStatus={{ state: 'online', version: 'v1.0.0' }} healthz={null}>
            <div>mobile-body</div>
          </ConsoleLayout>
        </ConfigProvider>
      </ThemeProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: '收起侧栏' }));
    await waitFor(() => expect(screen.getByText('模型管理')).toBeInTheDocument());
    fireEvent.click(screen.getByText('模型管理'));
    expect(onNav).toHaveBeenCalledWith('models');
    mobile.unmount();
    bpSpy.mockRestore();

    const desktopBp = vi.spyOn(Grid, 'useBreakpoint').mockReturnValue({ md: true });
    const desktop = render(
      <ThemeProvider>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <ConsoleLayout route="overview" onNavigate={onNav} liveStatus={{ state: 'degraded', version: 'v1.0.0' }} healthz={null}>
            <div>desktop-body</div>
          </ConsoleLayout>
        </ConfigProvider>
      </ThemeProvider>,
    );
    expect(screen.getByText('授权异常')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '收起侧栏' }));
    fireEvent.click(screen.getByRole('button', { name: '展开侧栏' }));
    desktop.unmount();
    desktopBp.mockRestore();
  });

  it('navigates to #about and renders metadata', async () => {
    window.location.hash = '#about';
    render(<App />);
    await waitFor(() => expect(screen.getByText('MIT License')).toBeInTheDocument());
    expect(screen.getByText('darwin/arm64')).toBeInTheDocument();
  });

  it('treats environment credentials as online in header', async () => {
    const base = mockApiFetch();
    vi.stubGlobal('fetch', vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
      if (String(input).includes('/healthz')) {
        return new Response(
          JSON.stringify({ status: 'ok', auth_status: 'environment', auth_mode: 'environment', version: 'v1.0.0', platform: 'darwin/arm64', database: 'ok' }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return base(input);
    }));
    render(<App />);
    await waitFor(() => expect(screen.getByText('在线')).toBeInTheDocument());
  });
});
