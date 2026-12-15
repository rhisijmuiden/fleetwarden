// Device detail > Intune: the Intune and Autopilot record matched to this device.
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CloudOff, ExternalLink } from "lucide-react";
import { ApiError, intuneApi, type Device, type IntuneDevice } from "../../api";
import { Alert, Badge, Card, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { ComplianceBadge, intuneDeviceUrl } from "./util";

export function DeviceIntuneTab({ device }: { device: Device }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [row, setRow] = useState<IntuneDevice | null | "none">(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setRow(null);
    intuneApi
      .device(device.id)
      .then(setRow)
      .catch((e) => {
        if (e instanceof ApiError && (e.code === "not_in_intune" || e.status === 404)) setRow("none");
        else setError(errorText(e));
      });
  }, [device.id]);

  if (error) return <Alert tone="danger">{error}</Alert>;
  if (row === null) return <Spinner />;
  if (row === "none")
    return (
      <Card>
        <div className="mx-auto grid max-w-md place-items-center py-10 text-center">
          <CloudOff className="size-10 text-muted" strokeWidth={1.5} aria-hidden />
          <p className="mt-3 font-medium">{t("intune.device.notInIntune")}</p>
          <p className="mt-1 text-sm text-muted">{t("intune.device.notInIntuneText", { serial: device.serial || "–" })}</p>
          <Link to="/intune?filter=intune-only" className="mt-4 rounded-sm text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary">
            {t("intune.device.showUnlinked")}
          </Link>
        </div>
      </Card>
    );

  const lang = i18n.language;
  const when = (iso: string | null) => (iso ? `${formatDate(iso, lang)} (${timeAgo(iso, lang)})` : "");
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card
        title={t("intune.device.managed")}
        description={row.intuneId ? undefined : t("intune.device.autopilotOnly")}
        actions={
          row.intuneId && (
            <a
              href={intuneDeviceUrl(row.intuneId)}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1.5 rounded-sm text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
            >
              {t("intune.device.openInIntune")}
              <ExternalLink className="size-3.5" aria-hidden />
              <span className="sr-only">{t("intune.opensNewTab")}</span>
            </a>
          )
        }
      >
        {row.intuneId ? (
          <Facts
            rows={[
              [t("intune.cols.compliance"), <ComplianceBadge state={row.complianceState} />],
              [t("intune.cols.name"), row.deviceName],
              [t("intune.cols.user"), row.userPrincipalName],
              [t("intune.cols.lastSync"), when(row.lastSyncDateTime)],
              [t("intune.device.enrolled"), when(row.enrolledDateTime)],
              [t("intune.device.agent"), row.managementAgent],
              [t("intune.cols.os"), row.osVersion && <span className="font-mono text-xs">{row.osVersion}</span>],
              [t("intune.device.intuneId"), <Mono v={row.intuneId} />],
              [t("intune.device.entraId"), row.azureAdDeviceId && <Mono v={row.azureAdDeviceId} />],
            ]}
          />
        ) : (
          <p className="text-sm text-muted">{t("intune.device.noManagedDevice")}</p>
        )}
      </Card>
      <Card title={t("intune.device.autopilot")}>
        {row.autopilotId ? (
          <Facts
            rows={[
              [t("intune.cols.groupTag"), row.groupTag ? <Badge>{row.groupTag}</Badge> : t("intune.device.noGroupTag")],
              [t("intune.device.enrollmentState"), row.enrollmentState && t(`intune.enrollment.${row.enrollmentState}`, { defaultValue: row.enrollmentState })],
              [t("intune.cols.serial"), <Mono v={row.serial} />],
              [t("intune.cols.model"), [row.manufacturer, row.model].filter(Boolean).join(" ")],
              [t("intune.device.autopilotId"), <Mono v={row.autopilotId} />],
            ]}
          />
        ) : (
          <p className="text-sm text-muted">{t("intune.device.noAutopilot")}</p>
        )}
      </Card>
    </div>
  );
}

function Mono({ v }: { v: string }) {
  return <span className="font-mono text-xs break-all">{v}</span>;
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[minmax(110px,40%)_1fr] gap-x-4 gap-y-2.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "–"}</dd>
        </div>
      ))}
    </dl>
  );
}
