import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { ApiError, request } from "./api";
import { BotAvatar } from "./BotAvatar";
import { TofiIcon } from "./icons";
import { MessageMarkdown } from "./MessageMarkdown";
import { InlineConfirm } from "./InlineConfirm";
import { ApprovalCard } from "./ApprovalCard";
import { approvalFactRows } from "./extensionFacts";
import { useUserTimezone } from "./UserTimezone";
import type { Bot } from "./types";
import { autoReviewPresentation, reconcileQuestion, REMEMBERED_APPROVAL_ACTOR, STANDING_ALLOWANCE_ACTOR, type Question } from "./questionTimeline";
import { isPrivateInputForm, userFormAnswerRows, userFormIdentity, userFormSchemaError, validateUserForm } from "./userForm";
import { canAnswerQuestion, presentTaskIssue } from "./taskIssuePresentation";
import { i18n, useTranslation } from "./i18n";
import { formatNumber } from "./i18n/format";
import { allowedSecretEnv, normalizeSecretEnvInput, SECRET_ENV_RESERVED_NAMES, secretEnvProblem } from "./secretEnvName";
import { TaskIssueCard } from "./TaskIssueCard";
import { Button } from "./ds/Button/Button";
import { TextArea } from "./ds/TextArea/TextArea";
import { TextInput } from "./ds/TextInput/TextInput";
import "./ds/ApprovalCard/ApprovalCard.css";
import "./question-card.css";
import { intlLocale } from "./i18n/format";
import { sameData } from "./sameData";
import { ConnectionCard, TakeoverCard } from "./HandoverCards";
import { useQuestionDetail } from "./useQuestions";
import { linkRuntime, openConnectionDeepLink, openPermissionsDeepLink } from "./settings/deepLinks";
import { Note } from "./ds/Notice/Notice";

function answerLabel(item: Question) {
  const t = i18n.getFixedT(null, "tasks");
  if (typeof item.answer === "boolean") return item.answer ? t("question.yes") : t("question.no");
  const label = (id: string) => item.options?.find(option => option.id === id)?.label ?? id;
  const separator = t("question.list_separator");
  if (Array.isArray(item.answer)) return item.answer.map(label).join(separator);
  if (item.answer && typeof item.answer === "object" && "other_text" in item.answer && typeof item.answer.other_text === "string" && Array.isArray(item.answer.values)) return [...item.answer.values.map(label), t("question.other_answer", { text: item.answer.other_text })].join(separator);
  return item.question_type === "single_choice" && typeof item.answer === "string" ? label(item.answer) : String(item.answer ?? "");
}

type QuestionCardProps = { item: Question; bot?: Bot; group?: boolean; archived?: boolean; onChanged: (resolved?: Question) => Promise<void> };

export function QuestionCard(props: QuestionCardProps) {
  if (props.item.question_type === "takeover") return <TakeoverCard key={props.item.question_id} {...props} />;
  if (props.item.question_type === "connection") return <ConnectionCard key={props.item.question_id} {...props} />;
  if (props.item.question_type === "approval" || (props.item.question_type === "yes_no" && !props.item.allow_other)) return <BinaryQuestionCard key={props.item.question_id} {...props} />;
  return props.item.question_type === "form"
    ? <UserFormCard key={userFormIdentity(props.item)} {...props} />
    : <LegacyQuestionCard key={props.item.question_id} {...props} />;
}

