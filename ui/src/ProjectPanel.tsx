import { useEffect, useRef, useState, type RefObject } from "react";
import { Button } from "./ds/Button/Button";
import { Banner } from "./ds/Banner/Banner";
import { EmptyState } from "./ds/EmptyState/EmptyState";
import { FileRow } from "./ds/FileRow/FileRow";
import { IconButton } from "./ds/IconButton/IconButton";
import { TextArea } from "./ds/TextArea/TextArea";
import { OverlayMenu } from "./overlays/OverlayHost";
import { ConfirmQuestion, useConfirmation } from "./ConfirmAction";
import { errorText } from "./errorText";
import { formatBytes } from "./storageApi";
import { formatRelativeTime } from "./i18n/format";
import { useTranslation } from "./i18n";
import { previewText } from "./chat/shared";
import { projectApi, setNewChatProject, type Project } from "./projects";
import type { Conversation } from "./types";
import "./project-panel.css";

/** The project page: it takes the chat's place in the main area. Chats lead; instructions and files sit in the rail beside them.
 *  The name and the instructions save themselves when they lose focus, so there is no form to submit. */
export function ProjectPanel({ projectId, conversations, onOpenChat, onNewChat, onClose, onSaveError, returnFocus }: {
  projectId: string; conversations: Conversation[]; onOpenChat: (id: string) => void; onNewChat: () => void; onClose: () => void;
  /** A save that fails after the page has closed is reported here, so it is never lost silently. */
  onSaveError: (cause: unknown) => void;
  /** Where focus goes when the page closes (the sidebar row that opened it). */
  returnFocus?: HTMLElement | null;
}) {
  const { t } = useTranslation("chat");
  const [project, setProject] = useState<Project>();
  const [name, setName] = useState("");
  const [instructions, setInstructions] = useState("");
  const saved = useRef({ name: "", instructions: "" });
  const [status, setStatus] = useState<"" | "saving" | "saved">("");
  const [uploading, setUploading] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [error, setError] = useState("");
  const [menuOpen, setMenuOpen] = useState(false);
  const [editingName, setEditingName] = useState(false);
  const menuTrigger = useRef<HTMLButtonElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  const load = (p: Project) => { setProject(p); setName(p.name); setInstructions(p.instructions); saved.current = { name: p.name, instructions: p.instructions }; };
  useEffect(() => { void projectApi.get(projectId).then(load, cause => setError(errorText(cause))); }, [projectId]);

  const mounted = useRef(true);
  const deleted = useRef(false);
  const inflight = useRef<{ name?: string; instructions?: string }>({});
  async function save(field: "name" | "instructions", raw: string) {
    if (!project || deleted.current) return;
    const value = raw.trim();
    if (field === "name" && !value) { if (mounted.current) setName(saved.current.name); return; }
    if (value === saved.current[field] || value === inflight.current[field]) return;
    inflight.current[field] = value;
    if (mounted.current) { setStatus("saving"); setError(""); }
    try {
      const fresh = await projectApi.update(project.id, { [field]: value });
      saved.current = { ...saved.current, [field]: fresh[field] };
      if (mounted.current) { setProject(current => current ? { ...current, name: fresh.name, instructions: fresh.instructions } : fresh); setStatus("saved"); }
    } catch (cause) {
      if (mounted.current) { setError(errorText(cause)); setStatus(""); } else onSaveError(cause);
    } finally { if (inflight.current[field] === value) delete inflight.current[field]; }
  }
  // Leaving with an unsaved edit (Escape, a sidebar click) still saves it; a failure then reaches the workspace's error toast.
  const latest = useRef({ save, name, instructions, returnFocus });
  latest.current = { save, name, instructions, returnFocus };
  useEffect(() => () => {
    mounted.current = false;
    const now = latest.current;
    void now.save("name", now.name); void now.save("instructions", now.instructions);
    if (now.returnFocus?.isConnected) now.returnFocus.focus();
  }, []);
  // Escape in the name field puts the old name back and must not save the edit on the blur that follows.
  const revertName = useRef(false);

  async function upload(files: FileList | File[] | null) {
    if (!project || !files?.length) return;
    setUploading(true); setError("");
    try {
      for (const file of Array.from(files)) await projectApi.upload(project, file);
      const fresh = await projectApi.get(project.id);
      setProject(current => current ? { ...current, files: fresh.files } : fresh);
    } catch (cause) { setError(errorText(cause)); }
    finally { setUploading(false); }
  }
  async function removeFile(fileId: string) {
    if (!project) return;
    try { const fresh = await projectApi.removeFile(project.id, fileId); setProject(current => current ? { ...current, files: fresh.files } : fresh); }
    catch (cause) { setError(errorText(cause)); }
  }
  const deletion = useConfirmation(async () => { if (project) { await projectApi.remove(project.id); deleted.current = true; onClose(); } });

  const chats = conversations.filter(c => c.project_id === projectId && !c.archived)
    .sort((a, b) => (b.last_message?.created_at ?? b.updated_at ?? "").localeCompare(a.last_message?.created_at ?? a.updated_at ?? ""));
  const files = project?.files ?? [];
  const newChat = () => { setNewChatProject(projectId); onNewChat(); };

  return <main className="project-page" aria-busy={!project || uploading || status === "saving"} aria-label={name || t("projects.title")}>
    <header className="project-head">
      <span className="project-back-slot"><IconButton className="project-back" icon="chevron-left" label={t("detail.close")} onClick={onClose} /></span>
      <span className="project-eyebrow">{t("projects.title")}</span>
      <div className="project-head-actions">
        {status && <span className="project-status" role="status">{status === "saving" ? t("projects.saving") : t("projects.saved")}</span>}
        <IconButton ref={menuTrigger} icon="more" label={t("projects.more")} aria-haspopup="menu" aria-expanded={menuOpen} disabled={!project} onClick={() => setMenuOpen(open => !open)} />
        {menuOpen && <OverlayMenu open onOpenChange={setMenuOpen} className="mcp-menu" label={t("projects.more")} trigger={menuTrigger as RefObject<HTMLElement | null>} anchor={menuTrigger as RefObject<HTMLElement | null>} align="end" sideOffset={6}>
          <button type="button" className="is-danger" onClick={() => { setMenuOpen(false); deletion.ask(); }}>{t("projects.delete")}</button>
        </OverlayMenu>}
        <span className="project-close-slot"><IconButton className="project-close" icon="close" label={t("detail.close")} onClick={onClose} /></span>
      </div>
    </header>
    <div className="project-scroll tb-scroll">
      <div className="project-layout">
        <section className="project-main">
          {editingName
            ? <input className="project-title" autoFocus aria-label={t("projects.name")} value={name} maxLength={80} placeholder={t("projects.untitled")}
                onChange={event => setName(event.target.value)} onBlur={() => { setEditingName(false); if (revertName.current) { revertName.current = false; return; } void save("name", name); }}
                onKeyDown={event => { if (event.key === "Enter") event.currentTarget.blur(); if (event.key === "Escape") { revertName.current = true; setName(saved.current.name); event.stopPropagation(); event.currentTarget.blur(); } }} />
            : <h1 className="project-title-text"><button type="button" className="project-title" title={t("projects.rename")} disabled={!project} onClick={() => setEditingName(true)}>{name || project?.name || t("projects.untitled")}</button></h1>}
          {error && <Banner tone="error">{error}</Banner>}
          <button type="button" className="project-start" disabled={!project} onClick={newChat}>
            <span className="project-start-plus" aria-hidden="true">+</span>
            <span>{t("projects.start_chat")}</span>
          </button>
          <h2 className="project-label">{t("projects.chats")}{chats.length ? <span className="project-count">{chats.length}</span> : null}</h2>
          {chats.length ? <ul className="project-chats">{chats.map(chat => <li key={chat.id}>
            <button type="button" className="project-chat" onClick={() => onOpenChat(chat.id)}>
              <span className="project-chat-name">{chat.name}</span>
              {chat.last_message?.content ? <span className="project-chat-preview">{previewText(chat.last_message.content, 140)}</span> : null}
              <time className="project-chat-time">{formatRelativeTime(chat.last_message?.created_at ?? chat.updated_at)}</time>
            </button>
          </li>)}</ul> : <EmptyState className="project-empty" icon="chat" title={t("projects.no_chats")}>{t("projects.no_chats_hint")}</EmptyState>}
        </section>
        <aside className="project-rail">
          <section className="project-card">
            <h2 className="project-label">{t("projects.instructions")}</h2>
            <TextArea className="project-instructions" aria-label={t("projects.instructions")} rows={5} maxLength={8000} value={instructions} disabled={!project}
              placeholder={t("projects.instructions_placeholder")} onChange={event => setInstructions(event.target.value)} onBlur={() => void save("instructions", instructions)} />
          </section>
          <section className={`project-card project-drop${dragging ? " is-dragging" : ""}`}
            onDragOver={event => { if (event.dataTransfer.types.includes("Files")) { event.preventDefault(); setDragging(true); } }}
            onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node)) setDragging(false); }}
            onDrop={event => { event.preventDefault(); setDragging(false); void upload(Array.from(event.dataTransfer.files)); }}>
            <div className="project-card-head">
              <h2 className="project-label">{t("projects.files")}{files.length ? <span className="project-count">{files.length}</span> : null}</h2>
              <input ref={fileInput} type="file" multiple hidden onChange={event => { const list = event.currentTarget.files; void upload(list).finally(() => { if (fileInput.current) fileInput.current.value = ""; }); }} />
              <Button size="sm" variant="ghost" icon="upload" busy={uploading} disabled={!project || uploading} onClick={() => fileInput.current?.click()}>{uploading ? t("projects.uploading") : t("projects.add_files")}</Button>
            </div>
            {files.length ? <div className="project-files">{files.map(file => <div className="project-file" key={file.id}>
              <FileRow name={file.name} meta={formatBytes(file.size)} onOpen={() => window.open(`/api/attachments/${encodeURIComponent(file.id)}`, "_blank", "noopener")} />
              <IconButton size="sm" icon="trash" label={t("projects.remove_file", { name: file.name })} onClick={() => void removeFile(file.id)} />
            </div>)}</div> : <p className="project-hint">{t("projects.files_hint")}</p>}
          </section>
        </aside>
      </div>
    </div>
    {deletion.asking && <ConfirmQuestion question={t("projects.delete_question", { name: project?.name ?? "" })} confirmLabel={t("projects.delete")} pending={deletion.pending} error={deletion.error} onConfirm={() => void deletion.confirm()} onCancel={deletion.cancel} />}
  </main>;
}
