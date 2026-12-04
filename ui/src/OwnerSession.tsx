import { createContext, Fragment, lazy, Suspense, useCallback, useContext, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { AccountMenu, preloadPanel } from "./lazyPanels";
import { Brand } from "./ds/Brand/Brand";
import { Button } from "./ds/Button/Button";
import { Card } from "./ds/Card/Card";
import { Banner } from "./ds/Banner/Banner";
import { Field } from "./ds/Field/Field";
import { TextInput } from "./ds/TextInput/TextInput";
import { BootScreen } from "./BootScreen";
import { useAppearance } from "./InteractionSystem";
import { arrowOpens, pressToggle } from "./overlays/OverlayHost";
import { hydrateDesktopState, isDesktop, flushDesktopState } from "./desktop";
import { i18n, useTranslation } from "./i18n";
import { authRequest, type OwnerSession } from "./ownerAuthApi";
// The native updater is a Mac-app feature: its status logic and its Banner stay out of the entry bundle and load only when the bridge exists.
const AppUpdateButton = lazy(() => import("./AppUpdateButton").then(module => ({ default: module.AppUpdateButton })));
import { Avatar } from "./ds/Avatar/Avatar";
import { SidebarRow } from "./ds/SidebarRow/SidebarRow";
import { AuthLanguageSwitch } from "./AuthLanguageSwitch";
import "./layout/auth-gate.css";
import "./ds/Ground/Ground.css";

// First-run setup and the password checklist are only ever drawn on the gate: keep them out of the entry bundle.
const OwnerSetup = lazy(() => import("./OwnerSetup").then(module => ({ default: module.OwnerSetup })));
const PasswordChecklist = lazy(() => import("./OwnerSetup").then(module => ({ default: module.PasswordChecklist })));

export function useOwnerSession(){return useContext(SessionContext).session}
export const SessionContext = createContext<{ session: OwnerSession | null; logout: () => Promise<void>; hosting?: "cloud" | "self" }>({ session: null, logout: async () => {} });
const anonymous: OwnerSession = { enabled: false, setup_required: false, authenticated: false, password_transport_allowed: false };

export function OwnerSessionGate({ children }: { children: ReactNode }) {
  useAppearance();
  const { t } = useTranslation("auth");
  const [session, setSession] = useState<OwnerSession | null>(null);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [expired, setExpired] = useState(false);
  const [checked, setChecked] = useState(false);
  const [instanceID, setInstanceID] = useState("");
  const [hosting, setHosting] = useState<"cloud" | "self">();
  const observedInstance = useRef("");
  const sessionRef = useRef(session);
  sessionRef.current = session;
  const requestVersion = useRef(0);
  const loggingOut = useRef(false);
  const refresh = useCallback(async () => {
    if (loggingOut.current) return;
    const version = ++requestVersion.current;
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), 12_000);
    try {
      const response = await fetch("/api/server-info", { cache: "no-store", signal: controller.signal });
      if (!response.ok) throw new Error(i18n.t("auth:error.server_unreachable"));
      const info = await response.json();
      if (version !== requestVersion.current) return;
      if (info.service !== "tofi" || info.protocol_version !== 1 || typeof info.instance_id !== "string" || !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(info.instance_id)) throw new Error(i18n.t("auth:error.not_tofi"));
      if (observedInstance.current && observedInstance.current !== info.instance_id) {
        // A confirmed replacement is not an offline refresh of the same
        // workspace. Unmount old content before checking the new owner's
        // session, including when the new instance allows anonymous access.
        sessionRef.current = null;
        setSession(null); setChecked(false); setError(""); setExpired(false);
      }
      observedInstance.current = info.instance_id;
      const next = info.auth?.mode === "none" ? anonymous : await authRequest("session", undefined, controller.signal);
      if (version !== requestVersion.current) return;
      if (!next.enabled || next.authenticated) await hydrateDesktopState(info.instance_id);
      if (version !== requestVersion.current) return;
      setHosting(info.hosting === "self" || info.hosting === "cloud" ? info.hosting : undefined);
      setInstanceID(info.instance_id); setSession(next); setError(""); setChecked(true);
    } catch (cause) {
      // A refused connection surfaces as the browser's own "Failed to fetch" / "Load failed": say what happened instead.
      if (version === requestVersion.current && !sessionRef.current) setError(cause instanceof TypeError ? i18n.t("auth:error.server_unreachable") : cause instanceof Error && cause.name !== "AbortError" ? cause.message : i18n.t("auth:error.timeout"));
      // An offline server does not log out an authenticated user or discard UI state.
    } finally { window.clearTimeout(timer); }
  }, []);
  useEffect(() => {
    void refresh();
    const unauthorized = () => {
      if (!sessionRef.current?.enabled) return;
      flushDesktopState(); setExpired(true);
      setSession(current => current ? { ...current, authenticated: false, owner: undefined } : current);
      void refresh();
    };
    const focused = () => { if (!document.hidden) void refresh(); };
    window.addEventListener("tofi:unauthorized", unauthorized);
    window.addEventListener("focus", focused);
    window.addEventListener("online", focused);
    const timer = window.setInterval(focused, 60_000);
    return () => { ++requestVersion.current; window.clearInterval(timer); window.removeEventListener("tofi:unauthorized", unauthorized); window.removeEventListener("focus", focused); window.removeEventListener("online", focused); };
  }, [refresh]);
  // Until the first answer arrives the screen is a dead end: keep trying on a short backoff instead of the 60s poll.
  const startupAttempt = useRef(0);
  useEffect(() => {
    if (session) { startupAttempt.current = 0; return; }
    if (!error) return;
    const delay = Math.min(2000 * 2 ** startupAttempt.current, 15_000);
    const timer = window.setTimeout(() => { startupAttempt.current += 1; void refresh(); }, delay);
    return () => window.clearTimeout(timer);
  }, [session, error, refresh]);
  async function logout() {
    loggingOut.current = true; ++requestVersion.current;
    flushDesktopState();
    // The next person on this browser must not get this account's pushes.
    await Promise.race([import("./webPush").then(push => push.disablePush()).catch(() => undefined), new Promise(resolve => window.setTimeout(resolve, 3000))]);
    try { const next = await authRequest("logout", {}); setExpired(false); setSession(next); }
    finally { loggingOut.current = false; }
  }
  // The POST may have consumed setup or issued a cookie, but only a fresh
  // identity/session check may open the workspace. Retire the old form so a
  // failed check exposes reconnect, not another POST.
  const rulesID = useId();
  const [newPassword, setNewPassword] = useState("");
  const finishAuth = async () => { setExpired(false); sessionRef.current = null; setSession(null); setChecked(false); await refresh(); };
  const mustChange = Boolean(session?.authenticated && session?.owner?.must_change_password);
  const allowed = checked && session && (!session.enabled || session.authenticated) && !mustChange;
  return <SessionContext.Provider value={{ session, logout, hosting }}>{allowed ? <Fragment key={`${instanceID}:${session?.owner?.id ?? "legacy"}`}>{children}</Fragment> : !session && !error ? <BootScreen label={t("gate.connecting")} /> : <div className="owner-gate tb-dots">
    <div className="native-titlebar" aria-hidden="true" />
    <AuthLanguageSwitch />
    <Card className="owner-card tb-card--sheet" pad={false}>
     <div className="owner-body">
      <Brand size={52} />
      {!session ? <><h1>{t("gate.connect_title")}</h1>{error ? <><Banner tone="error">{error}</Banner><Button variant="primary" onClick={() => void refresh()}>{t("gate.reconnect")}</Button></> : null}</> : session.setup_required && session.password_transport_allowed && !mustChange ? <Suspense fallback={null}><OwnerSetup onDone={finishAuth} /></Suspense> : <>
        <h1>{mustChange ? t("gate.title.set_password") : session.setup_required ? t("gate.title.welcome_new") : expired ? t("gate.title.sign_in_again") : t("gate.title.welcome_back")}</h1>
        {(mustChange || session.setup_required) && <p className="owner-subtitle">{mustChange ? t("gate.subtitle.change_initial") : t("gate.subtitle.create_admin")}</p>}
        {!session.password_transport_allowed ? <Banner tone="error">{t("error.password_transport_required")}</Banner> : <form onSubmit={async event => {
          event.preventDefault(); if (pending) return;
          const form = event.currentTarget;
          const data = new FormData(form);
          setPending(true); setError("");
          try {
            await authRequest(mustChange ? "password" : "login", mustChange ? {current_password:data.get("current_password"),password:data.get("password")} : { identifier: data.get("identifier"), password: data.get("password") });
            form.reset(); setNewPassword("");
            await finishAuth();
          } catch (cause) { setError(cause instanceof Error ? cause.message : t("error.login_failed")); }
          finally { setPending(false); }
        }}>
          {mustChange ? <Field label={t("field.current_initial_password")}><TextInput name="current_password" type="password" autoComplete="current-password" required disabled={pending} /></Field>
            : <Field label={t("field.identifier")}><TextInput name="identifier" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus disabled={pending} /></Field>}
          <Field label={t("field.password")}><TextInput name="password" type="password" autoComplete={mustChange ? "new-password" : "current-password"} required minLength={mustChange ? 12 : undefined} maxLength={1024} disabled={pending} aria-describedby={mustChange ? rulesID : undefined} onChange={mustChange ? event => setNewPassword(event.target.value) : undefined} /></Field>
          {mustChange && <Suspense fallback={null}><PasswordChecklist id={rulesID} password={newPassword} username={session.owner?.username ?? ""} email={session.owner?.email ?? ""} /></Suspense>}
          {error && <Banner tone="error">{error}</Banner>}
          <Button type="submit" variant="primary" busy={pending} disabled={pending}>{pending ? t("gate.submit.wait") : mustChange ? t("gate.submit.update_password") : t("gate.submit.sign_in")}</Button>
        </form>}
      </>}
      {isDesktop && <a className="owner-switch" href="/__desktop/setup">{t("gate.switch_server")}</a>}
     </div>
    </Card>
  </div>}</SessionContext.Provider>;
}

