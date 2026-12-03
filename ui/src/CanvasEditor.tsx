/**
 * Canvas: edit a Bot-made text document in place, or hand a passage back to the Bot to revise (contracts/canvas.md).
 * Saving uploads the edited text as a new file of the same name and sends it in the chat, so it becomes the newest
 * version and the Bot sees it. "Revise with Bot" puts the selected passage into the composer; the person adds what to
 * change. Lazy: only the viewer's Edit button loads it. Plain fetch, not api.ts (importing api.ts here would reshuffle
 * the entry bundle).
 */
import { useRef, useState } from "react";
import { useTranslation } from "./i18n";
import { closeFilePreview, type PreviewTarget } from "./filePreviewModel";
import { messageId } from "./chat/shared";

async function call<T>(path: string, init: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, credentials: "same-origin" });
  if (!response.ok) throw new Error(String(response.status));
  return await response.json() as T;
}

/** The workspace fills the composer of a conversation from this event (Workspace.tsx). */
export function composeInto(conversationId: string, text: string) {
  window.dispatchEvent(new CustomEvent("tofi:compose", { detail: { conversationId, text } }));
}

export function CanvasEditor({ target, text, onCancel }: { target: PreviewTarget; text: string; onCancel: () => void }) {
  const { t } = useTranslation("chat");
  const [value, setValue] = useState(text);
  const [selection, setSelection] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const box = useRef<HTMLTextAreaElement>(null);
  const conversationId = target.conversationId ?? "";
  const readSelection = () => { const el = box.current; setSelection(el ? el.value.slice(el.selectionStart, el.selectionEnd).trim() : ""); };

  async function save() {
    setBusy(true); setFailed(false);
    try {
      const body = new FormData();
      body.append("file", new File([value], target.name, { type: target.mime || "text/plain" }));
      const uploaded = await call<{ id: string }>(`/api/conversations/${encodeURIComponent(conversationId)}/attachments`, { method: "POST", body });
      await call(`/api/conversations/${encodeURIComponent(conversationId)}/messages`, { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content: t("canvas.saved_message", { name: target.name }), client_message_id: messageId(), attachment_ids: [uploaded.id] }) });
      closeFilePreview();
    } catch { setFailed(true); }
    finally { setBusy(false); }
  }
  function revise() {
    const quoted = selection.split("\n").map(line => `> ${line}`).join("\n");
    composeInto(conversationId, `${t("canvas.revise_prompt", { name: target.name })}\n${quoted}\n\n`);
    closeFilePreview();
  }

  return <div className="fp-canvas">
    <textarea ref={box} className="fp-canvas-text" value={value} spellCheck={false} aria-label={target.name} disabled={busy}
      onChange={event => setValue(event.target.value)} onSelect={readSelection} onKeyUp={readSelection} onMouseUp={readSelection} />
    <div className="fp-canvas-actions">
      <button type="button" className="fp-action" disabled={!selection || busy} onClick={revise}>{t("canvas.revise")}</button>
      <span className="fp-canvas-spacer" />
      <button type="button" className="fp-action" disabled={busy} onClick={onCancel}>{t("canvas.cancel")}</button>
      <button type="button" className="fp-action fp-action--primary" disabled={busy || value === text} onClick={() => void save()}>{t("canvas.save")}</button>
    </div>
    {failed && <p className="fp-note" role="alert">{t("canvas.failed")}</p>}
  </div>;
}
