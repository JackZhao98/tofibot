import type { ReactNode } from "react";
import { useTranslation } from "./i18n";
import { Button } from "./ds/Button/Button";
import { Disclosure } from "./InteractionPrimitives";

/** Versions live only while this settings cover is open. Restoring always creates an editable draft. */
export function SettingsHistory<T>({ versions, preview, restore, disabled }: {
  versions: readonly T[];
  preview: (value: T) => ReactNode;
  restore: (value: T) => void;
  disabled: boolean;
}) {
  const { t } = useTranslation("chat");
  if (!versions.length) return null;
  return <Disclosure title={t("botSettings.edit_history")}>
    {versions.map((version, i) => <div className="bs-version" key={i}>
      <div className="bs-preview">{preview(version)}</div>
      <Button size="sm" disabled={disabled} onClick={() => restore(version)}>{t("botSettings.restore_draft")}</Button>
    </div>)}
  </Disclosure>;
}
