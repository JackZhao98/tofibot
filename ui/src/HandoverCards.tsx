import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { Button } from "./ds/Button/Button";
import { ApprovalCard, type ApprovalResolved } from "./ds/ApprovalCard/ApprovalCard";
import { ScreenPanel } from "./ds/ScreenPanel/ScreenPanel";
import { Skeleton } from "./ds/Skeleton/Skeleton";
const attachmentUrl = (id: string) => `/api/attachments/${encodeURIComponent(id)}`;
import { ApiError, request } from "./api";
import { BotAvatar } from "./BotAvatar";
import { isDesktop } from "./desktop";
import { useTranslation } from "./i18n";
import { MessageMarkdown } from "./MessageMarkdown";
import { PasteBackDialog } from "./connections/PasteBackDialog";
import { mcpOAuthRoute, type OAuthOptions } from "./mcpOAuthRoute";
import { reconcileQuestion, type Question } from "./questionTimeline";
import { canAnswerQuestion } from "./taskIssuePresentation";
import { VMOAuthDialog, type VMOAuthSession } from "./VMOAuthDialog";
import type { Bot } from "./types";
import "./handover.css";
import { Note } from "./ds/Notice/Notice";
import { Banner } from "./ds/Banner/Banner";
import { DIALOG_SCRIM, Dialog } from "./ds/Dialog/Dialog";
import { ModalDialog } from "./overlays/ModalDialog";

const TakeoverDialog = lazy(() => import("./TakeoverDialog").then(module => ({ default: module.TakeoverDialog })));

type CardProps = { item: Question; bot?: Bot; group?: boolean; archived?: boolean; onChanged: (resolved?: Question) => Promise<void> };
type Result = "done" | "cannot" | "connected" | "failed" | "declined";

/** One answer path for both cards: the body is a single enumerated word, never typed content. */
function useHandoverAnswer(item: Question, onChanged: CardProps["onChanged"]) {
  const { t } = useTranslation("tasks");
  const [resolved, setResolved] = useState<Question | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const sending = useRef(false);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const send = useCallback(async (result: Result) => {
    if (sending.current) return false;
    sending.current = true; setBusy(true); setError("");
    try {
      const response = await request<{ question: Question }>(`/api/questions/${encodeURIComponent(item.question_id)}/answer`, { method: "POST", body: JSON.stringify({ result }) });
      if (!mounted.current) return true;
      setResolved(response.question);
      try { await onChanged(response.question); } catch { if (mounted.current) setError(t("question.answered_refresh_failed")); }
      return true;
    } catch (cause) {
      if (!mounted.current) return false;
      if (cause instanceof ApiError && (cause.status === 404 || cause.status === 409) && cause.code !== "connection_not_ready") {
        setError(t("handover.state_changed"));
        try { await onChanged(); } catch { /* The next poll shows the real state. */ }
      } else setError(cause instanceof ApiError && cause.code === "connection_not_ready" ? t("handover.connection.error.not_ready") : t("handover.send_failed"));
      return false;
    } finally { sending.current = false; if (mounted.current) setBusy(false); }
  }, [item.question_id, onChanged, t]);
  return { current: reconcileQuestion(item, resolved), busy, error, setError, send };
}

function resolutionLabel(current: Question, t: (key: any) => string) {
  if (current.status === "answered") return null;
  return current.status === "expired" ? t("status.expired") : current.status === "run_done" ? t("question.resolution.run_done") : t("status.cancelled");
}

function Frame({ item, bot, group, children }: { item: Question; bot?: Bot; group?: boolean; children: React.ReactNode }) {
  const { t } = useTranslation("tasks");
  return <article className={`question-message${group ? " is-group" : " is-dm"}`} data-question-id={item.question_id} data-question-type={item.question_type} tabIndex={-1} aria-label={t("question.aria", { name: bot?.name ?? "Bot" })}>
    {group && <BotAvatar id={item.bot_id} mini />}
    <div className="question-body">{group && <div className="message-meta"><strong>{bot?.name ?? "Bot"}</strong></div>}
      {children}
    </div>
  </article>;
}

function Shell({ item, bot, group, children, active }: { item: Question; bot?: Bot; group?: boolean; active: boolean; children: React.ReactNode }) {
  return <Frame item={item} bot={bot} group={group}>
    <section className={`question-card tb-approval ${active ? "is-pending" : "is-resolved"}`}>
      <div className="question-prompt"><MessageMarkdown content={item.question} /></div>
      {children}
    </section>
  </Frame>;
}

/** The newest picture the server kept of the Bot computer when the takeover was requested (work trace action
 *  handover.snapshot), taken no later than the card. null: none (old server, trace off, private site, redacted). */
