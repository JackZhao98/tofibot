import { useContext, useEffect, useRef, useState } from "react";
import { request } from "../api";
import { ComputerLookContext } from "../ComputerLookButton";
import { IconButton } from "../ds/IconButton/IconButton";
import { Button } from "../ds/Button/Button";
import { useTranslation } from "../i18n";
import { TofiIcon } from "../icons";
import { formatRunDuration } from "./RunActivity";
import { StopTaskButton } from "../StopTaskButton";
import type { Run } from "../types";
import type { ComputerSession as Session } from "./computerSessions";
import "./computer-session.css";

function PreviewFrame({ runId, mode, large, onHost }: { runId: string; mode: Session["mode"]; large: boolean; onHost: (host: string) => void }) {
  const { t } = useTranslation("computer");
  const pane = useRef<HTMLDivElement>(null);
  const [image, setImage] = useState<string | null>(null);
  useEffect(() => {
    let visible = false, disposed = false;
    let active: AbortController | undefined;
    let timer = 0, failures = 0;
    const poll = async () => {
      const controller = new AbortController();
      active = controller;
      const timeout = window.setTimeout(() => controller.abort(), 5000);
      try {
        const frame = await request<{ image_url: string; target_id?: string; host?: string }>(`/api/runs/${encodeURIComponent(runId)}/${mode}-preview`, { signal: controller.signal, cache: "no-store" });
        if (active !== controller) return;
        // A browser frame must identify its tab. Never fall back to an unscoped desktop capture.
        if (!frame.image_url?.startsWith("data:image/jpeg;base64,") || (mode === "browser" && !frame.target_id)) throw new Error("invalid frame");
        onHost(mode === "browser" ? frame.host ?? "" : "");
        setImage(frame.image_url);
        failures = 0;
      } catch {
        if (active !== controller) return;
        onHost("");
        setImage("");
        failures++;
      } finally {
        window.clearTimeout(timeout);
        if (active === controller) timer = window.setTimeout(poll, Math.min(8000, 1000 * 2 ** failures));
      }
    };
    const stop = () => {
      window.clearTimeout(timer);
      active?.abort();
      active = undefined;
    };
    const sync = () => {
      if (disposed) return;
      if (!visible || document.hidden) { stop(); setImage(null); onHost(""); }
      else if (!active) void poll();
    };
    const watcher = new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; sync(); });
    watcher.observe(pane.current!);
    document.addEventListener("visibilitychange", sync);
    return () => { disposed = true; stop(); onHost(""); watcher.disconnect(); document.removeEventListener("visibilitychange", sync); };
  }, [mode, runId, onHost]);
  return <div ref={pane} className="computer-session-frame" tabIndex={large && image ? 0 : undefined}>
    {image ? <img src={image} draggable={false} alt={mode === "browser" ? t("session.browser") : t("session.desktop")} onError={() => { onHost(""); setImage(""); }} /> :
      <span>{image === null ? (mode === "browser" ? t("session.loading") : t("desktop.status.connecting_preview")) : t("session.retry")}</span>}
  </div>;
}

export default function ComputerSession({ session, auto, blocked, inlineDesktop, name, onStopped, onStopError }: { session: Session; auto: boolean; inlineDesktop: boolean; blocked: boolean; name?: string; onStopped?: (run: Run) => void; onStopError?: (message: string) => void }) {
  const { t } = useTranslation("computer");
  const look = useContext(ComputerLookContext);
  const { mode, run, elapsed, running, end, live } = session;
  const [large, setLarge] = useState(false);
  const [host, setHost] = useState("");
  const [manual, setManual] = useState<boolean>();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!live || blocked || !running) return;
    const interval = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(interval);
  }, [live, blocked, running]);
  const browser = mode === "browser";
  const inline = browser || inlineDesktop;
  const expanded = live && inline && !blocked && (manual ?? auto);
  const duration = formatRunDuration(elapsed + (live && running ? Math.max(0, now - end) : 0), !live || !running);
  return <section className="computer-session" data-mode={mode} data-large={expanded && large || undefined} data-state={live ? "live" : "ended"}>
    <div className="computer-session-line">
      <TofiIcon name={browser ? "browser" : "monitor"} size={16} />
      {name && <span className="computer-session-bot">{name}</span>}
      <span>{browser ? t("session.browser") : t("session.desktop")}</span>
      <span className="computer-session-duration">{duration}</span>
      {expanded && host && <bdi className="computer-session-host" dir="ltr" title={host}>{host}</bdi>}
      {live && !blocked && <div className="computer-session-controls">
        {expanded && <Button size="sm" variant="ghost" aria-pressed={large} onClick={() => setLarge(!large)}>{large ? t("desktop.shrink") : t("desktop.expand")}</Button>}
        {inline && (expanded
          ? <IconButton size="sm" icon="chevron-down" aria-expanded label={t("session.fold")} onClick={() => setManual(false)} />
          : <Button size="sm" variant="ghost" aria-expanded={false} onClick={() => setManual(true)}>{t("session.show")}</Button>)}
        {!inline && look && <Button size="sm" variant="ghost" onClick={() => look.open({ kind: "bot_computer", bot_id: run.bot_id })}>{t("desktop.look")}</Button>}
        <StopTaskButton runId={run.id} name={name} onStopped={onStopped} onError={onStopError} />
      </div>}
    </div>
    {expanded && <PreviewFrame runId={run.id} mode={mode} large={large} onHost={setHost} />}
  </section>;
}
