// The JS mirror of the motion vocabulary in skin/structure.css (--m-* durations, --ease-* curves). Web Animations
// callers take their numbers from here; scripts/test-motion-tokens.mjs fails if the two drift apart or if new
// code brings in a duration or curve outside the vocabulary.
export const MOTION = { instant: 80, press: 120, quick: 140, base: 220, panelIn: 280, panelOut: 180, flight: 640 } as const;
export const EASE = {
  out: "cubic-bezier(.22,1,.36,1)",
  settle: "cubic-bezier(.2,.8,.2,1)",
  spring: "cubic-bezier(.34,1.3,.64,1)",
  inout: "cubic-bezier(.45,0,.2,1)",
  in: "cubic-bezier(.5,0,.75,0)",
} as const;

// Springs, for motion a finger hands over mid-flight (it has a velocity a fixed duration and curve cannot carry). JS only:
// a spring is baked into keyframes at run time, so there is no CSS twin. stiffness in 1/s^2 per unit mass, damping in 1/s.
//   push: the phone swipe-back (phoneSwipeGesture.ts) after the finger lifts. Critically damped (damping = 2 * sqrt(stiffness *
//         mass)), so it never rings past the pane's edge. From half way at rest it is within 2 px of home after ~225 ms and
//         within 0.5 px after ~280 ms, the tap push's base (220) and panel-in (280); a flick leaves faster, lands as soon.
//   pipSnap: the Bot-computer mini window (FloatingDesktop.tsx) settling into the nearest corner after the release, ~235 ms, under 1% overshoot (ratio 0.83).
//   pipFollow: a stacked second window chasing the one in front (P3; no caller yet). Tunable live: window.__TOFI_PIP = { snap: { stiffness: 380 } }.
export const SPRING = {
  push: { stiffness: 900, damping: 60, mass: 1 },
  // At rest within a pixel: the release writes the exact corner afterwards, so the sub-pixel tail is not worth frames.
  pipSnap: { stiffness: 420, damping: 34, mass: 1, restDelta: 1, restSpeed: 10 },
  pipFollow: { stiffness: 320, damping: 30, mass: 1 },
} as const;

// Arrival cascade (useConversationScroll + motion/arrival.ts): a whole message arriving under a reader who follows the
// bottom. The scroll lands exactly at once; the messages in view ride a visual `translate` offset that settles to 0 as a
// spring chain: the new message first, each message further up starting STAGGER later, each overshooting its true place by
// a few px and settling back. Tunable live: assign window.__TOFI_CASCADE = { staggerMs: 25 } in the console (merged over
// these values on the next arrival).
export const CASCADE = {
  // V2's spring chain, on Motion's spring generator (motion/arrivalSpring.ts, a lazy chunk the arrival preloads at idle).
  staggerMs: 15,        // start delay between neighbouring messages, nearest the new one first
  durationMs: 240,      // one message's whole motion, its own delay excluded (last of 12: 11 * 15 + 240 = 405 ms)
  crossShare: 0.45,     // share of durationMs until a message first reaches its true place; it passes it by 2-4 px and settles
  leadSpeedup: 0.85,    // the new message's crossing time as a share of the others' (it is the impulse)
  overshootPx: 3.8,     // how far the nearest message passes its true place; 2-4 px by design
  overshootTaperPx: 0.13, // less for every link further up
  overshootMinPx: 2.4,
  enterExtraPx: 24,     // the new message starts this much lower than the content it pushes, so it rises in from below
  maxLinks: 12,         // the chain staggers over this many links; every further message in view shares the last link's delay
  maxShiftPx: 130,      // the cascade carries at most this much of a hop; a taller block hands the rest to the ordinary glide
  glideMs: 420,         // the plain V3 glide, used only until the spring chunk has loaded
  glideStaggerMs: 16,
  glideLinks: 8,
} as const;
