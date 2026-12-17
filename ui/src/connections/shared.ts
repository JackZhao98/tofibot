import { i18n } from "../i18n";

export type OAuth = { client_id: string; client_secret?: string; scopes?: string[]; auth_server_metadata_url?: string; connected?: boolean; /** The provider accepts only a 127.0.0.1 redirect (catalog `oauthRedirect`). */ redirect_policy?: "loopback" };
export type TestResult = { ok: boolean; tool_count?: number; auth_required?: boolean; diagnostics?: { message: string; code?: string; api?: string; enable_url?: string }[] };
export type MCPTransport = "streamable_http" | "sse";
export type MCPStatus = { checked_at: string; ok: boolean; tool_count: number; error_class?: "auth" | "failed"; error_code?: string; api?: string; enable_url?: string };
export type MCP = { name: string; url: string; transport?: MCPTransport; status?: MCPStatus; headers?: Record<string, string>; tool_allowlist?: string[]; tool_denylist?: string[]; oauth?: OAuth; google_client?: boolean; /** Paused connections keep their configuration but are not used (absent = on). */ enabled?: boolean; provenance?: { origin: string; kind?: string; package?: string; version?: string } };

/** Tool tiers (docs/agent-plan/mcp-tool-tiers.md). The words a person sees: read_only "Runs without asking" (marked by the service, or by you), write "Asks when unsure", high_risk "Always asks me". */
export type ToolTier = "read_only" | "write" | "high_risk";
export type ToolTierView = { name: string; description?: string; tier: ToolTier; source: "owner" | "provider" | "default"; override?: ToolTier; changed?: boolean; duplicated?: boolean; read_only_hint?: boolean; destructive_hint?: boolean };
export type ToolTierList = { tools: ToolTierView[]; read_only: number; write: number; high_risk: number; checked?: boolean; error_class?: "auth" | "failed"; diagnostics?: { message: string; code?: string }[] };
export const TIERS: readonly ToolTier[] = ["read_only", "write", "high_risk"];

export const toolsEndpoint = (name: string) => `/api/extensions/mcp/${encodeURIComponent(name)}/tools`;
export const endpoint = (name: string) => `/api/extensions/mcp/${encodeURIComponent(name)}`;
export const normalizeTiers = (value: Partial<ToolTierList> | null | undefined): ToolTierList => ({ tools: Array.isArray(value?.tools) ? value!.tools : [], read_only: value?.read_only ?? 0, write: value?.write ?? 0, high_risk: value?.high_risk ?? 0, checked: value?.checked, error_class: value?.error_class, diagnostics: value?.diagnostics });

/** Turns a raw failure into the sentence a person can act on; unknown text passes through. */
export const message = (e: unknown) => {
  // The desktop app's own reasons arrive wrapped as "Error invoking remote method '…': Error: <reason>".
  const text = (e instanceof Error ? e.message : String(e)).replace(/^Error invoking remote method '[^']*': (?:Error: )?/, "").trim();
  if (text === "Failed to fetch") return i18n.t("extensions:error.offline");
  if (text === "MCP server connection or discovery failed") return i18n.t("extensions:error.discovery_failed");
  if (text.includes("HTTP redirects must use localhost")) return i18n.t("extensions:error.redirect_needs_https");
  if (text.includes("OAuth discovery or client registration failed")) return i18n.t("extensions:error.oauth_discovery_failed");
  if (text.startsWith("This server may not connect to that address.")) return i18n.t("extensions:error.endpoint_not_allowed");
  if (text.startsWith("OAuth connection could not be started")) return i18n.t("extensions:error.oauth_start_failed");
  if (text === "MCP endpoint changed; re-enter or remove saved headers before saving") return i18n.t("extensions:error.endpoint_changed_headers");
  if (text === "MCP endpoint changed; explicitly configure OAuth for the new endpoint before saving") return i18n.t("extensions:error.endpoint_changed_oauth");
  if (text === "OAuth metadata destination changed; re-enter or remove the saved client secret before saving") return i18n.t("extensions:error.metadata_changed_secret");
  return text;
};
/** A diagnostic as a person reads it: a LAN or remote reason (from the status or error type) in their language, else the plain sentence. */
export const diagnosticText = (item: { message: string; code?: string }) => {
  switch (item.code) {
    case "lan_mdns_unresolved": return i18n.t("extensions:lan.mdns_unresolved");
    case "lan_host_not_found": return i18n.t("extensions:lan.host_not_found");
    case "lan_connection_refused": return i18n.t("extensions:lan.connection_refused");
    case "lan_unreachable": return i18n.t("extensions:lan.unreachable");
    case "lan_timeout": return i18n.t("extensions:lan.timeout");
    case "lan_unauthorized": return i18n.t("extensions:lan.unauthorized");
    case "lan_forbidden": return i18n.t("extensions:lan.forbidden");
    case "lan_not_found": return i18n.t("extensions:lan.not_found");
    case "remote_unauthorized": return i18n.t("extensions:remote.unauthorized");
    case "remote_forbidden": return i18n.t("extensions:remote.forbidden");
    case "remote_not_found": return i18n.t("extensions:remote.not_found");
    case "remote_server_error": return i18n.t("extensions:remote.server_error");
    case "remote_host_not_found": return i18n.t("extensions:remote.host_not_found");
    case "remote_connection_refused": return i18n.t("extensions:remote.connection_refused");
    case "remote_tls": return i18n.t("extensions:remote.tls");
    case "remote_timeout": return i18n.t("extensions:remote.timeout");
    case "endpoint_not_allowed": return i18n.t("extensions:error.endpoint_not_allowed");
    default: return message(item.message);
  }
};
/** Protocol names, not translated. */
export const transportLabels: Record<MCPTransport, string> = { streamable_http: "Streamable HTTP", sse: "SSE" };
export const post = (body: unknown) => ({ method: "POST", body: JSON.stringify(body) });
export const words = (value: string) => value.split(/[,\n]/).map(x => x.trim()).filter(Boolean);

/** A server added from "Local plugins" is saved as `local_<plugin id>`; that name is plumbing, never shown. */
export const localPluginId = (serverName: string) => serverName.startsWith("local_") ? serverName.slice(6) : "";
