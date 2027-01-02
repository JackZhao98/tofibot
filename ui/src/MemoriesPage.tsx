import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Banner } from "./ds/Banner/Banner";
import { Button } from "./ds/Button/Button";
import { Card } from "./ds/Card/Card";
import { Field } from "./ds/Field/Field";
import { Tag } from "./ds/Tag/Tag";
import { TextArea } from "./ds/TextArea/TextArea";
import { TextInput } from "./ds/TextInput/TextInput";
import { Disclosure } from "./InteractionPrimitives";
import { Select } from "./Select";
import { CATS, EmptyState } from "./EmptyCat";
import { ConfirmAction } from "./ConfirmAction";
import { ApiError, api } from "./api";
import { contentEditPatch } from "./contentEditPatch";
import { memoryDisplay } from "./displayMetadata";
import { takeMemoryFocus } from "./memoryFocus";
import { useTranslation } from "./i18n";
import type { Memory, MemoryDisclosure, MemoryEntry, MemoryInput, MemoryScope } from "./types";
import "./memory-metadata.css";
import "./memories-page.css";

type Filter = "all" | MemoryScope;
type Section = { key: string; title: string; items: MemoryEntry[] };

/** Sections: one per Bot (its own memories), then everything shared, then one per group chat. */
function sections(items: MemoryEntry[], sharedTitle: string, fallbackBot: string): Section[] {
  const bots = new Map<string, Section>(), groups = new Map<string, Section>(), shared: MemoryEntry[] = [];
  for (const item of items) {
    if (item.scope === "shared") shared.push(item);
    else if (item.scope === "group") { const s = groups.get(item.conversation_id) ?? { key: `g:${item.conversation_id}`, title: item.conversation_name || fallbackBot, items: [] }; s.items.push(item); groups.set(item.conversation_id, s); }
    else { const k = item.bot_id ?? ""; const s = bots.get(k) ?? { key: `b:${k}`, title: item.bot_name || fallbackBot, items: [] }; s.items.push(item); bots.set(k, s); }
  }
  const byTitle = (a: Section, b: Section) => a.title.localeCompare(b.title);
  return [...[...bots.values()].sort(byTitle), ...(shared.length ? [{ key: "shared", title: sharedTitle, items: shared }] : []), ...[...groups.values()].sort(byTitle)];
}

const empty: MemoryInput = { title: "", description: "", content: "" };

