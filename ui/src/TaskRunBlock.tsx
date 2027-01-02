import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import * as Collapsible from "@radix-ui/react-collapsible";
import { CollapsibleContent } from "./ds/Collapsible/Collapsible";
import { TofiIcon } from "./icons";
import { LiveMark } from "./LiveMark";
import { ComputerLookButton } from "./ComputerLookButton";
import { isComputerAction, compareActivityTime, toolDisplayState, formatStepSeconds, orderToolActivities, toolActivityKey } from "./toolTimeline";
import { canAnswerQuestion, presentTaskIssue, taskPhaseLabel, taskPhaseVisible, type TaskOwner } from "./taskIssuePresentation";
import { useTranslation, type Language } from "./i18n";
import { REMEMBERED_APPROVAL_ACTOR, STANDING_ALLOWANCE_ACTOR, type Question } from "./questionTimeline";
import type { MailDraft } from "./MailDraftCard";
import type { Message, Run, ToolActivity, ToolActivityRunSummary } from "./types";
import { isTerminalRun } from "./runFamily";
import { planHistory } from "./planModel";
import { WorkTimeline, SilentNoteBody, TaskActivityBody, TaskIssueCard, PlanHistoryRow, panelLoaded, usePanelLoaded, whenPanelLoaded } from "./lazyPanels";
import "./task-issue-card.css";
import { Button } from "./ds/Button/Button";

/**
 * One stretch of a run's calls in the conversation (see splitActivitySegments). A run cut by other items is drawn as several
 * blocks, one per segment, in time order: every block shows its own calls, the first (`index` 0) also the run's earlier attempts
 * and recorded answers, and only the last (`primary`) the live line, the issue card, pending decisions and drafts: the card
 * stays last while it waits. Without `segment` the block is the whole run, as before.
 */
export type TaskSegment = { tools: ToolActivity[]; index: number; count: number; primary: boolean; /** Progress notes created from this time (inclusive) up to `until` (exclusive) are kept in this segment. */ from?: string; until?: string };
export type TaskDetailState = { loaded: number; toolCount: number; hasMore: boolean; loading: boolean; error?: string };
export type TaskRunBlockProps = { /** An earlier attempt of an account-level fault: its card folds into the newest attempt's (taskIssuePresentation.consolidateGlobalIssues). */ hideIssue?: boolean; /** Attempts folded into this block's issue card, this one included; above one, the card says so. */ foldedIssueCount?: number; senderHead?: React.ReactNode; owner: TaskOwner; tools: ToolActivity[]; questions: Question[]; drafts: MailDraft[]; messages: Message[]; summaries: ToolActivityRunSummary[]; details?: Record<string, TaskDetailState>; connected?: boolean; /** Sends a failed run again (the server accepts it for busy or dropped service). */ onRetryRun?: (runId: string) => void | Promise<void>; /** The run a retry of this one started: the failure card folds to a one-line note. */ retriedBy?: Run; /** Pins one language (tests, fixtures); the active UI language otherwise. */ locale?: Language; botName?: string; showName?: boolean; onFeedback?: (text:string) => void; /** The stretch of the run this block draws; absent: the whole run. */ segment?: TaskSegment; onOpenTools: () => void; onRefresh: () => Promise<void>; onLoadDetails?: (runId: string, offset: number) => Promise<void>; liveStatus?: string; /** The run's reply is already on screen (a streaming draft with text, or its final message): the live line steps aside in that same frame instead of leaving later. */ replying?: boolean; /** Chat default: no Activity row. Cards (approvals, issues) and a live status line still show. */ hideActivity?: boolean; /** The run's Activity was asked for (message action); shows it although hidden. */ revealed?: boolean; /** V3 4.3: draw only the run's work, open, for the Activity sidebar view. */ activityOnly?: boolean; /** V3 4.3: the work opens in the Activity sidebar view instead of in the conversation. */ onViewActivity?: () => void; renderMessage?: (message: Message) => ReactNode; renderQuestion: (question: Question) => ReactNode; renderDraft: (draft: MailDraft) => ReactNode };

export type ActivityDisclosureHandle = { open: () => void; element: HTMLDivElement | null };

/** A live status this long can be cut on a phone; opened, the first row carries it whole. */
const LONG_STATUS = 28;

