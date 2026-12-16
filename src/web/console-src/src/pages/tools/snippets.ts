/**
 * 接入管理代码片段生成器：为 cURL、Codex、Claude Code、OmO、OpenAI SDK 生成即时配置代码。
 */
import { API_PATHS, PRODUCT_DISPLAY_NAME } from '@/constants';

export type ClientKind = 'curl' | 'codex' | 'claude' | 'omo' | 'openai';

/** 根据网关基址与模型生成对应客户端的接入示例。 */
export function buildClientSnippet(kind: ClientKind, baseUrl: string, model: string): string {
  const m = model || 'DeepSeek-V4.1-Flash-1017-TokenPlan';
  const v1Base = `${baseUrl}${API_PATHS.V1_BASE}`;
  const map: Record<ClientKind, string> = {
    curl: `curl ${baseUrl}${API_PATHS.V1_CHAT_COMPLETIONS} \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer \${OPENAI_API_KEY:-codefree}" \\
  -d '{"model":"${m}","messages":[{"role":"user","content":"Hello"}]}'`,
    codex: `# ~/.codex/config.toml
model_provider = "codefree"
model = "${m}"

[model_providers.codefree]
name = "${PRODUCT_DISPLAY_NAME}"
base_url = "${v1Base}"
env_key = "OPENAI_API_KEY"
wire_api = "responses"`,
    claude: `export ANTHROPIC_BASE_URL="${baseUrl}"
export ANTHROPIC_AUTH_TOKEN="codefree"
export ANTHROPIC_MODEL="${m}"
claude`,
    omo: `// opencode / oh-my-opencode provider config
{
  "provider": {
    "codefree": {
      "npm": "@ai-sdk/openai-compatible",
      "options": { "baseURL": "${v1Base}", "apiKey": "codefree" },
      "models": { "${m}": { "name": "${m}" } }
    }
  }
}`,
    openai: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${v1Base}",
  apiKey: process.env.OPENAI_API_KEY || "codefree",
});
const res = await client.chat.completions.create({
  model: "${m}",
  messages: [{ role: "user", content: "Hello" }],
});`,
  };
  return map[kind];
}
