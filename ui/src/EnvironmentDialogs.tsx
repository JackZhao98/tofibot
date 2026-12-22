import {useCallback, useEffect, useRef, useState, type FormEvent} from "react";
import {ApiError, request} from "./api";
import {ComputerAttach} from "./ComputerAttach";
import {ComputerResources} from "./ComputerResources";
import {CopyFeedbackIcon} from "./CopyFeedbackIcon";
import {useTranslation} from "./i18n";
import {useOwnerSession} from "./OwnerSession";
import {ConfirmDialog, ModalDialog} from "./overlays/ModalDialog";
import "./computer-resources.css";
import "./environments.css";
import { Button } from "./ds/Button/Button";
import { Field } from "./ds/Field/Field";
import { TextInput } from "./ds/TextInput/TextInput";

/**
 * The dialogs behind Settings > Environments. Lazy with the Settings panel: only this file (and ComputerResources/ComputerAttach)
 * reaches the Radix dialog, never the entry bundle. Every dialog reuses the Bot computer restart dialog's markup and classes
 * (`resource-restart-*`), so it looks like the confirmations the person already knows.
 */
const E2B_KEYS_URL = "https://e2b.dev/dashboard?tab=keys";

/** The dialogs sit inside the page body, so the settings styles that scope to `.settings-page-body` still reach them. */
const pageContainer = () => document.querySelector<HTMLElement>('.settings-content [data-page="computer"]');

const knownErrors = ["home_too_large", "target_disk_full", "move_failed", "busy", "invalid_key", "e2b_unreachable", "e2b_limit", "image_missing", "template_build_failed", "sandbox_failed", "guest_unreachable", "sandbox_gone", "token_unreadable", "org_resource_missing", "not_ready", "guest_outdated_required", "computer_upgrade_failed", "not_outdated", "computer_busy"] as const;
export const reasonKey = (code: string) => (knownErrors as readonly string[]).includes(code) ? code : "generic";

/** Copy button with the same glyph the rest of the app uses; clipboard failures stay silent (the text is selectable). */
function CopyButton({text, label}: {text: string; label: string}) {
  const {t} = useTranslation("computer");
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return <Button type="button" className="env-copy" aria-label={label} onClick={() => {
    void navigator.clipboard?.writeText(text).then(() => { setCopied(true); window.clearTimeout(timer.current); timer.current = window.setTimeout(() => setCopied(false), 1600); }, () => {});
  }}><CopyFeedbackIcon copied={copied} size={16}/>{copied ? t("environments.copied") : t("environments.copy")}</Button>;
}

type Pairing = {pairing_id: string; code: string; expires_at: string};
type PairingState = Pairing | "loading" | "failed" | "limit" | "expired" | "paired" | null;

/** Separate from the Mac switch. Only the person's click can issue a code.
 * The command is safe to copy to shell history. The code is entered at the prompt. */
