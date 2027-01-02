import { useContext } from "react";
import { Link } from "react-router";
import { UiConfigContext } from "../auth/useUiConfig";
import { useI18n } from "../i18n";
import type { Answer } from "./api";

/**
 * The device a ticket names, as it was when the ticket was filed. Its page in the inventory is
 * linked only for a reader who may open it, and never on the portal listener, which has none.
 */
export function DeviceAnswer({ device }: { device: NonNullable<Answer["object"]> }) {
  const { t } = useI18n();
  const ui = useContext(UiConfigContext);
  const link = device.openable && ui !== null && ui !== undefined && !ui.desk?.portal_only;
  return (
    <>
      <strong>{device.name}</strong>
      <dl className="facts portal-device">
        {device.model ? (
          <div>
            <dt>{t("desk.object.model")}</dt>
            <dd>{device.model}</dd>
          </div>
        ) : null}
        {device.os ? (
          <div>
            <dt>{t("desk.object.os")}</dt>
            <dd>{device.os}</dd>
          </div>
        ) : null}
        {device.serial ? (
          <div>
            <dt>{t("desk.object.serial")}</dt>
            <dd className="mono">{device.serial}</dd>
          </div>
        ) : null}
      </dl>
      {link ? <Link to={`/objects/${encodeURIComponent(device.id)}`}>{t("desk.object.open")}</Link> : null}
    </>
  );
}
