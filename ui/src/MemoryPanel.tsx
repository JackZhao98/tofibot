import { TextArea } from "./ds/TextArea/TextArea";
import { TextInput } from "./ds/TextInput/TextInput";
import { Button } from "./ds/Button/Button";
import { Banner } from "./ds/Banner/Banner";
import { Card } from "./ds/Card/Card";
import { Field } from "./ds/Field/Field";
import { IconButton } from "./ds/IconButton/IconButton";
import { Tag } from "./ds/Tag/Tag";
import { Disclosure } from "./InteractionPrimitives";
import { useEffect, useState } from "react";
import { SettingsHistory } from "./SettingsHistory";
import { formatRelativeTime } from "./i18n/format";
import { CATS, EmptyState } from "./EmptyCat";
import { ConfirmAction } from "./ConfirmAction";
import { useDebugMode } from "./debugMode";
import { memoryDisplay } from "./displayMetadata";
import { ApiError } from "./api";
import { contentEditPatch } from "./contentEditPatch";
import type { Memory, MemoryDisclosure, MemoryInput, MemoryPatch } from "./types";
import { Select } from "./Select";
import { useTranslation } from "./i18n";
import "./memory-metadata.css";

const empty: MemoryInput = { title: "", description: "", content: "" };
const ready = (input: MemoryInput) => !!(input.title.trim() && input.description.trim() && input.content.trim());