/** Name, initial and "email · role" line for the settings account card. Single-owner mode has no session owner, so it falls back to the product name with no email. */
export function useAccountIdentity() {
  const session = useOwnerSession();
  const { t } = useTranslation("settings");
  const owner = session?.enabled ? session.owner : undefined;
  const name = owner?.username || "Tofi";
  const email = owner && !owner.email.endsWith("@account.invalid") ? owner.email : "";
  const role = owner?.role ? (owner.role === "admin" ? t("shell.account.role.admin") : t("shell.account.role.member")) : "";
  return { name, initial: Array.from(name)[0]?.toUpperCase() ?? "T", detail: [email, role].filter(Boolean).join(" · "), signedIn: Boolean(owner) };
}

/** The compact identity dock shares the authenticated session with Settings. */

export function SidebarAccount({ onSettings, onUsage, onArtifacts, onMemory, connected = true, compact = false }: { compact?: boolean; onSettings: () => void; onUsage: () => void; onConnection: () => void; onArtifacts: () => void; onMemory: () => void; connected?: boolean }) {
  const { session, logout, hosting } = useContext(SessionContext);
  const [open, setOpen] = useState(false);
  // Warm the account menu when the dock mounts so the first press draws it at once.
  useEffect(() => { preloadPanel("accountMenu"); }, []);
  const trigger = useRef<HTMLButtonElement>(null);
  const { t } = useTranslation(["auth", "common", "settings"]);
  const name = session?.owner?.username ?? "Tofi";
  // The Mac page is served by a local proxy: ask the app which server it is connected to.
  const [desktopAddress, setDesktopAddress] = useState("");
  useEffect(() => {
    if (!isDesktop || hosting !== "self") return;
    let alive = true;
    void window.tofiDesktop?.serverAddress?.().then(value => { if (alive) setDesktopAddress(typeof value === "string" ? value : ""); }, () => {});
    return () => { alive = false; };
  }, [hosting]);
  const address = hosting !== "self" ? "" : isDesktop ? desktopAddress : window.location.host;
  return <div className={`sidebar-account${!connected ? " is-offline" : ""}`}>
    {window.tofiDesktop?.appUpdate && <Suspense fallback={null}><AppUpdateButton compact={compact}/></Suspense>}
    <SidebarRow as="button" className="sidebar-account-settings" compact={compact} icon="settings" label={t("common:nav.settings")} data-hint={t("common:nav.settings")} aria-label={t("common:nav.settings")} onClick={onSettings} />
    <SidebarRow as="button" ref={trigger} className="sidebar-account-identity" compact={compact} aria-label={t("account.menu_label", { name, status: connected ? t("account.live_ok") : t("account.live_lost") })} aria-haspopup="menu" aria-expanded={open} {...pressToggle(() => setOpen(value => !value))} onKeyDown={arrowOpens(setOpen)} data-hint={t("account.settings_hint", { name })}
      avatar={<Avatar className="sidebar-account-monogram" name={name} tone="cobalt" size={34} status={connected ? "online" : "offline"} />}
      label={name} meta={!connected ? <span className="sidebar-account-lost">{t("account.live_lost")}</span> : address || undefined} />
    {open && <Suspense fallback={null}><AccountMenu setOpen={setOpen} name={name} trigger={trigger} session={session} logout={logout} onSettings={onSettings} onUsage={onUsage} onArtifacts={onArtifacts} onMemory={onMemory}/></Suspense>}
  </div>;
}
