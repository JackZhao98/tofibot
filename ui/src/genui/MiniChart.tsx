import { useId, useLayoutEffect, useRef, useState } from "react";
import { formatNumber } from "../i18n/format";

type Series = { name: string; points: { x: string; y: number }[] };
const COLORS = ["var(--teal)", "var(--cobalt)", "var(--mustard)", "var(--grape)", "var(--tomato)"];
const PAD = { top: 8, right: 8, bottom: 22, left: 40 };

/** Monotone cubic (Fritsch-Carlson): smooth, and never overshoots the data. */
export function monotonePath(pts: [number, number][]): string {
  const n = pts.length;
  if (n === 0) return "";
  if (n === 1) return `M${pts[0][0]},${pts[0][1]}`;
  const dx: number[] = [], m: number[] = [];
  for (let i = 0; i < n - 1; i++) { dx.push(pts[i + 1][0] - pts[i][0]); m.push((pts[i + 1][1] - pts[i][1]) / (dx[i] || 1)); }
  const t: number[] = [m[0]];
  for (let i = 1; i < n - 1; i++) t.push(m[i - 1] * m[i] <= 0 ? 0 : (m[i - 1] + m[i]) / 2);
  t.push(m[n - 2]);
  for (let i = 0; i < n - 1; i++) {
    if (m[i] === 0) { t[i] = 0; t[i + 1] = 0; continue; }
    const a = t[i] / m[i], b = t[i + 1] / m[i], s = a * a + b * b;
    if (s > 9) { const k = 3 / Math.sqrt(s); t[i] = k * a * m[i]; t[i + 1] = k * b * m[i]; }
  }
  let d = `M${pts[0][0]},${pts[0][1]}`;
  for (let i = 0; i < n - 1; i++) { const h = dx[i] / 3; d += `C${pts[i][0] + h},${pts[i][1] + t[i] * h},${pts[i + 1][0] - h},${pts[i + 1][1] - t[i + 1] * h},${pts[i + 1][0]},${pts[i + 1][1]}`; }
  return d;
}

function niceTicks(lo: number, hi: number, count = 4): number[] {
  if (lo === hi) { hi = lo + 1; }
  const raw = (hi - lo) / count, mag = 10 ** Math.floor(Math.log10(raw)), norm = raw / mag;
  const step = (norm < 1.5 ? 1 : norm < 3 ? 2 : norm < 7 ? 5 : 10) * mag;
  const out: number[] = [];
  for (let v = Math.floor(lo / step) * step; v <= hi + step * 0.5; v += step) out.push(Math.round(v / step) * step);
  return out;
}

