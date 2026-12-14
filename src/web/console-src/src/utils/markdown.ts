/**
 * 安全 Markdown 渲染工具：
 * 使用 marked 解析 Markdown 后经 DOMPurify 严格清洗，
 * 拦截 <script>、javascript: 协议及内联事件属性以防 XSS。
 */
import DOMPurify from 'dompurify';
import { marked } from 'marked';

marked.setOptions({
  breaks: true,
  gfm: true,
});

/** 将 Markdown 文本渲染为安全的 HTML 字符串。 */
export function renderSafeMarkdown(markdownText: string): string {
  if (!markdownText) return '';
  const rawHtml = marked.parse(markdownText, { async: false });
  return DOMPurify.sanitize(rawHtml, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed'],
    FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover'],
  });
}
