import { useEffect, useRef, useState } from "react";
import { Button } from "./ds/Button/Button";
import { Banner } from "./ds/Banner/Banner";
import { FileRow } from "./ds/FileRow/FileRow";
import { IconButton } from "./ds/IconButton/IconButton";
import { SettingsSection } from "./ds/SettingsSection/SettingsSection";
import { SettingsShell as Frame } from "./ds/SettingsShell/SettingsShell";
import { TextArea } from "./ds/TextArea/TextArea";
import { TextInput } from "./ds/TextInput/TextInput";
import { SettingsCard, SettingsRow } from "./settings/components";
import { DirtyBar, LeaveConfirm } from "./CoverForm";
import { useCover, useCoverGuard } from "./coverGuard";
import { ConfirmAction } from "./ConfirmAction";
import { errorText } from "./errorText";
import { formatBytes } from "./storageApi";
import { useTranslation } from "./i18n";
import { projectApi, setNewChatProject, type Project } from "./projects";
import type { Conversation } from "./types";
import "./project-panel.css";

/** The `project` cover: name, shared instructions, shared files and the project's chats. */
export function ProjectPanel({ projectId, conversations, onOpenChat, onNewChat }: {
  projectId: string; conversations: Conversation[]; onOpenChat: (id: string) => void; onNewChat: () => void;
}) {
  const { t } = useTranslation("chat");
  const cover = useCover();
  const [project, setProject] = useState<Project>();
  const [name, setName] = useState("");
  const [instructions, setInstructions] = useState("");
  const base = useRef({ name: "", instructions: "" });
  const [saving, setSaving] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  const load = (p: Project) => { setProject(p); setName(p.name); setInstructions(p.instructions); base.current = { name: p.name, instructions: p.instructions }; };
  useEffect(() => { void projectApi.get(projectId).then(load, cause => setError(errorText(cause))); }, [projectId]);

  const changed = !!project && (name.trim() !== base.current.name || instructions.trim() !== base.current.instructions);
  useCoverGuard(changed, () => setAsking(true));

  async function save() {
    if (!project || saving) return;
    setSaving(true); setError("");
    try { load(await projectApi.update(project.id, { name: name.trim(), instructions: instructions.trim() })); }
    catch (cause) { setError(errorText(cause)); }
    finally { setSaving(false); }
  }
  async function upload(files: FileList | null) {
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
  async function remove() {
    if (!project) return;
    try { await projectApi.remove(project.id); cover.close(); }
    catch (cause) { setError(errorText(cause)); throw cause; }
  }

  const chats = conversations.filter(c => c.project_id === projectId && !c.archived);
  const files = project?.files ?? [];
  return <div className="project-panel" aria-busy={saving || uploading}>
    <Frame flush groups={[]} active="" onNavigate={() => {}} navLabel={t("projects.title")} title={name.trim() || project?.name || t("projects.title")} hooks={{ root: "gs-frame", content: "gs-content" }}>
      <div className="gs-scroll">
        <div className="gs-column">
          {error && !changed && <Banner tone="error">{error}</Banner>}
          <SettingsCard>
            <SettingsRow label={t("projects.name")} labelFor="project-name" control={<TextInput id="project-name" value={name} maxLength={80} disabled={!project} onChange={event => setName(event.target.value)} />} />
          </SettingsCard>
          <SettingsSection title={t("projects.instructions")}>
            <TextArea className="project-instructions" aria-label={t("projects.instructions")} rows={6} maxLength={8000} value={instructions} disabled={!project} placeholder={t("projects.instructions_placeholder")} onChange={event => setInstructions(event.target.value)} />
          </SettingsSection>
          <SettingsSection title={t("projects.files")} actions={<>
            <input ref={fileInput} type="file" multiple hidden onChange={event => { const list = event.currentTarget.files; void upload(list).finally(() => { if (fileInput.current) fileInput.current.value = ""; }); }} />
            <Button size="sm" variant="secondary" icon="upload" disabled={!project || uploading} onClick={() => fileInput.current?.click()}>{uploading ? t("projects.uploading") : t("projects.add_files")}</Button>
          </>}>
            {files.length ? <div className="project-files">{files.map(file => <div className="project-file" key={file.id}>
              <FileRow name={file.name} meta={formatBytes(file.size)} onOpen={() => window.open(`/api/attachments/${encodeURIComponent(file.id)}`, "_blank", "noopener")} />
              <IconButton size="sm" icon="trash" label={t("projects.remove_file", { name: file.name })} onClick={() => void removeFile(file.id)} />
            </div>)}</div> : <p className="project-empty">{t("projects.no_files")}</p>}
          </SettingsSection>
          <SettingsSection title={t("projects.chats")} actions={<Button size="sm" variant="secondary" icon="plus" disabled={!project} onClick={() => { setNewChatProject(projectId); onNewChat(); }}>{t("projects.new_chat")}</Button>}>
            {chats.length ? <div className="project-chats">{chats.map(chat => <button type="button" className="project-chat" key={chat.id} onClick={() => onOpenChat(chat.id)}>{chat.name}</button>)}</div> : <p className="project-empty">{t("projects.no_chats")}</p>}
          </SettingsSection>
          <SettingsCard>
            <SettingsRow label={t("projects.delete")} inline control={<ConfirmAction label={t("projects.delete")} question={t("projects.delete_question", { name: project?.name ?? "" })} disabled={!project} onConfirm={remove} />} />
          </SettingsCard>
        </div>
      </div>
    </Frame>
    <DirtyBar open={changed} busy={saving} error={error} canSave={name.trim().length > 0} onDiscard={() => { setName(base.current.name); setInstructions(base.current.instructions); setError(""); }} onSave={() => void save()} />
    {asking && <LeaveConfirm busy={saving} onKeep={() => setAsking(false)} onLeave={() => { setAsking(false); cover.close(); }} />}
  </div>;
}
