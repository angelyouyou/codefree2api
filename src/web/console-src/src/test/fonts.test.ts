/**
 * 字体一致性回归：中文必须显式落到无衬线字体，避免 monospace 缺字时回退成仿宋。
 */
import { readFileSync } from 'node:fs';
import path from 'node:path';

const tokensCss = readFileSync(path.resolve(process.cwd(), 'src/styles/tokens.css'), 'utf8');
const globalCss = readFileSync(path.resolve(process.cwd(), 'src/styles/global.css'), 'utf8');
const antdTheme = readFileSync(path.resolve(process.cwd(), 'src/theme/antdTheme.ts'), 'utf8');
const CJK_SANS = ["'PingFang SC'", "'Microsoft YaHei'", "'Noto Sans SC'"];
const FORBIDDEN = /FangSong|仿宋|STFangsong|FangSong_GB2312|SimSun|宋体|Songti/i;

/** 取 CSS 中选择器对应规则体；找不到返回空串。 */
function ruleBody(css: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\s+/g, '\\s*');
  return css.match(new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? '';
}

/** 提取 CSS 中所有 font-family 声明值。 */
function fontDeclarations(css: string): string[] {
  return [...css.matchAll(/font-family\s*:\s*([^;]+);/g)].map((match) => match[1].trim());
}

describe('控制台字体一致性', () => {
  it('sans/mono 令牌都带中文字体回退', () => {
    expect(tokensCss).toMatch(/--ui-font-sans\s*:[^;]+sans-serif/);
    expect(tokensCss).toMatch(/--ui-font-mono\s*:[^;]+monospace/);
    for (const family of CJK_SANS) {
      expect(tokensCss).toContain(family);
    }
  });

  it('代码块与 Markdown 原生代码节点使用统一 mono 令牌', () => {
    expect(ruleBody(globalCss, '.code-block')).toContain('var(--ui-font-mono)');
    expect(globalCss).toMatch(/\bpre\s*,\s*code\s*,\s*kbd\s*,\s*samp\s*\{[^}]*var\(--ui-font-mono\)/);
  });

  it('空状态显式使用 sans 令牌，不继承到等宽字体', () => {
    expect(ruleBody(globalCss, '.ant-empty .ant-empty-description')).toContain('var(--ui-font-sans)');
  });

  it('所有字体声明都包含中文无衬线回退或引用令牌', () => {
    const declarations = [...fontDeclarations(tokensCss), ...fontDeclarations(globalCss)];
    expect(declarations.length).toBeGreaterThan(0);
    for (const value of declarations) {
      if (value.includes('var(--ui-font-') || value === 'inherit') continue;
      expect(value).toMatch(/PingFang SC|Microsoft YaHei|Noto Sans SC|sans-serif/);
    }
    expect(`${tokensCss}\n${globalCss}\n${antdTheme}`).not.toMatch(FORBIDDEN);
  });

  it('Ant Design 主题字体栈与 CSS 中文回退一致', () => {
    for (const family of CJK_SANS) {
      expect(antdTheme).toContain(family);
    }
  });
});
