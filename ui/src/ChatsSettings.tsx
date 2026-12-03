import {useEffect, useState} from "react";
import {useTranslation} from "./i18n";
import {useUserTimezone, type NotifyKey} from "./UserTimezone";
import {ShowActivitySetting} from "./TimezoneSettings";
import {SettingsRow} from "./ds/SettingsRow/SettingsRow";
import {SettingsSection} from "./ds/SettingsSection/SettingsSection";
import {SettingsSwitch} from "./settings/components";
import {ExpandRow} from "./settings/ExpandRow";
import {ServerAddressRow} from "./ConnectionInfo";
import {useBrowserNotifierState} from "./attentionNotifier";
import type {DesktopNotifierSettings, DesktopNotifierStatus} from "./desktop";
import {Button} from "./ds/Button/Button";
import {checkPush, disablePush, enablePush, listPushDevices, removePushDevice, setPushDeviceContent, usePushState, type PushDevice} from "./webPush";
import {TextInput} from "./ds/TextInput/TextInput";
import {ApiError, request} from "./api";
import "./settings/general.css";

type Bridge = NonNullable<NonNullable<Window["tofiDesktop"]>["notifications"]>;

/** The Mac app's notifier state and its three switches (null until the first read). Only a Mac app with the bridge has one. */
function useDeviceNotifier(bridge: Bridge | undefined) {
  const [status, setStatus] = useState<DesktopNotifierStatus | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!bridge) return;
    let alive = true;
    bridge.status().then(next => { if (alive) setStatus(next); }, () => { if (alive) setFailed(true); });
    const off = bridge.onStatus(next => { if (alive) setStatus(next); });
    return () => { alive = false; off(); };
  }, [bridge]);
  async function update(patch: Partial<DesktopNotifierSettings>) {
    setFailed(false);
    try { if (bridge) setStatus(await bridge.update(patch)); return true; } catch { setFailed(true); return false; }
  }
  return {status, failed, update};
}