/** Binary answers use the approval layout without claiming authorization. */
function BinaryQuestionCard({ item, bot, group, archived, onChanged }: QuestionCardProps) {
  const { timezone } = useUserTimezone();
  const [busy, setBusy] = useState<"accept" | "decline" | "cancel" | "remember" | "always" | undefined>();
  const [error, setError] = useState("");
  const [resolved, setResolved] = useState<Question | null>(null);
  const sending = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const current = reconcileQuestion(item, resolved);
  const { t } = useTranslation("tasks");
  const record = useRef<HTMLElement>(null);
  const restoreFocus = useRef(false);
  const answerable = canAnswerQuestion(current, Boolean(archived));
  useLayoutEffect(() => {
    if (restoreFocus.current) { record.current?.focus(); restoreFocus.current = false; }
    return () => { restoreFocus.current = Boolean(record.current?.contains(document.activeElement)); };
  }, [current.status, current.approval?.review?.status]);
  // A settled card shown whole (archived chat) needs the payload and facts the list row left out; fetched once it is on screen.
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    const node = record.current;
    if (seen || !archived || !current.detail_omitted || !node) return;
    if (typeof IntersectionObserver === "undefined") { setSeen(true); return; }
    const observer = new IntersectionObserver(entries => { if (entries.some(entry => entry.isIntersecting)) { setSeen(true); observer.disconnect(); } });
    observer.observe(node);
    return () => observer.disconnect();
  }, [seen, archived, current.detail_omitted]);
  const { question: detailed, failed: detailFailed } = useQuestionDetail(current, seen && current.question_type === "approval");
  const approval = current.question_type === "approval" ? detailed.approval : undefined;
  const review = approval?.review;
  const reviewPresentation = autoReviewPresentation(current);
  const reviewOnly = approval?.review_only === true;
  const reviewInProgress = review?.policy_version?.startsWith("mcp-all-external-v") && review.status === "reviewing";
  const reviewBlocked = ["setup_required", "context_required", "unavailable", "policy_denied", "terminal"].includes(review?.status ?? "");
  // Why a person is asked: the reviewer's one-line reason (model text, shown as-is) and its risk level.
  const riskLevel = review?.risk_level && ["low", "medium", "high", "unknown"].includes(review.risk_level) ? review.risk_level : undefined;
  const whyAsked = approval && !reviewOnly && current.status === "pending" && review?.status === "human_required" ? [
    ...(review.reason?.trim() ? [{ label:t("record.review_reason"), value:<span className="approval-review-reason" lang="en">{review.reason.trim()}</span> }] : []),
    ...(riskLevel ? [{ label:t("record.review_risk"), value:<span className="approval-review-risk" data-risk={riskLevel}>{t(`record.risk.${riskLevel}`)}</span> }] : []),
  ] : [];
  // Consequence tiers: the server derives the tier from the reviewer's own reading. Light confirm is one line; an outward-facing or irreversible call keeps the full card and offers no standing allowance.
  const consequence = approval && !reviewOnly ? review?.consequence : undefined;
  const lightConfirm = Boolean(approval && !reviewOnly && consequence && review?.tier === "confirm" && review.status === "human_required" && current.status === "pending");
  const strictCard = Boolean(consequence && (consequence.outward || !consequence.reversible || consequence.amount));
  const consequenceRows = consequence && review?.tier === "approval" && current.status === "pending" ? [
    ...(consequence.recipient ? [{ label:t("tier.recipient"), value:consequence.recipient }] : []),
    ...(consequence.amount ? [{ label:t("tier.amount"), value:<strong>{consequence.amount}</strong> }] : []),
    ...(consequence.affects ? [{ label:t("tier.affects"), value:consequence.affects }] : []),
    { label:t("tier.reversible"), value:<strong>{consequence.reversible ? t("tier.reversible_yes") : t("tier.reversible_no")}</strong> },
  ] : [];
  const autoApproved = current.answered_by === "auto-review" && current.status === "answered" && current.answer === true;
  const remembered = current.answered_by === REMEMBERED_APPROVAL_ACTOR && current.status === "answered" && current.answer === true;
  // Offered by the server only for an MCP proposal a memory could later decide (never an "Always ask me" tool, never an unattended run).
  const standing = current.answered_by === STANDING_ALLOWANCE_ACTOR && current.status === "answered" && current.answer === true;
  // Offered by the server only for a write-tier MCP call in a conversation a person can see (never an "Always ask me" tool).
  const standingOffer = approval && !reviewOnly && !strictCard && current.status === "pending" && approval.standing ? approval.standing : undefined;
  const rememberOffer = approval && !reviewOnly && !strictCard && current.status === "pending" && approval.remember ? approval.remember : undefined;
  useEffect(() => () => controller.current?.abort(), []);
  async function answer(value: boolean | null, remember = false, always = false) {
    if (sending.current || !answerable) return;
    sending.current = true; setBusy(value === null ? "cancel" : remember ? "remember" : always ? "always" : value ? "accept" : "decline"); setError("");
    const pending = new AbortController(); controller.current = pending;
    try {
      const result = await request<{ question: Question; remembered?: unknown; remember_error?: string; allowance?: unknown; always_allow_error?: string }>(`/api/questions/${encodeURIComponent(item.question_id)}${value === null ? "" : "/answer"}`, { method:value === null ? "DELETE" : "POST", body:value === null ? undefined : JSON.stringify(remember ? { value, remember: true } : always ? { value, always_allow: true } : { value }), signal:pending.signal });
      setResolved(result.question);
      if (remember && result.remembered) window.dispatchEvent(new Event("tofi:remembered-approvals-changed"));
      if (remember && result.remember_error) setError(t("question.remember.stale"));
      if (always && result.allowance) window.dispatchEvent(new Event("tofi:standing-allowances-changed"));
      if (always && result.always_allow_error) setError(t("question.always_allow.stale"));
      try { await onChanged(result.question); } catch { if (!pending.signal.aborted) setError(t("question.answered_refresh_failed")); }
    } catch (cause) {
      if (pending.signal.aborted) return;
      setError(cause instanceof Error ? cause.message : t("question.submit_failed"));
      if (cause instanceof ApiError && (cause.status === 404 || cause.status === 409)) {
        try { await onChanged(); } catch { if (!pending.signal.aborted) setError(t("question.state_changed")); }
      }
    } finally { sending.current = false; if (!pending.signal.aborted) setBusy(undefined); }
  }
  const validTime = Number.isFinite(Date.parse(item.created_at));
  if (approval && !answerable && !archived) {
    const issue = presentTaskIssue({ run: { id:current.run_id, conversation_id:current.conversation_id, bot_id:current.bot_id, status:current.status === "pending" ? "running" : "done", created_at:current.created_at, updated_at:current.updated_at ?? current.created_at }, questions:[current] });
    return <article ref={record} className="binary-question-message" data-question-id={item.question_id} tabIndex={-1}>
      {issue ? <TaskIssueCard issue={issue} onAction={() => { if (issue.action === "open_tools") window.dispatchEvent(new Event("tofi:open-tool-settings")); }} /> : <section className="task-question-record"><p>{reviewOnly || review?.status.startsWith("shadow") ? t("record.observation_only") : review?.status === "reviewing" ? t("phase.reviewing") : current.status === "answered" && current.answer === true ? t("record.approved_unconfirmed") : current.superseded ? t("status.superseded") : t("record.proposal_ended")}</p><details><summary>{t("record.view_decision")}</summary><p>{current.status} · {review?.status}</p>{review?.failure_category && <Note >{t("review.failure.title")}: {t(`review.failure.${review.failure_category}`)}</Note>}<p>{current.question_id}</p></details></section>}
      {error && <p role="alert">{error}</p>}
    </article>;
  }
  if (lightConfirm && consequence) return <article ref={record} className={`binary-question-message${group ? " is-group" : " is-dm"}`} data-question-id={item.question_id} tabIndex={-1} aria-label={t("question.aria", { name: bot?.name ?? "Bot" })}>
    {group && <div className="message-meta"><strong>{bot?.name ?? "Bot"}</strong></div>}
    <InlineConfirm summary={<span lang="en">{consequence.summary}</span>} onAnswer={value => void answer(value)} busy={busy} disabled={!answerable} error={error} />
  </article>;
  return <article ref={record} className={`binary-question-message${group ? " is-group" : " is-dm"}`} data-question-id={item.question_id} tabIndex={-1} aria-label={t("question.aria", { name: bot?.name ?? "Bot" })}>
    {group && <div className="message-meta"><strong>{bot?.name ?? "Bot"}</strong></div>}
    <ApprovalCard outward={strictCard && consequence?.outward === true && current.status === "pending"} outwardLabel={t("tier.outward")} title={<MessageMarkdown content={item.question} />} avatar={group ? <BotAvatar id={item.bot_id} mini /> : undefined}
      time={validTime ? new Intl.DateTimeFormat(intlLocale(), { timeZone:timezone, hour:"2-digit", minute:"2-digit", hourCycle:"h23" }).format(new Date(item.created_at)) : undefined}
      exactTime={item.created_at} facts={approval ? [{ label:t("record.action"), value:approval.action }, ...(approval.facts ? [] : [{ label:t("record.target"), value:approval.target }]), { label:t("record.impact"), value:approval.impact }, ...consequenceRows, ...whyAsked] : undefined} verified={approval?.facts ? approvalFactRows(approval.facts, t) : undefined} verifiedTitle={t("record.facts.title")} factsCaption={t("record.facts.bot_wording")} payload={approval?.payload}
      acceptLabel={approval ? approval.approve_label || t("question.approve") : t("question.yes")} declineLabel={approval ? approval.deny_label || t("question.decline") : t("question.no")} onAnswer={value => void answer(value)} busy={busy} disabled={!answerable}
      onAlwaysAllow={standingOffer && answerable ? () => void answer(true, false, true) : undefined} alwaysAllowHint={standingOffer ? t("question.always_allow.hint", { tool: standingOffer.tool, server: standingOffer.server, bot: bot?.name ?? "Bot" }) : undefined}
      manage={approval?.facts?.setting ? { label: t("record.facts.setting_open"), onClick: () => void linkRuntime().then(module => module.openHref(approval.facts!.setting!.link)) } : standingOffer ? { label: t("approval.manage_connection", { tool: standingOffer.tool, server: standingOffer.server }), onClick: () => openConnectionDeepLink({ server: standingOffer.server, tool: standingOffer.tool }) } : standing ? { label: t("approval.manage_allowances"), onClick: openPermissionsDeepLink } : undefined}
      onRemember={rememberOffer && answerable ? () => void answer(true, true) : undefined} rememberHint={rememberOffer ? rememberOffer.kind === "identifier" && rememberOffer.target ? t("question.remember.hint_identifier", { target: rememberOffer.target }) : t("question.remember.hint_exact") : undefined}
      secondaryAction={answerable && <><button type="button" disabled={Boolean(busy)} onClick={() => void answer(null)}>{busy === "cancel" ? t("question.cancelling") : approval ? t("question.cancel_proposal") : t("question.cancel_question")}</button>{approval?.draft_id && <button type="button" onClick={() => { const node = [...document.querySelectorAll<HTMLElement>("[data-draft-id]")].find(element => element.dataset.draftId === approval.draft_id); node?.scrollIntoView({ behavior:"smooth", block:"center" }); }} >{t("question.view_draft")}</button>}</>}
      note={reviewInProgress ? t("question.note.reviewing") : reviewOnly ? t("question.note.observation") : archived ? t("question.note.archived") : reviewBlocked ? t("question.note.blocked") : approval ? t("question.not_executed_yet") : undefined} error={error || (detailFailed ? t("record.detail_unavailable") : "")}
      resolution={reviewInProgress ? {label:t("question.resolution.reviewing"),accepted:false} : reviewOnly ? {label:t("question.resolution.observation"), accepted:false} : reviewBlocked && (current.status === "pending" || review?.policy_version?.startsWith("mcp-all-external-v")) ? {label:reviewPresentation?.label ?? t("review.label.not_executable"), accepted:false} : current.status === "pending" ? undefined : { label:current.status === "answered" ? autoApproved ? t("question.resolution.auto_approved") : remembered ? t("question.resolution.remembered") : standing ? t("question.resolution.standing") : approval ? t("question.resolution.human_decided") : t("status.answered") : current.status === "expired" ? t("status.expired") : current.status === "run_done" ? t("question.resolution.run_done") : t(current.superseded ? "status.superseded" : "status.cancelled"), answer:current.status === "answered" ? approval ? current.answer === true ? approval.approve_label || t("question.resolution.approved") : approval.deny_label || t("status.approval_denied") : answerLabel(current) : undefined, accepted:current.status === "answered" && current.answer === true }} />


  </article>;
}

