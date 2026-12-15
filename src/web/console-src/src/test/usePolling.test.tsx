import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { usePolling } from '@/hooks/usePolling';

/** 恢复被测试改写的 document.hidden，避免影响后续用例。 */
function setDocumentHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
}

describe('hooks/usePolling', () => {
  afterEach(() => {
    vi.useRealTimers();
    setDocumentHidden(false);
  });

  it('立即执行并按间隔轮询，卸载后停止', () => {
    vi.useFakeTimers();
    const callback = vi.fn();
    const { unmount } = renderHook(() => usePolling(callback, 1000));

    expect(callback).toHaveBeenCalledTimes(1);
    act(() => vi.advanceTimersByTime(2000));
    expect(callback).toHaveBeenCalledTimes(3);

    unmount();
    act(() => vi.advanceTimersByTime(2000));
    expect(callback).toHaveBeenCalledTimes(3);
  });

  it('页面不可见时暂停，恢复可见后立即补一次', () => {
    vi.useFakeTimers();
    setDocumentHidden(true);
    const callback = vi.fn();
    renderHook(() => usePolling(callback, 1000));

    expect(callback).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(2000));
    expect(callback).not.toHaveBeenCalled();

    setDocumentHidden(false);
    act(() => document.dispatchEvent(new Event('visibilitychange')));
    expect(callback).toHaveBeenCalledTimes(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(callback).toHaveBeenCalledTimes(2);
  });
});
