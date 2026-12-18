import { cleanup, render, screen } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import type { ComponentProps } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import type { QuotaSnapshot, QuotaWindow } from '@/api/generated/models';

type QuotaProp = ComponentProps<typeof QuotaCard>['quota'];

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

function window(period: QuotaWindow['period'], overrides: Partial<QuotaWindow> = {}): QuotaWindow {
  return {
    period,
    status: 'ACTIVE',
    used: 0,
    limit: 100,
    usage_percent: 0,
    warning_percent: 80,
    ...overrides,
  };
}

function quota(overrides: Partial<QuotaSnapshot> = {}): QuotaProp {
  return {
    available: true,
    quota: {
      can_upgrade: false,
      fetched_at: '2026-12-17T00:11:00Z',
      five_hour: window('5H'),
      grading_pending: false,
      level: 'L4',
      seven_day: window('7D'),
      stale: false,
      status: 'ACTIVE',
      vip: false,
      work_end: '17:30',
      work_start: '08:30',
      ...overrides,
    },
  };
}

describe('QuotaCard', () => {
  afterEach(() => cleanup());

  it('renders two quota rows with remaining percentages and footer meta', () => {
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: window('5H', { status: 'ACTIVE', used: 8000, limit: 10000, usage_percent: 80, reset_at: '2026-12-22T07:40:00Z' }),
          seven_day: window('7D', { status: 'NOT_STARTED', used: 0, limit: 600000000, usage_percent: 0 }),
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText('剩余额度')).toBeInTheDocument();
    expect(screen.getByText('5 小时额度')).toBeInTheDocument();
    expect(screen.getByText('周额度')).toBeInTheDocument();
    expect(screen.getByText('用量累计中')).toBeInTheDocument();
    expect(screen.getByText(/已用 80% · 剩余 20% · 额度恢复/)).toBeInTheDocument();
    expect(screen.getByText(/剩余 2000 \/ 1\.0 万 Token/)).toBeInTheDocument();
    expect(screen.getAllByRole('progressbar')[0]).toHaveAttribute('aria-valuenow', '80');
    expect(screen.getByText('尚未产生用量')).toBeInTheDocument();
    expect(screen.getByText('当前等级 L4')).toBeInTheDocument();
    expect(screen.getByText(/数据更新于/)).toBeInTheDocument();
  });

  it('keeps remaining token amounts on one line', () => {
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: window('5H', { used: 51801000, limit: 165000000, usage_percent: 31 }),
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText(/剩余 1\.13 亿 \/ 1\.65 亿 Token/)).toHaveStyle({ whiteSpace: 'nowrap' });
  });

  it('renders off-hours banner without VIP or timezone noise', () => {
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: window('5H', { status: 'NOT_STARTED' }),
          reason: 'OUTSIDE_WORK_TIME',
          seven_day: window('7D', { status: 'ACTIVE', used: 336000000, limit: 600000000, usage_percent: 56, reset_at: '2026-12-22T07:40:00Z' }),
          status: 'BYPASSED',
          vip: true,
          work_time_zone: 'Asia/Shanghai',
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText('非工作时间 · 不限量')).toBeInTheDocument();
    expect(screen.getByText('当前为非工作时间：可不限量使用，且不累计用量。')).toBeInTheDocument();
    expect(screen.queryByText(/VIP/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Asia\/Shanghai/)).not.toBeInTheDocument();
    expect(screen.getByText('尚未使用 · 发送第一条消息后开始 5 小时计时')).toBeInTheDocument();
  });

  it('renders exhausted windows with zero remaining and a red banner', () => {
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: window('5H', { status: 'EXHAUSTED', used: 165000000, limit: 165000000, usage_percent: 100, reset_at: '2026-12-22T07:40:00Z' }),
          seven_day: window('7D', { status: 'EXHAUSTED', used: 600000000, limit: 600000000, usage_percent: 100, reset_at: '2026-12-22T07:40:00Z' }),
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText('额度已用尽')).toBeInTheDocument();
    expect(screen.getAllByText('已用尽')).toHaveLength(2);
    expect(screen.getAllByText(/额度已用尽 · 额度恢复/)).toHaveLength(2);
    expect(screen.getByText('额度已用尽，额度恢复后可继续使用。')).toBeInTheDocument();
    expect(screen.getAllByRole('progressbar').map((bar) => bar.getAttribute('aria-valuenow'))).toEqual(['100', '100']);
  });

  it('renders degraded quota without fake zero usage when no history exists', () => {
    const empty = (period: QuotaWindow['period']) =>
      window(period, { status: '' as QuotaWindow['status'], used: 0, limit: 0, usage_percent: 0 });
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: empty('5H'),
          reason: 'REDIS_UNAVAILABLE',
          seven_day: empty('7D'),
          stale: true,
          status: 'DEGRADED',
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText('暂无额度管控')).toBeInTheDocument();
    expect(screen.getByText('当前暂无额度管控，不会限制使用。')).toBeInTheDocument();
    expect(screen.getByText('暂无历史额度记录，请稍后点击右上角「刷新」重试。')).toBeInTheDocument();
    expect(screen.getAllByText('暂未获取到额度数据')).toHaveLength(2);
    expect(screen.queryByText(/0%/)).not.toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  });

  it('shows last recorded values with a delay hint when degraded but history exists', () => {
    wrap(
      <QuotaCard
        quota={quota({
          data_at: '2026-12-17T07:35:00Z',
          five_hour: window('5H', { used: 45000000, limit: 165000000, usage_percent: 27 }),
          reason: 'REDIS_UNAVAILABLE',
          seven_day: window('7D', { used: 390000000, limit: 600000000, usage_percent: 65 }),
          stale: true,
          status: 'DEGRADED',
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getAllByText(/数据可能延迟 · 上次记录/)).toHaveLength(2);
    expect(screen.getByText('额度数据暂时无法获取，请稍后点击右上角「刷新」重试。')).toBeInTheDocument();
    expect(screen.getByText(/剩余 1\.20 亿 \/ 1\.65 亿 Token/)).toBeInTheDocument();
    expect(screen.getByText(/剩余 2\.10 亿 \/ 6\.00 亿 Token/)).toBeInTheDocument();
  });

  it('ignores the upstream VIP flag when rendering status', () => {
    wrap(<QuotaCard quota={quota({ vip: true })} loading={false} onRefresh={() => { }} />);

    expect(screen.getByText('用量累计中')).toBeInTheDocument();
    expect(screen.queryByText(/VIP/)).not.toBeInTheDocument();
  });
});
