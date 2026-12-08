import { useEffect, useRef, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { TofiIcon as Icon } from "../icons";
import { projectApi, setEditingFolder, useEditingFolder, type Project } from "../projects";
import type { Conversation } from "../types";

/**
 * One folder in the sidebar: a section on the same level as Pinned and Messages, under the same small label. The label folds and
 * unfolds it, and nothing else; ⋯ (or a right-click) opens the folder's menu. The whole section is a drop target of the drag engine
 * (`data-dnd-target`). A folded folder still shows the open chat, and its label shows the unread total (or the number of chats).
 */
export function SidebarFolder({ project, items, folded, activeId, onToggle, onMenu, t, children }: {
  project: Project; items: Conversation[]; folded: boolean; activeId: string | null;
  onToggle: () => void; onMenu: (x: number, y: number) => void;
  t: TFunction<readonly ["chat", "common"], undefined>; children: (item: Conversation) => ReactNode;
}) {
  const editing = useEditingFolder() === project.id;
  const [draft, setDraft] = useState(project.name);
  const cancelled = useRef(false);
  // Renaming can start from the folder's menu too: the field always opens on the current name.
  useEffect(() => { if (editing) { cancelled.current = false; setDraft(project.name); } }, [editing, project.name]);
  const unread = items.reduce((sum, item) => sum + (item.unread_count ?? 0), 0);
  const shown = folded ? items.filter(item => item.id === activeId) : items;
  const startRename = () => setEditingFolder(project.id);
  const commit = () => {
    setEditingFolder("");
    const name = draft.trim();
    if (cancelled.current || !name || name === project.name) return;
    void projectApi.update(project.id, { name }).catch(() => undefined);
  };
  return <section className="sidebar-folder" data-dnd-target={`folder:${project.id}`} data-folded={folded ? "" : undefined} aria-label={project.name}>
    <div className="sidebar-folder-head" onContextMenu={event => { event.preventDefault(); onMenu(event.clientX, event.clientY); }}>
      {editing
        ? <input className="sidebar-folder-rename" aria-label={t("folders.name")} value={draft} maxLength={80} autoFocus onFocus={event => event.currentTarget.select()}
            onChange={event => setDraft(event.target.value)} onBlur={commit}
            onKeyDown={event => { if (event.key === "Enter") event.currentTarget.blur(); if (event.key === "Escape") { event.stopPropagation(); cancelled.current = true; event.currentTarget.blur(); } }} />
        : <button type="button" className="tb-eyebrow sidebar-eyebrow sidebar-folder-toggle" aria-expanded={!folded} onClick={onToggle} onDoubleClick={startRename}
            onKeyDown={event => {
              if (event.key === "F2") { event.preventDefault(); startRename(); }
              else if ((event.key === "ArrowLeft" && !folded) || (event.key === "ArrowRight" && folded)) { event.preventDefault(); onToggle(); }
            }}>
            <span className="sidebar-folder-name">{project.name}</span>
            <Icon name="chevron-down" size={12} className="sidebar-folder-chev" />
            {folded && (unread > 0 ? <span className="tb-count sidebar-folder-count">{unread}</span> : <span className="sidebar-folder-total">{t("folders.chats", { count: items.length })}</span>)}
          </button>}
      {!editing && <button type="button" className="sidebar-folder-more" aria-label={t("folders.more")} aria-haspopup="menu"
        onClick={event => { const r = event.currentTarget.getBoundingClientRect(); onMenu(r.left, r.bottom + 4); }}><Icon name="more" size={16} /></button>}
    </div>
    {shown.map(children)}
    {!folded && !items.length && <div className="sidebar-folder-empty"><Icon name="folder" size={16} />{t("folders.drop_here")}</div>}
  </section>;
}