/** Pure SVG chart: the viewBox is the measured pixel size, so strokes and text are never scaled. */
export function MiniChart({ kind, series, label, xLabel, yLabel }: { kind: "line" | "bar"; series: Series[]; label: string; xLabel?: string; yLabel?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [focus, setFocus] = useState<number | null>(null);
  const gradient = useId();
  useLayoutEffect(() => {
    const el = ref.current; if (!el) return;
    setWidth(el.clientWidth);
    const observer = new ResizeObserver(() => setWidth(el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const xs = series[0]?.points.map(p => p.x) ?? [];
  const values = series.flatMap(s => s.points.map(p => p.y));
  const height = width && width <= 560 ? 140 : 180;
  const ticks = niceTicks(Math.min(0, ...values), Math.max(0, ...values));
  const lo = ticks[0], hi = ticks[ticks.length - 1];
  const w = Math.max(0, width - PAD.left - PAD.right), h = height - PAD.top - PAD.bottom;
  const y = (v: number) => PAD.top + h - ((v - lo) / (hi - lo || 1)) * h;
  const band = xs.length ? w / xs.length : 0;
  const xAt = (i: number) => PAD.left + (kind === "bar" ? band * (i + 0.5) : xs.length > 1 ? (w * i) / (xs.length - 1) : w / 2);
  const every = Math.max(1, Math.ceil(xs.length / 5));
  const summary = `${label}: ${series.map(s => `${s.name} ${s.points.length ? `${formatNumber(Math.min(...s.points.map(p => p.y)))} to ${formatNumber(Math.max(...s.points.map(p => p.y)))}` : ""}`).join("; ")}`;
  const key = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowRight") { e.preventDefault(); setFocus(f => Math.min(xs.length - 1, (f ?? -1) + 1)); }
    if (e.key === "ArrowLeft") { e.preventDefault(); setFocus(f => Math.max(0, (f ?? xs.length) - 1)); }
    if (e.key === "Escape") setFocus(null);
  };
  const barW = band * 0.6 / series.length;
  return <div className="tb-gen-chart" ref={ref} style={{ height }} tabIndex={0} onKeyDown={key} onBlur={() => setFocus(null)}>
    {width > 0 && <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label={summary} onPointerLeave={() => setFocus(null)}
      onPointerMove={e => { const r = e.currentTarget.getBoundingClientRect(); const i = Math.round(((e.clientX - r.left - PAD.left) / (w || 1)) * (kind === "bar" ? xs.length : xs.length - 1) - (kind === "bar" ? 0.5 : 0)); setFocus(xs.length ? Math.max(0, Math.min(xs.length - 1, i)) : null); }}>
      <defs><linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={COLORS[0]} stopOpacity="0.14" /><stop offset="100%" stopColor={COLORS[0]} stopOpacity="0" /></linearGradient></defs>
      {ticks.map(t => <g key={t}><line x1={PAD.left} x2={width - PAD.right} y1={y(t)} y2={y(t)} className={t === 0 ? "tb-gen-axis" : "tb-gen-grid"} vectorEffect="non-scaling-stroke" /><text x={PAD.left - 6} y={y(t) + 3.5} textAnchor="end" className="tb-gen-tick">{formatNumber(t)}</text></g>)}
      {xs.map((x, i) => i % every === 0 && <text key={i} x={xAt(i)} y={height - 6} textAnchor="middle" className="tb-gen-tick">{x.length > 10 ? `${x.slice(0, 9)}…` : x}</text>)}
      {kind === "line" && series.map((s, si) => {
        const pts = s.points.map((p, i) => [xAt(i), y(p.y)] as [number, number]);
        const d = monotonePath(pts);
        return <g key={si}>
          {series.length === 1 && pts.length > 1 && <path d={`${d}L${pts[pts.length - 1][0]},${y(0 < lo ? lo : 0)}L${pts[0][0]},${y(0 < lo ? lo : 0)}Z`} fill={`url(#${gradient})`} />}
          <path d={d} fill="none" stroke={COLORS[si % 5]} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" />
          {pts.length === 1 && <circle cx={pts[0][0]} cy={pts[0][1]} r={3} fill={COLORS[si % 5]} />}
        </g>;
      })}
      {kind === "bar" && series.map((s, si) => s.points.map((p, i) => {
        const top = Math.min(y(p.y), y(0)), bh = Math.abs(y(p.y) - y(0)), x0 = xAt(i) - (barW * series.length) / 2 + barW * si, r = Math.min(4, barW / 2, bh);
        return <path key={`${si}-${i}`} fill={COLORS[si % 5]} d={p.y >= 0 ? `M${x0},${top + bh}V${top + r}Q${x0},${top} ${x0 + r},${top}H${x0 + barW - r}Q${x0 + barW},${top} ${x0 + barW},${top + r}V${top + bh}Z` : `M${x0},${top}V${top + bh - r}Q${x0},${top + bh} ${x0 + r},${top + bh}H${x0 + barW - r}Q${x0 + barW},${top + bh} ${x0 + barW},${top + bh - r}V${top}Z`} />;
      }))}
      {focus != null && <g className="tb-gen-focus"><line x1={xAt(focus)} x2={xAt(focus)} y1={PAD.top} y2={PAD.top + h} className="tb-gen-axis" vectorEffect="non-scaling-stroke" />
        {kind === "line" && series.map((s, si) => s.points[focus] && <circle key={si} cx={xAt(focus)} cy={y(s.points[focus].y)} r={4} fill={COLORS[si % 5]} stroke="var(--surface)" strokeWidth={2} />)}</g>}
    </svg>}
    {focus != null && width > 0 && <div className="tb-gen-tip" style={{ left: Math.min(Math.max(xAt(focus), 60), width - 60) }} role="status">
      <strong>{xs[focus]}</strong>{series.map((s, si) => s.points[focus] && <span key={si}><i style={{ background: COLORS[si % 5] }} />{series.length > 1 ? `${s.name} ` : ""}{formatNumber(s.points[focus].y)}</span>)}</div>}
    {(xLabel || yLabel) && <span className="tb-gen-sr">{[xLabel, yLabel].filter(Boolean).join(" / ")}</span>}
  </div>;
}

export const chartColor = (i: number) => COLORS[i % COLORS.length];