export function LocalAssistantPairing({onPaired}: {onPaired: () => Promise<void>}) {
  const {t} = useTranslation("computer");
  const [state, setState] = useState<PairingState>(null);
  const [offline, setOffline] = useState(false);
  const pending = useRef<AbortController | null>(null);
  const close = useRef<HTMLButtonElement>(null);
  const pairing = state && typeof state === "object" ? state : null;
  const dismiss = () => {
    pending.current?.abort();
    pending.current = null;
    setState(null);
  };
  useEffect(() => {
    window.addEventListener("pagehide", dismiss);
    return () => { pending.current?.abort(); pending.current = null; window.removeEventListener("pagehide", dismiss); };
  }, []);

  async function issue() {
    if (pending.current) return;
    const abort = new AbortController();
    pending.current = abort;
    setOffline(false);
    setState("loading");
    try {
      const value = await request<Pairing>("/api/computers/pairings", {method: "POST", signal: AbortSignal.any([abort.signal, AbortSignal.timeout(15000)]), cache: "no-store"});
      if (pending.current !== abort) return;
      const expires = Date.parse(value.expires_at);
      if (typeof value.pairing_id !== "string" || !value.pairing_id || typeof value.code !== "string" ||
        !value.code || value.code === value.pairing_id || !Number.isFinite(expires)) setState("failed");
      else setState(expires <= Date.now() ? "expired" : value);
    } catch (cause) {
      if (pending.current === abort) setState(cause instanceof ApiError && cause.code === "pairing_limit" ? "limit" : "failed");
    } finally {
      if (pending.current === abort) pending.current = null;
    }
  }

  // The status route takes the public pairing ID, never the secret code.
  // Expiry is independent of the network or a suspended polling timer.
  useEffect(() => {
    if (!pairing) return;
    const until = Math.min(Date.parse(pairing.expires_at), Date.now() + 5 * 60_000);
    const abort = new AbortController();
    let timer = 0;
    const expire = () => {
      if (Date.now() < until) return;
      abort.abort();
      setState("expired");
    };
    const expiry = window.setTimeout(() => { abort.abort(); setState("expired"); }, Math.max(0, until - Date.now()));
    const poll = async () => {
      if (abort.signal.aborted) return;
      try {
        const {status} = await request<{status: string}>(`/api/computers/pairings/${encodeURIComponent(pairing.pairing_id)}`, {signal: AbortSignal.any([abort.signal, AbortSignal.timeout(10000)]), cache: "no-store"});
        if (abort.signal.aborted) return;
        if (status === "paired") { setState("paired"); void onPaired(); return; }
        if (status === "expired") { setState("expired"); return; }
        setOffline(status !== "pending");
      } catch (cause) {
        if (abort.signal.aborted) return;
        if (cause instanceof ApiError && cause.status === 404) { setState("expired"); return; }
        setOffline(true);
      }
      timer = window.setTimeout(poll, 2500);
    };
    timer = window.setTimeout(poll, 2000);
    document.addEventListener("visibilitychange", expire);
    return () => {
      abort.abort();
      window.clearTimeout(timer);
      window.clearTimeout(expiry);
      document.removeEventListener("visibilitychange", expire);
    };
  }, [pairing, onPaired]);

  // The desktop bridge does not expose the connected server's address.
  const web = !window.tofiDesktop && /^[a-z0-9.\[\]:-]+$/i.test(location.host) && (location.protocol === "https:" ||
    (location.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)));
  const server = location.hostname.startsWith("[") ? `'${location.origin}'` : location.origin;
  const command = `python3 scripts/local-assistant.py ${web ? server : "SERVER_URL"}`;
  return <>
    <Button className="env-assistant-link" variant="ghost" size="sm" icon="terminal" aria-haspopup="dialog" onClick={issue}>{t("assistant.pair")}</Button>
    {/* Keep the instructions above the scrolling settings page and its sticky header. */}
    {state && <ModalDialog onClose={dismiss} initialFocus={close} overlayClassName="resource-restart-overlay">
      <section className="resource-restart-dialog env-dialog is-wide" aria-labelledby="env-assistant-title" aria-describedby="env-assistant-status">
        <h3 id="env-assistant-title">{t("assistant.pair")}</h3>
        {pairing && <>
          <p>{t("assistant.access")}</p>
          <p className="env-dialog-note">{t("assistant.run")}</p>
          <div className="env-code-row"><code className="env-command" dir="ltr">{command}</code><CopyButton text={command} label={t("environments.vm.copy_aria")}/></div>
          {!web && <p className="env-dialog-note">{t("assistant.server")}</p>}
          <p className="env-dialog-note">{t("assistant.code")}</p>
          <div className="env-code-row"><code className="env-command env-assistant-code" dir="ltr" translate="no">{pairing.code}</code></div>
        </>}
        <p id="env-assistant-status" role="status" className="env-dialog-note">
          {typeof state === "string" ? t(`assistant.${state}`) : t(offline ? "assistant.offline" : "assistant.grant")}
        </p>
        <div className="resource-restart-actions">
          {state !== "loading" && state !== "paired" && !pairing && <Button onClick={issue}>{t("assistant.refresh")}</Button>}
          <Button ref={close} variant="primary" onClick={dismiss}>{t("environments.close")}</Button>
        </div>
      </section>
    </ModalDialog>}
  </>;
}

