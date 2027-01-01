import { Disclosure } from "../InteractionPrimitives";
import { IntegrationTile } from "../IntegrationBrowser";
import { googlePersonalModeURL, integrationCatalog, isPresetURL, type IntegrationPreset } from "../integrationCatalog";
import { useTranslation } from "../i18n";
import { useRepoStars } from "./repoStars";

/**
 * Google's official Workspace MCP servers, the Google step's whole content: one connection per product.
 * A personal account needs only Personal mode onboarding: its own project and OAuth client, no app verification.
 */
export function GoogleWorkspace({ servers, onSelect, defaultOpen = true }: { servers: { url: string }[]; onSelect: (preset: IntegrationPreset) => void; defaultOpen?: boolean }) {
  const { t } = useTranslation("extensions");
  const presets = integrationCatalog.filter(item => item.category === "google");
  const stars = useRepoStars(presets.map(item => item.repo ?? ""));
  return <div className="connect-workspace" data-section="workspace">
    <Disclosure title={t("google.workspace.title")} defaultOpen={defaultOpen}>
      <p className="integration-catalog-note">{t("google.workspace.note")} <a href={googlePersonalModeURL} target="_blank" rel="noopener noreferrer">{t("google.personal_mode")}</a></p>
      <div className="integration-grid">{presets.map(item => <IntegrationTile key={item.id} item={item} installed={servers.some(server => isPresetURL(item, server.url))} stars={stars} onSelect={onSelect} />)}</div>
    </Disclosure>
  </div>;
}
