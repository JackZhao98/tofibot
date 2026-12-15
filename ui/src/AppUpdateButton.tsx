import { useEffect, useState, type CSSProperties } from "react";
import type { AppUpdateStatus } from "./desktop";
import { Icon } from "./ds/Icon/Icon";
import { useTranslation } from "./i18n";
import { Note } from "./ds/Notice/Notice";

/** The Mac app's update, as one round button beside the account row (owner 2026-12-15). The app checks by itself; when a version is
 *  out the button appears. One click downloads it, the button's rim fills clockwise as the download runs, and the app restarts to
 *  install (the native updater still asks first if work is in progress). An app that downloaded already restarts on the click. */
export function AppUpdateButton() {
  const bridge = window.tofiDesktop?.appUpdate;
  const { t } = useTranslation("auth");
  const [status, setStatus] = useState<AppUpdateStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!bridge) return;
    let active = true, received = false;
    const unsubscribe = bridge.onStatus(next => { received = true; if (active) { setStatus(next); setError(""); } });
    void bridge.status().then(next => { if (active && !received) setStatus(next); }, () => { if (active && !received) setError(t("app_update.status_failed")); });
    return () => { active = false; unsubscribe(); };
  }, [bridge, t]);
  const state = status?.state;
  const visible = state === "available" || state === "downloading" || state === "downloaded" || state === "installing";
  const progress = state === "downloading" ? Math.max(0, Math.min(1, status?.progress ?? 0)) : state === "available" ? 0 : 1;
  const label = state === "available" ? status?.version ? t("app_update.install", { version: status.version }) : t("app_update.install_plain")
    : state === "downloading" ? t("app_update.downloading")
    : status?.version ? t("app_update.restart", { version: status.version }) : t("app_update.restart_without_version");
  const ready = state === "available" || state === "downloaded";
  const install = () => {
    if (!ready || !bridge || busy) return;
    setBusy(true); setError("");
    void bridge.install().catch(() => setError(t("app_update.install_failed"))).finally(() => setBusy(false));
  };
  return <>
    {visible && <button type="button" className="sidebar-app-update" data-state={state} aria-label={label} data-hint={label} title={label}
      aria-busy={busy || state === "downloading" || state === "installing" || undefined} disabled={!ready || busy} onClick={install}
      style={{ "--update-progress": progress } as CSSProperties}>
      <svg className="sidebar-app-update-rim" viewBox="0 0 32 32" aria-hidden="true"><circle className="sidebar-app-update-track" cx="16" cy="16" r="15" /><circle className="sidebar-app-update-ring" cx="16" cy="16" r="15" pathLength="1" /></svg>
      <Icon name="download" size={16} />
    </button>}
    {error && <Note tone="error" as="span" role="alert">{error}</Note>}
  </>;
}
