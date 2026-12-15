// Shared bits of the Microsoft Intune integration (module "intune").
import { useTranslation } from "react-i18next";
import { Plane } from "lucide-react";
import { Badge } from "../../components/ui";
import type { DeviceIntuneSummary, IntuneSettings } from "../../api";

export const intuneGuideUrl = (lang: string) => `https://github.com/rhisijmuiden/fleetwarden/blob/test/docs/${lang === "nl" ? "intune.nl.md" : "intune.md"}`;

/** The device page in the Intune admin center. */
export const intuneDeviceUrl = (intuneId: string) => `https://intune.microsoft.com/#view/Microsoft_Intune_Devices/DeviceSettingsMenuBlade/~/overview/mdmDeviceId/${encodeURIComponent(intuneId)}`;

/** Whether the integration has what it needs to sync. */
export function intuneConfigured(s: IntuneSettings): boolean {
  const credential = s.authMethod === "certificate" ? s.certificateSet : s.clientSecretSet;
  return s.enabled && !!s.tenantId && !!s.clientId && credential;
}

export type IntuneState = "off" | "incomplete" | "error" | "warning" | "waiting" | "ok";

/** The state of the integration. A sync error after an earlier successful sync is a warning:
 * the sync can partly work (for example when only the Autopilot permission is missing). */
export function intuneState(s: IntuneSettings): IntuneState {
  if (!s.enabled) return "off";
  if (!intuneConfigured(s)) return "incomplete";
  if (s.lastSyncError) return s.lastSync ? "warning" : "error";
  return s.lastSync ? "ok" : "waiting";
}

export const intuneStateTone = { off: "neutral", incomplete: "warning", error: "danger", warning: "warning", waiting: "primary", ok: "success" } as const;

const complianceTone: Record<string, "success" | "danger" | "warning" | "neutral"> = {
  compliant: "success",
  noncompliant: "danger",
  conflict: "danger",
  error: "danger",
  inGracePeriod: "warning",
};

export function ComplianceBadge({ state }: { state: string }) {
  const { t } = useTranslation();
  if (!state) return <span className="text-muted">–</span>;
  return <Badge tone={complianceTone[state] ?? "neutral"}>{t(`intune.compliance.${state}`, { defaultValue: state })}</Badge>;
}

/** Small Autopilot mark with an accessible name. */
export function AutopilotMark({ groupTag }: { groupTag?: string }) {
  const { t } = useTranslation();
  const label = groupTag ? t("intune.autopilotWithTag", { tag: groupTag }) : t("intune.autopilot");
  return (
    <span title={label} className="inline-flex size-6 shrink-0 items-center justify-center rounded-sm bg-info/10 text-info">
      <Plane className="size-3.5" strokeWidth={2} aria-hidden />
      <span className="sr-only">{label}</span>
    </span>
  );
}

/** Small "MDM" mark: the agent reports an MDM enrollment on the PC (part 3). */
export function MdmMark() {
  const { t } = useTranslation();
  return (
    <span title={t("intune.mdm.enrolledMark")} className="inline-flex h-6 shrink-0 items-center rounded-sm bg-success/10 px-1.5 text-[11px] font-semibold tracking-wide text-success">
      <span aria-hidden>MDM</span>
      <span className="sr-only">{t("intune.mdm.enrolledMark")}</span>
    </span>
  );
}

/** The Intune column of the device list: enrolment and compliance, plus the MDM and Autopilot marks. */
export function IntuneCell({ intune }: { intune?: DeviceIntuneSummary }) {
  const { t } = useTranslation();
  if (!intune) return <span className="text-muted">–</span>;
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
      {intune.enrolled ? (
        intune.complianceState && intune.complianceState !== "unknown" ? (
          <ComplianceBadge state={intune.complianceState} />
        ) : (
          <Badge tone="primary">{t("intune.enrolled")}</Badge>
        )
      ) : intune.mdmEnrolled ? (
        <span title={t("intune.mdm.waitingSync")}>
          <Badge tone="success">{t("intune.mdm.enrolledMark")}</Badge>
        </span>
      ) : (
        <Badge>{t("intune.notEnrolled")}</Badge>
      )}
      {intune.mdmEnrolled && intune.enrolled && <MdmMark />}
      {intune.autopilot && <AutopilotMark groupTag={intune.groupTag} />}
    </span>
  );
}
