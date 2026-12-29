/**
 * 通用数值与时间格式化工具。
 */
import {
  HOURS_PER_DAY,
  LANG_EN_US,
  MINUTES_PER_HOUR,
  SCALE_BILLION,
  SCALE_HUNDRED_MILLION,
  SCALE_MILLION,
  SCALE_TEN_THOUSAND,
  SCALE_THOUSAND,
  SECONDS_PER_MINUTE,
  TIME_PAD_WIDTH,
} from '@/constants';

const DECIMAL_TWO = 2;
const MONTHS_EN = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

const AUTH_STATUS_META: Record<string, { labelKey: string; color: string }> = {
  authorized: { labelKey: 'overview.authorized', color: 'success' },
  environment: { labelKey: 'overview.authorized', color: 'success' },
  expired: { labelKey: 'overview.expiredAuth', color: 'error' },
  missing: { labelKey: 'overview.missingAuth', color: 'warning' },
  unauthenticated: { labelKey: 'overview.missingAuth', color: 'warning' },
};

/** 解析授权状态对应的 i18n 文案键与徽标颜色。 */
export function resolveAuthStatusMeta(status?: string) {
  return AUTH_STATUS_META[status ?? ''] ?? { labelKey: 'overview.missingAuth', color: 'warning' };
}

/** 授权是否已就绪：已授权或凭据来自环境变量均视为可用。 */
export function isAuthReadyStatus(status?: string | null): boolean {
  return status === 'authorized' || status === 'environment';
}

const AUTH_MODE_KEYS: Record<string, string> = {
  auto: 'auth.modeAuto',
  oauth: 'auth.modeOauth',
  environment: 'auth.modeEnv',
  env: 'auth.modeEnv',
  'codefree-o': 'auth.modeImport',
};

/** 将后端 auth_mode 枚举映射为用户可读的 i18n 文案键。 */
export function resolveAuthModeLabelKey(mode?: string | null): string {
  return AUTH_MODE_KEYS[(mode ?? '').toLowerCase()] ?? 'auth.modeAuto';
}

const RESPONSE_STATUS_META: Record<string, { labelKey: string; color: string }> = {
  completed: { labelKey: 'history.statusCompleted', color: 'success' },
  failed: { labelKey: 'history.statusFailed', color: 'error' },
};

/** 解析响应记录状态对应的 i18n 文案键与标签颜色。 */
export function resolveResponseStatusMeta(status?: string | null) {
  return RESPONSE_STATUS_META[(status ?? '').toLowerCase()] ?? { labelKey: 'history.statusInProgress', color: 'processing' };
}

/** 千分位格式化整数，缺省返回占位符。 */
export function formatInt(value?: number | null): string {
  if (typeof value !== 'number' || Number.isNaN(value)) return '—';
  return value.toLocaleString(LANG_EN_US);
}

/** 格式化亿/万级 token 额度显示（中文用亿/万，英文用 M/K）。 */
export function formatQuotaTokens(value?: number | null, isEn = false): string {
  if (typeof value !== 'number' || Number.isNaN(value)) return '0';
  if (isEn) {
    if (value >= SCALE_BILLION) return `${(value / SCALE_BILLION).toFixed(DECIMAL_TWO)}B`;
    if (value >= SCALE_MILLION) return `${(value / SCALE_MILLION).toFixed(DECIMAL_TWO)}M`;
    if (value >= SCALE_THOUSAND) return `${(value / SCALE_THOUSAND).toFixed(1)}K`;
    return String(value);
  }
  if (value >= SCALE_HUNDRED_MILLION) return `${(value / SCALE_HUNDRED_MILLION).toFixed(DECIMAL_TWO)} 亿`;
  if (value >= SCALE_TEN_THOUSAND) return `${(value / SCALE_TEN_THOUSAND).toFixed(1)} 万`;
  return String(value);
}

/** 解析 Go time.Duration 字符串（如 168h0m0s）为总秒数。 */
function parseDurationSec(raw: string): number | null {
  const m = raw.match(/^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/);
  if (!m) return null;
  const [, h, min, s] = m;
  if (!h && !min && !s) return null;
  const secPerHour = MINUTES_PER_HOUR * SECONDS_PER_MINUTE;
  return Number(h ?? 0) * secPerHour + Number(min ?? 0) * SECONDS_PER_MINUTE + Number(s ?? 0);
}

/** 将总小时数按中英文习惯格式化为天或小时。 */
function formatHoursUnit(totalHours: number, isEn: boolean): string {
  if (totalHours >= HOURS_PER_DAY && totalHours % HOURS_PER_DAY === 0) {
    const days = totalHours / HOURS_PER_DAY;
    return isEn ? `${days}d` : `${days} 天`;
  }
  const rounded = Number.isInteger(totalHours) ? String(totalHours) : totalHours.toFixed(1);
  return isEn ? `${rounded}h` : `${rounded} 小时`;
}

/** 将 Go 时长字符串（如 168h0m0s）向上转换为天/小时/分钟可读文本。 */
export function formatDurationHuman(raw?: string | null, isEn = false): string {
  if (!raw) return '—';
  const totalSec = parseDurationSec(raw);
  if (totalSec === null) return raw;
  const totalHours = totalSec / (MINUTES_PER_HOUR * SECONDS_PER_MINUTE);
  if (totalHours >= 1) return formatHoursUnit(totalHours, isEn);
  const mins = Math.max(1, Math.round(totalSec / SECONDS_PER_MINUTE));
  return isEn ? `${mins}m` : `${mins} 分钟`;
}

/** 将 ISO 时间串格式化为本地简洁可读时间（YYYY-MM-DD HH:mm:ss）。 */
export function formatLocalTime(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(TIME_PAD_WIDTH, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** 将 ISO 时间格式化为本地短时间（中文为“M月D日 HH:mm”，英文为“Mon D, HH:mm”）。 */
export function formatLocalShortTime(iso?: string | null, isEn = false): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(TIME_PAD_WIDTH, '0');
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  return isEn ? `${MONTHS_EN[d.getMonth()]} ${d.getDate()}, ${time}` : `${d.getMonth() + 1}月${d.getDate()}日 ${time}`;
}