type Snapshot = { id: string; takenAt: string };
type Capture = { seq: number; attachment_id?: string; action?: string; redacted?: boolean; taken_at: string };
function useHandoverSnapshot(item: Question, enabled = true) {
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [image, setImage] = useState<"loading" | "ok" | "failed">("loading");
  useEffect(() => {
    if (!enabled || !item.run_id) return;
    let live = true;
    const cardAt = Date.parse(item.created_at);
    void request<{ captures?: Capture[] }>(`/api/runs/${encodeURIComponent(item.run_id)}/captures`).then(result => {
      const shots = (result.captures ?? []).filter(capture => capture.action === HANDOVER_SNAPSHOT && !capture.redacted && capture.attachment_id && Date.parse(capture.taken_at) <= cardAt);
      const newest = shots.reduce<Capture | null>((best, capture) => !best || capture.seq > best.seq ? capture : best, null);
      if (live && newest) setSnap({ id: newest.attachment_id!, takenAt: newest.taken_at });
    }).catch(() => { /* No picture: the card stays the text card. */ });
    return () => { live = false; };
  }, [enabled, item.run_id, item.created_at]);
  useEffect(() => {
    if (!snap) return;
    let live = true;
    setImage("loading");
    const probe = new Image();
    probe.onload = () => { if (live) setImage("ok"); };
    probe.onerror = () => { if (live) setImage("failed"); };
    probe.src = attachmentUrl(snap.id);
    return () => { live = false; probe.onload = probe.onerror = null; };
  }, [snap]);
  return { snap, image, url: snap ? attachmentUrl(snap.id) : "" };
}
const HANDOVER_SNAPSHOT = "handover.snapshot";

const siteHost = (url?: string) => { if (!url) return ""; try { return new URL(url).host || url; } catch { return url; } };

export function TakeoverCard({ item, bot, group, archived, onChanged }: CardProps) {
  const { t } = useTranslation("tasks");
  const { current, busy, error, send } = useHandoverAnswer(item, onChanged);
  const [open, setOpen] = useState(false);
  const [owned, setOwned] = useState(false);
  const media = useRef<HTMLDivElement>(null);
  const shot = useHandoverSnapshot(item);
  const active = canAnswerQuestion(current, Boolean(archived));
  // A decision that happens in front of the reader presses its stamp in; a card loaded already decided does not.
  const sawPending = useRef(false);
  if (active) sawPending.current = true;
  const host = siteHost(item.source_url);
  // The overlay belongs to the open request: when the card ends for any reason the overlay leaves with it.
  const take = () => { if (!busy) setOpen(true); };
  const screenRect = useCallback(() => media.current?.querySelector(".tb-device-screen")?.getBoundingClientRect() ?? null, []);

  let picture: React.ReactNode = null;
  if (shot.snap && active && shot.image !== "failed") {
    picture = <div className="takeover-media">
      <ScreenPanel size="small" driver={owned ? "you" : null} title={t("handover.takeover.shot_alt")} src={shot.image === "ok" ? shot.url : undefined} alt={t("handover.takeover.shot_alt")}
        overlay={owned ? t("handover.takeover.in_control") : undefined} screenClassName="takeover-shot"
        screenProps={{ role: "button", tabIndex: busy || open ? -1 : 0, "aria-label": t("handover.takeover.take"), "aria-disabled": busy || open || undefined, onClick: take, onKeyDown: event => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); take(); } } }}>
        {shot.image === "loading" ? <Skeleton lines={1} /> : null}
      </ScreenPanel>
    </div>;
  } else if (shot.snap && !active) {
    picture = <div className="takeover-done-row"><span className="takeover-thumb" role="img" aria-label={t("handover.takeover.shot_alt")}>{shot.image === "ok" ? <img src={shot.url} alt="" /> : null}</span>{host ? <span className="takeover-done-host">{host}</span> : null}</div>;
  }

  const ended = current.status === "answered" ? null : current.status === "expired" ? t("handover.takeover.expired")
    : current.superseded ? t("status.superseded") : current.status === "run_done" ? t("question.resolution.run_done") : current.status === "cancelled" ? t("status.cancelled") : null;
  const resolved: ApprovalResolved | undefined = active ? undefined
    : current.status === "answered" ? { label: current.answer === "done" ? t("handover.takeover.resolved_done") : t("handover.takeover.resolved_cannot"), declined: current.answer !== "done", fresh: sawPending.current }
    : archived && current.status === "pending" ? { reason: t("question.note.archived") }
    : { icon: current.status === "expired" ? "clock" : undefined, reason: ended ?? t("status.cancelled") };

  return <Frame item={item} bot={bot} group={group}>
    <ApprovalCard className={`question-card keeps-title${active ? " is-pending" : ""}`} icon="monitor" approveIcon="monitor" title={t("handover.takeover.title")}
      media={picture ? <div ref={media}>{picture}</div> : null}
      facts={active && host ? [[t("handover.site"), <span title={item.source_url}>{host}</span>, true]] : undefined}
      approveLabel={t("handover.takeover.take")} rememberLabel={t("handover.done")} declineLabel={t("handover.cannot")}
      busy={busy || open} onApprove={take} onRemember={() => void send("done")} onDecline={() => void send("cannot")}
      resolved={resolved}
      note={error ? <Note tone="error" role="alert">{error}</Note> : undefined}>
      {active ? <>
        <MessageMarkdown content={item.question} />
      </> : null}
    </ApprovalCard>
    {open && <Suspense fallback={null}><TakeoverDialog botId={item.bot_id} questionId={item.question_id} site={host} prompt={item.question} busy={busy} error={error}
      still={shot.image === "ok" ? shot.url : ""} getFrom={screenRect} ended={!active} onOwnership={setOwned}
      onResult={result => void send(result)} onClose={() => setOpen(false)} /></Suspense>}
  </Frame>;
}

