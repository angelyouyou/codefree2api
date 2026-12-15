/**
 * @file 统一轮询 hook：固定间隔、页面不可见时暂停、卸载清理。
 */
import { useEffect, useRef } from 'react';

/** 轮询选项。 */
export interface PollingOptions {
  /** 为 false 时暂停（用于授权流程这类按需启动的轮询）。 */
  enabled?: boolean;
  /** 挂载后是否立刻执行一次；默认 true。 */
  immediate?: boolean;
}

/**
 * 统一轮询：固定间隔、页面不可见时暂停、卸载时清理，并始终调用最新的回调。
 *
 * 回调放在 ref 里，避免调用方每次渲染生成新函数导致定时器反复重建；
 * 页面重新可见时立即补一次，避免切回标签页后看到过期数据。
 */
export function usePolling(
  callback: () => void | Promise<void>,
  intervalMs: number,
  options: PollingOptions = {},
): void {
  const { enabled = true, immediate = true } = options;
  const savedCallback = useRef(callback);

  useEffect(() => {
    savedCallback.current = callback;
  }, [callback]);

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return undefined;

    let timer: number | null = null;
    let stopped = false;

    const tick = () => {
      if (!stopped && !document.hidden) void savedCallback.current();
    };
    const start = () => {
      if (timer === null) timer = window.setInterval(tick, intervalMs);
    };
    const stop = () => {
      if (timer !== null) {
        window.clearInterval(timer);
        timer = null;
      }
    };
    const onVisibilityChange = () => {
      if (document.hidden) {
        stop();
        return;
      }
      tick();
      start();
    };

    if (immediate && !document.hidden) tick();
    start();
    document.addEventListener('visibilitychange', onVisibilityChange);

    return () => {
      stopped = true;
      stop();
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [enabled, immediate, intervalMs]);
}