export function MemoryPanel({ memories, scope = "bot", onDirty, onSource, onClose, onOpenAll, onCreate, onUpdate, onDelete }: {
  memories: Memory[];
  scope?: "bot" | "group";
  conversationId: string;
  onDirty?: (dirty: boolean) => void;
  onSource?: (messageId: string) => void;
  onClose?: () => void;
  onOpenAll?: () => void;
  onCreate: (input: MemoryInput) => Promise<void>;
  onUpdate: (id: string, input: MemoryPatch) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
}) {
  const inSettings = !onClose;
  const debug = useDebugMode();
  const { t } = useTranslation(["bots", "chat"]);
  const [creating, setCreating] = useState(false);
  const [draft, setDraft] = useState<MemoryInput>(empty);
  const [editing, setEditing] = useState<string | null>(null);
  const [edit, setEdit] = useState<MemoryInput>(empty);
  const [baseline, setBaseline] = useState<MemoryInput>(empty);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [history, setHistory] = useState<Record<string, MemoryInput[]>>({});
  const dirty = !!contentEditPatch(empty, draft) || !!(editing && contentEditPatch(baseline, edit));
  useEffect(() => { onDirty?.(dirty); }, [dirty, onDirty]);
  const beginEdit = (memory: Memory, version?: MemoryInput) => {
    const initial = { title: memory.title || "", description: memory.description || "", content: memory.content };
    setEditing(memory.id);
    setBaseline(initial);
    setEdit(version ?? initial);
    setError("");
  };
  async function save(action: () => Promise<void>, success: () => void) {
    if (busy) return;
    setBusy(true); setError("");
    try { await action(); success(); } catch (cause) { setError(cause instanceof ApiError && cause.code === "edit_conflict" ? t("memory.error.edit_conflict") : cause instanceof Error ? cause.message : t("memory.error.save")); }
    finally { setBusy(false); }
  }
  function fields(input: MemoryInput, change: (input: MemoryInput) => void, isEdit = false) {
    const aria = isEdit
      ? { title: t("memory.edit.title_aria"), description: t("memory.edit.description_aria"), content: t("memory.edit.content_aria") }
      : { title: t("memory.create.title_aria"), description: t("memory.create.description_aria"), content: t("memory.create.content_aria") };
    return <>
      <Field label={t("memory.field.title")}><TextInput aria-label={aria.title} maxLength={120} required={!isEdit} value={input.title} disabled={busy} onChange={event => change({ ...input, title: event.target.value })} /></Field>
      <Field label={t("memory.field.description")}><TextArea aria-label={aria.description} maxLength={280} required={!isEdit} rows={2} value={input.description} disabled={busy} onChange={event => change({ ...input, description: event.target.value })} /></Field>
      <Field label={t("memory.field.content")}><TextArea aria-label={aria.content} required rows={4} value={input.content} disabled={busy} onChange={event => change({ ...input, content: event.target.value })} placeholder={t("memory.field.content_placeholder")} /></Field>
    </>;
  }
  const visible = memories.filter(item => editing === item.id || [item.title, item.description, item.content].some(value => value?.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())));
  // The heading is title and close only, so a frame that has its own (side column, cover) hides it. Then one row with the
  // search field and Add, the cards, and the way to every Bot's memory at the foot (owner 2026-12-16: the link and the add
  // button were glued together under the heading).
  return <div className={onClose ? "detail-content memory-panel" : "memory-panel"}>
    {onClose && <div className="detail-heading"><h2>{scope === "group" ? t("memory.heading.group") : t("memory.heading.bot")}</h2><IconButton className="close-button" icon="close" label={t("memory.close_aria")} onClick={onClose} /></div>}
    {error && !editing && <Banner tone="error">{error}</Banner>}
    <div className="memory-toolbar">{!!memories.length && <TextInput className="memory-search" icon="search" type="search" aria-label={t("memory.search")} placeholder={inSettings ? t("chat:search.title") : t("memory.search")} value={query} onChange={event => setQuery(event.target.value)} />}<Button size="sm" icon="plus" className="memory-add" aria-expanded={creating} disabled={busy} onClick={() => setCreating(value => !value)}>{t("memory.add")}</Button></div>
    {creating && <form className="memory-create" onSubmit={event => { event.preventDefault(); if (ready(draft)) void save(() => onCreate(draft), () => { setDraft(empty); setCreating(false); }); }}>
      {fields(draft, setDraft)}
      <div className="card-actions">
        <Button variant="ghost" size="sm" disabled={busy} onClick={() => { setDraft(empty); setCreating(false); }}>{t("memory.cancel")}</Button>
        <Button type="submit" variant="primary" size="sm" disabled={!ready(draft) || busy}>{t("memory.save_memory")}</Button>
      </div>
    </form>}

    <div className="memory-list">{visible.map(memory => {
      const display = memoryDisplay(memory);
      return <Card variant="quiet" className="memory-card" key={memory.id}>{editing === memory.id ? <form className="memory-edit" onSubmit={event => {
        event.preventDefault();
        if (!edit.content.trim()) return;
        const patch = contentEditPatch(baseline, edit);
        if (!patch) { setEditing(null); return; }
        void save(() => onUpdate(memory.id, patch), () => {
          if (inSettings) setHistory(items => ({ ...items, [memory.id]: [baseline, ...(items[memory.id] ?? [])].slice(0, 10) }));
          setEditing(null);
        });
      }}>
        {fields(edit, setEdit, true)}
        {error && <Banner tone="error">{error}</Banner>}
        <div className="card-actions"><Button type="submit" variant="primary" size="sm" disabled={!edit.content.trim() || busy}>{t("memory.save")}</Button><Button variant="ghost" size="sm" disabled={busy} onClick={() => { setEditing(null); setError(""); }}>{t("memory.cancel")}</Button></div>
      </form> : <>
        <div className="memory-card-head"><strong className="memory-title">{display.title}</strong>{memory.scope === "shared" && <Tag>{t("memory.scope.shared")}</Tag>}<Tag>{t(`memory.disclosure.${memory.disclosure === "public" || memory.disclosure === "negotiable" ? memory.disclosure : "private"}`)}</Tag></div><p className="memory-description">{display.description}</p>
        <Disclosure title={t("memory.view_full")}><div className="memory-details">
          <p>{memory.content}</p>
          {memory.source_message_id && onSource && <Button variant="link" size="sm" onClick={() => onSource(memory.source_message_id!)}>{t("memory.source.link")}</Button>}
        </div></Disclosure>
        {inSettings && <SettingsHistory versions={history[memory.id] ?? []} disabled={busy || !!editing}
          preview={item => <>{item.title}{"\n"}{item.description}{"\n"}{item.content}</>} restore={item => beginEdit(memory, item)} />}
        <div className="memory-footer">
          {inSettings && <span className="bs-memory-meta">{t("memory.revision", { revision: memory.revision })} · {formatRelativeTime(memory.updated_at)}</span>}
          {debug && !inSettings && <Tag>{t("memory.revision", { revision: memory.revision })}</Tag>}
          <span>
            <Select size="sm" aria-label={t("memory.disclosure.change")} value={memory.disclosure === "public" || memory.disclosure === "negotiable" ? memory.disclosure : "private"} disabled={busy || !!editing} onValueChange={value => { const tier = value as MemoryDisclosure; if (tier !== (memory.disclosure ?? "private")) void save(() => onUpdate(memory.id, { disclosure: tier }), () => {}); }} options={(["public", "negotiable", "private"] as MemoryDisclosure[]).map(tier => ({ value: tier, label: t(`memory.disclosure.${tier}`) }))} />
            <Button variant="ghost" size="sm" disabled={busy || !!editing} onClick={() => beginEdit(memory)}>{t("memory.edit_action")}</Button>
            <ConfirmAction label={t("memory.delete")} question={t("memory.delete_question")} disabled={busy} onConfirm={() => save(() => onDelete(memory.id), () => {
              setHistory(items => { const next = { ...items }; delete next[memory.id]; return next; });
            })} />
          </span>
        </div>
      </>}</Card>;
    })}{!visible.length && !!memories.length && <EmptyState name="memory-no-match" className="panel-empty is-compact" look={CATS.azuki} pose="curious"><p>{t("memory.no_match")}</p></EmptyState>}{!memories.length && <EmptyState name="memory-empty" className="panel-empty web-memory-empty is-card" look={CATS.mochi} pose="asleep" size={72} title={t("memory.empty_title")}><p>{scope === "group" ? t("memory.empty.group") : t("memory.empty.bot")}</p></EmptyState>}</div>
    {onOpenAll && <div className="memory-panel-foot"><Button variant="link" size="sm" className="memory-all-link" onClick={onOpenAll}>{t("memory.page.all_link")}</Button></div>}
  </div>;
}