/** Settings > General > Chats: what the chat list shows, the notifications (folded) and the server address (folded). Each switch applies at once and is stored on the account. */
export function ChatsSettings() {
  const {t} = useTranslation(["settings", "chat"]);
  const preference = useUserTimezone();
  const [busy, setBusy] = useState<NotifyKey | null>(null);
  const [failed, setFailed] = useState(false);
  const [permission, setPermission] = useState<string>(() => typeof window !== "undefined" && "Notification" in window ? Notification.permission : "unsupported");
  const bridge = typeof window !== "undefined" ? window.tofiDesktop?.notifications : undefined;
  const notifier = useBrowserNotifierState();
  const device = useDeviceNotifier(bridge);
  async function change(kind: NotifyKey, on: boolean) {
    setBusy(kind); setFailed(false);
    // The browser asks once; a refusal is shown below the switches. The Mac app asks macOS itself.
    if (on && !bridge && "Notification" in window && Notification.permission === "default") setPermission(await Notification.requestPermission());
    const ok = await preference.saveNotify(kind, on);
    if (!ok) setFailed(true);
    setBusy(null);
    return ok;
  }
  const rows: {kind: NotifyKey; label: string; on: boolean}[] = [
    {kind: "tasks", label: t("settings:chats.task_notifications"), on: preference.notifyTasks},
    {kind: "chats", label: t("settings:chats.chat_notifications"), on: preference.notifyChats},
    {kind: "needs_you", label: t("settings:chats.needs_you_notifications"), on: preference.notifyNeedsYou},
    {kind: "spend_alerts", label: t("settings:chats.spend_alert_notifications"), on: preference.notifySpendAlerts},
  ];
  const anyOn = rows.some(row => row.on);
  // A browser without the Mac app: its own permission. A Mac app reports its own state.
  const blocked = !bridge && anyOn && permission !== "granted" && permission !== "default";
  const unsupported = !bridge && notifier === "server_unsupported";
  const deviceState = device.status?.state;
  const deviceProblem = Boolean(bridge && device.status && deviceState !== "on" && (device.status.settings.enabled || deviceState === "blocked_by_system"));
  const problem = blocked || unsupported || deviceProblem;
  // The summary counts every switch that decides whether something arrives: the four of the account, and "on this Mac" with the app.
  const total = rows.length + (bridge ? 1 : 0);
  const onCount = rows.filter(row => row.on).length + (bridge && device.status?.settings.enabled ? 1 : 0);
  // Nothing is claimed before the preferences (and, on the Mac, the app's state) have arrived.
  const loaded = preference.ready && (!bridge || device.status !== null);
  const summary = !loaded ? undefined : problem ? t("settings:chats.summary_attention") : onCount === total ? t("settings:chats.summary_all_on") : onCount === 0 ? t("settings:chats.summary_all_off") : t("settings:chats.summary_some", {on: onCount, total});
  const deviceText = !device.status ? t("settings:chats.device_status_unknown")
    : deviceState === "offline" && device.status.lastSuccessAt ? t("settings:chats.device_status_offline_since", {time: new Date(device.status.lastSuccessAt).toLocaleTimeString([], {hour: "2-digit", minute: "2-digit"})})
    : t(`settings:chats.device_status_${deviceState}`, {defaultValue: t("settings:chats.device_status_unknown")});
  return <SettingsSection title={t("settings:general.chat")}>
    <ShowActivitySetting/>
    <ExpandRow label={t("settings:chats.notifications")} summary={summary} attention={problem} reveal={{tab: "general", section: "chats"}} data-setting="notifications">
      {rows.map(row => <SettingsRow key={row.kind} label={row.label} data-setting={`notify-${row.kind}`}><SettingsSwitch label={row.label} checked={row.on} disabled={busy !== null || !preference.ready} busy={busy === row.kind} onChange={on => change(row.kind, on)}/></SettingsRow>)}
      {failed && <p className="gen-note gen-note--danger" role="alert">{t("settings:general.activity_save_failed")}</p>}
      {!bridge && <PushNotifications/>}
      {bridge && <DeviceNotifications status={device.status} failed={device.failed} update={device.update} text={deviceText}/>}
    </ExpandRow>
    {/* A problem is said outside the fold: the person must not have to open the row to learn nothing arrives. */}
    {unsupported && <p className="gen-note gen-note--danger" role="status" data-setting="notify-server-unsupported">{t("settings:chats.server_unsupported")}</p>}
    {blocked && <p className="gen-note gen-note--danger" role="status" data-setting="notify-blocked">{permission === "unsupported" ? t("chat:notifications.unsupported") : t("chat:notifications.off")}</p>}
    {deviceProblem && <p className="gen-note gen-note--danger" role="status" data-setting="notify-device-attention">{deviceText}</p>}
    <DailyBriefSetting/>
    <SharedLinks/>
    <TelegramSetting/>
    <ServerAddressRow/>
  </SettingsSection>;
}

const KNOWN_REASONS = ["connecting", "too_many_waiters", "wait_ignored", "cursor_stalled", "bad_response", "session_expired", "notifications_unsupported"] as const;

/** "This device": the Mac app's notifier state and its three switches, in the open Notifications row. */
function DeviceNotifications({status, failed, update, text}: {status: DesktopNotifierStatus | null; failed: boolean; update: (patch: Partial<DesktopNotifierSettings>) => Promise<boolean>; text: string}) {
  const {t} = useTranslation(["settings"]);
  // Only reasons the Mac app is known to send are worded; any other value is left out.
  const reasonKey = KNOWN_REASONS.find(known => known === status?.reason);
  const switches: {key: keyof DesktopNotifierSettings; label: string}[] = [
    {key: "enabled", label: t("settings:chats.device_enabled")},
    {key: "content", label: t("settings:chats.device_content")},
    {key: "openAtLogin", label: t("settings:chats.device_login")},
  ];
  return <section aria-label={t("settings:chats.device_title")} data-setting="notify-device">
    <h3 className="gen-subhead">{t("settings:chats.device_title")}</h3>
    {switches.map(item => <SettingsRow key={item.key} label={item.label} data-setting={`notify-device-${item.key}`}><SettingsSwitch label={item.label} checked={status?.settings[item.key] ?? false} disabled={!status} onChange={on => update({[item.key]: on})}/></SettingsRow>)}
    <p className="gen-note" role="status" data-setting="notify-device-status" data-state={status?.state ?? "unknown"}>{text}</p>
    {reasonKey && <p className="gen-note" data-setting="notify-device-reason" data-reason={reasonKey}>{t(`settings:chats.device_reason_${reasonKey}`)}</p>}
    <p className="gen-note">{t("settings:chats.device_login_hint")}</p>
    {failed && <p className="gen-note gen-note--danger" role="alert">{t("settings:general.activity_save_failed")}</p>}
  </section>;
}

