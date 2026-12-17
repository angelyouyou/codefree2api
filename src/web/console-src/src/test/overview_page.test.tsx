import { act, fireEvent, render, screen } from '@testing-library/react';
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
  beforeEach(() => { window.location.hash = ''; });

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
});
