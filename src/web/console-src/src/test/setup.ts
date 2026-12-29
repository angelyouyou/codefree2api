import '@testing-library/jest-dom/vitest';
import { configure } from '@testing-library/react';
import { beforeEach, vi } from 'vitest';
import i18n from '@/i18n';

configure({ asyncUtilTimeout: 5000 });

// jsdom 默认 about:blank 没有 localStorage；控制台的一次性引导/升级提示依赖它，
// 测试环境补一个内存实现，浏览器里仍使用真实 Storage。
if (!window.localStorage) {
  const store = new Map<string, string>();
  const memoryStorage = {
    getItem: (key: string) => (store.has(key) ? store.get(key) ?? null : null),
    setItem: (key: string, value: string) => { store.set(key, String(value)); },
    removeItem: (key: string) => { store.delete(key); },
    clear: () => { store.clear(); },
    key: (index: number) => Array.from(store.keys())[index] ?? null,
    get length() { return store.size; },
  };
  Object.defineProperty(window, 'localStorage', { value: memoryStorage, configurable: true });
}

beforeEach(async () => {
  await i18n.changeLanguage('zh-CN');
});

Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  })),
});

globalThis.ResizeObserver = class ResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
};

// jsdom 没实现伪元素的样式查询，antd 的滚动条测量（ScrollLocker）会带伪元素参数调用
// getComputedStyle，于是每条弹层用例都往 stderr 打一行 "Not implemented"。
// 这里忽略伪元素参数、返回元素本身的样式：测的是布局逻辑，不测 ::before/::after。
const nativeGetComputedStyle = window.getComputedStyle.bind(window);
window.getComputedStyle = ((element: Element) => nativeGetComputedStyle(element)) as typeof window.getComputedStyle;
