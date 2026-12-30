import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider, Grid } from 'antd';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { getReleaseNotes } from '@/content';
import { LANG_ZH_CN } from '@/constants';
import { ThemeProvider, useTheme } from '@/contexts/ThemeContext';
import { ConsoleLayout } from '@/layouts/ConsoleLayout';

const CURRENT_VERSION = /^## \[([^\]]+)\]/m.exec(getReleaseNotes(LANG_ZH_CN))?.[1] ?? '';

function mockApiFetch(settingsVersion = 'v1.0.50', failSettings = false) {
  return vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input);
    if (failSettings && url.includes('/settings')) throw new Error('offline');
    const body = url.includes('/healthz')
      ? { status: 'ok', auth_status: 'authorized', version: 'v0.0.1.21', platform: 'darwin/arm64', database: 'ok' }
      : url.includes('/settings')
        ? { configurable: true, port_mode: 'fixed', port: 7864, listen_addr: '127.0.0.1:7864', version: settingsVersion, platform: 'darwin/arm64' }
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

describe('App documentation routes and upgrade notice', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.location.hash = '#about';
    vi.stubGlobal('fetch', mockApiFetch(`v${CURRENT_VERSION}`));
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    window.localStorage.clear();
  });

  it('opens release notes from the about page and about dialog', async () => {
    render(<App />);
    await waitFor(() => expect(screen.getByText('MIT License')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /查看更新/ }));
    await waitFor(() => expect(screen.getByTestId('release-notes-page')).toBeInTheDocument());
    expect(window.location.hash).toBe('#releases');

    fireEvent.click(screen.getByTestId('about-toggle'));
    await waitFor(() => expect(screen.getAllByText('MIT License').length).toBeGreaterThan(0));
    const viewNotes = screen.getAllByRole('button', { name: /查看更新/ }).pop();
    expect(viewNotes).toBeTruthy();
    if (viewNotes) fireEvent.click(viewNotes);
    await waitFor(() => expect(screen.getByTestId('release-notes-page')).toBeInTheDocument());
    expect(window.location.hash).toBe('#releases');
  });

  it('renders the usage help page under the help route', async () => {
    window.location.hash = '#help';
    render(<App />);
    await waitFor(() => expect(screen.getByTestId('help-page')).toBeInTheDocument());
    expect(screen.getByTestId('help-page').textContent).toContain('CodeFree 2API 使用说明');
    expect(screen.getByText('使用说明', { selector: '.ant-breadcrumb-link' })).toBeInTheDocument();
    expect(screen.getByText('使用帮助', { selector: '.ant-breadcrumb-link' })).toBeInTheDocument();
  });

  it('shows a one-time upgrade notice and jumps to release notes', async () => {
    window.localStorage.setItem('cf2api:console:last-seen-version', '0.0.0.1');
    render(<StrictMode><App /></StrictMode>);
    await waitFor(() => expect(screen.getByText(`本次更新 · ${CURRENT_VERSION}`)).toBeInTheDocument());
    expect(screen.getByTestId('upgrade-notes').textContent).toContain(CURRENT_VERSION);
    fireEvent.click(screen.getByRole('button', { name: '查看更新' }));
    await waitFor(() => expect(screen.getByTestId('release-notes-page')).toBeInTheDocument());
    expect(window.location.hash).toBe('#releases');
  });

  it('records the first-launch version without showing the notice', async () => {
    render(<App />);
    await waitFor(() => expect(screen.getByText('MIT License')).toBeInTheDocument());
    expect(screen.queryByText(/本次更新/)).not.toBeInTheDocument();
    expect(window.localStorage.getItem('cf2api:console:last-seen-version')).toBe(CURRENT_VERSION);
  });

  it('ignores settings failures when bootstrapping the console', async () => {
    vi.stubGlobal('fetch', mockApiFetch(`v${CURRENT_VERSION}`, true));
    render(<App />);
    await waitFor(() => expect(screen.getByText('MIT License')).toBeInTheDocument());
    expect(screen.queryByText(/本次更新/)).not.toBeInTheDocument();
  });
});