/** Web Push: "this device" (one switch, plus whether pushes show message text) and the other devices of the account. */
function PushNotifications() {
  const {t} = useTranslation(["settings"]);
  const state = usePushState();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [devices, setDevices] = useState<PushDevice[] | null>(null);
  const reload = () => listPushDevices().then(setDevices, () => setDevices([]));
  useEffect(() => { void checkPush(); void reload(); }, []);
  async function toggle(on: boolean) {
    setBusy(true); setFailed(false);
    try { if (on) await enablePush(); else await disablePush(); await reload(); }
    catch { setFailed(true); }
    finally { setBusy(false); }
  }
  async function remove(id: string) {
    setFailed(false);
    try { await removePushDevice(id); await reload(); } catch { setFailed(true); }
  }
  async function content(id: string, on: boolean) {
    setFailed(false);
    try { await setPushDeviceContent(id, on); await reload(); } catch { setFailed(true); }
  }
  const usable = state === "on" || state === "off";
  const label = t("settings:chats.push_this_device");
  return <section aria-label={t("settings:chats.push_title")} data-setting="notify-push" data-state={state}>
    <h3 className="gen-subhead">{t("settings:chats.push_title")}</h3>
    <SettingsRow label={label} data-setting="notify-push-this-device">
      <SettingsSwitch label={label} checked={state === "on"} disabled={!usable || busy} busy={busy} onChange={toggle}/>
    </SettingsRow>
    {!usable && state !== "checking" && <p className="gen-note" role="status" data-setting="notify-push-state">{t(`settings:chats.push_state_${state}`)}</p>}
    {(devices ?? []).map(device => <SettingsRow key={device.id} label={device.label || t("settings:chats.push_unnamed")} data-setting="notify-push-device">
      <SettingsSwitch label={t("settings:chats.device_content")} checked={device.content} onChange={on => content(device.id, on)}/>
      <Button variant="ghost" size="sm" onClick={() => void remove(device.id)}>{t("settings:chats.push_remove")}</Button>
    </SettingsRow>)}
    {failed && <p className="gen-note gen-note--danger" role="alert">{t("settings:general.activity_save_failed")}</p>}
  </section>;
}

type DailyBrief = {enabled: boolean; time: string};

/** Daily brief: one switch and its time. It is an ordinary daily schedule on the Primary Assistant (internal/app/daily_brief.go). */
function DailyBriefSetting() {
  const {t} = useTranslation(["settings"]);
  const [state, setState] = useState<DailyBrief | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { void request<DailyBrief>("/api/daily-brief").then(setState, () => setState({enabled: false, time: "08:00"})); }, []);
  async function save(next: DailyBrief) {
    setBusy(true); setError("");
    try { setState(await request<DailyBrief>("/api/daily-brief", {method: "PUT", body: JSON.stringify({...next, title: t("settings:chats.brief")})})); }
    catch (cause) { setError(cause instanceof ApiError && cause.code === "no_primary_assistant" ? t("settings:chats.brief_no_primary") : t("settings:general.activity_save_failed")); }
    finally { setBusy(false); }
  }
  const label = t("settings:chats.brief");
  return <>
    <SettingsRow label={label} data-setting="daily-brief">
      {state?.enabled && <TextInput type="time" aria-label={t("settings:chats.brief_time")} value={state.time} disabled={busy} onChange={event => { const time = event.target.value; if (/^\d{2}:\d{2}$/.test(time)) void save({enabled: true, time}); }}/>}
      <SettingsSwitch label={label} checked={state?.enabled ?? false} disabled={!state || busy} busy={busy} onChange={on => save({enabled: on, time: state?.time ?? "08:00"})}/>
    </SettingsRow>
    {error && <p className="gen-note gen-note--danger" role="alert">{error}</p>}
  </>;
}

type Share = {token: string; title: string; message_count: number; created_at: string; path: string};

