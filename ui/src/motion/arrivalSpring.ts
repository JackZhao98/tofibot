import { spring } from "motion";
import { CASCADE } from "../motion";

/*
 * V2's arrival spring on Motion's spring generator (a lazy chunk; the entry never imports Motion). Each message below the
 * reader's line starts `start` px off its place and is a slightly under-damped spring: it first crosses its true place after
 * `crossMs`, passes it by `overshoot` px and settles. The stiffness and damping are derived from the CASCADE numbers in
 * motion.ts, so a link crosses at the same time and overshoots by the same 2-4 px as V2 did.
 */

/** Unit mass: stiffness and damping above are per unit mass. */
const UNIT_MASS = 1;

export type CascadeConfig = { -readonly [K in keyof typeof CASCADE]: number };

/** The damping ratio that makes a spring starting `start` px away pass its resting place by `overshoot` px. */
function dampingRatio(start: number, overshoot: number) {
  const ratio = Math.min(0.4, Math.max(0.01, overshoot / start));
  const ln = -Math.log(ratio);
  return ln / Math.sqrt(Math.PI * Math.PI + ln * ln);
}

/** Stiffness and damping of the spring that starts at rest, first crosses 0 after crossMs and overshoots by `overshoot` px. */
export function arrivalSpring(start: number, overshoot: number, crossMs: number) {
  const zeta = dampingRatio(start, overshoot);
  const wd = (Math.PI / 2 + Math.asin(zeta)) / (crossMs / 1000);
  const w = wd / Math.sqrt(1 - zeta * zeta);
  const stiffness = w * w;
  const damping = 2 * zeta * w;
  return { stiffness, damping, mass: UNIT_MASS };
}

/** One message's offset as keyframes (linear between samples), sampled from Motion's spring: `start` px -> 0. */
export function arrivalFrames(start: number, k: number, cfg: CascadeConfig) {
  const lead = k === 0;
  const overshoot = Math.max(cfg.overshootMinPx, cfg.overshootPx - k * cfg.overshootTaperPx);
  const crossMs = (lead ? cfg.crossShare * cfg.leadSpeedup : cfg.crossShare) * cfg.durationMs;
  const generator = spring({ keyframes: [start, 0], ...arrivalSpring(start, overshoot, crossMs), restDelta: 0.05, restSpeed: 0.5 });
  const step = 1000 / 90;
  const samples: number[] = [];
  for (let t = 0; t <= 2000; t += step) {
    const { value, done } = generator.next(t);
    samples.push(value);
    if (done) break;
  }
  samples[samples.length - 1] = 0;
  const last = samples.length - 1;
  const frames: Keyframe[] = samples.map((y, i) => ({ offset: i / last, translate: `0 ${y.toFixed(2)}px` }));
  return { frames, duration: Math.max(1, last * step) };
}
