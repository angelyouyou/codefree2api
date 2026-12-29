import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/api/client', () => ({
  consoleApi: {
    getQuota: vi.fn(async () => ({ available: true, quota: {} })),
    getRequestHistory: vi.fn(async () => ({ data: [] })),
    getRequests: vi.fn(async () => ({ data: [] })),
    getModelUsage: vi.fn(async () => ({ data: [] })),
    upgradeQuota: vi.fn(),
    getQuotaUpgrades: vi.fn(async () => []),
  },
}));

import { consoleApi } from '@/api/client';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { OverviewPage } from '@/pages/overview/OverviewPage';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

describe('OverviewPage auth link', () => {
  beforeEach(() => {
    window.location.hash = '';
    vi.mocked(consoleApi.getQuota).mockReset();
    vi.mocked(consoleApi.getQuota).mockResolvedValue({ available: true, quota: {} } as never);
  });

  it('授权过期时显示去授权管理并跳转 #auth', async () => {
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'expired' }} />);
    const link = screen.getByText('去授权管理');
    fireEvent.click(link);
    expect(window.location.hash).toBe('#auth');
    await act(async () => {});
  });

  it('已授权不显示去授权管理', async () => {
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'authorized' }} />);
    await act(async () => {});
    expect(screen.queryByText('去授权管理')).not.toBeInTheDocument();
  });

  it('环境变量凭据（environment）视为已授权，不显示去授权管理', async () => {
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'environment' }} />);
    await act(async () => {});
    expect(screen.queryByText('去授权管理')).not.toBeInTheDocument();
    const authCard = screen.getByText('账号授权').closest('[class*="ant-card"]');
    expect(within(authCard as HTMLElement).getByText('已授权')).toBeInTheDocument();
  });

  it('额度卡已给出授权入口时全页仅保留一个去授权管理', async () => {
    vi.mocked(consoleApi.getQuota).mockResolvedValue({ available: false, reason: 'not_configured' } as never);
    wrap(<OverviewPage healthz={{ status: 'ok', auth_status: 'unauthorized' }} />);
    await act(async () => {});

    expect(screen.getAllByText('去授权管理')).toHaveLength(1);

    const authCard = screen.getByText('账号授权').closest('[class*="ant-card"]');
    expect(authCard).not.toBeNull();
    expect(within(authCard as HTMLElement).queryByText('去授权管理')).toBeNull();
  });
});
