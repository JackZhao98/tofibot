import { useTranslation } from "../i18n";
import { Badge } from "../ds/Badge/Badge";

/**
 * Under the partial reply of a run the person stopped: a neutral STOPPED stamp (Stop is a choice, not a failure) and one
 * line saying what was kept. The words say only what holds: the text written so far is the message above.
 */
export function StoppedNote() {
  const { t } = useTranslation("chat");
  return <div className="stopped-note"><Badge tone="neutral" icon="stop">{t("queued.stopped")}</Badge><span>{t("queued.partial_kept")}</span></div>;
}
