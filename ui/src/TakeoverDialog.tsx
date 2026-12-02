import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api";
import { DesktopVideo, type DesktopVideoState } from "./DesktopVideo";
import { RemoteDesktopControl, type RemoteControlHandle } from "./RemoteDesktopControl";
import { useTranslation } from "./i18n";
import "./handover.css";
import "./desktop-screen.css";
import { BotAvatar } from "./BotAvatar";
import { Button } from "./ds/Button/Button";
import { DIALOG_SCRIM } from "./ds/Dialog/Dialog";
import { DriverSwitch } from "./ds/DriverSwitch/DriverSwitch";
import { Note } from "./ds/Notice/Notice";
import { Skeleton } from "./ds/Skeleton/Skeleton";
import { ScreenPanel } from "./ds/ScreenPanel/ScreenPanel";
import { MessageMarkdown } from "./MessageMarkdown";
import { EASE, MOTION } from "./motion";
import { prefersReducedMotion } from "./motion/reduced";
import { ModalDialog } from "./overlays/ModalDialog";

type Props = {
  botId: string; questionId: string; site: string; prompt: string; busy: boolean; error: string;
  /** The card's screenshot: the poster until the first live frame. */
  still: string;
  /** The card's screen rectangle now (null: not on screen). The overlay's screen grows from it and shrinks back to it. */
  getFrom: () => DOMRect | null;
  /** The card has ended (answered, expired, cancelled): the overlay leaves. */
  ended: boolean;
  onResult: (result: "done" | "cannot") => void; onClose: () => void;
};

const curve = (value: string) => (value.match(/-?[\d.]+/g) ?? []).map(Number) as [number, number, number, number];
const wait = (ms: number) => new Promise<void>(resolve => setTimeout(resolve, ms));

/** Where the large device must start so that its screen covers `from`: a translate and a uniform scale about its top-left corner. */
function flipFrom(device: HTMLElement, from: DOMRect) {
  const screen = device.querySelector(".tb-device-screen")?.getBoundingClientRect();
  const box = device.getBoundingClientRect();
  if (!screen || !screen.width) return null;
  const scale = from.width / screen.width;
  return { scale, x: from.left - box.left - (screen.left - box.left) * scale, y: from.top - box.top - (screen.top - box.top) * scale };
}

/**
 * The person's side of a takeover card: the Bot's shared computer as a large device on the scrim. The card's
 * screenshot grows into it (a FLIP on the device) and the switch on its chin is the whole control: it sits on you,
 * and flipping it to the cat hands the computer back, then answers done. Back to chat leaves the request open; Can't
 * complete answers cannot. Keystrokes and clipboard go to the computer only; the answer is one enumerated word.
 */