/**
 * The strong call-out for an open takeover: pinned where the person is looking (the conversation, the Bot computer), so the step
 * that only they can do is never lost above the fold. In the chat, Take over opens the same control overlay as the card; on the
 * enlarged Bot computer the person is already at the screen (its own switch takes control), so the banner only closes the step.
 */
export function TakeoverBanner({ item, botName, onChanged, inPanel = false, className, prompt, pinned }: { prompt?: boolean; pinned?: boolean; item: Question; botName: string; onChanged: CardProps["onChanged"]; /** Shown above the enlarged Bot computer. */ inPanel?: boolean; className?: string }) {
  const { t } = useTranslation("tasks");
  const { current, busy, error, send } = useHandoverAnswer(item, onChanged);
  const [open, setOpen] = useState(false);
  // Offer control once, without acquiring it or forwarding a single key
  // until the person explicitly opens the Bot computer.
  const [ask, setAsk] = useState(() => {
    if (!prompt || document.hidden || !document.hasFocus() || document.querySelector("[data-tofi-modal]")) return false;
    const focused = document.activeElement;
    // Sending a message normally leaves focus in the empty composer.
    if (focused instanceof HTMLTextAreaElement && focused.closest(".composer")) return focused.value === "";
    return !focused?.matches('input,textarea,[contenteditable="true"]');
  });
  const host = siteHost(item.source_url);
  const shot = useHandoverSnapshot(item, open);
  if (current.status !== "pending") return null;
  // Beside the text on a wide screen, under it on a phone: two placements of the same buttons, one shown (the kit's layout is not overridden).
  const actions = (place: string) => <div className={`takeover-banner-actions ${place}`}>
    <Button size="sm" variant="ghost" disabled={busy || open} onClick={() => void send("cannot")}>{t("handover.cannot")}</Button>
    <Button size="sm" variant={inPanel ? "primary" : "secondary"} disabled={busy || open} onClick={() => void send("done")}>{t("handover.done")}</Button>
    {!inPanel && <Button size="sm" variant="primary" disabled={busy || open} onClick={() => setOpen(true)}>{t("handover.takeover.take")}</Button>}
  </div>;
  const banner = <Banner tone="warning" className={`takeover-banner${className ? ` ${className}` : ""}`} title={t("handover.banner.title", { name: botName })}
      action={actions("is-side")}
      more={<>{actions("is-below")}{error ? <Note tone="error" role="alert">{error}</Note> : null}</>}>
      {host ? <><span className="takeover-banner-host">{host}</span><span aria-hidden="true"> · </span></> : null}{item.question}
    </Banner>;
  return <>
    {pinned === undefined ? banner : pinned ? <div className="takeover-banner-slot">{banner}</div> : null}
    {ask && <ModalDialog overlayClassName={DIALOG_SCRIM} onClose={() => setAsk(false)}>
      <Dialog className="takeover-request" title={t("handover.banner.title", { name: botName })} onClose={() => setAsk(false)}
        actions={<><Button variant="ghost" onClick={() => setAsk(false)}>{t("handover.dialog.close")}</Button>
          <Button variant="primary" onClick={() => { setAsk(false); setOpen(true); }}>{t("handover.takeover.take")}</Button></>}>
        {host && <strong className="takeover-banner-host">{host}</strong>}
        <MessageMarkdown content={item.question} />
      </Dialog>
    </ModalDialog>}
    {open && <Suspense fallback={null}><TakeoverDialog botId={item.bot_id} questionId={item.question_id} site={host} prompt={item.question} busy={busy} error={error}
      still={shot.image === "ok" ? shot.url : ""} getFrom={() => null} ended={false}
      onResult={result => void send(result)} onClose={() => setOpen(false)} /></Suspense>}
  </>;
}

