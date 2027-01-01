/**
 * Curated remote MCP presets.
 *
 * A preset only fills the safe, public parts of an MCP connection form. It
 * never contains credentials and it does not imply that Tofi can register an
 * OAuth client on the provider's behalf.
 */
import { i18n } from "./i18n";
import { googleEnableURL } from "./connections/google";

export type IntegrationPreset = {
  id: string;
  name: string;
  description: string;
  category: "google" | "service";
  /** Remote Streamable HTTP MCP endpoint. */
  url: string;
  docsURL: string;
  /** Provider-owned and community-maintained servers are distinct. */
  upstream?: "vendor" | "community";
  /** The open-source repository behind this connector (owner/name), verified against the upstream; shown as a GitHub link with its star count. */
  repo?: string;
  /** Provider exposes read tools only; this does not waive Tofi approvals. */
  readOnly?: true;
  /** Public enablement IDs, never inferred from a user's OAuth client ID. */
  googleAPIs?: { api: string; mcp: string };
  /** Human-readable prerequisites shown before saving the form. */
  setup: string[];
  auth: "oauth" | "token" | "none";
  /** OAuth client is registered on the fly (dynamic client registration), so no Client ID is asked for. */
  dcr?: true;
  /** Suggested API scopes; the provider may grant a narrower set. */
  scopes?: string[];
  /** Optional OAuth authorization-server metadata endpoint. */
  metadataURL?: string;
  /** The provider accepts only a 127.0.0.1 redirect URI (native and CLI clients). Stored on the connection as `oauth.redirect_policy`; Tofi never registers or uses another redirect for it (decision 0055). */
  oauthRedirect?: "loopback";
  /** Header used when auth is token based, e.g. Context7-API-Key. */
  tokenHeader?: string;
  /** Prefix used before a token value, e.g. `Bearer `. */
  tokenPrefix?: string;
  /** A server on the person's own network: the address is theirs to edit (the preset's is only the usual one), plain http is fine, and a failure is explained in LAN terms. */
  lan?: true;
  note?: string;
  status?: "active" | "developer-preview" | "public-preview";
};

export const googleAudienceURL = "https://console.cloud.google.com/auth/audience";
/** Google's Personal mode onboarding: one page that creates or picks the project, enables the Workspace APIs and MCP services, and creates a Web OAuth client marked for an AI-powered agent. A personal account needs no app verification and no consent-screen setup. */
export const googlePersonalModeURL = "https://console.cloud.google.com/auth/overview/personal?apis=ws,wsmcp,tasksmcp&clientType=web&isAgent=true";
export const googleAPIEnableURL = (api: string, project?: string) => googleEnableURL(api, project) || `https://console.cloud.google.com/apis/enableflow;apiid=${api}`;
// Catalog text is read at access time, so it follows the current UI language.
const googleSetup = () => [
  i18n.t("extensions:catalog.google_setup.personal_mode"),
  i18n.t("extensions:catalog.google_setup.enable_apis"),
  i18n.t("extensions:catalog.google_setup.consent_screen"),
  i18n.t("extensions:catalog.google_setup.agentic_client"),
  i18n.t("extensions:catalog.google_setup.client_credentials"),
];

/**
 * Google Workspace's first-party MCP servers are separate endpoints, one per
 * product, so they are eight presets rather than a fictional all-in-one
 * endpoint. They are generally available; a personal account sets them up
 * through Personal mode onboarding with its own OAuth client (no shared Tofi
 * client, no app verification). The presets use the /mcp/v1self endpoint:
 * /mcp/v1 asks for human approval through MCP form elicitation, which Tofi's
 * MCP client does not answer, and Google documents /mcp/v1self as the
 * fallback for such hosts. Tofi's own approvals still gate every write. A
 * connection saved earlier on /mcp/v1 keeps working and is still recognised
 * (isPresetURL); only new connections get /mcp/v1self.
 */
