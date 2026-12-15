/**
 * 近 1 小时并发分布平滑面积图：对齐 /console/api/request-history（bucket + count）真实结构，
 * 使用三次贝塞尔平滑曲线 + 渐变面积填充 + 分时段悬停提示。
 */
import { Card, Empty, Space, Tag, Tooltip, Typography } from 'antd';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { FONT_SIZE_SM, FONT_SIZE_XS, SPACING_SM, TIME_PAD_WIDTH } from '@/constants';
import type { RequestHistoryPoint } from '@/api/generated/models';
import { formatLocalTime } from '@/utils/format';

interface TrafficBarCardProps {
  points: RequestHistoryPoint[];
}

const SVG_W = 480;
const SVG_H = 128;
const TRAFFIC_CARD_MIN_HEIGHT = 300;
const PAD_TOP = 20;
const PAD_BOTTOM = 8;
const HALF = 0.5;
const GRID_Q1 = 0.25;
const GRID_Q3 = 0.75;
const GRID_STEPS = [GRID_Q1, HALF, GRID_Q3, 1];
const TREND_STROKE_W = 2.2;
const CURVE_DIVISOR = 6;
const DIV_TWO = 2;

/** 将 ISO 时间桶格式化为 HH:mm 标签。 */
function formatBucketLabel(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(TIME_PAD_WIDTH, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 将纵坐标限制在绘图安全区间内，防止曲线下穿基线。 */
function clampY(y: number, minY: number, maxY: number): number {
  return Math.min(maxY, Math.max(minY, y));
}

/** 生成 Catmull-Rom 三次贝塞尔平滑曲线 SVG 路径。 */
function buildSmoothCurvePath(coords: Array<{ x: number; y: number }>, baselineY: number): string {
  if (coords.length === 0) return '';
  if (coords.length === 1) return `M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)}`;
  const segs = [`M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)}`];
  for (let i = 0; i < coords.length - 1; i += 1) {
    const p0 = coords[Math.max(0, i - 1)];
    const p1 = coords[i];
    const p2 = coords[i + 1];
    const p3 = coords[Math.min(coords.length - 1, i + DIV_TWO)];
    const cp1x = p1.x + (p2.x - p0.x) / CURVE_DIVISOR;
    const cp1y = clampY(p1.y + (p2.y - p0.y) / CURVE_DIVISOR, PAD_TOP, baselineY);
    const cp2x = p2.x - (p3.x - p1.x) / CURVE_DIVISOR;
    const cp2y = clampY(p2.y - (p3.y - p1.y) / CURVE_DIVISOR, PAD_TOP, baselineY);
    segs.push(`C${cp1x.toFixed(1)},${cp1y.toFixed(1)} ${cp2x.toFixed(1)},${cp2y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`);
  }
  return segs.join(' ');
}

/** 渲染近 1 小时请求分布平滑面积图与悬停提示区。 */
function ChartSvg({ points, maxCount, t }: { points: RequestHistoryPoint[]; maxCount: number; t: TFunction }) {
  const baselineY = SVG_H - PAD_BOTTOM;
  const usableH = baselineY - PAD_TOP;
  const stepX = SVG_W / Math.max(1, points.length);
  const coords = points.map((pt, idx) => ({
    x: (idx + HALF) * stepX,
    y: baselineY - ((pt.count || 0) / maxCount) * usableH,
    val: pt.count || 0,
    bucket: pt.bucket,
  }));
  const linePath = buildSmoothCurvePath(coords, baselineY);
  const areaPath = `${linePath} L${coords[coords.length - 1].x.toFixed(1)},${baselineY} L${coords[0].x.toFixed(1)},${baselineY} Z`;

  return (
    <svg
      role="img"
      aria-label={t('overview.trafficTitle')}
      viewBox={`0 0 ${SVG_W} ${SVG_H}`}
      style={{ width: '100%', height: 160, display: 'block' }}
      preserveAspectRatio="none"
    >
      <defs>
        <linearGradient id="trafficAreaGrad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="var(--ui-primary)" stopOpacity="0.34" />
          <stop offset="70%" stopColor="var(--ui-primary)" stopOpacity="0.08" />
          <stop offset="100%" stopColor="var(--ui-primary)" stopOpacity="0.01" />
        </linearGradient>
      </defs>
      {GRID_STEPS.map((ratio) => {
        const y = baselineY - ratio * usableH;
        return <line key={ratio} x1={0} y1={y} x2={SVG_W} y2={y} stroke="var(--ui-border)" strokeDasharray="3 3" />;
      })}
      <line x1={0} y1={baselineY} x2={SVG_W} y2={baselineY} stroke="var(--ui-border)" />
      <path d={areaPath} fill="url(#trafficAreaGrad)" />
      <path d={linePath} fill="none" stroke="var(--ui-primary)" strokeWidth={TREND_STROKE_W} strokeLinecap="round" strokeLinejoin="round" />
      {coords.map((pt, idx) => (
        <Tooltip key={`${pt.bucket}-${idx}`} title={`${formatLocalTime(pt.bucket)} · ${t('overview.reqCount', { count: pt.val })}`}>
          <rect x={idx * stepX} y={0} width={stepX} height={SVG_H} fill="transparent" style={{ cursor: 'pointer' }} />
        </Tooltip>
      ))}
    </svg>
  );
}

/** 渲染最近 1 小时请求分布柱状与趋势图。 */
export function TrafficBarCard({ points }: TrafficBarCardProps) {
  const { t } = useTranslation();
  const maxCount = Math.max(1, ...points.map((p) => p.count || 0));
  const peakVal = Math.max(0, ...points.map((p) => p.count || 0));
  const totalVal = points.reduce((acc, p) => acc + (p.count || 0), 0);

  return (
    <Card
      style={{ height: '100%', minHeight: TRAFFIC_CARD_MIN_HEIGHT, display: 'flex', flexDirection: 'column' }}
      styles={{ body: { flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'space-between' } }}
      title={<div><div>{t('overview.trafficTitle')}</div><Typography.Text type="secondary" style={{ fontSize: FONT_SIZE_SM, fontWeight: 400 }}>{t('overview.trafficSub')}</Typography.Text></div>}
      extra={
        <Space size={SPACING_SM}>
          <Tag color="blue" className="mono">{t('overview.peakTag', { val: peakVal })}</Tag>
          <Tag className="mono">{t('overview.sumTag', { val: totalVal })}</Tag>
        </Space>
      }
    >
      {points.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('common.empty')} />
      ) : (
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'center' }}>
          <ChartSvg points={points} maxCount={maxCount} t={t} />
          <div className="mono" style={{ display: 'flex', justifyContent: 'space-between', fontSize: FONT_SIZE_XS, color: 'var(--ui-text-muted)', marginTop: 4 }}>
            <span>{formatBucketLabel(points[0]?.bucket ?? '')}</span>
            <span>{formatBucketLabel(points[points.length - 1]?.bucket ?? '')}</span>
          </div>
        </div>
      )}
    </Card>
  );
}