type Phase = "idle" | "starting" | "waiting";

/**
 * Starts the same connect flow Settings uses for this client (native app,
 * popup on https, or the shared computer on plain http) for one service.
 */
function useConnect(name: string, botId: string, onConnected: () => void, onBlocked: (note: string) => void) {
  const { t } = useTranslation("tasks");
  const [options, setOptions] = useState<OAuthOptions | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const [error, setError] = useState("");
  const [vm, setVM] = useState<VMOAuthSession | null>(null);
  const [paste, setPaste] = useState(false);
  const [pastePopup, setPastePopup] = useState<Window | null>(null);
  const popup = useRef<Window | null>(null);
  const alive = useRef(true);
  const operation = useRef(0);
  const connected = useRef(onConnected); connected.current = onConnected;
  const blocked = useRef(onBlocked); blocked.current = onBlocked;
  const base = `/api/extensions/mcp/${encodeURIComponent(name)}`;
  useEffect(() => {
    alive.current = true;
    let live = true;
    void request<OAuthOptions>("/api/extensions/oauth-options").then(result => { if (live) setOptions(result); }).catch(() => { if (live) setOptions({ vm_available: false, web_callback_origin: "", desktop_redirect_uri: "" }); });
    return () => { live = false; alive.current = false; operation.current++; if (window.tofiDesktop?.cancelMCPAuthorization) void window.tofiDesktop.cancelMCPAuthorization(name).catch(() => {}); };
  }, [name]);
  const isConnected = useCallback(async () => {
    try {
      const list = await request<{ servers: { name: string; oauth?: { connected?: boolean } }[] }>("/api/extensions/mcp");
      return Boolean(list.servers?.find(server => server.name === name)?.oauth?.connected);
    } catch { return false; }
  }, [name]);
  // Connected elsewhere (Settings, another tab) while the card is open.
  useEffect(() => {
    const check = () => { if (!document.hidden) void isConnected().then(yes => { if (yes && alive.current) connected.current(); }); };
    check();
    window.addEventListener("focus", check); document.addEventListener("visibilitychange", check);
    return () => { window.removeEventListener("focus", check); document.removeEventListener("visibilitychange", check); };
  }, [isConnected]);
  // Web popup: the provider returns to Tofi; the server flips the connection, so watch it.
  useEffect(() => {
    if (phase !== "waiting" || vm || paste || isDesktop) return;
    const timer = window.setInterval(() => { void isConnected().then(yes => { if (yes && alive.current) { popup.current = null; setPhase("idle"); connected.current(); } }); }, 2000);
    const timeout = window.setTimeout(() => { setPhase("idle"); setError(t("handover.connection.error.timeout")); }, 10 * 60 * 1000);
    return () => { window.clearInterval(timer); window.clearTimeout(timeout); };
  }, [phase, vm, paste, isConnected, t]);
  const post = (body: unknown) => ({ method: "POST", body: JSON.stringify(body) });
  const start = async () => {
    const id = ++operation.current;
    setError(""); setPhase("starting");
    // A provider that accepts only a 127.0.0.1 redirect never takes the https popup (decision 0055); unreadable means the popup is tried and refused by the server.
    let loopbackOnly = false;
    try { const list = await request<{ servers: { name: string; oauth?: { redirect_policy?: string } }[] }>("/api/extensions/mcp"); loopbackOnly = list.servers?.find(server => server.name === name)?.oauth?.redirect_policy === "loopback"; } catch { /* the server refuses a public redirect for such a connection anyway */ }
    if (!alive.current || id !== operation.current) return;
    const route = mcpOAuthRoute(window.location.protocol, isDesktop, Boolean(window.tofiDesktop?.authorizeMCP), options, loopbackOnly);
    if (route.mode === "blocked") { setPhase("idle"); blocked.current(route.note); return; }
    if (route.mode === "desktop") {
      setPhase("waiting");
      try { await window.tofiDesktop!.authorizeMCP!(name); if (alive.current && id === operation.current) { setPhase("idle"); connected.current(); } }
      catch (cause) { if (alive.current && id === operation.current) { setPhase("idle"); setError(desktopAuthError(cause) || t("handover.connection.error.incomplete")); } }
      return;
    }
    if (route.mode === "vm") {
      try {
        const session = await request<VMOAuthSession>(`${base}/oauth/vm/start`, post({ bot_id: botId }));
        if (!alive.current || id !== operation.current) { void request(`${base}/oauth/vm/${encodeURIComponent(session.session_id)}/cancel`, { ...post({}), keepalive: true }).catch(() => {}); return; }
        setVM(session); setPhase("waiting");
      } catch { if (alive.current && id === operation.current) { setPhase("idle"); setError(t("handover.connection.error.start")); } }
      return;
    }
    if (route.mode === "paste") { setPastePopup(null); setPaste(true); setPhase("waiting"); return; }
    // Opened inside the click: many browsers block a window opened after an await.
    let opened: Window | null = null;
    try {
      opened = window.open(`${base}/oauth/pending`, "_blank"); popup.current = opened; if (opened) opened.opener = null;
      const result = await request<{ authorization_url: string }>(`${base}/oauth/start`, post({}));
      if (!alive.current || id !== operation.current) { opened?.close(); return; }
      const url = new URL(result.authorization_url);
      if (!["https:", "http:"].includes(url.protocol)) throw new Error("scheme");
      setPhase("waiting"); if (opened && !opened.closed) opened.location.replace(url.href);
    } catch (cause) {
      // The provider refused the public callback at registration; the server remembered it, so sign in by paste-back.
      if (cause instanceof ApiError && cause.code === "oauth_loopback_required" && alive.current && id === operation.current) { setPastePopup(opened); setPaste(true); setPhase("waiting"); return; }
      opened?.close(); if (alive.current && id === operation.current) { setPhase("idle"); setError(t("handover.connection.error.start")); }
    }
  };
  const finishVM = (status: string) => {
    setVM(null); setPhase("idle");
    if (status === "complete") connected.current();
    else if (status !== "cancelled") setError(t("handover.connection.error.incomplete"));
  };
  const finishPaste = (status: string, detail?: string) => {
    setPaste(false); setPastePopup(null); setPhase("idle");
    if (status === "complete") connected.current();
    else if (status !== "cancelled") setError(detail || t("handover.connection.error.incomplete"));
  };
  return { phase, error, vm, paste, pastePopup, start, finishVM, finishPaste, ready: options !== null, setError };
}

