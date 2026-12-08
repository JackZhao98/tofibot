import { useState } from "react";
import type { TFunction } from "i18next";
import { TofiIcon as Icon } from "../icons";
import { OverlayMenu, OverlaySubmenu } from "../overlays/OverlayHost";
import type { Bot, Conversation } from "../types";
import { projectApi, setEditingFolder, useProjects, type Project } from "../projects";

/** The New menu rides in the same chunk, so one fetch serves both sidebar menus. */
export { default as CreateMenu } from "./CreateMenu";

type T = TFunction<readonly ["chat", "common"], undefined>;
export type RowMenuTarget = { conversation: Conversation; x: number; y: number };
export type RowMenuActions = {
  close: () => void;
  togglePinned: (c: Conversation) => void;
  /** Into a folder, or back to Messages with "". A pinned chat moved into a folder is unpinned, or the move could not be seen. */
  moveToFolder: (c: Conversation, folder: string) => void;
  markUnread: (id: string, seq: number) => Promise<void>;
  fail: (cause: unknown) => void;
  openBotSettings: (c: Conversation) => void;
  makePrimary: (id: string) => Promise<void> | void;
  copyLink: (c: Conversation) => Promise<void> | void;
  archive: (c: Conversation, archived: boolean) => Promise<void>;
  confirmDelete: (c: Conversation) => void;
};

/** A phone has no room for a flyout beside the menu (and a second glass layer over the first): the folder list replaces the menu in place. */
const twoStep = () => typeof matchMedia === "function" && matchMedia("(pointer: coarse) and (max-width: 767px)").matches;

/** The right-click menu of a sidebar row. A lazy chunk, preloaded in idle time: the entry bundle has no room for its items. */
export default function SidebarRowMenu({ menu, t, bot, a }: { menu: RowMenuTarget; t: T; bot: Bot | undefined; a: RowMenuActions }) {
  const c = menu.conversation;
  const projects = useProjects();
  const [step, setStep] = useState<"main" | "folders">("main");
  const into = (id: string) => { if (id !== c.project_id) a.moveToFolder(c, id); else a.close(); };
  const newFolder = () => {
    a.close();
    void projectApi.create(t("folders.default")).then(p => { a.moveToFolder(c, p.id); setEditingFolder(p.id); }, a.fail);
  };
  const folderItems = <>
    {projects.map(p => <button key={p.id} data-action="move-to-folder" role="menuitemradio" aria-checked={p.id === c.project_id} onClick={() => into(p.id)}><Icon name="folder" size={17} /><span className="tb-menu-label">{p.name}</span></button>)}
    {projects.length > 0 && <div className="tb-menu-sep" role="separator" />}
    <button data-action="new-folder" onClick={newFolder}><Icon name="plus" size={17} />{t("folders.new_folder")}</button>
  </>;
  return <OverlayMenu open onOpenChange={open => { if (!open) a.close(); }} className="sidebar-context-menu" label={c.name} point={menu} key={`${c.id}:${menu.x}:${menu.y}`}>
    {step === "folders" ? <>
      <div className="tb-menu-heading">{t("folders.move_to")}</div>
      {folderItems}
    </> : <>
      <button onClick={() => a.togglePinned(c)}><Icon name="pin" size={17} />{c.pinned ? t("sidebar.unpin") : t("sidebar.pin")}</button>
      {twoStep()
        ? <button data-keep-open="" data-action="move-to-folder-step" onClick={() => setStep("folders")}><Icon name="folder" size={17} />{t("folders.move_to")}…</button>
        : <OverlaySubmenu label={t("folders.move_to")} icon={<Icon name="folder" size={17} />} className="sidebar-context-menu">{folderItems}</OverlaySubmenu>}
      {c.project_id && projects.some(p => p.id === c.project_id) && <button data-action="remove-from-folder" onClick={() => a.moveToFolder(c, "")}><Icon name="folder-open" size={17} />{t("folders.remove_from")}</button>}
      {!c.archived && <button onClick={() => { const seq = Math.max(0, (c.last_message?.seq ?? 1) - 1); void a.markUnread(c.id, seq).catch(a.fail); a.close(); }}><Icon name="bell" size={17} />{t("sidebar.mark_unread")}</button>}
      <div className="tb-menu-sep" role="separator" />
      {c.kind === "dm" && <button onClick={() => a.openBotSettings(c)}><Icon name="edit" size={17} />{t("sidebar.rename_bot")}</button>}
      {c.kind === "dm" && !c.archived && bot && !bot.is_primary && <button onClick={() => { a.close(); void a.makePrimary(bot.id); }}><Icon name="star" size={17} />{t("primary.make")}</button>}
      <button onClick={() => { void a.copyLink(c); a.close(); }}><Icon name="copy" size={17} />{t("sidebar.copy_link")}</button>
      <button onClick={() => void a.archive(c, !c.archived)}><Icon name="eye-off" size={17} />{c.archived ? t("sidebar.show") : t("sidebar.hide")}</button>
      <div className="tb-menu-sep" role="separator" />
      <button className="delete-menu-action is-danger" onClick={() => { a.confirmDelete(c); a.close(); }}><Icon name="trash" size={17} />{t("sidebar.delete")}</button>
    </>}
  </OverlayMenu>;
}

export type FolderMenuActions = {
  close: () => void; fail: (cause: unknown) => void;
  newChat: () => void; shared: () => void;
  /** The folder is gone: its chats go back to Messages. */
  removed: (id: string) => void;
};

/** A folder's menu (its ⋯ or a right-click on its label). Deleting a folder that holds shared instructions or files asks once, in place. */
export function FolderMenu({ target, t, a }: { target: { project: Project; x: number; y: number }; t: T; a: FolderMenuActions }) {
  const p = target.project;
  const [confirming, setConfirming] = useState(false);
  const remove = async () => {
    if (!confirming) {
      const full = await projectApi.get(p.id).catch(() => p);
      if (full.instructions.trim() || (full.files?.length ?? 0) > 0) { setConfirming(true); return; }
    }
    a.close();
    await projectApi.remove(p.id).then(() => a.removed(p.id), a.fail);
  };
  return <OverlayMenu open onOpenChange={open => { if (!open) a.close(); }} className="sidebar-context-menu" label={p.name} point={target} key={`${p.id}:${target.x}:${target.y}`}>
    <button onClick={() => { a.close(); a.newChat(); }}><Icon name="group-add" size={17} />{t("folders.new_chat_here")}</button>
    <button onClick={() => { a.close(); setEditingFolder(p.id); }}><Icon name="edit" size={17} />{t("folders.rename")}</button>
    <button onClick={() => { a.close(); a.shared(); }}><Icon name="folder-open" size={17} />{t("folders.shared")}</button>
    <div className="tb-menu-sep" role="separator" />
    <button className="is-danger" data-keep-open="" data-action="delete-folder" onClick={() => void remove()}><Icon name="trash" size={17} />{confirming ? t("folders.delete_confirm") : t("folders.delete")}</button>
  </OverlayMenu>;
}