/** Settings > Chats > Shared links: every public snapshot of this account, each with Open and Remove. */
function SharedLinks() {
  const {t} = useTranslation(["settings"]);
  const [shares, setShares] = useState<Share[] | null>(null);
  const [failed, setFailed] = useState(false);
  const load = () => request<{shares: Share[]}>("/api/shares").then(result => setShares(result.shares), () => setShares([]));
  useEffect(() => { void load(); }, []);
  async function remove(token: string) {
    setFailed(false);
    try { await request(`/api/shares/${encodeURIComponent(token)}`, {method: "DELETE"}); await load(); } catch { setFailed(true); }
  }
  if (!shares?.length) return null;
  return <ExpandRow label={t("settings:chats.shared_links")} summary={String(shares.length)} reveal={{tab: "general", section: "chats"}} data-setting="shared-links">
    {shares.map(share => <SettingsRow key={share.token} label={share.title} data-setting="shared-link">
      <a className="tb-btn tb-btn--ghost tb-btn--sm" href={share.path} target="_blank" rel="noreferrer noopener">{t("settings:chats.shared_open")}</a>
      <Button variant="ghost" size="sm" onClick={() => void remove(share.token)}>{t("settings:chats.push_remove")}</Button>
    </SettingsRow>)}
    {failed && <p className="gen-note gen-note--danger" role="alert">{t("settings:general.activity_save_failed")}</p>}
  </ExpandRow>;
}

type TelegramState = {linked: boolean; bot_username?: string; paired: boolean; user_name?: string; pairing_code?: string};

/** Telegram: link a bot made with BotFather, pair the person with a one-time code, unlink (internal/app/telegram.go). */
function TelegramSetting() {
  const {t} = useTranslation(["settings"]);
  const [state, setState] = useState<TelegramState | null>(null);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const load = () => request<TelegramState>("/api/telegram").then(setState, () => setState({linked: false, paired: false}));
  useEffect(() => { void load(); }, []);
  // While waiting for the pairing message, look again every few seconds.
  useEffect(() => { if (!state?.linked || state.paired) return; const id = window.setInterval(() => void load(), 4000); return () => window.clearInterval(id); }, [state?.linked, state?.paired]);
  async function act(run: () => Promise<unknown>) {
    setBusy(true); setError("");
    try { await run(); await load(); }
    catch (cause) { setError(cause instanceof ApiError && cause.code === "telegram_token_rejected" ? t("settings:chats.telegram_token_rejected") : cause instanceof ApiError && cause.code === "telegram_unreachable" ? t("settings:chats.telegram_unreachable") : t("settings:general.activity_save_failed")); }
    finally { setBusy(false); }
  }
  const label = t("settings:chats.telegram");
  const summary = !state ? undefined : state.paired ? t("settings:chats.telegram_connected", {name: state.user_name ?? ""}) : state.linked ? t("settings:chats.telegram_waiting") : t("settings:chats.telegram_off");
  return <ExpandRow label={label} summary={summary} reveal={{tab: "general", section: "chats"}} data-setting="telegram">
    {!state?.linked && <SettingsRow label={t("settings:chats.telegram_token")} data-setting="telegram-token">
      <TextInput type="password" autoComplete="off" spellCheck={false} aria-label={t("settings:chats.telegram_token")} value={token} disabled={busy} onChange={event => setToken(event.target.value)}/>
      <Button variant="primary" size="sm" busy={busy} disabled={busy || !token.trim()} onClick={() => void act(async () => { await request("/api/telegram", {method: "PUT", body: JSON.stringify({token})}); setToken(""); })}>{t("settings:chats.telegram_link")}</Button>
    </SettingsRow>}
    {state?.linked && !state.paired && state.pairing_code && <SettingsRow label={`@${state.bot_username}`} data-setting="telegram-pairing">
      <a className="tb-btn tb-btn--primary tb-btn--sm" href={`https://t.me/${encodeURIComponent(state.bot_username ?? "")}?start=${encodeURIComponent(state.pairing_code)}`} target="_blank" rel="noreferrer noopener">{t("settings:chats.telegram_open")}</a>
    </SettingsRow>}
    {state?.linked && <SettingsRow label={state.paired ? (state.user_name ?? "") : `@${state.bot_username}`} data-setting="telegram-linked">
      {state.paired && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void act(() => request("/api/telegram/pairing", {method: "POST"}))}>{t("settings:chats.telegram_repair")}</Button>}
      <Button variant="ghost" size="sm" disabled={busy} onClick={() => void act(() => request("/api/telegram", {method: "DELETE"}))}>{t("settings:chats.telegram_unlink")}</Button>
    </SettingsRow>}
    {error && <p className="gen-note gen-note--danger" role="alert">{error}</p>}
  </ExpandRow>;
}
