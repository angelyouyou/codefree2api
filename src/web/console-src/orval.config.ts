import { defineConfig } from 'orval';

export default defineConfig({
  api: {
    input: {
      target: './openapi.json',
      parserOptions: {
        validate: true,
      },
    },
    output: {
      mode: 'tags-split',
      target: 'src/api/generated',
      schemas: 'src/api/generated/models',
      client: 'fetch',
      httpClient: 'fetch',
      mock: false,
      override: {
        mutator: {
          path: 'src/api/mutator.ts',
          name: 'customFetch',
        },
      },
    },
  },
});