/** The desktop app's own reason (already in the person's words) without Electron's "Error invoking remote method …: Error:" prefix. */
function desktopAuthError(cause: unknown) {
  const text = cause instanceof Error ? cause.message : "";
  return text.replace(/^Error invoking remote method '[^']*': (?:Error: )?/, "").trim();
}

export function ConnectionCard({ item, bot, group, archived, onChanged }: CardProps) {
  const { t } = useTranslation("tasks");
  const { current, busy, error: sendError, send } = useHandoverAnswer(item, onChanged);
  const active = canAnswerQuestion(current, Boolean(archived));
  const service = item.target ?? "";
  const connect = useConnect(service, item.bot_id, () => { if (active) void send("connected"); }, note => { connect.setError(note); void send("failed"); });
  const ended = resolutionLabel(current, t);
  const answered = current.status === "answered" ? t(`handover.connection.resolved_${current.answer === "connected" ? "connected" : current.answer === "declined" ? "declined" : "failed"}`) : null;
  const waiting = connect.phase !== "idle";
  return <Shell item={item} bot={bot} group={group} active={active}>
    <p className="handover-site"><span>{t("handover.service")}</span><span>{service}</span></p>
    {active ? <>
      <p className="handover-hint">{t("handover.connection.hint")}</p>
      <div className="question-actions handover-actions">
        <Button variant="ghost" disabled={busy || waiting} onClick={() => void send("declined")}>{t("handover.connection.decline")}</Button>
        <Button variant="primary" disabled={busy || waiting || !connect.ready} onClick={() => void connect.start()}>{waiting ? t("handover.connection.waiting") : connect.error || sendError ? t("handover.connection.retry") : t("handover.connection.connect")}</Button>
      </div>
      {connect.paste && <PasteBackDialog serverName={service} title={service} popup={connect.pastePopup} onFinish={connect.finishPaste} />}
      {connect.vm && <VMOAuthDialog session={connect.vm} serverName={service} title={service} onFinish={status => connect.finishVM(status)} />}
    </> : archived && current.status === "pending" ? <Note >{t("question.note.archived")}</Note> : <div className="question-result" role="status"><span>{answered ?? ended}</span></div>}
    {(connect.error || sendError) && <Note tone="error" role="alert">{connect.error || sendError}</Note>}
  </Shell>;
}