export function TakeoverDialog({ botId, questionId, site, prompt, busy, error, still, getFrom, ended, onResult, onClose }: Props) {
  const { t } = useTranslation("tasks");
  const { t: tc } = useTranslation("computer");
  const control = useRef<RemoteControlHandle | null>(null);
  const pane = useRef<HTMLDivElement>(null);
  const stage = useRef<HTMLDivElement | null>(null);
  const entered = useRef(false);
  const leaving = useRef(false);
  const [owned, setOwned] = useState(false);
  const [backing, setBacking] = useState(false);
  const [poster, setPoster] = useState(still);
  const [videoState, setVideoState] = useState<DesktopVideoState>("connecting");
  const video = useRef(videoState); video.current = videoState;

  useEffect(() => { void control.current?.acquire(); }, []);

  useEffect(() => {
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    const capture = async () => {
      if (!document.hidden && video.current !== "live") {
        try {
          const response = await api.computerAction({ bot_id: botId, action: "desktop.capture", args: {} });
          const url = (response.result as { image_url?: string } | undefined)?.image_url;
          if (response.ok && url?.startsWith("data:image/")) {
            const frame = new Image(); frame.src = url; await frame.decode();
            if (alive) setPoster(url);
          }
        } catch { /* Keep the last frame while the live stream reconnects. */ }
      }
      if (alive) timer = setTimeout(capture, 1500);
    };
    void capture();
    return () => { alive = false; clearTimeout(timer); };
  }, [botId]);

  // Enter: before the first paint the device sits on the card's screenshot; then it grows to its place. Reduced motion: a fade.
  const enter = useCallback((node: HTMLDivElement | null) => {
    stage.current = node;
    if (!node || entered.current) return;
    entered.current = true;
    const sheet = node.parentElement as HTMLElement | null;
    const from = prefersReducedMotion() ? null : getFrom();
    const start = from ? flipFrom(node, from) : null;
    const rest = sheet ? [...sheet.children].filter(child => child !== node) as HTMLElement[] : [];
    const chin = node.querySelector<HTMLElement>(".tb-device-chin");
    if (start) {
      node.style.transformOrigin = "0 0";
      node.style.transform = `translate(${start.x}px, ${start.y}px) scale(${start.scale})`;
      for (const part of [chin, ...rest]) if (part) part.style.opacity = "0";
    }
    void import("motion").then(({ animate }) => {
      if (!start) {
        if (sheet) void animate(sheet, { opacity: [0, 1] }, { duration: MOTION.quick / 1000, ease: curve(EASE.out) });
        return;
      }
      void animate(node, { x: [start.x, 0], y: [start.y, 0], scale: [start.scale, 1] }, { duration: MOTION.panelIn / 1000, ease: curve(EASE.out) })
        .then(() => { node.style.transform = ""; node.style.transformOrigin = ""; });
      for (const part of [chin, ...rest]) if (part) void animate(part, { opacity: [0, 1] }, { duration: MOTION.base / 1000, delay: MOTION.press / 1000, ease: curve(EASE.out) }).then(() => { part.style.opacity = ""; });
    });
  }, [getFrom]);

  // Exit: back to the card's screen over the shorter panel-out time; with no card in sight, a fade and a small shrink.
  const exit = useCallback(async () => {
    const node = stage.current;
    if (!node || leaving.current) return;
    leaving.current = true;
    const sheet = node.parentElement as HTMLElement | null;
    const scrim = sheet?.parentElement as HTMLElement | null;
    const reduced = prefersReducedMotion();
    const from = reduced ? null : getFrom();
    const visible = from && from.bottom > 0 && from.top < innerHeight && from.right > 0 && from.left < innerWidth;
    const target = visible ? flipFrom(node, from) : null;
    try {
      const { animate } = await import("motion");
      const timing = { duration: (reduced ? MOTION.press : MOTION.panelOut) / 1000, ease: curve(EASE.in) };
      const runs = [] as Promise<unknown>[];
      if (scrim) runs.push(animate(scrim, { opacity: [1, 0] }, timing).then(() => undefined));
      if (target) {
        node.style.transformOrigin = "0 0";
        runs.push(animate(node, { x: [0, target.x], y: [0, target.y], scale: [1, target.scale] }, timing).then(() => undefined));
        for (const part of [...(sheet ? [...sheet.children].filter(child => child !== node) : []), node.querySelector(".tb-device-chin")]) if (part) runs.push(animate(part as HTMLElement, { opacity: [1, 0] }, { ...timing, duration: MOTION.press / 1000 }).then(() => undefined));
      } else if (sheet) runs.push(animate(sheet, reduced ? { opacity: [1, 0] } : { opacity: [1, 0], scale: [1, .98] }, timing).then(() => undefined));
      await Promise.all(runs);
    } catch { /* Leaving never waits on animation. */ }
    onClose();
  }, [getFrom, onClose]);

  // The card ended while the overlay was open (decided here or on another device, expired, cancelled): leave with it.
  useEffect(() => { if (ended) void exit(); }, [ended, exit]);
  // A failed answer: the overlay stays, the switch is ready to be used again.
  useEffect(() => { if (error) setBacking(false); }, [error]);

  // Hand the screen back before the answer travels, so the resumed run never queues behind this hold. The bezel takes the
  // Bot's colour for one beat: that is the confirmation, no toast.
  async function finish(result: "done" | "cannot") {
    await control.current?.release();
    if (result === "done") { setBacking(true); if (!prefersReducedMotion()) await wait(MOTION.base); }
    onResult(result);
  }
  async function leave() { await control.current?.release(); await exit(); }
  const flip = () => { if (!backing && !busy) void finish("done"); };

  // The shared Radix modal keeps Tab inside and returns focus. Escape and a press outside never close it: the keyboard
  // belongs to the remote computer, and the person leaves with the switch, Can't complete or Back to chat.
  return <ModalDialog onClose={() => void leave()} overlayClassName={DIALOG_SCRIM} closeOnEscape={false} closeOnOutside={false} initialFocus={pane}>
    <div ref={pane} className="takeover-sheet" aria-label={t("handover.dialog.label", { site })} aria-describedby={undefined} aria-labelledby={undefined} tabIndex={-1} data-question-id={questionId} aria-busy={busy || undefined}>
      <div ref={enter} className="takeover-stage">
        <ScreenPanel size="large" driver={backing ? "bot" : owned ? "you" : null} title={t("handover.dialog.screen_alt")} source={site || undefined}
          closeLabel={t("handover.dialog.close")} onClose={() => void leave()}
          chin={<DriverSwitch driver={backing ? "bot" : "you"} disabled={busy || backing} label={t("handover.takeover.handback")} youLabel={tc("desktop.control.you")} bot={<BotAvatar id={botId} mini />} onToggle={flip} />}>
          <RemoteDesktopControl botId={botId} enabled expanded handoverQuestion={questionId} onControlChange={setOwned} controlRef={control}>
            {videoState !== "live" && poster && <img className="computer-screen takeover-still" src={poster} alt={t("handover.dialog.screen_alt")} draggable={false} />}
            {videoState !== "live" && !poster && <div className="takeover-wait"><Skeleton lines={1} /></div>}
            <DesktopVideo botId={botId} enabled cursor={owned ? "hidden" : "visible"} poster={poster} className={`computer-screen${videoState === "fallback" ? " handover-video-hidden" : videoState !== "live" ? " handover-video-pending" : ""}`} onState={setVideoState} />
          </RemoteDesktopControl>
        </ScreenPanel>
      </div>
      <div className="takeover-lines">
        <div className="takeover-ask"><MessageMarkdown content={prompt} /></div>
        <Button variant="ghost" disabled={busy || backing} onClick={() => void finish("cannot")}>{t("handover.cannot")}</Button>
        {error ? <Note tone="error" role="alert" className="takeover-status">{error}</Note> : null}
      </div>
    </div>
  </ModalDialog>;
}