export function ActivityDisclosure({ children, locale, detail, count, duration, issues, live, disclosureRef, onOpen }: { children: ReactNode; locale?: Language; /** The whole line in words (the accessible name). */ detail?: string; count?: number; duration?: string; /** Steps that did not finish; shown red. */ issues?: number; live?: { label: string; full: string }; disclosureRef: React.RefObject<ActivityDisclosureHandle | null>; onOpen: () => void }) {
  const { t } = useTranslation("tasks", { lng: locale });
  const [open, setOpen] = useState(false);
  const element = useRef<HTMLDivElement>(null);
  const request = useRef(0);
  const change = (next: boolean) => {
    const id = ++request.current;
    if (!next) { setOpen(false); return; }
    const show = () => { if (request.current === id && panelLoaded("taskActivity")) { setOpen(true); onOpen(); } };
    if (panelLoaded("taskActivity")) show();
    else void whenPanelLoaded("taskActivity").then(show);
  };
  useEffect(() => () => { request.current++; }, []);
  useImperativeHandle(disclosureRef, () => ({ open: () => change(true), element: element.current }));
  const name = [t("activity.title"), detail, issues ? t("step.state.failed") + " " + issues : ""].filter(Boolean).join(" · ");
  return <Collapsible.Root className={`task-activity${live ? " is-live" : ""}`} ref={element} open={open} onOpenChange={change}><Collapsible.Trigger className="process-line" aria-label={live ? undefined : name}>{live ? <><LiveMark /><span className="process-line-text task-activity-live" role="status">{live.label}</span><TofiIcon className="process-line-chevron" name="chevron-right" size={14} aria-hidden="true" /></> : <><TofiIcon className="process-line-chevron" name="chevron-right" size={14} aria-hidden="true" /><TofiIcon className="activity-glyph" name="terminal" size={14} aria-hidden="true" /><span className="process-line-text" aria-hidden="true">{count !== undefined && <span>{count}</span>}{duration && <span className="task-activity-detail">{duration}</span>}{issues ? <span className="task-activity-problem"><TofiIcon name="alert" size={13} aria-hidden="true" />{issues}</span> : null}</span></>}</Collapsible.Trigger><CollapsibleContent forceMount inert={!open || undefined} aria-hidden={!open}><div className="task-activity-records">{live && live.full.length > LONG_STATUS && <p className="task-live-full">{live.full}</p>}{children}</div></CollapsibleContent></Collapsible.Root>;
}

export const problemStates = ["failed", "not_executed", "interrupted"];

/** One durable owner replaces progress in place; actual final answers stay in chat. */
type BlockScopeInput = Pick<TaskRunBlockProps, "owner" | "tools" | "questions" | "drafts" | "messages" | "summaries" | "details" | "connected" | "locale" | "segment" | "hideIssue">;

/** Everything the block shows is derived here, so the timeline can ask whether a block draws anything without rendering it. */
function scopeTaskBlock({ owner, tools, questions, drafts, messages, summaries, details = {}, connected = true, locale, segment, hideIssue = false }: BlockScopeInput) {
  const run = owner.family.latest;
  const ids = new Set(owner.family.attempts.map(attempt => attempt.id));
  const matches = (item: { run_id: string; conversation_id: string; bot_id: string }) => ids.has(item.run_id) && item.conversation_id === run.conversation_id && item.bot_id === run.bot_id;
  tools = orderToolActivities(tools.filter(matches));
  questions = questions.filter(matches); drafts = drafts.filter(matches);
  const segmentKeys = segment ? new Set(segment.tools.map(toolActivityKey)) : undefined;
  const shownTools = segmentKeys ? tools.filter(tool => segmentKeys.has(toolActivityKey(tool))) : tools;
  const currentTools = (segmentKeys ? shownTools : tools).filter(tool => tool.run_id === run.id);
  const currentQuestions = questions.filter(question => question.run_id === run.id);
  const currentDrafts = drafts.filter(draft => draft.run_id === run.id);
  const summary = summaries.find(item => item.run_id === run.id);
  const hasFinal = messages.some(message => message.run_id === run.id && message.conversation_id === run.conversation_id && message.role === "assistant" && !["notice", "progress", "segment"].includes(message.kind ?? "") && Boolean(message.content || message.attachments?.length));
  // A finished run that left notes but no answer (a co-addressed Bot that ended silent) would otherwise show nothing at all.
  const ofRun = (message: Message) => ids.has(message.run_id ?? "") && message.conversation_id === run.conversation_id && message.role === "assistant";
  const answered = messages.some(message => ofRun(message) && (!message.kind || message.kind === "segment") && Boolean(message.content || message.attachments?.length));
  const silentNotes = run.status === "done" && !answered && (!segment || segment.primary) ? messages.filter(message => ofRun(message) && message.kind === "progress" && Boolean(message.content.trim())).sort((a, b) => a.seq - b.seq) : [];
  const input = { run, tools: currentTools, questions: currentQuestions, drafts: currentDrafts, summary, recordsComplete: details[run.id]?.hasMore === false, connected, replied: hasFinal, locale };
  // Only the last stretch of a run carries its cards: an earlier one is history, the card belongs to what is happening now.
  const primary = !segment || segment.primary;
  const issue = primary && !hideIssue ? presentTaskIssue({...input, family:owner.family, tools, questions, drafts}) : undefined;
  const decisions = primary ? currentQuestions.filter(question => canAnswerQuestion(question)) : [];
  // say and update_plan are bookkeeping: the reply and the step list show them.
  const hasWork = shownTools.some(tool => tool.name !== "say" && tool.name !== "send_message" && tool.name !== "update_plan");
  return { run, ids, silentNotes, hasWork, tools, shownTools, questions, drafts, currentTools, currentQuestions, currentDrafts: primary ? currentDrafts : [], input, issue, decisions };
}

