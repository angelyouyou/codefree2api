import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp, ConfigProvider } from 'antd';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { OnboardingCard } from '@/components/OnboardingCard';
import { UpgradeNoticeModal } from '@/components/UpgradeNoticeModal';
import { getReleaseNotes, getUserManual } from '@/content';
import { ThemeProvider, useTheme } from '@/contexts/ThemeContext';
import { LANG_EN_US, LANG_ZH_CN } from '@/constants';
import { ReleaseNotesPage, UsagePage } from '@/pages/docs/DocsPage';
import { consumeUpgradeNotice, dismissOnboarding, isOnboardingDismissed } from '@/utils/consoleState';
import { extractVersionSection, normalizeVersion } from '@/utils/releaseNotes';

const CURRENT_VERSION = /^## \[([^\]]+)\]/m.exec(getReleaseNotes(LANG_ZH_CN))?.[1] ?? '';

const SAMPLE_NOTES = [
  '# 版本发布说明',
  '',
  '## [0.0.1.21] - 2026-12-29',
  '',
  '### 新增',
  '',
  '- 新页面',
  '',
  '## [0.0.1.20] - 2026-12-18',
  '',
  '- 旧版本',
].join('\n');

function wrap(ui: React.ReactNode) {
  return render(
    <ThemeProvider>
      <ConfigProvider>
        <AntdApp>{ui}</AntdApp>
      </ConfigProvider>
    </ThemeProvider>,
  );
}

function LangSwitch() {
  const { setLang } = useTheme();
  return <button onClick={() => setLang(LANG_EN_US)}>switch-en</button>;
}

describe('release notes helpers', () => {
  it('normalizes version prefixes and extracts the matching section', () => {
    expect(normalizeVersion(' v0.0.1.21 ')).toBe('0.0.1.21');
    expect(extractVersionSection('', '0.0.1.21')).toBe('');
    expect(extractVersionSection(SAMPLE_NOTES, '')).toBe('');
    expect(extractVersionSection(SAMPLE_NOTES, '9.9.9')).toBe('');
    const latest = extractVersionSection(SAMPLE_NOTES, 'v0.0.1.21');
    expect(latest).toContain('## [0.0.1.21]');
    expect(latest).toContain('新页面');
    expect(latest).not.toContain('旧版本');
    const older = extractVersionSection(SAMPLE_NOTES, '0.0.1.20');
    expect(older).toContain('旧版本');
    expect(extractVersionSection('## 0.0.1.21\n## 0.0.1.20\n- x', '0.0.1.21')).toBe('## 0.0.1.21\n');
  });

  it('selects Chinese and English embedded documents', () => {
    expect(getUserManual(LANG_ZH_CN)).toContain('CodeFree 2API 使用说明');
    expect(getUserManual(LANG_EN_US)).toContain('CodeFree 2API User Guide');
    expect(CURRENT_VERSION).not.toBe('');
    expect(getReleaseNotes(LANG_ZH_CN)).toContain(CURRENT_VERSION);
    expect(getReleaseNotes(LANG_EN_US)).toContain('Release Notes');
  });
});

describe('console one-time state', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    window.localStorage.clear();
  });

  it('tracks onboarding dismissal and tolerates storage errors', () => {
    expect(isOnboardingDismissed()).toBe(false);
    dismissOnboarding();
    expect(isOnboardingDismissed()).toBe(true);
    const getItem = vi.spyOn(window.localStorage, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    const setItem = vi.spyOn(window.localStorage, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(isOnboardingDismissed()).toBe(false);
    expect(() => dismissOnboarding()).not.toThrow();
    getItem.mockRestore();
    setItem.mockRestore();
  });

  it('shows the upgrade notice only when the stored version is older or newer', () => {
    expect(consumeUpgradeNotice(undefined)).toBeNull();
    expect(consumeUpgradeNotice('')).toBeNull();
    expect(consumeUpgradeNotice('v0.0.1.21')).toBeNull();
    expect(consumeUpgradeNotice('0.0.1.21')).toBeNull();
    expect(consumeUpgradeNotice('v0.0.1.22')).toBe('0.0.1.22');
    window.localStorage.setItem('cf2api:console:last-seen-version', '');
    expect(consumeUpgradeNotice('v0.0.1.23')).toBeNull();
    const getItem = vi.spyOn(window.localStorage, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(consumeUpgradeNotice('v0.0.1.24')).toBeNull();
    getItem.mockRestore();
  });
});

describe('embedded docs pages', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders the user manual and switches to English', async () => {
    wrap(<><UsagePage /><LangSwitch /></>);
    expect(screen.getByTestId('usage-page')).toBeInTheDocument();
    expect(screen.getByText('安装、授权、接入客户端与常见问题；内容内嵌在控制台中，可离线阅读。')).toBeInTheDocument();
    expect(screen.getByText('CodeFree 2API 使用说明')).toBeInTheDocument();
    fireEvent.click(screen.getByText('switch-en'));
    await waitFor(() => expect(screen.getByText('CodeFree 2API User Guide')).toBeInTheDocument());
    expect(screen.getByText('User Guide', { selector: 'h4' })).toBeInTheDocument();
  });

  it('renders release notes in both languages', async () => {
    wrap(<><ReleaseNotesPage /><LangSwitch /></>);
    expect(screen.getByTestId('release-notes-page')).toBeInTheDocument();
    expect(screen.getByTestId('release-notes-page').textContent).toContain(CURRENT_VERSION);
    fireEvent.click(screen.getByText('switch-en'));
    await waitFor(() => expect(screen.getByText('Release Notes', { selector: 'h4' })).toBeInTheDocument());
    expect(screen.getByTestId('release-notes-page').textContent).toContain('Added');
  });
});

