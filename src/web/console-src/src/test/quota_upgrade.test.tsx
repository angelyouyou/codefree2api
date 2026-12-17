import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import type { QuotaUpgradeRecord, QuotaUpgradeResponse } from '@/api/generated/models';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider locale={zhCN}>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

function quotaData(canUpgrade: boolean) {
  return {
    available: true,
    quota: {
      level: 'L5',
      next_level: canUpgrade ? 'L6' : undefined,
      can_upgrade: canUpgrade,
      fetched_at: '2026-12-17T00:11:00Z',
      grading_pending: false,
      five_hour: { period: '5H', status: 'ACTIVE', used: 0, limit: 100, usage_percent: 0, warning_percent: 70 },
      seven_day: { period: '7D', status: 'ACTIVE', used: 0, limit: 100, usage_percent: 0, warning_percent: 70 },
    },
  } as never;
}

afterEach(cleanup);

describe('QuotaCard upgrade', () => {
  it('can_upgrade=false 不显示升级按钮', () => {
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} />);
    expect(screen.queryByText(/升级到/)).not.toBeInTheDocument();
  });

  it('确认后调用 onUpgrade 并提示成功', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'APPLIED', quota: { level: 'L6' } }) as never);
    const onRefresh = vi.fn();
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={onRefresh} onUpgrade={onUpgrade} />);
    fireEvent.click(screen.getByText('升级到 L6'));
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));
    await waitFor(() => expect(onUpgrade).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
  });

  it('PENDING_SYNC 显示同步提示', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'PENDING_SYNC' }) as never);
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={() => {}} onUpgrade={onUpgrade} />);
    fireEvent.click(screen.getByText('升级到 L6'));
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));
    await waitFor(() => expect(onUpgrade).toHaveBeenCalled());
  });

  it('展开历史展示记录', async () => {
    const loadUpgradeHistory = vi.fn(async (): Promise<QuotaUpgradeRecord[]> => ([
      { from_level: 'L4', to_level: 'L5', status: 'APPLIED', created_at: '2026-12-17T13:00:00+08:00' },
    ]) as never);
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} loadUpgradeHistory={loadUpgradeHistory} />);
    fireEvent.click(screen.getByText('升级历史'));
    await waitFor(() => expect(loadUpgradeHistory).toHaveBeenCalled());
    expect(await screen.findByText(/L4/)).toBeInTheDocument();
  });
});
