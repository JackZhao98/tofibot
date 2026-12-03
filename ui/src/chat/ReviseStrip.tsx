/**
 * Edit and resend, regenerate (contracts/message-revise.md). A lazy strip under the newest exchange of a direct chat.
 * The server decides whether the exchange can be revised (only when its run did nothing outside the chat); a refused
 * action is shown disabled with its named reason as the tooltip. Earlier versions fold under "Edited" / "Regenerated".
 */
import { useEffect, useRef, useState } from "react";
import { request, ApiError } from "../api";
import { useTranslation } from "../i18n";
import { Button } from "../ds/Button/Button";
import { readReplyMarker } from "../replyMarker";
import type { Message } from "../types";
import "./revise.css";
import { messageId } from "./shared";

type Check = { message_id?: string; edit: string; regenerate: string };
type Revision = { id: string; reason: "edited" | "regenerated"; replaced_by: string; superseded_at: string; messages: { id: string; role: string; content: string; created_at: string }[] };

const base = (conversationId: string) => `/api/conversations/${encodeURIComponent(conversationId)}`;

export function ReviseStrip({ conversationId, lastUser, settled, version }: { conversationId: string; lastUser: Message | undefined; settled: boolean; version: string }) {
  const { t } = useTranslation("chat");
  const [check, setCheck] = useState<Check | null>(null);
  const [revisions, setRevisions] = useState<Revision[]>([]);
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  const box = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    let alive = true;
    if (!settled) { setCheck(null); return; }
    void request<Check>(`${base(conversationId)}/revise`).then(next => { if (alive) setCheck(typeof next?.edit === "string" ? next : null); }, () => { if (alive) setCheck(null); });
    void request<{ revisions: Revision[] }>(`${base(conversationId)}/revisions`).then(next => { if (alive) setRevisions(Array.isArray(next.revisions) ? next.revisions : []); }, () => {});
    return () => { alive = false; };
  }, [conversationId, settled, version]);
  useEffect(() => { setEditing(false); setFailed(""); setOpen(null); }, [conversationId]);

  const reason = (code: string) => t(`revise.reason_${code}`, { defaultValue: t("revise.reason_unavailable") });
  const mine = revisions.filter(revision => revision.replaced_by === lastUser?.id);

  async function regenerate() {
    setBusy(true); setFailed("");
    try { await request(`${base(conversationId)}/regenerate`, { method: "POST" }); setCheck(null); }
    catch (cause) { setFailed(cause instanceof ApiError && cause.code ? reason(cause.code) : t("revise.failed")); }
    finally { setBusy(false); }
  }
  async function save() {
    if (!lastUser || !text.trim()) return;
    setBusy(true); setFailed("");
    try {
      await request(`${base(conversationId)}/messages/${encodeURIComponent(lastUser.id)}/edit`, { method: "POST", body: JSON.stringify({ content: text, client_message_id: messageId() }) });
      setEditing(false); setCheck(null);
    } catch (cause) { setFailed(cause instanceof ApiError && cause.code ? reason(cause.code) : t("revise.failed")); }
    finally { setBusy(false); }
  }
  function startEdit() {
    setText(readReplyMarker(lastUser?.content ?? "").body);
    setEditing(true);
    requestAnimationFrame(() => { box.current?.focus(); box.current?.setSelectionRange(box.current.value.length, box.current.value.length); });
  }

  if (!lastUser || (!check && !mine.length)) return null;
  return <div className="revise-strip" data-revise={check?.edit ?? "loading"}>
    {mine.map(revision => <div key={revision.id} className="revise-history">
      <button type="button" className="revise-toggle" aria-expanded={open === revision.id} onClick={() => setOpen(open === revision.id ? null : revision.id)}>
        {t(revision.reason === "edited" ? "revise.edited" : "revise.regenerated")}
      </button>
      {open === revision.id && <ol className="revise-versions">
        {revision.messages.filter(item => item.content.trim()).map(item => <li key={item.id} data-role={item.role}>{readReplyMarker(item.content).body}</li>)}
      </ol>}
    </div>)}
    {editing ? <div className="revise-editor">
      <textarea ref={box} value={text} onChange={event => setText(event.target.value)} rows={3} aria-label={t("revise.edit")}
        onKeyDown={event => { if (event.key === "Escape") setEditing(false); if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) void save(); }} />
      <div className="revise-editor-actions">
        <Button variant="ghost" size="sm" onClick={() => setEditing(false)} disabled={busy}>{t("revise.cancel")}</Button>
        <Button variant="primary" size="sm" onClick={() => void save()} busy={busy} disabled={busy || !text.trim()}>{t("revise.send")}</Button>
      </div>
    </div> : check && check.message_id === lastUser.id && <div className="revise-actions">
      <Button variant="ghost" size="sm" icon="edit" disabled={busy || check.edit !== "ok"} title={check.edit === "ok" ? undefined : reason(check.edit)} data-action="edit" onClick={startEdit}>{t("revise.edit")}</Button>
      <Button variant="ghost" size="sm" icon="retry" disabled={busy || check.regenerate !== "ok"} title={check.regenerate === "ok" ? undefined : reason(check.regenerate)} data-action="regenerate" onClick={() => void regenerate()}>{t("revise.regenerate")}</Button>
    </div>}
    {failed && <p className="revise-error" role="alert">{failed}</p>}
  </div>;
}
