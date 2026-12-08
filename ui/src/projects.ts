// Folders (the API and the code say "project"): sidebar sections any chat can sit in, with optional shared instructions and
// files for the group chats inside. One small store the sidebar, the row menu and the shared-instructions cover read; every
// mutation refetches the list so they agree.
import { useSyncExternalStore } from "react";
import { request } from "./api";
import type { Attachment, Conversation } from "./types";

export type Project = {
  id: string; name: string; instructions: string; files_conversation_id: string;
  created_at: string; updated_at: string; conversation_ids: string[]; files?: Attachment[];
};

let projects: Project[] = [];
let loaded = false;
/** The project the `project` cover shows, and the project a new group is created in. */
let openId = "";
let newChatIn = "";
const listeners = new Set<() => void>();
const emit = () => { for (const fn of listeners) fn(); };
const subscribe = (fn: () => void) => { listeners.add(fn); if (!loaded) { loaded = true; void refreshProjects(); } return () => listeners.delete(fn); };

export async function refreshProjects() {
  try { const list = (await request<{ projects?: Project[] }>("/api/projects"))?.projects; projects = Array.isArray(list) ? list : []; emit(); } catch { /* the list stays as it was */ }
}
export const useProjects = () => useSyncExternalStore(subscribe, () => projects, () => projects);
export const projectOf = (list: Project[], conversationId: string) => list.find(p => p.conversation_ids.includes(conversationId));

export const openProjectId = () => openId;
export const setOpenProject = (id: string) => { openId = id; emit(); };
export const newChatProject = () => newChatIn;
/** The folder whose name is being typed in the sidebar (a new folder starts there). */
let editingId = "";
export const editingFolder = () => editingId;
export const setEditingFolder = (id: string) => { editingId = id; emit(); };
export const useEditingFolder = () => useSyncExternalStore(subscribe, editingFolder, editingFolder);
export const setNewChatProject = (id: string) => { newChatIn = id; };

const json = (method: string, body: unknown): RequestInit => ({ method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });

export const projectApi = {
  create: async (name: string) => { const p = await request<Project>("/api/projects", json("POST", { name })); await refreshProjects(); return p; },
  get: (id: string) => request<Project>(`/api/projects/${encodeURIComponent(id)}`),
  update: async (id: string, input: { name?: string; instructions?: string }) => { const p = await request<Project>(`/api/projects/${encodeURIComponent(id)}`, json("PATCH", input)); await refreshProjects(); return p; },
  remove: async (id: string) => { await request<void>(`/api/projects/${encodeURIComponent(id)}`, { method: "DELETE" }); await refreshProjects(); },
  upload: async (project: Project, file: File) => {
    const form = new FormData();
    form.append("file", file, file.name);
    await request<Attachment>(`/api/conversations/${encodeURIComponent(project.files_conversation_id)}/attachments`, { method: "POST", body: form });
  },
  removeFile: (id: string, fileId: string) => request<Project>(`/api/projects/${encodeURIComponent(id)}/files/${encodeURIComponent(fileId)}`, { method: "DELETE" }),
  move: async (conversationId: string, projectId: string) => { const c = await request<Conversation>(`/api/conversations/${encodeURIComponent(conversationId)}`, json("PATCH", { project_id: projectId })); await refreshProjects(); return c; },
};