describe('OnboardingCard', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.location.hash = '';
  });

  afterEach(() => {
    cleanup();
    window.localStorage.clear();
  });

  it('hides when already dismissed', () => {
    dismissOnboarding();
    const { container } = wrap(<OnboardingCard />);
    expect(container.querySelector('[data-testid="onboarding-card"]')).toBeNull();
  });

  it('navigates to auth, integrations, and playground then hides', () => {
    const { unmount } = wrap(<OnboardingCard />);
    fireEvent.click(screen.getByRole('button', { name: '去完成授权' }));
    expect(window.location.hash).toBe('#auth');
    expect(isOnboardingDismissed()).toBe(true);
    expect(screen.queryByTestId('onboarding-card')).not.toBeInTheDocument();
    unmount();

    window.localStorage.clear();
    wrap(<OnboardingCard />);
    fireEvent.click(screen.getByRole('button', { name: '去接入管理' }));
    expect(window.location.hash).toBe('#tools');
    cleanup();

    window.localStorage.clear();
    wrap(<OnboardingCard />);
    fireEvent.click(screen.getByRole('button', { name: '去接口调试' }));
    expect(window.location.hash).toBe('#playground');
  });

  it('supports skipping the guide', () => {
    wrap(<OnboardingCard />);
    fireEvent.click(screen.getByRole('button', { name: '跳过引导' }));
    expect(isOnboardingDismissed()).toBe(true);
    expect(screen.queryByTestId('onboarding-card')).not.toBeInTheDocument();
  });
});

describe('UpgradeNoticeModal', () => {
  afterEach(() => {
    cleanup();
  });

  it('shows release notes and invokes close/view-all handlers', async () => {
    const onClose = vi.fn();
    const onViewAll = vi.fn();
    wrap(<UpgradeNoticeModal open version={CURRENT_VERSION} onClose={onClose} onViewAll={onViewAll} />);
    expect(screen.getByText(`本次更新 · ${CURRENT_VERSION}`)).toBeInTheDocument();
    expect(screen.getByTestId('upgrade-notes').textContent).toContain(CURRENT_VERSION);
    fireEvent.click(screen.getByRole('button', { name: '知道了' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: '查看完整版本发布说明' }));
    expect(onViewAll).toHaveBeenCalledTimes(1);
  });

  it('falls back when a version has no notes and follows English locale', async () => {
    wrap(<><UpgradeNoticeModal open version="9.9.9" onClose={() => {}} onViewAll={() => {}} /><LangSwitch /></>);
    expect(screen.getByTestId('upgrade-notes').textContent).toContain('该版本暂无发布说明');
    act(() => {
      fireEvent.click(screen.getByText('switch-en'));
    });
    expect(screen.getByTestId('upgrade-notes').textContent).toContain('No release notes for this version.');
  });

  it('renders current version notes in English', async () => {
    wrap(<><UpgradeNoticeModal open version={CURRENT_VERSION} onClose={() => {}} onViewAll={() => {}} /><LangSwitch /></>);
    fireEvent.click(screen.getByText('switch-en'));
    await waitFor(() => expect(screen.getByText(`What's new · ${CURRENT_VERSION}`)).toBeInTheDocument());
    expect(screen.getByTestId('upgrade-notes').textContent).toContain('Added');
  });
});
