/**
 * 前端 ESLint 质量门禁配置：
 * - 圈复杂度 <= 10（与 Go 侧 check-complexity.py 对齐）
 * - 单函数 NBNC（非空非注释行）<= 50（React 组件函数与工具函数统一约束）
 */
import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import globals from 'globals';
import tseslint from 'typescript-eslint';

export default tseslint.config(
  { ignores: ['dist', 'coverage', 'scripts', 'src/api/generated'] },
  {
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    files: ['src/**/*.{ts,tsx}'],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
    plugins: {
      'react-hooks': reactHooks,
      'react-refresh': reactRefresh,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'react-refresh/only-export-components': ['warn', { allowConstantExport: true }],
      complexity: ['error', 10],
      'max-depth': ['error', 4],
      'no-console': ['error', { allow: ['warn', 'error', 'info'] }],
      'max-lines-per-function': [
        'error',
        { max: 50, skipBlankLines: true, skipComments: true },
      ],
      '@typescript-eslint/no-magic-numbers': [
        'error',
        { ignore: [0, 1], ignoreArrayIndexes: true, ignoreDefaultValues: true },
      ],
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['..', '../*'],
              message: '禁止使用 .. 相对路径导入，请统一使用 @/ 别名。',
            },
          ],
        },
      ],
      'no-restricted-syntax': [
        'error',
        {
          selector: "Literal[value='Content-Type']",
          message: '禁止裸字符串 "Content-Type"，请使用 @/constants 中的 HEADER_CONTENT_TYPE。',
        },
        {
          selector: "Literal[value='application/json']",
          message: '禁止裸字符串 "application/json"，请使用 @/constants 中的 CONTENT_TYPE_JSON。',
        },
        {
          selector: "Literal[value='zh-CN']",
          message: '禁止裸字符串 "zh-CN"，请使用 @/constants 中的 LANG_ZH_CN。',
        },
        {
          selector: "Literal[value='en-US']",
          message: '禁止裸字符串 "en-US"，请使用 @/constants 中的 LANG_EN_US。',
        },
      ],
    },
  },
  {
    files: ['src/constants/**/*.ts'],
    rules: {
      '@typescript-eslint/no-magic-numbers': 'off',
      'no-restricted-syntax': 'off',
    },
  },
  {
    files: ['src/test/**/*.{ts,tsx}'],
    rules: {
      'max-lines-per-function': 'off',
      complexity: 'off',
      '@typescript-eslint/no-magic-numbers': 'off',
      'no-restricted-syntax': 'off',
    },
  },
  {
    files: ['src/contexts/**/*.tsx'],
    rules: {
      'react-refresh/only-export-components': 'off',
    },
  },
);