/** Every memory in the workspace, by Bot: where it came from, how far it reaches, and edit, re-scope or delete. */
export function MemoriesPage({ onOpenMessage, onChanged }: { onOpenMessage: (conversationId: string, messageId: string) => void; onChanged?: () => void }) {
  const { t, i18n } = useTranslation("bots");
  const [items, setItems] = useState<MemoryEntry[] | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [editing, setEditing] = useState<string | null>(null);
  const [edit, setEdit] = useState<MemoryInput>(empty);
  const [baseline, setBaseline] = useState<MemoryInput>(empty);
  const [busy, setBusy] = useState("");
  const [rowError, setRowError] = useState<{ id: string; text: string } | null>(null);
  const [arrived] = useState(takeMemoryFocus);
  const arrivedRef = useRef<HTMLDivElement | null>(null);
  const load = useCallback(() => { setError(""); api.allMemories().then(setItems, cause => setError(cause instanceof Error ? cause.message : t("memory.page.load_error"))); }, [t]);
  useEffect(load, [load]);
  useEffect(() => { if (items && arrived) arrivedRef.current?.scrollIntoView({ block: "center" }); }, [items, arrived]);
  const scopeLabel = (scope: MemoryScope) => t(`memory.scope.${scope}`);
  const disclosureOf = (item: MemoryEntry): MemoryDisclosure => item.disclosure === "public" || item.disclosure === "negotiable" ? item.disclosure : "private";
  const disclosureLabel = (tier: MemoryDisclosure) => t(`memory.disclosure.${tier}`);
  const needle = query.trim().toLocaleLowerCase();
  const visible = useMemo(() => (items ?? []).filter(item => (filter === "all" || item.scope === filter) && (!needle || [item.title, item.description, item.content, item.bot_name].some(value => value?.toLocaleLowerCase().includes(needle)))), [items, filter, needle]);
  const groups = useMemo(() => sections(visible, t("memory.scope.shared"), t("memory.page.unnamed")), [visible, t]);
  const replace = (next: Memory) => setItems(current => (current ?? []).map(item => item.id === next.id ? { ...item, ...next } : item));
  async function run(id: string, action: () => Promise<void>, failure: string) {
    if (busy) return;
    setBusy(id); setRowError(null);
    try { await action(); } catch (cause) { setRowError({ id, text: cause instanceof ApiError && cause.code === "edit_conflict" ? t("memory.error.edit_conflict") : failure }); }
    finally { setBusy(""); }
  }
  const when = (value: string) => new Date(value).toLocaleDateString(i18n.language, { year: "numeric", month: "short", day: "numeric" });
  const filters = [{ value: "all", label: t("memory.scope.all") }, { value: "bot", label: scopeLabel("bot") }, { value: "shared", label: scopeLabel("shared") }, { value: "group", label: scopeLabel("group") }];

  return <div className="memories-page">
    {error ? <Banner tone="error">{error} <Button type="button" variant="link" onClick={load}>{t("memory.page.retry")}</Button></Banner>
      : items === null ? <p className="memories-lede" aria-busy="true">{t("memory.page.loading")}</p>
      : !items.length ? <EmptyState name="memory-all-empty" className="panel-empty is-card" look={CATS.mochi} pose="asleep" size={72} title={t("memory.page.empty_title")} />
      : <>
        <div className="memories-toolbar">
          <Field label={t("memory.search")}><TextInput type="search" aria-label={t("memory.search")} value={query} onChange={event => setQuery(event.target.value)} /></Field>
          <Field label={t("memory.page.filter")}><Select aria-label={t("memory.page.filter")} value={filter} onValueChange={value => setFilter(value as Filter)} options={filters} /></Field>
        </div>
        <div className="memories-scroll">
          {!visible.length && <EmptyState name="memory-no-match" className="panel-empty is-compact" look={CATS.azuki} pose="curious"><p>{t("memory.page.no_match")}</p><Button variant="link" onClick={() => { setQuery(""); setFilter("all"); }}>{t("memory.page.clear")}</Button></EmptyState>}
          {groups.map(section => <section key={section.key} className="memories-section" aria-label={section.title}>
            <h3 className="memories-section-head">{section.title}<span>{t("memory.page.count", { count: section.items.length })}</span></h3>
            <div className="memory-list">{section.items.map(item => {
              const display = memoryDisplay(item);
              const isBusy = busy === item.id;
              return <div key={item.id} ref={item.id === arrived ? arrivedRef : undefined}><Card variant="quiet" className={`memory-card${item.id === arrived ? " is-arrived" : ""}`} aria-busy={isBusy || undefined}>
                {editing === item.id ? <form className="memory-edit" onSubmit={event => { event.preventDefault(); const patch = contentEditPatch(baseline, edit); if (!patch) { setEditing(null); return; } void run(item.id, async () => { replace(await api.updateMemory(item.id, patch)); setEditing(null); onChanged?.(); }, t("memory.error.save")); }}>
                  <Field label={t("memory.field.title")}><TextInput aria-label={t("memory.edit.title_aria")} maxLength={120} value={edit.title} disabled={isBusy} onChange={event => setEdit({ ...edit, title: event.target.value })} /></Field>
                  <Field label={t("memory.field.description")}><TextArea aria-label={t("memory.edit.description_aria")} maxLength={280} rows={2} value={edit.description} disabled={isBusy} onChange={event => setEdit({ ...edit, description: event.target.value })} /></Field>
                  <Field label={t("memory.field.content")}><TextArea aria-label={t("memory.edit.content_aria")} required rows={4} value={edit.content} disabled={isBusy} onChange={event => setEdit({ ...edit, content: event.target.value })} /></Field>
                  <div className="card-actions"><Button type="submit" variant="primary" size="sm" disabled={!edit.content.trim() || isBusy}>{t("memory.save")}</Button><Button variant="ghost" size="sm" disabled={isBusy} onClick={() => setEditing(null)}>{t("memory.cancel")}</Button></div>
                </form> : <>
                  <div className="memories-card-head"><strong className="memory-title">{display.title}</strong><Tag>{scopeLabel(item.scope)}</Tag><Tag>{disclosureLabel(disclosureOf(item))}</Tag></div>
                  <p className="memory-description">{display.description}</p>
                  <p className="memories-meta">
                    {item.origin === "user" ? t("memory.origin.user") : t("memory.origin.bot", { bot: item.bot_name || t("memory.page.unnamed") })}
                    {" · "}{when(item.created_at)}
                    {item.source_message_id && (item.source_excerpt
                      ? <> · <Button variant="link" size="sm" onClick={() => onOpenMessage(item.conversation_id, item.source_message_id!)} title={item.source_excerpt}>{t("memory.source.link")}</Button></>
                      : <> · {t("memory.source.gone")}</>)}
                  </p>
                  <Disclosure title={t("memory.view_full")}><div className="memory-details"><p>{item.content}</p></div></Disclosure>
                  {rowError?.id === item.id && <Banner tone="error">{rowError.text}</Banner>}
                  <div className="memory-footer"><span className="memories-scope-pick">
                    <Select size="sm" aria-label={t("memory.disclosure.change")} value={disclosureOf(item)} disabled={isBusy} onValueChange={value => { if (value !== disclosureOf(item)) void run(item.id, async () => { replace(await api.updateMemory(item.id, { disclosure: value as MemoryDisclosure })); onChanged?.(); }, t("memory.disclosure.error")); }} options={(["public", "negotiable", "private"] as MemoryDisclosure[]).map(tier => ({ value: tier, label: disclosureLabel(tier) }))} />
                    {item.scope !== "group" && <Select size="sm" aria-label={t("memory.page.change_scope")} value={item.scope} disabled={isBusy} onValueChange={value => { if (value !== item.scope) void run(item.id, async () => { replace(await api.updateMemory(item.id, { scope: value as "bot" | "shared" })); onChanged?.(); }, t("memory.page.scope_error")); }} options={[{ value: "bot", label: scopeLabel("bot") }, { value: "shared", label: scopeLabel("shared") }]} />}
                  </span><span>
                    <Button variant="ghost" size="sm" disabled={isBusy} onClick={() => { const initial = { title: item.title || "", description: item.description || "", content: item.content }; setEditing(item.id); setBaseline(initial); setEdit(initial); setRowError(null); }}>{t("memory.edit_action")}</Button>
                    <ConfirmAction label={t("memory.delete")} question={t("memory.page.delete_question", { title: display.title })} disabled={isBusy} onConfirm={() => api.deleteMemory(item.id).then(() => { setItems(current => (current ?? []).filter(entry => entry.id !== item.id)); onChanged?.(); })} />
                  </span></div>
                </>}
              </Card></div>;
            })}</div>
          </section>)}
        </div>
      </>}
  </div>;
}