export const integrationCatalog: IntegrationPreset[] = [
  {id:"microsoft-learn", repo: "MicrosoftDocs/mcp", name:"Microsoft Learn", get description() { return i18n.t("extensions:catalog.microsoft_learn.description"); }, category:"service", url:"https://learn.microsoft.com/api/mcp", docsURL:"https://learn.microsoft.com/en-us/training/support/mcp", upstream:"vendor", get setup() { return [i18n.t("extensions:catalog.microsoft_learn.setup.no_account")]; }, auth:"none", status:"active"},
  {
    id: "google-gmail",
    googleAPIs: { api: "gmail.googleapis.com", mcp: "gmailmcp.googleapis.com" },
    name: "Google Gmail",
    get description() { return i18n.t("extensions:catalog.google_gmail.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://gmailmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/gmail/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/gmail.compose"],
    get note() { return i18n.t("extensions:catalog.google_gmail.note"); },
    status: "active",
  },
  {
    id: "google-drive",
    googleAPIs: { api: "drive.googleapis.com", mcp: "drivemcp.googleapis.com" },
    name: "Google Drive",
    get description() { return i18n.t("extensions:catalog.google_drive.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://drivemcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/drive/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/drive.readonly", "https://www.googleapis.com/auth/drive.file"],
    get note() { return i18n.t("extensions:catalog.google_drive.note"); },
    status: "active",
  },
  {
    id: "google-docs",
    googleAPIs: { api: "docs.googleapis.com", mcp: "docsmcp.googleapis.com" },
    name: "Google Docs",
    get description() { return i18n.t("extensions:catalog.google_docs.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://docsmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/docs/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/drive.readonly", "https://www.googleapis.com/auth/drive.file", "https://www.googleapis.com/auth/documents.readonly", "https://www.googleapis.com/auth/documents"],
    get note() { return i18n.t("extensions:catalog.google_docs.note"); },
    status: "active",
  },
  {
    id: "google-sheets",
    googleAPIs: { api: "sheets.googleapis.com", mcp: "sheetsmcp.googleapis.com" },
    name: "Google Sheets",
    get description() { return i18n.t("extensions:catalog.google_sheets.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://sheetsmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/sheets/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/drive.readonly", "https://www.googleapis.com/auth/drive.file", "https://www.googleapis.com/auth/spreadsheets.readonly", "https://www.googleapis.com/auth/spreadsheets"],
    get note() { return i18n.t("extensions:catalog.google_sheets.note"); },
    status: "active",
  },
  {
    id: "google-slides",
    googleAPIs: { api: "slides.googleapis.com", mcp: "slidesmcp.googleapis.com" },
    name: "Google Slides",
    get description() { return i18n.t("extensions:catalog.google_slides.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://slidesmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/slides/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/drive.readonly", "https://www.googleapis.com/auth/drive.file", "https://www.googleapis.com/auth/presentations.readonly", "https://www.googleapis.com/auth/presentations"],
    get note() { return i18n.t("extensions:catalog.google_slides.note"); },
    status: "active",
  },
  {
    id: "google-calendar",
    googleAPIs: { api: "calendar-json.googleapis.com", mcp: "calendarmcp.googleapis.com" },
    name: "Google Calendar",
    get description() { return i18n.t("extensions:catalog.google_calendar.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://calendarmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/calendar/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/calendar.calendarlist.readonly", "https://www.googleapis.com/auth/calendar.events.freebusy", "https://www.googleapis.com/auth/calendar.events.readonly"],
    get note() { return i18n.t("extensions:catalog.google_calendar.note"); },
    status: "active",
  },
  {
    id: "google-chat",
    googleAPIs: { api: "chat.googleapis.com", mcp: "chatmcp.googleapis.com" },
    name: "Google Chat",
    get description() { return i18n.t("extensions:catalog.google_chat.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://chatmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/chat/api/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    // Read and send: the write scopes Google lists beyond sending (memberships, reactions, creating spaces) stay out.
    scopes: ["https://www.googleapis.com/auth/chat.spaces.readonly", "https://www.googleapis.com/auth/chat.memberships.readonly", "https://www.googleapis.com/auth/chat.messages.readonly", "https://www.googleapis.com/auth/chat.messages.create"],
    get note() { return i18n.t("extensions:catalog.google_chat.note"); },
    status: "active",
  },
  {
    id: "google-tasks",
    googleAPIs: { api: "tasks.googleapis.com", mcp: "tasksmcp.googleapis.com" },
    name: "Google Tasks",
    get description() { return i18n.t("extensions:catalog.google_tasks.description"); },
    category: "google",
    upstream: "vendor", // Google publishes these servers itself (generally available)
    url: "https://tasksmcp.googleapis.com/mcp/v1self",
    docsURL: "https://developers.google.com/workspace/tasks/guides/configure-mcp-server",
    get setup() { return googleSetup(); },
    auth: "oauth",
    scopes: ["https://www.googleapis.com/auth/tasks.readonly", "https://www.googleapis.com/auth/tasks"],
    get note() { return i18n.t("extensions:catalog.google_tasks.note"); },
    status: "active",
  },
  {
    id: "github-readonly", repo: "github/github-mcp-server",
    get name() { return i18n.t("extensions:catalog.github_readonly.name"); },
    get description() { return i18n.t("extensions:catalog.github_readonly.description"); },
    category: "service",
    url: "https://api.githubcopilot.com/mcp/readonly",
    docsURL: "https://github.com/github/github-mcp-server/blob/main/docs/remote-server.md",
    upstream: "vendor",
    readOnly: true,
    get setup() {
      return [
        i18n.t("extensions:catalog.github_readonly.setup.create_pat"),
        i18n.t("extensions:catalog.github_readonly.setup.enter_token"),
        i18n.t("extensions:catalog.github_readonly.setup.verify"),
      ];
    },
    auth: "token",
    tokenHeader: "Authorization",
    tokenPrefix: "Bearer ",
    get note() { return i18n.t("extensions:catalog.github_readonly.note"); },
    status: "public-preview",
  },
  {
    id: "github", repo: "github/github-mcp-server",
    name: "GitHub",
    get description() { return i18n.t("extensions:catalog.github.description"); },
    category: "service",
    url: "https://api.githubcopilot.com/mcp/",
    docsURL: "https://github.com/github/github-mcp-server",
    upstream: "vendor",
    get setup() {
      return [
        i18n.t("extensions:catalog.github.setup.prepare_pat"),
        i18n.t("extensions:catalog.github.setup.check_scope"),
      ];
    },
    auth: "token",
    tokenHeader: "Authorization",
    tokenPrefix: "Bearer ",
    get note() { return i18n.t("extensions:catalog.github.note"); },
    status: "public-preview",
  },
  {
    id: "notion", repo: "makenotion/notion-mcp-server",
    name: "Notion",
    get description() { return i18n.t("extensions:catalog.notion.description"); },
    category: "service",
    url: "https://mcp.notion.com/mcp",
    docsURL: "https://www.notion.com/help/notion-mcp",
    upstream: "vendor",
    get setup() {
      return [
        i18n.t("extensions:catalog.notion.setup.auto_client"),
        i18n.t("extensions:catalog.notion.setup.choose_workspace"),
        i18n.t("extensions:catalog.notion.setup.check_access"),
      ];
    },
    auth: "oauth",
    dcr: true,
    get note() { return i18n.t("extensions:catalog.notion.note"); },
    status: "active",
  },
  {
    id: "robinhood",
    name: "Robinhood",
    get description() { return i18n.t("extensions:catalog.robinhood.description"); },
    category: "service",
    url: "https://agent.robinhood.com/mcp/trading",
    docsURL: "https://robinhood.com/newsroom/robinhood-is-now-open-to-agents/",
    upstream: "vendor",
    get setup() {
      return [
        i18n.t("extensions:catalog.robinhood.setup.auto_client"),
        i18n.t("extensions:catalog.robinhood.setup.sign_in"),
        i18n.t("extensions:catalog.robinhood.setup.agentic_account"),
      ];
    },
    auth: "oauth",
    dcr: true,
    oauthRedirect: "loopback",
    get note() { return i18n.t("extensions:catalog.robinhood.note"); },
    status: "active",
  },
  {
    // Home Assistant's own "Model Context Protocol Server" integration: Streamable HTTP at /api/mcp. HA signs clients in with
    // OAuth 2.0 + PKCE and OAuth Client ID Metadata Documents (no dynamic client registration), which needs a client_id URL the
    // HA host can fetch, so a Tofi on the same LAN cannot use it; HA's API also takes a long-lived access token as a Bearer
    // token, which is what this preset uses.
    id: "home-assistant", repo: "home-assistant/core",
    name: "Home Assistant (MCP)",
    get description() { return i18n.t("extensions:catalog.home_assistant.description"); },
    category: "service",
    url: "http://homeassistant.local:8123/api/mcp",
    docsURL: "https://www.home-assistant.io/integrations/mcp_server/",
    upstream: "vendor",
    lan: true,
    get setup() {
      return [
        i18n.t("extensions:catalog.home_assistant.setup.add_integration"),
        i18n.t("extensions:catalog.home_assistant.setup.create_token"),
        i18n.t("extensions:catalog.home_assistant.setup.address"),
      ];
    },
    auth: "token",
    tokenHeader: "Authorization",
    tokenPrefix: "Bearer ",
    get note() { return i18n.t("extensions:catalog.home_assistant.note"); },
    status: "active",
  },
  {
    id: "linear-readonly",
    get name() { return i18n.t("extensions:catalog.linear_readonly.name"); },
    get description() { return i18n.t("extensions:catalog.linear_readonly.description"); },
    category: "service",
    url: "https://mcp.linear.app/mcp/readonly",
    docsURL: "https://linear.app/docs/mcp",
    upstream: "vendor",
    readOnly: true,
    get setup() {
      return [
        i18n.t("extensions:catalog.linear_readonly.setup.create_key"),
        i18n.t("extensions:catalog.linear_readonly.setup.enter_token"),
        i18n.t("extensions:catalog.linear_readonly.setup.verify"),
      ];
    },
    auth: "token",
    tokenHeader: "Authorization",
    tokenPrefix: "Bearer ",
    get note() { return i18n.t("extensions:catalog.linear_readonly.note"); },
    status: "active",
  },
  {
    id: "linear",
    name: "Linear",
    get description() { return i18n.t("extensions:catalog.linear.description"); },
    category: "service",
    url: "https://mcp.linear.app/mcp",
    docsURL: "https://linear.app/docs/mcp",
    upstream: "vendor",
    get setup() {
      return [
        i18n.t("extensions:catalog.linear.setup.prepare_key"),
        i18n.t("extensions:catalog.linear.setup.check_scope"),
      ];
    },
    auth: "token",
    tokenHeader: "Authorization",
    tokenPrefix: "Bearer ",
    get note() { return i18n.t("extensions:catalog.linear.note"); },
    status: "active",
  },
  {
    id: "context7", repo: "upstash/context7",
    name: "Context7",
    get description() { return i18n.t("extensions:catalog.context7.description"); },
    category: "service",
    url: "https://mcp.context7.com/mcp",
    docsURL: "https://context7.com/docs/resources/all-clients",
    upstream: "vendor",
    get setup() {
      return [
        i18n.t("extensions:catalog.context7.setup.create_key"),
        i18n.t("extensions:catalog.context7.setup.enter_key"),
      ];
    },
    auth: "token",
    tokenHeader: "Context7-API-Key",
    get note() { return i18n.t("extensions:catalog.context7.note"); },
    status: "active",
  },
];

export const getIntegrationPreset = (id: string): IntegrationPreset | undefined =>
  integrationCatalog.find((preset) => preset.id === id);

/** Whether a saved connection address is this preset's: the same address, or a Google Workspace server on either of Google's two endpoint paths (connections saved before the presets moved to /mcp/v1self still count as added and keep their setup help). */
export const isPresetURL = (preset: IntegrationPreset, url: string): boolean => {
  if (preset.url === url) return true;
  if (preset.category !== "google") return false;
  try {
    const saved = new URL(url), own = new URL(preset.url);
    return saved.protocol === "https:" && saved.host === own.host && (saved.pathname === "/mcp/v1" || saved.pathname === "/mcp/v1self");
  } catch { return false; }
};

/** Research status only. No endpoint or installation arguments can be saved. */
export type HeldIntegration = {
  id: string;
  name: string;
  description: string;
  upstream: "vendor" | "community";
  /** Historical vendor origin does not imply ongoing provider maintenance. */
  maintenance?: "retired";
  auth: "oauth" | "integration-token" | "bot-token" | "none";
  docsURL: string;
  reason: string;
};

export const heldIntegrations: HeldIntegration[] = [
  {
    id: "notion-token", get name() { return i18n.t("extensions:held.notion_token.name"); }, get description() { return i18n.t("extensions:held.notion_token.description"); },
    upstream: "vendor", maintenance: "retired", auth: "integration-token",
    docsURL: "https://github.com/makenotion/notion-mcp-server/blob/730ae781ba28beeaf0865025a3f2ed4c25ea2387/README.md",
    get reason() { return i18n.t("extensions:held.notion_token.reason"); },
  },
  {
    id: "discord", name: "Discord", get description() { return i18n.t("extensions:held.discord.description"); },
    upstream: "community", auth: "bot-token", docsURL: "https://github.com/SaseQ/discord-mcp",
    get reason() { return i18n.t("extensions:held.discord.reason"); },
  },
  {
    id: "slack", name: "Slack", get description() { return i18n.t("extensions:held.slack.description"); },
    upstream: "vendor", auth: "oauth", docsURL: "https://docs.slack.dev/ai/slack-mcp-server/",
    get reason() { return i18n.t("extensions:held.slack.reason"); },
  },
  {
    id: "yahoo-finance", name: "Yahoo Finance", get description() { return i18n.t("extensions:held.yahoo_finance.description"); },
    upstream: "community", auth: "none", docsURL: "https://github.com/Alex2Yang97/yahoo-finance-mcp",
    get reason() { return i18n.t("extensions:held.yahoo_finance.reason"); },
  },
];

const authLabelKeys = {
  oauth: "extensions:auth.oauth",
  token: "extensions:auth.token",
  none: "extensions:auth.none",
  "integration-token": "extensions:auth.integration_token",
  "bot-token": "extensions:auth.bot_token",
} as const;

export const integrationAuthLabel = (auth: IntegrationPreset["auth"] | HeldIntegration["auth"]): string =>
  i18n.t(authLabelKeys[auth]);

export const integrationOriginLabel = (upstream: IntegrationPreset["upstream"]): string =>
  upstream === "vendor" ? i18n.t("extensions:origin.vendor") : upstream === "community" ? i18n.t("extensions:origin.community") : i18n.t("extensions:origin.preset");

export const matchesIntegration = (item: Pick<IntegrationPreset, "name" | "description">, query: string): boolean =>
  `${item.name} ${item.description}`.toLowerCase().includes(query.trim().toLowerCase());

/** Open-source repositories of the local plugins TOFI ships (owner/name, checked against what the runner image builds). */
