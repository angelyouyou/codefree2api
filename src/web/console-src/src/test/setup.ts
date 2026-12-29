import '@testing-library/jest-dom/vitest';
import { configure } from '@testing-library/react';
import { beforeEach, vi } from 'vitest';
import i18n from '@/i18n';

configure({ asyncUtilTimeout: 5000 });

// 测试统一使用内存 localStorage：jsdom 在不同 Node 版本下有的提供真实 Storage、
// 有的直接缺失，而控制台的一次性引导/升级提示依赖它；统一替换后行为可预测，spy 也稳定。
const memoryStore = new Map<string, string>();
const memoryStorage = {
  getItem: (key: string) => (memoryStore.has(key) ? memoryStore.get(key) ?? null : null),
  setItem: (key: string, value: string) => { memoryStore.set(key, String(value)); },
  removeItem: (key: string) => { memoryStore.delete(key); },
  clear: () => { memoryStore.clear(); },
  key: (index: number) => Array.from(memoryStore.keys())[index] ?? null,
  get length() { return memoryStore.size; },
};
Object.defineProperty(window, 'localStorage', { value: memoryStorage, configurable: true });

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
