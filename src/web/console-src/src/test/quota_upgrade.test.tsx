import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import type { QuotaUpgradeRecord, QuotaUpgradeResponse } from '@/api/generated/models';

const I18N = {
  'overview.quotaUpgradeApplied': '升级成功，当前等级 L6',
} as const;

const UPGRADE_BUTTON = /升级到|Upgrade quota/;
const CONFIRM_OK = /确\s*定/;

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
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} onUpgrade={vi.fn()} />);
    expect(screen.queryByRole('button', { name: UPGRADE_BUTTON })).toBeNull();
  });

  it('点击升级按钮但未确认时不调用 onUpgrade', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'APPLIED' }) as never);
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={() => {}} onUpgrade={onUpgrade} />);

    fireEvent.click(screen.getByRole('button', { name: UPGRADE_BUTTON }));
    const ok = await screen.findByRole('button', { name: CONFIRM_OK });
    expect(onUpgrade).not.toHaveBeenCalled();

    fireEvent.click(ok);
    await waitFor(() => expect(onUpgrade).toHaveBeenCalledTimes(1));
  });

  it('APPLIED 显示成功提示并刷新', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'APPLIED' }) as never);
    const onRefresh = vi.fn();
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={onRefresh} onUpgrade={onUpgrade} />);

    fireEvent.click(screen.getByRole('button', { name: UPGRADE_BUTTON }));
    fireEvent.click(await screen.findByRole('button', { name: CONFIRM_OK }));

    expect(await screen.findByText(I18N['overview.quotaUpgradeApplied'])).toBeInTheDocument();
    await waitFor(() => expect(onRefresh).toHaveBeenCalled());
  });

  it('失败显示错误信息', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => { throw new Error('boom'); });
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={() => {}} onUpgrade={onUpgrade} />);

    fireEvent.click(screen.getByRole('button', { name: UPGRADE_BUTTON }));
    fireEvent.click(await screen.findByRole('button', { name: CONFIRM_OK }));

    expect(await screen.findByText('boom')).toBeInTheDocument();
    await waitFor(() => expect(onUpgrade).toHaveBeenCalledTimes(1));
  });

  it('PENDING_SYNC 显示同步提示', async () => {
    const onUpgrade = vi.fn(async (): Promise<QuotaUpgradeResponse> => ({ status: 'PENDING_SYNC' }) as never);
    wrap(<QuotaCard quota={quotaData(true)} loading={false} onRefresh={() => {}} onUpgrade={onUpgrade} />);

    fireEvent.click(screen.getByRole('button', { name: UPGRADE_BUTTON }));
    fireEvent.click(await screen.findByRole('button', { name: CONFIRM_OK }));
    await waitFor(() => expect(onUpgrade).toHaveBeenCalled());
  });

  it('展开历史展示记录', async () => {
    const loadUpgradeHistory = vi.fn(async (): Promise<QuotaUpgradeRecord[]> => ([
      { from_level: 'L4', to_level: 'L5', status: 'APPLIED', created_at: '2026-12-17T13:00:00+08:00' },
      { from_level: 'L5', to_level: 'L6', status: 'FAILED', message: '当前不满足升级条件', created_at: '2026-12-17T14:00:00+08:00' },
    ]) as never);
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} loadUpgradeHistory={loadUpgradeHistory} />);

    fireEvent.click(screen.getByText('额度等级升级记录'));
    await waitFor(() => expect(loadUpgradeHistory).toHaveBeenCalled());
    expect(await screen.findByText(/L4/)).toBeInTheDocument();
    expect(screen.getByText('当前不满足升级条件')).toBeInTheDocument();
  });

  it('历史加载失败显示错误', async () => {
    const loadUpgradeHistory = vi.fn(async (): Promise<QuotaUpgradeRecord[]> => { throw new Error('history boom'); });
    wrap(<QuotaCard quota={quotaData(false)} loading={false} onRefresh={() => {}} loadUpgradeHistory={loadUpgradeHistory} />);

    fireEvent.click(screen.getByText('额度等级升级记录'));
    expect(await screen.findByText('history boom')).toBeInTheDocument();
    await waitFor(() => expect(loadUpgradeHistory).toHaveBeenCalled());
  });
});