function UserFormCard({ item, bot, group, archived, onChanged }: QuestionCardProps) {
  const title = useId();
  const { t } = useTranslation("tasks");
  const { t: tc } = useTranslation("computer");
  const privacy = `${title}-privacy`;
  // "Save for this Bot" is the person's choice on a private-input card; the Bot only suggests a name.
  const [saveForBot, setSaveForBot] = useState(false);
  const [saveName, setSaveName] = useState(() => normalizeSecretEnvInput(item.fields?.[0]?.suggested_name ?? ""));
  const saveProblem = saveForBot ? secretEnvProblem(saveName) : null;
  const saveProblemText = saveProblem ? tc(`credentials.error.env_${saveProblem.code}`, { chars: saveProblem.code === "bad_chars" ? saveProblem.chars : "", name: saveProblem.code === "reserved" ? saveProblem.name : "", list: SECRET_ENV_RESERVED_NAMES.join(", ") }) : "";
  const form = useRef<HTMLFormElement | null>(null);
  const mounted = useRef(false);
  const inFlight = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState<"submit" | "cancel" | null>(null);
  const [error, setError] = useState("");
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [resolved, setResolved] = useState<Question | null>(null);
  const current = reconcileQuestion(item, resolved);
  const active = !resolved && item.status === "pending";
  const fields = item.fields ?? [];
  const schemaError = userFormSchemaError(item.fields);

  // Uncontrolled inputs keep private values out of React state and rendered value
  // attributes. Clear detached nodes too, before an identity/status change commits.
  const attachForm = useCallback((node: HTMLFormElement | null) => {
    if (form.current && form.current !== node) clearUserForm(form.current);
    form.current = node;
  }, []);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      controller.current?.abort();
      if (form.current) clearUserForm(form.current);
    };
  }, []);

  async function finish(cancel = false) {
    if (inFlight.current || !active || archived || !form.current) return;
    let body: string | undefined;
    if (cancel) {
      clearUserForm(form.current);
      setFieldErrors({});
    } else {
      if (schemaError) return;
      const data = new FormData(form.current);
      const values = Object.fromEntries(fields.map(field => [field.id, String(data.get(field.id) ?? "")]));
      const errors = validateUserForm(fields, values);
      setFieldErrors(errors);
      if (Object.keys(errors).length) {
        setError(t("form.check_fields"));
        const first = fields.find(field => Object.hasOwn(errors, field.id));
        const control = first && form.current.elements.namedItem(first.id);
        if (control instanceof HTMLElement) control.focus();
        return;
      }
      if (isPrivateInputForm(item) && saveForBot && !allowedSecretEnv(saveName)) {
        setError(t("form.save.name_required"));
        return;
      }
      body = JSON.stringify(isPrivateInputForm(item) && saveForBot ? { fields: values, save_as: saveName } : { fields: values });
    }
    inFlight.current = true;
    setBusy(cancel ? "cancel" : "submit"); setError("");
    const pending = new AbortController(); controller.current = pending;
    let result: { question: Question };
    try {
      const sending = request<{ question: Question }>(`/api/questions/${encodeURIComponent(item.question_id)}${cancel ? "" : "/answer"}`,
        { method: cancel ? "DELETE" : "POST", body, signal: pending.signal });
      body = undefined;
      result = await sending;
    } catch (cause) {
      if (!mounted.current || pending.signal.aborted) return;
      // Server/network messages may echo an input. Only fixed UI copy is safe here.
      if (cause instanceof ApiError && (cause.status === 409 || cause.status === 404)) {
        clearUserForm(form.current);
        setError(t("form.state_changed"));
        try { await onChanged(); } catch { if (mounted.current) setError(t("form.refresh_failed")); }
      } else {
        setError(cancel ? t("form.cancel_failed") : t("form.submit_failed"));
      }
      return;
    } finally {
      body = undefined;
      if (mounted.current) { inFlight.current = false; setBusy(null); }
    }
    if (!mounted.current || pending.signal.aborted) return;
    clearUserForm(form.current);
    setResolved(result.question);
    // Acceptance clears the draft even if the following list refresh fails.
    try { await onChanged(result.question); }
    catch { if (mounted.current) setError(cancel ? t("form.cancelled_refresh_failed") : t("form.answered_refresh_failed")); }
  }

  return <article className={`question-message${group ? " is-group" : " is-dm"}`} data-question-id={item.question_id} tabIndex={-1}>
    {group && <BotAvatar id={item.bot_id} mini />}
    <div className="question-body">{group && <div className="message-meta"><strong>{bot?.name ?? "Bot"}</strong></div>}
      <form ref={attachForm} className={`question-card question-form tb-approval ${active ? "is-pending" : "is-resolved"}`}
        aria-labelledby={title} aria-describedby={active ? privacy : undefined} aria-busy={Boolean(busy)}
        autoComplete="off" noValidate onSubmit={event => { event.preventDefault(); void finish(); }}>
        <div id={title} className="question-prompt"><MessageMarkdown content={item.question} /></div>
        {!isPrivateInputForm(item) && <p className="question-form-target"><span>{t("form.target_site")}</span> <span>{item.source_url}</span></p>}
        {active ? <>
          {/* A form without a website is a private input: one secret, no destination. */}
          <div id={privacy} className="question-form-privacy">
            {isPrivateInputForm(item) ? <p>{t("form.privacy_secret")}</p> : <><p>{t("form.privacy_fields")}</p><p>{t("form.privacy_continue")}</p></>}
          </div>
          {schemaError ? <Note tone="error" role="alert">{schemaError}</Note> : <fieldset className="question-form-fields" disabled={Boolean(busy) || archived} aria-labelledby={title}>
            {fields.map((field, index) => {
              const id = `${title}-field-${index}`;
              const fieldError = Object.hasOwn(fieldErrors, field.id) ? fieldErrors[field.id] : "";
              const attributes = {
                id, name: field.id, required: field.required, placeholder: field.placeholder,
                autoComplete: field.type === "password" ? "new-password" : "off",
                "aria-invalid": Boolean(fieldError), "aria-describedby": fieldError ? `${id}-error ${privacy}` : privacy,
              };
              return <div className="question-form-field" key={field.id}>
                <label htmlFor={id}><span>{field.label}{field.type === "password" && <span className="question-form-private"> · {t("form.private_field")}</span>}</span><span className="question-form-optional">{field.required ? t("form.required") : t("form.optional")}</span></label>
                {field.type === "textarea" ? <TextArea {...attributes} rows={3} />
                  : <TextInput {...attributes} type={field.type} autoCapitalize="none" autoCorrect="off" spellCheck={false} />}
                {fieldError && <Note id={`${id}-error`} tone="error">{fieldError}</Note>}
              </div>;
            })}
          </fieldset>}
          {isPrivateInputForm(item) && !schemaError && <div className="question-form-save">
            <label className="question-form-save-toggle"><input type="checkbox" checked={saveForBot} disabled={Boolean(busy) || archived} onChange={event => setSaveForBot(event.target.checked)} /><span>{t("form.save.label")}<small>{t("form.save.hint")}</small></span></label>
            {saveForBot && <div className="question-form-field">
              <label htmlFor={`${title}-save-name`}><span>{t("form.save.name")}</span></label>
              <TextInput id={`${title}-save-name`} value={saveName} disabled={Boolean(busy)} onChange={event => setSaveName(normalizeSecretEnvInput(event.target.value))} placeholder="MY_API_KEY" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} aria-invalid={saveProblem ? true : undefined} aria-describedby={`${title}-save-hint`} />
              <Note  id={`${title}-save-hint`}>{tc("credentials.field.env_name_hint")}</Note>
              {saveProblem && <Note tone="error" role="alert">{saveProblemText}</Note>}
            </div>}
          </div>}
          {archived ? <Note >{t("form.archived")}</Note> : <div className="question-actions">
            <Button variant="ghost" disabled={Boolean(busy)} onClick={() => void finish(true)}>{busy === "cancel" ? t("question.cancelling") : t("question.cancel")}</Button>
            <Button variant="primary" type="submit" disabled={Boolean(busy) || Boolean(schemaError) || Boolean(saveProblem)}>{busy === "submit" ? t("question.submitting") : t("form.submit")}</Button>
          </div>}
        </> : <div className="question-result" role="status">
          <span>{current.status === "answered" ? t("form.submitted") : current.status === "expired" ? t("status.expired") : current.status === "run_done" ? t("question.resolution.run_done") : t(current.superseded ? "status.superseded" : "status.cancelled")}</span>
          {current.status === "answered" && <dl className="question-form-summary">{userFormAnswerRows(fields, current.answer).map(row => <div key={row.id}><dt>{row.label}</dt><dd>{row.value}</dd></div>)}</dl>}
        </div>}
        {error && <Note tone="error" role="alert">{error}</Note>}
      </form>
    </div>
  </article>;
}

