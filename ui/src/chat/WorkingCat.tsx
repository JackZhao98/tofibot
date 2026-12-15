import { useEffect, useRef, useState } from "react";
import type { WorkingCat as Player, WorkingClip } from "../lib/tofi-motion/player";
import { getBotAvatarConfig, subscribeBotAvatar } from "../avatarStore";
import { useTranslation } from "../i18n";
import { toolActionCode } from "../toolTimeline";
import type { ToolActivity } from "../types";

type Motion = typeof import("../lib/tofi-motion/player");
let loading: Promise<Motion> | undefined;
// three.js is its own chunk, fetched the first time a Bot works. A tab left open across a deploy may find the old chunk
// gone: then the header keeps the still cat.
const loadMotion = () => (loading ??= import("../lib/tofi-motion/player").catch(error => { loading = undefined; throw error; }));

/** The header cat at work: the title-bar animation (keyboard, loupe, pencil, letter) in the Bot's own look. Until the
 *  animation is ready, or when it cannot run (no WebGL, chunk gone, reduced motion), the still cat (`fallback`) shows. */
export function WorkingCat({ id, clip, name, fallback }: { id: string; clip: WorkingClip; name: string; fallback: React.ReactNode }) {
  const { t } = useTranslation();
  const canvas = useRef<HTMLCanvasElement | null>(null);
  const player = useRef<Player | null>(null);
  const [ready, setReady] = useState(false);
  const [failed, setFailed] = useState(() => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches);
  const clipRef = useRef(clip);
  clipRef.current = clip;
  useEffect(() => {
    if (failed) return;
    let gone = false, unsubscribe = () => {};
    let idle = 0;
    loadMotion().then(motion => new Promise<Motion>(resolve => {
      // Building the model (tens of ms) and compiling its shaders waits for idle time; the still cat covers the wait.
      idle = typeof requestIdleCallback === "function" ? requestIdleCallback(() => resolve(motion), { timeout: 600 }) : window.setTimeout(() => resolve(motion), 50);
    })).then(motion => {
      if (gone || !canvas.current) return;
      // Throws without WebGL: the catch keeps the still cat.
      player.current = motion.createWorkingCat(canvas.current, { config: getBotAvatarConfig(id), clip: clipRef.current, onLost: () => setFailed(true) });
      unsubscribe = subscribeBotAvatar(id, config => player.current?.setConfig(config));
      setReady(true);
    }).catch(() => { if (!gone) setFailed(true); });
    return () => {
      gone = true;
      if (typeof cancelIdleCallback === "function") cancelIdleCallback(idle); else window.clearTimeout(idle);
      unsubscribe(); player.current?.destroy(); player.current = null; setReady(false);
    };
  }, [id, failed]);
  useEffect(() => { player.current?.play(clip); }, [clip, ready]);
  if (failed) return <>{fallback}</>;
  return <span className={`tb-chathead-working${ready ? " is-ready" : ""}`} role={ready ? "img" : undefined} aria-label={ready ? `${name}, ${t("ds.botState.working")}` : undefined}>
    {!ready && fallback}
    <canvas ref={canvas} className="tb-chathead-working-stage" aria-hidden="true" />
  </span>;
}

/** Which working animation the header cat plays for a running step: looking things up, writing, delivering a message,
 *  or (anything else, a command or a connected tool) typing. */
export function workingClip(activity: Pick<ToolActivity, "name" | "arguments">): WorkingClip {
  const name = activity.name.toLowerCase();
  if (/write|edit|draft|artifact|publish|compose/.test(name)) return "write";
  switch (toolActionCode(activity)) {
    case "browse": case "documents": case "search_tools": case "search_history": case "inspect_runs": return "find";
    case "send_message": case "contact": return "rush";
    default: return "type";
  }
}
