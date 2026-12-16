/**
 * 模型厂商官方图标组件：使用 @lobehub/icons-static-svg 官方彩色品牌 SVG
 * （DeepSeek、Qwen、Claude、Gemini、OpenAI），GLM 使用智谱 BigModel 官方图标，
 * TeleXing/Xing 使用 TeleAI 官方标识。
 */
import { RobotOutlined } from '@ant-design/icons';
import claudeIcon from '@lobehub/icons-static-svg/icons/claude-color.svg';
import deepseekIcon from '@lobehub/icons-static-svg/icons/deepseek-color.svg';
import geminiIcon from '@lobehub/icons-static-svg/icons/gemini-color.svg';
import openaiIcon from '@lobehub/icons-static-svg/icons/openai.svg';
import qwenIcon from '@lobehub/icons-static-svg/icons/qwen-color.svg';
// 智谱 BigModel 官方 favicon：https://bigmodel.cn/static/images/favicon.png
import bigmodelIcon from '@/assets/bigmodel.png';
// 中国电信 TeleAI 官方标识：https://www.teleai.com.cn
import teleaiIcon from '@/assets/teleai.png';

const ICON_SIZE = 16;

interface VendorRule {
  pattern: RegExp;
  label: string;
  src: string;
}

const VENDOR_RULES: readonly VendorRule[] = [
  { pattern: /deepseek/i, label: 'DeepSeek', src: deepseekIcon },
  { pattern: /glm|zhipu|chatglm/i, label: 'Zhipu BigModel', src: bigmodelIcon },
  { pattern: /qwen/i, label: 'Qwen', src: qwenIcon },
  { pattern: /xing|tele/i, label: 'TeleAI Xing', src: teleaiIcon },
  { pattern: /claude|anthropic/i, label: 'Claude', src: claudeIcon },
  { pattern: /gemini/i, label: 'Gemini', src: geminiIcon },
  { pattern: /gpt|openai|o1|o3|o4/i, label: 'OpenAI', src: openaiIcon },
];

/** 根据模型 ID 渲染对应厂商官方图标。 */
export function ModelVendorIcon({ modelId }: { modelId: string }) {
  const matched = VENDOR_RULES.find((rule) => rule.pattern.test(modelId));
  if (!matched) {
    return <RobotOutlined style={{ color: 'var(--ui-primary)', flexShrink: 0 }} />;
  }
  return (
    <img
      src={matched.src}
      alt={matched.label}
      title={matched.label}
      width={ICON_SIZE}
      height={ICON_SIZE}
      style={{ display: 'inline-block', flexShrink: 0, objectFit: 'contain' }}
    />
  );
}

/** 渲染带厂商图标的模型名称标签。 */
export function ModelBadge({ modelId, className }: { modelId: string; className?: string }) {
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, minWidth: 0, maxWidth: '100%' }}>
      <ModelVendorIcon modelId={modelId} />
      {/* minWidth:0 是 flex 子项能收缩的前提；否则长模型名会越出列宽，压到相邻列上。 */}
      <span className={className} title={modelId} style={{ minWidth: 0, flex: '1 1 auto', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
        {modelId}
      </span>
    </span>
  );
}