function clearUserForm(form: HTMLFormElement | null) {
  form?.querySelectorAll("input, textarea").forEach(control => { (control as HTMLInputElement | HTMLTextAreaElement).value = ""; });
}

function LegacyQuestionCard({ item, bot, group, archived, onChanged }: QuestionCardProps) {
  const title = useId();
  const { t } = useTranslation("tasks");
  const [text, setText] = useState("");
  const [selection, setSelection] = useState<string[]>([]);
  const [otherSelected, setOtherSelected] = useState(false);
  const [otherText, setOtherText] = useState("");
  const [resolved, setResolved] = useState<Question | null>(null);
  const submitting = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const current = reconcileQuestion(item, resolved);
  const active = current.status === "pending";
  const allowOther = Boolean(item.allow_other) && ["yes_no", "single_choice", "multi_choice"].includes(item.question_type);
  const selectedCount = selection.length + (otherSelected ? 1 : 0);
  const previousActive = useRef(active);
  const closing = useRef(false);
  const [settled, setSettled] = useState(false);
  const foldAnswer = !active && current.status === "answered" && selectedCount > 0 && !settled && (previousActive.current || closing.current);
  useEffect(() => {
    const changedToAnswered = previousActive.current && !active && current.status === "answered" && selectedCount > 0;
    previousActive.current = active;
    if (!changedToAnswered) return;
    closing.current = true;
    const timer = window.setTimeout(() => { closing.current = false; setSettled(true); }, window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 440);
    return () => window.clearTimeout(timer);
  }, [active, current.status, selectedCount]);
  const options = item.question_type === "yes_no" ? [{ id: "yes", label: t("question.yes") }, { id: "no", label: t("question.no") }] : item.options ?? [];
  const minimum = Math.max(1, item.min_selections ?? 1);
  const maximum = item.question_type === "multi_choice" ? item.max_selections || options.length + (allowOther ? 1 : 0) : 1;
  const valid = item.question_type === "text" ? Boolean(text.trim()) : selectedCount >= minimum && selectedCount <= maximum && (!otherSelected || (allowOther && Boolean(otherText.trim()) && [...otherText.trim()].length <= 4000));
  async function finish(cancel = false) {
    if (submitting.current || busy || !active || archived || (!cancel && !valid)) return;
    const answer = otherSelected && allowOther ? { values:selection, other_text:otherText.trim() } : item.question_type === "text" ? { text: text.trim() } : item.question_type === "yes_no" ? { value: selection[0] === "yes" } : { values: selection };
    submitting.current = true;
    setBusy(true); setError("");
    try {
      const result = await request<{ question: Question }>(`/api/questions/${encodeURIComponent(item.question_id)}${cancel ? "" : "/answer"}`, cancel ? { method: "DELETE" } : { method: "POST", body: JSON.stringify(answer) });
      setResolved(result.question);
      setOtherText("");
      try { await onChanged(result.question); } catch { setError(t("question.answered_refresh_failed")); }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : t("question.submit_failed"));
      if (cause instanceof ApiError && (cause.status === 404 || cause.status === 409)) { try { await onChanged(); } catch { setError(t("question.state_changed")); } }
    } finally { submitting.current = false; setBusy(false); }
  }
  return <article className={`question-message${group ? " is-group" : " is-dm"}`} data-question-id={item.question_id} tabIndex={-1}>
    {group && <BotAvatar id={item.bot_id} mini />}
    <div className="question-body">{group && <div className="message-meta"><strong>{bot?.name ?? "Bot"}</strong></div>}
      <form className={`question-card tb-approval ${active ? "is-pending" : foldAnswer ? "is-folding" : "is-resolved"}${current.status === "expired" ? " is-expired" : ""}${current.status === "answered" ? " is-answered" : ""}`} aria-labelledby={title} onSubmit={event => { event.preventDefault(); void finish(); }}>
        <div id={title} className="question-prompt"><MessageMarkdown content={item.question} /></div>
        {active || foldAnswer ? <>
          {item.question_type === "text" ? <TextArea aria-labelledby={title} value={text} onChange={event => setText(event.target.value)} rows={3} disabled={busy || archived || !active} placeholder={t("question.answer_placeholder")} /> : <fieldset className="question-options" disabled={busy || archived || !active} aria-labelledby={title}>
            {options.map(option => <label key={option.id} className={`${selection.includes(option.id) ? "selected" : ""}${foldAnswer && !selection.includes(option.id) ? " is-fold-away" : ""}`}>
              <input type={item.question_type === "multi_choice" ? "checkbox" : "radio"} name={item.question_id} value={option.id} checked={selection.includes(option.id)} disabled={item.question_type === "multi_choice" && !selection.includes(option.id) && selectedCount >= maximum} onChange={() => { if (item.question_type !== "multi_choice") setOtherSelected(false); setSelection(current => item.question_type === "multi_choice" ? current.includes(option.id) ? current.filter(id => id !== option.id) : [...current, option.id] : [option.id]); }} /><span>{option.label}</span>
            </label>)}
            {allowOther && <label className={`${otherSelected ? "selected" : ""}${foldAnswer && !otherSelected ? " is-fold-away" : ""}`}>
              <input type={item.question_type === "multi_choice" ? "checkbox" : "radio"} name={item.question_id} checked={otherSelected} disabled={item.question_type === "multi_choice" && !otherSelected && selectedCount >= maximum} onChange={() => { if (item.question_type !== "multi_choice") setSelection([]); setOtherSelected(value => item.question_type === "multi_choice" ? !value : true); }} /><span>{t("question.other_option")}</span>
            </label>}
          </fieldset>}
          {allowOther && otherSelected && !foldAnswer && <div className="question-other-answer">
            <label htmlFor={`${title}-other`}>{t("question.your_answer")}</label>
            <TextArea id={`${title}-other`} value={otherText} onChange={event => setOtherText(event.target.value)} rows={3} disabled={busy || archived || !active} placeholder={t("question.other_placeholder")} aria-describedby={`${title}-other-note`} />
            <Note id={`${title}-other-note`} tone={[...otherText.trim()].length > 4000 ? "error" : undefined}>{t("question.other_note", { limit: formatNumber(4000) })}</Note>
          </div>}
          {item.question_type === "multi_choice" && <Note >{minimum === maximum ? t("question.select_exact", { count: minimum }) : t("question.select_range", { min: minimum, max: maximum })}</Note>}
          {foldAnswer ? null : archived ? <Note >{t("question.note.archived")}</Note> : <div className="question-actions"><Button variant="ghost" disabled={busy} onClick={() => void finish(true)}>{t("question.cancel")}</Button><Button variant="primary" type="submit" disabled={busy || !valid}>{busy ? t("question.submitting") : error ? t("question.retry_submit") : t("question.submit_answer")}</Button></div>}
        </> : <div className="question-result" role="status">{current.status === "answered" && <TofiIcon name="check" size={15} variant="filled" aria-hidden="true" />}<span>{current.status === "answered" ? t("status.answered") : current.status === "expired" ? t("status.expired") : current.status === "run_done" ? t("question.resolution.run_done") : t(current.superseded ? "status.superseded" : "status.cancelled")}</span>{current.status === "answered" && <p>{answerLabel(current)}</p>}</div>}
        {error && <Note tone="error" role="alert">{error}</Note>}
      </form>
    </div>
  </article>;
}
