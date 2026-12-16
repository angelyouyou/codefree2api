import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ModelBadge } from '@/components/ModelVendorIcon';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { ModelUsageCard } from '@/pages/overview/ModelUsageCard';
import { QuotaCard } from '@/pages/overview/QuotaCard';
import { RecentRequestsCard } from '@/pages/overview/RecentRequestsCard';
import { ToolsPage } from '@/pages/tools/ToolsPage';
import type { ModelUsageItem, RequestItem } from '@/api/generated/models';

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

const request = (overrides: Partial<RequestItem>): RequestItem => ({
  api: 'chat',
  completion_tokens: 0,
  created_at: '2026-12-15T11:00:00Z',
  error: '',
  id: 'req_1',
  latency_ms: 100,
  model: 'GLM-5.3',
  prompt_tokens: 0,
  response_id: '',
  status: 200,
  total_tokens: 0,
  ...overrides,
});

const usage = (overrides: Partial<ModelUsageItem>): ModelUsageItem => ({
  completion_tokens: 0,
  count: 1,
  model: 'GLM-5.3',
  prompt_tokens: 0,
  ...overrides,
});

describe('Overview cards and Tools install commands', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('ModelUsageCard formats B/M/K tokens and hides zero-token rows', () => {
    wrap(
      <ModelUsageCard
        usage={[
          usage({ model: 'B-Model', count: 3, prompt_tokens: 1_500_000_000 }),
          usage({ model: 'M-Model', count: 2, prompt_tokens: 750_000, completion_tokens: 750_000 }),
          usage({ model: 'K-Model', count: 1, prompt_tokens: 750, completion_tokens: 750 }),
          usage({ model: 'Zero-Model', count: 0 }),
        ]}
      />,
    );
    expect(screen.getByText('1.5B Token')).toBeInTheDocument();
    expect(screen.getByText('1.5M Token')).toBeInTheDocument();
    expect(screen.getByText('1.5K Token')).toBeInTheDocument();
    expect(screen.getByText('0 (0.0%)')).toBeInTheDocument();
  });

  it('RecentRequestsCard colors Anthropic rows and marks missing usage', () => {
    wrap(
      <RecentRequestsCard
        recent={[
          request({ id: 'chat_1', api: 'chat', total_tokens: 3 }),
          request({ id: 'resp_1', api: 'responses', total_tokens: 2 }),
          request({ id: 'anthropic_1', api: 'anthropic', total_tokens: 0, error: 'context canceled' }),
        ]}
      />,
    );
    expect(screen.getByLabelText('anthropic')).toBeInTheDocument();
    expect(screen.getByText('—')).toBeInTheDocument();
  });

  it('uses the official BigModel icon for GLM models', () => {
    wrap(<ModelBadge modelId="GLM-5.3" />);
    const icon = screen.getByAltText('Zhipu BigModel');
    expect(icon).toHaveAttribute('src', expect.stringContaining('bigmodel'));
  });

  it('uses the official TeleAI icon for Xing models', () => {
    wrap(<ModelBadge modelId="Xing4.1-Preview" />);
    const icon = screen.getByAltText('TeleAI Xing');
    expect(icon).toHaveAttribute('src', expect.stringContaining('teleai'));
  });

  it('QuotaCard gives actionable guidance for upstream failures', () => {
    wrap(<QuotaCard quota={{ available: false, reason: 'upstream_error', message: '上游返回 HTTP 500：boom' }} loading={false} onRefresh={() => { }} />);
    expect(screen.getByText(/暂时无法连接上游额度服务/)).toBeInTheDocument();
    expect(screen.queryByText(/HTTP 500|boom/)).not.toBeInTheDocument();
    expect(screen.queryByText('去授权管理')).not.toBeInTheDocument();
  });

  it('ToolsPage copies install commands for both clipboard outcomes', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ data: [] }), { status: 200 })));
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    wrap(<ToolsPage />);
    await waitFor(() => expect(screen.getAllByText('复制')).toHaveLength(3));

    fireEvent.click(screen.getAllByText('复制')[1]);
    await waitFor(() => expect(screen.getByText('已复制')).toBeInTheDocument());

    writeText.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(screen.getAllByText('复制')[2]);
    await waitFor(() => expect(screen.getByText('复制失败，请手动复制')).toBeInTheDocument());
  });
});
