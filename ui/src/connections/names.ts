import { integrationCatalog, isPresetURL, type IntegrationPreset } from "../integrationCatalog";
import { localPluginId, type MCP } from "./shared";

/** The catalog entry a saved connection came from, by address; a LAN service's address is the person's own, so it is found by the preset's name too. */
export const presetFor = (server: MCP): IntegrationPreset | undefined => integrationCatalog.find(item => isPresetURL(item, server.url) || (item.lan && item.id === server.name));

/** The name a person sees: a catalog name, else the local plugin's id or what they called it. */
export function displayName(server: MCP, preset: IntegrationPreset | undefined = presetFor(server)) {
  if (preset) return preset.name;
  return localPluginId(server.name) || server.name;
}

/** The mark name for a connection: the display name. */
export const markName = (_server: MCP, display: string) => display;