/** Add an E2B cloud computer: paste a key. The server checks it and starts preparing the computer in the background. */
export function E2BDialog({onClose, onSaved}: {onClose: () => void; onSaved: (body: unknown) => void}) {
  const {t} = useTranslation("computer");
  const [key, setKey] = useState("");
  const [template, setTemplate] = useState("");
  const [showTemplate, setShowTemplate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !key.trim()) return;
    setBusy(true); setError("");
    try {
      const body = await request<unknown>("/api/environments/e2b", {method: "PUT", body: JSON.stringify(template.trim() ? {api_key: key.trim(), template_id: template.trim()} : {api_key: key.trim()})});
      if (!alive.current) return;
      onSaved(body);
    } catch (cause) {
      if (alive.current) { setError(t(`environments.error.${reasonKey(cause instanceof ApiError ? cause.code ?? "" : "")}` as "environments.error.generic")); setBusy(false); field.current?.focus(); }
    }
  }
  return <ModalDialog onClose={onClose} locked={busy} initialFocus={field} overlayClassName="resource-restart-overlay" container={pageContainer()}>
    <form className="resource-restart-dialog env-dialog" aria-labelledby="env-e2b-title" aria-describedby="env-e2b-cost" onSubmit={event => void submit(event)} noValidate>
      <h3 id="env-e2b-title">{t("environments.e2b.title")}</h3>
      <Field id="env-e2b-key" label={t("environments.e2b.key")} error={error || undefined}>
        <TextInput ref={field} mono name="e2b-api-key" type="password" autoComplete="off" spellCheck={false} autoCapitalize="off" autoCorrect="off" placeholder="e2b_…" value={key} disabled={busy} onChange={event => { setKey(event.target.value); if (error) setError(""); }}/>
      </Field>
      <p id="env-e2b-cost" className="env-dialog-note">{t("environments.e2b.cost")} <a className="env-field-link" href={E2B_KEYS_URL} target="_blank" rel="noopener noreferrer">{t("environments.e2b.get_key")}</a></p>
      {showTemplate ? <>
        <Field id="env-e2b-template" label={t("environments.e2b.template_id")} hint={t("environments.e2b.template_hint")}>
          <TextInput mono name="e2b-template-id" autoComplete="off" spellCheck={false} autoCapitalize="off" autoCorrect="off" value={template} disabled={busy} onChange={event => setTemplate(event.target.value)}/>
        </Field>
      </> : <Button size="sm" variant="ghost" className="env-template-toggle" aria-expanded={false} onClick={() => setShowTemplate(true)}>{t("environments.e2b.template_toggle")}</Button>}
      <div className="resource-restart-actions"><Button type="button" disabled={busy} onClick={onClose}>{t("environments.cancel")}</Button><Button type="submit" variant="primary" disabled={busy || !key.trim()}>{busy ? t("environments.e2b.saving") : t("environments.save")}</Button></div>
    </form>
  </ModalDialog>;
}

/** Bots the person denied on this Mac before (a local veto). Allowing one again asks in a native macOS dialog, so this page cannot lift it alone. */
export function DeniedBotsDialog({bots, onUndo, onClose}: {bots: {bot_id: string; bot_name: string}[]; onUndo: (botID: string) => void; onClose: () => void}) {
  const {t} = useTranslation("computer");
  const close = useRef<HTMLButtonElement>(null);
  return <ModalDialog onClose={onClose} initialFocus={close} overlayClassName="resource-restart-overlay" container={pageContainer()}>
    <section className="resource-restart-dialog env-dialog" aria-labelledby="env-denied-title" aria-describedby="env-denied-body">
      <h3 id="env-denied-title">{t("environments.rc.denied.title")}</h3>
      <p id="env-denied-body" className="env-dialog-note">{t("environments.rc.denied.body")}</p>
      {bots.length === 0 ? <p className="env-dialog-note" role="status">{t("environments.rc.denied.empty")}</p> : <ul className="rc-denied-list">
        {bots.map(bot => <li key={bot.bot_id} data-bot={bot.bot_id}><span>{bot.bot_name || t("environments.rc.denied.unnamed")}</span><Button size="sm" variant="ghost" className="rc-action" onClick={() => onUndo(bot.bot_id)}>{t("environments.rc.denied.allow")}</Button></li>)}
      </ul>}
      <div className="resource-restart-actions"><Button ref={close} type="button" onClick={onClose}>{t("environments.close")}</Button></div>
    </section>
  </ModalDialog>;
}

