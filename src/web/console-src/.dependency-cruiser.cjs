/**
 * @file .dependency-cruiser.cjs
 * @description 控制台前端架构分层与循环依赖守卫（对齐 ZhiYu-Backend/frontend）。
 */
module.exports = {
  forbidden: [
    {
      name: 'no-circular',
      severity: 'error',
      comment: '禁止模块间循环引用（A -> B -> A）。',
      from: {},
      to: { circular: true },
    },
    {
      name: 'no-component-depend-on-page',
      severity: 'error',
      comment: '通用组件（src/components/）严禁反向依赖业务页面（src/pages/）。',
      from: { path: '^src/components/' },
      to: { path: '^src/pages/' },
    },
    {
      name: 'no-utils-depend-on-ui',
      severity: 'error',
      comment: '纯工具层（src/utils/）严禁反向依赖 UI 组件、页面或布局。',
      from: { path: '^src/utils/' },
      to: { path: '^(src/components/|src/pages/|src/layouts/)' },
    },
    {
      name: 'no-api-depend-on-ui',
      severity: 'error',
      comment: '数据接口层（src/api/）严禁依赖 UI 组件、页面或布局。',
      from: { path: '^src/api/' },
      to: { path: '^(src/components/|src/pages/|src/layouts/)' },
    },
    {
      name: 'no-constants-depend-on-app',
      severity: 'error',
      comment: '常量层（src/constants/）必须保持零业务依赖。',
      from: { path: '^src/constants/' },
      to: { path: '^(src/api/|src/components/|src/contexts/|src/layouts/|src/pages/|src/router/|src/utils/)' },
    },
    {
      name: 'no-page-cross-depend',
      severity: 'error',
      comment: '业务页面之间严禁横向依赖其他页面的 *Page.tsx 入口组件。',
      from: { path: '^src/pages/' },
      to: { path: '^src/pages/[^/]+/[^/]+Page\\.(t|j)sx?$' },
    },
    {
      name: 'no-leaf-depend-on-router',
      severity: 'error',
      comment: 'api/utils 层严禁反向依赖路由表（src/router/）。',
      from: { path: '^(src/api/|src/utils/)' },
      to: { path: '^src/router/' },
    },
  ],
  options: {
    doNotFollow: { path: 'node_modules' },
    exclude: { path: '^src/test/' },
    tsConfig: { fileName: 'tsconfig.json' },
    enhancedResolveOptions: {
      exportsFields: ['exports'],
      conditionNames: ['import', 'require', 'node', 'default'],
    },
  },
};
