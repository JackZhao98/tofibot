/**
 * Microsoft 365 (Work IQ), as the Connections page knows it: the tenant whose
 * Microsoft Entra directory signs the person in, and the authorization-server
 * metadata address that tenant publishes.
 *
 * Microsoft's official Work IQ MCP server is a work-or-school service: the
 * tenant must be enabled for Work IQ, an administrator consents to the
 * delegated WorkIQAgent.Ask permission, and use is billed to the tenant in
 * Copilot Credits. It does not sign in personal Microsoft accounts
 * (Outlook.com / personal OneDrive); those reach Microsoft Graph instead,
 * which is an API, not an MCP server. See the manual page
 * connections/microsoft.
 */

/** A tenant is its Directory (tenant) ID (a GUID) or a verified domain of the tenant, e.g. contoso.com. The shared endpoints (common, organizations, consumers) are refused: Work IQ tokens must come from the user's own tenant, and a personal account has no tenant to enable. */
const TENANT_ID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;
const TENANT_DOMAIN = /^(?=.{4,253}$)([a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}$/;

export function isMicrosoftTenant(value: string): boolean {
  const tenant = value.trim();
  return TENANT_ID.test(tenant) || TENANT_DOMAIN.test(tenant);
}

/** The tenant's OpenID Connect discovery document; Entra publishes no RFC 8414 metadata. "" for a value that is not a tenant. */
export function microsoftMetadataURL(tenant: string): string {
  const value = tenant.trim();
  if (!isMicrosoftTenant(value)) return "";
  return `https://login.microsoftonline.com/${encodeURIComponent(value)}/v2.0/.well-known/openid-configuration`;
}

/** The tenant a saved metadata address belongs to, for editing a saved connection; "" when it is not Entra's. */
export function microsoftTenantFromMetadataURL(value: string | undefined): string {
  try {
    const url = new URL(value ?? "");
    if (url.protocol !== "https:" || url.hostname !== "login.microsoftonline.com") return "";
    const match = /^\/([^/]+)\/v2\.0\/\.well-known\/openid-configuration$/.exec(url.pathname);
    const tenant = match ? decodeURIComponent(match[1]) : "";
    return isMicrosoftTenant(tenant) ? tenant : "";
  } catch { return ""; }
}