/** Add the Bot computer on this server: the one command the host runs. The page picks the computer up by itself (it reads the list while this is open). */
export function VmCommandDialog({command, onClose}: {command: string; onClose: () => void}) {
  const {t} = useTranslation("computer");
  const close = useRef<HTMLButtonElement>(null);
  return <ModalDialog onClose={onClose} initialFocus={close} overlayClassName="resource-restart-overlay" container={pageContainer()}>
    <section className="resource-restart-dialog env-dialog" aria-labelledby="env-vm-title" aria-describedby="env-vm-after">
      <h3 id="env-vm-title">{t("environments.vm.title")}</h3>
      <p className="env-dialog-note">{t("environments.vm.run")}</p>
      <div className="env-code-row"><code className="env-command" data-computer-command="">{command}</code><CopyButton text={command} label={t("environments.vm.copy_aria")}/></div>
      <p id="env-vm-after" className="env-dialog-note">{t("environments.vm.after")}</p>
      <div className="resource-restart-actions"><Button ref={close} type="button" variant="primary" onClick={onClose}>{t("environments.close")}</Button></div>
    </section>
  </ModalDialog>;
}

/** The VM's size and attach controls, moved off the page. `ComputerResources` is the same component the page used to render. */
export function ConfigureDialog({onClose, onOpenAdmin, provided = false}: {onClose: () => void; onOpenAdmin: () => void; provided?: boolean}) {
  const {t} = useTranslation("computer");
  const session = useOwnerSession();
  const close = useRef<HTMLButtonElement>(null);
  const isAdmin = Boolean(session?.multi_account && session.owner?.role === "admin");
  const selfId = session?.owner?.id;
  return <ModalDialog onClose={onClose} initialFocus={close} overlayClassName="resource-restart-overlay" container={pageContainer()}>
    <section className="resource-restart-dialog env-dialog is-wide" aria-labelledby="env-config-title">
      <h3 id="env-config-title">{t(provided ? "environments.configure.provided_title" : "environments.configure.title")}</h3>
      <div className="env-config-body">
        <ComputerResources bare onOpenAdmin={() => { onClose(); onOpenAdmin(); }}/>
        {isAdmin && selfId && !provided && <ComputerAttach base={`/api/admin/accounts/${encodeURIComponent(selfId)}/computer`}/>}
      </div>
      <div className="resource-restart-actions"><Button ref={close} type="button" variant="primary" onClick={onClose}>{t("environments.done")}</Button></div>
    </section>
  </ModalDialog>;
}

export type ConfirmSpec = {title: string; body: string; action: string; /** A destructive confirmation: the action button takes the danger tone. */ danger?: boolean};

/** A confirmation with one named effect. Cancel is focused first; a press outside never confirms. */
export function ActionConfirm({spec, busy, onCancel, onConfirm}: {spec: ConfirmSpec; busy: boolean; onCancel: () => void; onConfirm: () => void}) {
  const {t} = useTranslation("computer");
  const cancel = useRef<HTMLButtonElement>(null);
  const confirm = useCallback(() => { if (!busy) onConfirm(); }, [busy, onConfirm]);
  return <ConfirmDialog onClose={onCancel} locked={busy} initialFocus={cancel} overlayClassName="resource-restart-overlay" container={pageContainer()}>
    <div className="resource-restart-dialog env-dialog" aria-labelledby="env-confirm-title" aria-describedby="env-confirm-body">
      <h3 id="env-confirm-title">{spec.title}</h3>
      <p id="env-confirm-body">{spec.body}</p>
      <div className="resource-restart-actions"><Button ref={cancel} type="button" disabled={busy} onClick={onCancel}>{t("environments.cancel")}</Button><Button type="button" variant={spec.danger ? "danger" : "primary"} disabled={busy} onClick={confirm}>{spec.action}</Button></div>
    </div>
  </ConfirmDialog>;
}
