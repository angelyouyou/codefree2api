import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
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

  it('renders two quota rings without window status tags', () => {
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

    expect(screen.getByText('5 小时额度')).toBeInTheDocument();
    expect(screen.getByText('周额度')).toBeInTheDocument();
    expect(screen.queryByText('5 小时窗口')).not.toBeInTheDocument();
    expect(screen.queryByText('7 天窗口')).not.toBeInTheDocument();
    expect(screen.queryByText('计时中')).not.toBeInTheDocument();
    expect(screen.queryByText('未开始')).not.toBeInTheDocument();
    expect(screen.getByText('用量累计中')).toBeInTheDocument();
    expect(screen.getByText('80%')).toBeInTheDocument();
    expect(screen.getByText(/下次额度重置 12月22日/)).toBeInTheDocument();
    expect(screen.getByText('尚未产生用量')).toBeInTheDocument();
  });

  it('keeps large token amounts on one line', () => {
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: window('5H', { used: 51801000, limit: 165000000, usage_percent: 31 }),
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    const tokenLine = screen.getByText(/5180\.1 万 \/ 1\.65 亿/);
    expect(tokenLine).toHaveStyle({ whiteSpace: 'nowrap' });
  });

  it('renders off-hours status without VIP or timezone', async () => {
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
    expect(screen.queryByText(/非工作时段/)).not.toBeInTheDocument();
    expect(screen.queryByText(/不限额/)).not.toBeInTheDocument();
    expect(screen.queryByText(/VIP/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Asia\/Shanghai/)).not.toBeInTheDocument();
    expect(screen.getByText('尚未使用 · 发送第一条消息后开始 5 小时计时')).toBeInTheDocument();

    fireEvent.mouseEnter(screen.getByText('非工作时间 · 不限量'));
    await waitFor(() => expect(screen.getByText(/Token 仅在工作日 08:30–17:30 累计用量；非工作时间不累计用量。/)).toBeInTheDocument());
  });

  it('renders exhausted windows without window status tags', () => {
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
    expect(screen.queryByText('已用尽')).not.toBeInTheDocument();
    expect(screen.queryByText('计时中')).not.toBeInTheDocument();
    expect(screen.queryByText('未开始')).not.toBeInTheDocument();
    expect(screen.getAllByText(/额度已用尽 · 下次额度重置/)).toHaveLength(2);
    expect(screen.getAllByText('100%')).toHaveLength(2);
  });

  it('renders degraded quota as a status error', () => {
    wrap(<QuotaCard quota={quota({ status: 'DEGRADED' })} loading={false} onRefresh={() => { }} />);

    expect(screen.getByText('额度状态异常')).toBeInTheDocument();
    expect(screen.queryByText('用量累计中')).not.toBeInTheDocument();
  });

  it('renders degraded quota without fake zero usage', () => {
    const empty = (period: QuotaWindow['period']) =>
      window(period, { status: '' as QuotaWindow['status'], used: 0, limit: 0, usage_percent: 0 });
    wrap(
      <QuotaCard
        quota={quota({
          five_hour: empty('5H'),
          reason: 'REDIS_UNAVAILABLE',
          seven_day: empty('7D'),
          status: 'DEGRADED',
        })}
        loading={false}
        onRefresh={() => { }}
      />,
    );

    expect(screen.getByText('额度服务降级')).toBeInTheDocument();
    expect(screen.queryByText('剩余 0')).not.toBeInTheDocument();
    expect(screen.queryByText('尚未使用 · 发送第一条消息后开始 5 小时计时')).not.toBeInTheDocument();
    expect(screen.queryByText('尚未产生用量')).not.toBeInTheDocument();
    expect(screen.getAllByText('上游暂未返回额度数据，请稍后刷新。')).toHaveLength(2);
    expect(screen.getAllByText('— / —')).toHaveLength(2);
    expect(screen.queryByText('0%')).not.toBeInTheDocument();
  });

  it('ignores the upstream VIP flag when rendering status', () => {
    wrap(<QuotaCard quota={quota({ vip: true })} loading={false} onRefresh={() => { }} />);

    expect(screen.getByText('用量累计中')).toBeInTheDocument();
    expect(screen.queryByText(/VIP/)).not.toBeInTheDocument();
  });
});