/**
 * Hidden activity leaves a block only for live work, notes and status or
 * decision cards. A finished tool batch alone leaves no empty sender head.
 */
export function taskBlockVisible(props: BlockScopeInput & { hideActivity?: boolean; revealed?: boolean }): boolean {
  if (!props.hideActivity || props.revealed) return true;
  const { run, issue, decisions, currentDrafts, silentNotes, hasWork } = scopeTaskBlock(props);
  // Work itself is drawn only with Activity on (the Activity sidebar view holds it otherwise): it alone opens no block.
  // A live run's status sits above the composer; its block stays only for the live screen button over running work.
  if (props.segment && !props.segment.primary) return false;
  return (!isTerminalRun(run) && hasWork) || silentNotes.length > 0 || Boolean(issue) || taskPhaseVisible(run) || decisions.length > 0 || currentDrafts.some(draft => draft.status !== "unknown");
}

export function TaskRunBlock({ owner, segment, tools, questions, drafts, messages, summaries, details = {}, connected = true, locale, botName, showName, senderHead, onFeedback, onOpenTools, onRefresh, onRetryRun, retriedBy, onLoadDetails, liveStatus, replying = false, hideActivity = false, revealed: revealedByMenu = false, activityOnly = false, onViewActivity, renderMessage, renderQuestion, renderDraft, hideIssue = false, foldedIssueCount = 0 }: TaskRunBlockProps) {
  const disclosure = useRef<ActivityDisclosureHandle>(null);
  const block = useRef<HTMLElement>(null);
  const needsFocus = useRef(false);
  const { run, ids, silentNotes, hasWork, tools: scopedTools, shownTools, questions: scopedQuestions, drafts: scopedDrafts, currentTools, currentQuestions, currentDrafts, input, issue, decisions } = scopeTaskBlock({ owner, tools, questions, drafts, messages, summaries, details, connected, locale, segment, hideIssue });
  const primary = !segment || segment.primary, firstPart = !segment || segment.index === 0;
  tools = scopedTools; questions = scopedQuestions; drafts = scopedDrafts;
  const { t } = useTranslation("tasks", { lng: locale });
  const superseded = Boolean(issue && retriedBy);
  const retriedNote = useRef<HTMLParagraphElement>(null);
  const cardHadFocus = useRef(false);
  // The Retry button leaves the page when the card folds: keep focus in the block, without scrolling.
  useLayoutEffect(() => {
    if (superseded && cardHadFocus.current) retriedNote.current?.focus({ preventScroll: true });
    cardHadFocus.current = false;
  }, [superseded]);
  const decisionKey = decisions.map(question => question.question_id).join(":");
  useLayoutEffect(() => {
    if (needsFocus.current && !block.current?.contains(document.activeElement)) (block.current?.querySelector<HTMLElement>("h3") ?? block.current)?.focus({preventScroll:true});
    needsFocus.current = false;
    return () => { needsFocus.current = Boolean(block.current?.contains(document.activeElement) && document.activeElement?.closest(".approval-actions")); };
  }, [decisionKey, issue?.kind]);
  // Approval proposals are bookkeeping: the step itself shows whether the call
  // ran. Only answers a person gave to a real question stay as records.
  const recordedQuestions = !firstPart ? [] : questions.filter(question => question.question_type !== "approval" && !decisions.some(item => item.question_id === question.question_id));
  // A card decided by a remembered approval ("Approve and remember in this chat") stays visible as a record: nobody was asked.
  const rememberedDecisions = !firstPart ? [] : questions.filter(question => question.question_type === "approval" && (question.answered_by === REMEMBERED_APPROVAL_ACTOR || question.answered_by === STANDING_ALLOWANCE_ACTOR) && !decisions.some(item => item.question_id === question.question_id));
  const inWindow = (message: Message) => !segment || (!segment.from || compareActivityTime(message.created_at, segment.from) >= 0) && (!segment.until || compareActivityTime(message.created_at, segment.until) < 0);
  const notes = messages.filter(message => ids.has(message.run_id ?? "") && message.conversation_id === run.conversation_id && message.role === "assistant" && message.kind === "progress" && inWindow(message));
  function loadInitial() {
    for (const attempt of owner.family.attempts) {
      const detail = details[attempt.id];
      if (!detail && onLoadDetails) void onLoadDetails(attempt.id, 0);
    }
  }
  useEffect(() => {
    if (firstPart) loadInitial();
  }, [owner.key, firstPart]); // eslint-disable-line react-hooks/exhaustive-deps
  const segmentSeconds = segment && segment.tools.every(tool => tool.status !== "running" && tool.status !== "queued") ? (Math.max(...segment.tools.map(tool => Date.parse(tool.updated_at))) - Math.min(...segment.tools.map(tool => Date.parse(tool.started_at)))) / 1000 : NaN;
  const toolTotal = segment ? segment.tools.length : owner.family.attempts.reduce<number | undefined>((sum, attempt) => { const count = summaries.find(item => item.run_id === attempt.id)?.tool_count ?? details[attempt.id]?.toolCount; return count === undefined || sum === undefined ? undefined : sum + count; }, 0);
  const runSeconds = segment ? segmentSeconds : run.status !== "running" && run.status !== "queued" ? (Date.parse(run.updated_at) - Date.parse(run.created_at)) / 1000 : NaN;
  const runSecondsOk = Number.isFinite(runSeconds) && runSeconds >= 0 && Boolean(toolTotal);
  const activityIssues = currentTools.filter(tool => problemStates.includes(toolDisplayState(tool))).length;
  const activityDetail = [toolTotal ? t("activity.tool_count", { count: toolTotal }) : "", Number.isFinite(runSeconds) && runSeconds >= 0 && toolTotal ? formatStepSeconds(runSeconds) : ""].filter(Boolean).join(" · ") || undefined;
  const [pendingStep, setPendingStep] = useState("");
  const bodyReady = usePanelLoaded("taskActivity");
  // While the Bot works the steps are open and the running step's clock ticks;
  // when the run ends they fold into the summary line (Motion Lab ToolSteps).
  const runLive = !isTerminalRun(run);
  const live = runLive && primary;
  const [now, setNow] = useState(() => Date.now());
  // An earlier stretch of a live run only ticks while one of its own calls is still running.
  const ticking = runLive && (primary || currentTools.some(tool => tool.status === "running"));
  useEffect(() => {
    if (!ticking) return;
    const ticker = window.setInterval(() => setNow(Date.now()), currentTools.some(tool => tool.status === "running") ? 100 : 1000);
    return () => window.clearInterval(ticker);
  }, [ticking, currentTools]);
  const liveSeconds = Math.max(0, Math.floor((now - Date.parse(run.created_at)) / 1000));
  const liveFull = liveStatus || t("activity.thinking");
  const liveLine = live && !(replying && hideActivity && !revealedByMenu) ? { label: `${liveFull} · ${formatStepSeconds(liveSeconds)}`, full: liveFull } : undefined;
  function openStep(runId: string, callId: string) {
    disclosure.current?.open();
    setPendingStep(`${runId}:${callId}`);
  }
  // The step may arrive with a later activity page; reveal it once it renders.
  useEffect(() => {
    if (!pendingStep) return;
    // The step may sit in an earlier stretch of the run, drawn as another block under the same owner.
    const step = block.current?.parentElement?.querySelector<HTMLLIElement>(`section[data-task-owner="${CSS.escape(owner.key)}"] li[data-step="${CSS.escape(pendingStep)}"]`) ?? block.current?.querySelector<HTMLLIElement>(`li[data-step="${CSS.escape(pendingStep)}"]`);
    if (!step) return;
    const holder = step.closest(".task-activity");
    const trigger = holder?.querySelector<HTMLButtonElement>(":scope > button");
    if (trigger?.getAttribute("aria-expanded") === "false") trigger.click();
    const record = step.querySelector<HTMLButtonElement>(".task-step-trigger");
    if (record?.getAttribute("aria-expanded") === "false") record.click();
    requestAnimationFrame(() => {
      step.scrollIntoView({ block: "center", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
      step.querySelector<HTMLElement>(".task-step-trigger")?.focus({ preventScroll: true });
    });
    setPendingStep("");
  }, [pendingStep, tools, bodyReady]);
  // Hidden Activity is mounted on request (a message's "View activity", or a card's own action) and opened once it exists.
  const [revealedHere, setRevealedHere] = useState(false);
  const revealed = revealedByMenu || revealedHere;
  const showActivity = !hideActivity || revealed;
  const openWhenShown = useRef(false);
  useEffect(() => { if (revealedByMenu) openWhenShown.current = true; }, [revealedByMenu]);
  useEffect(() => {
    if (!showActivity || !openWhenShown.current || !disclosure.current) return;
    openWhenShown.current = false;
    // The record opens as a drawer (--m-base) instead of pushing the list down in one frame. Radix Collapsible keeps the
    // animation off for content that opens before its first frame (it treats that as the initial state), so a drawer that
    // was just revealed opens on the next frame.
    const frame = requestAnimationFrame(() => {
      const drawer = disclosure.current;
      if (!drawer) return;
      drawer.open();
      drawer.element?.querySelector("button")?.focus({ preventScroll: true });
      drawer.element?.scrollIntoView({ block: "nearest", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    });
    return () => cancelAnimationFrame(frame);
  }, [showActivity, revealedByMenu]);
  function viewActivity() {
    if (onViewActivity) { onViewActivity(); return; }
    if (disclosure.current) { disclosure.current.open(); disclosure.current.element?.querySelector("button")?.focus(); }
    else { openWhenShown.current = true; setRevealedHere(true); }
  }
  // V3 4.4: a failed run's list and its failure are one card; the folded history row is then not drawn.
  const planned = issue && !superseded && !runLive ? [...owner.family.attempts].reverse().find(attempt => attempt.plan?.steps.length) : undefined;
  const failedSteps = planned ? planHistory(planned.plan, planned) : undefined;
  if (activityOnly) return <section className="task-run-block is-activity-view" data-task-owner={owner.key} data-run-id={run.id} aria-label={t("activity.records_label")}>
    {hasWork && <WorkTimeline tools={shownTools} notes={notes} runs={owner.family.attempts} locale={locale} />}
    <TaskActivityBody owner={owner} tools={shownTools} head={firstPart} tail={primary} allTools={tools} drafts={drafts} messages={messages} summaries={summaries} details={details} live={runLive} now={now} locale={locale} recordedQuestions={recordedQuestions} rememberedDecisions={rememberedDecisions} notes={notes} onOpenTools={onOpenTools} onLoadDetails={onLoadDetails} renderMessage={renderMessage} renderQuestion={renderQuestion} renderDraft={renderDraft} />
  </section>;
  if (!taskBlockVisible({ owner, tools, questions, drafts, messages, summaries, details, connected, locale, hideIssue, hideActivity, revealed })) return null;
  // Public work is a sender unit too. A block with only a live line keeps its inline Bot name.
  // The head only opens content this block draws: hidden work (Activity off) leaves nothing under it.
  const planRow = Boolean(primary && !runLive && !failedSteps && owner.family.attempts.some(attempt => attempt.plan));
  const head = senderHead && (showActivity || (hasWork && !hideActivity) || issue || silentNotes.length || planRow || taskPhaseVisible(run)) ? senderHead : undefined;
  const namedLive = Boolean(senderHead && !head && botName);
  return <section ref={block} className={`task-run-block${senderHead ? " in-group" : ""}`} data-sender={head ? run.bot_id : undefined} data-at={head ? run.created_at : undefined} data-task-owner={owner.key} data-run-id={run.id} data-latest-run-id={run.id} data-segment={segment ? segment.index : undefined} tabIndex={-1} aria-label={t("activity.records_label")} onFocusCapture={event => { if ((event.target as Element).closest(".task-issue-card")) cardHadFocus.current = true; }} onBlurCapture={event => { if ((event.target as Element).closest(".task-issue-card") && event.relatedTarget) cardHadFocus.current = false; }}>
    {senderHead ? head : showName && botName && <p className="task-run-identity">{botName}</p>}
    {silentNotes.length > 0 && <details className="task-silent-note"><summary>{t("activity.left_note")}</summary><SilentNoteBody notes={silentNotes} /></details>}
    {issue && superseded ? <p ref={retriedNote} className="task-issue-retried" tabIndex={-1} role="status" data-issue-retried="true"><TofiIcon name="retry" size={16} aria-hidden="true" />{t("issue.retried")}</p> : issue ?
      <>
        {!bodyReady && <p className="task-run-phase">{issue.title}</p>}
        <TaskIssueCard issue={issue} steps={failedSteps} locale={locale} onRetry={onRetryRun ? () => onRetryRun(run.id) : undefined} onFeedback={onFeedback} onOpenStep={openStep} onAction={issue.action === "open_tools" ? onOpenTools : issue.action === "open_codex" ? () => { window.dispatchEvent(new Event("tofi:open-codex-settings")); } : issue.action === "refresh_status" ? onRefresh : viewActivity} />
        {foldedIssueCount > 1 && <p className="task-issue-folded">{t("issue.folded_repeated", { count: foldedIssueCount })}</p>}
      </> : taskPhaseVisible(run) && <p className="task-run-phase">{taskPhaseLabel(input)}</p>}
    {/* V3 4.3: the work log lives in the Activity sidebar view; it stays in the conversation only when the person turned Activity on. */}
    {hasWork && !hideActivity && <WorkTimeline tools={shownTools} notes={notes} runs={owner.family.attempts} locale={locale} />}
    {/* Where the pinned card was when it left: the list of a run that ended before every step was done. */}
    {planRow && <PlanHistoryRow attempts={owner.family.attempts} />}
    {primary && owner.family.attempts.map(attempt => {
      const detail = details[attempt.id];
      // "Load more" only after the first page has arrived: before it, hasMore is a guess and the button would flash in and out.
      if (!detail || (!detail.error && !(detail.hasMore && detail.loaded > 0 && !detail.loading))) return null;
      return <Button key={attempt.id} type="button" variant="ghost" size="sm" disabled={detail.loading} onClick={() => void onLoadDetails?.(attempt.id, detail.loaded)}>{t(detail.error ? "activity.records_unavailable" : "activity.load")}</Button>;
    })}
    {/* A separate valid proposal survives another call's failure/unknown effect. */}
    {/* The live line sits with the working cat above the composer (WorkingMembers); only a live screen view stays here. */}
    {!showActivity && liveLine && (running => running && <p className="task-run-live-line"><ComputerLookButton activity={running} /></p>)(currentTools.find(tool => tool.status === "running" && (isComputerAction(tool) || tool.name === "computer_browser")))}
    {showActivity && <ActivityDisclosure locale={locale} detail={activityDetail} count={toolTotal || undefined} duration={runSecondsOk ? formatStepSeconds(runSeconds) : undefined} issues={activityIssues} live={liveLine} disclosureRef={disclosure} onOpen={loadInitial}>
      <TaskActivityBody owner={owner} tools={shownTools} head={firstPart} tail={primary} allTools={tools} drafts={drafts} messages={messages} summaries={summaries} details={details} live={runLive} now={now} locale={locale} recordedQuestions={recordedQuestions} rememberedDecisions={rememberedDecisions} notes={notes} onOpenTools={onOpenTools} onLoadDetails={onLoadDetails} renderMessage={renderMessage} renderQuestion={renderQuestion} renderDraft={renderDraft} />
    </ActivityDisclosure>}
    {/* The card the person must answer is the newest, bottom-most item of the turn: the process line and the activity list sit above it. */}
    {currentDrafts.filter(draft => draft.status !== "unknown").map(renderDraft)}
    {decisions.map(renderQuestion)}
  </section>;
}
