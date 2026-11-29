import { MOTION, EASE } from "../motion";
import { layerRoot } from "../layers";

/*
 * Send flight (V2's, back). The confirmed user bubble leaves the composer's box and lands in its place in the list along a
 * quadratic arc, lifted 70 px above the straight line, tilting up to 4 degrees and swelling by 10% mid-flight, in
 * MOTION.flight (640 ms) on the in-out curve. A lazy chunk: Workspace preloads it at idle and skips the flight if it has not arrived.
 */

type Point = { x: number; y: number };

/** Samples along a quadratic arc whose control point is lifted above the midpoint. */
function arcPoints(from: Point, to: Point, lift: number, samples: number): Point[] {
  const control = { x: (from.x + to.x) / 2, y: Math.min(from.y, to.y) - lift };
  return Array.from({ length: samples }, (_, index) => {
    const t = index / (samples - 1);
    const u = 1 - t;
    return { x: u * u * from.x + 2 * u * t * control.x + t * t * to.x, y: u * u * from.y + 2 * u * t * control.y + t * t * to.y };
  });
}

/** Fly the confirmed user bubble from `origin` (the composer's box) to its place in the list. */
export function flySentMessage(origin: DOMRect, target: HTMLElement): void {
  if (!target.isConnected || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const to = target.getBoundingClientRect();
  if (!to.width || !to.height) return;
  const style = getComputedStyle(target);
  const ghost = target.cloneNode(true) as HTMLElement;
  ghost.className = `${target.className} send-flight-ghost`;
  ghost.setAttribute("aria-hidden", "true");
  Object.assign(ghost.style, {
    position: "fixed", left: `${to.left}px`, top: `${to.top}px`, width: `${to.width}px`,
    minHeight: `${to.height}px`, margin: "0", padding: style.padding,
    font: style.font, lineHeight: style.lineHeight, color: style.color,
    backgroundColor: style.backgroundColor, border: style.border,
    borderRadius: style.borderRadius, boxSizing: "border-box", overflowWrap: "anywhere",
    zIndex: "var(--z-drag)", pointerEvents: "none", transformOrigin: "100% 100%", visibility: "visible",
  });
  const previousVisibility = target.style.visibility;
  target.style.visibility = "hidden";
  layerRoot().append(ghost);
  const path = arcPoints({ x: origin.left - to.left, y: origin.top - to.top }, { x: 0, y: 0 }, 70, 18);
  const animation = ghost.animate(path.map((point, index) => {
    const t = index / (path.length - 1);
    return {
      transform: `translate(${point.x.toFixed(1)}px, ${point.y.toFixed(1)}px) rotate(${(-4 * Math.sin(t * Math.PI)).toFixed(2)}deg) scale(${(0.94 + 0.06 * t + 0.1 * Math.sin(t * Math.PI)).toFixed(3)})`,
      backgroundColor: t < 0.25 ? "transparent" : style.backgroundColor,
      borderColor: t < 0.25 ? "transparent" : style.borderColor,
    };
  }), { duration: MOTION.flight, easing: EASE.inout });
  let frame = 0;
  const cleanup = () => {
    cancelAnimationFrame(frame);
    ghost.remove();
    target.style.visibility = previousVisibility;
  };
  // Composer clearing, streaming and manual scrolling can move the real bubble after its first measurement. Keep the
  // fixed overlay's resting position aligned with that bubble so revealing it never changes the landing point.
  const followTarget = () => {
    if (!target.isConnected || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      animation.cancel();
      cleanup();
      return;
    }
    const current = target.getBoundingClientRect();
    ghost.style.left = `${current.left}px`;
    ghost.style.top = `${current.top}px`;
    // Keyboard/orientation reflow can change line wrapping during the flight; position alone would leave the clone the wrong size.
    ghost.style.width = `${current.width}px`;
    ghost.style.minHeight = `${current.height}px`;
    frame = requestAnimationFrame(followTarget);
  };
  frame = requestAnimationFrame(followTarget);
  void animation.finished.then(cleanup, cleanup);
}
