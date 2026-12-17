// "Seeing few updates?" on the Updates overview: the usual reasons, each
// checked against the fleet, with a link to where it is fixed.
import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CircleAlert, CircleCheck, Info, Stethoscope } from "lucide-react";
import { get, type AutoApproval, type PatchDeviceRow, type PatchStats } from "../../api";
import { Card } from "../../components/ui";
import { useModules } from "../../modules";

type Check = { key: string; ok: boolean | null; text: string; to?: string; action?: string };

export function FewUpdatesCheck({ stats, policies }: { stats: PatchStats; policies: number }) {
  const { t } = useTranslation();
  const { on } = useModules();
  const [rows, setRows] = useState<PatchDeviceRow[] | null>(null);
  const [auto, setAuto] = useState<AutoApproval | null>(null);
  useEffect(() => {
    get<PatchDeviceRow[]>("/patches/devices")
      .then(setRows)
      .catch(() => setRows([]));
    get<AutoApproval>("/patches/auto-approval")
      .then(setAuto)
      .catch(() => setAuto(null));
  }, []);

  const notScanned = Math.max(stats.devices - stats.scanned, 0);
  const noPolicy = Math.max(stats.devices - stats.managed, 0);
  const wsus = rows?.filter((r) => r.conflicts.includes("wsus")).length ?? 0;
  const deferral = rows?.filter((r) => r.conflicts.includes("deferral") || r.conflicts.includes("intune")).length ?? 0;
  const checks: Check[] = [
    notScanned > 0
      ? { key: "scanned", ok: false, text: t("fewUpdates.notScanned", { count: notScanned }), to: "/devices", action: t("fewUpdates.openDevices") }
      : { key: "scanned", ok: true, text: t("fewUpdates.allScanned") },
    stats.scanErrors > 0
      ? { key: "errors", ok: false, text: t("fewUpdates.scanErrors", { count: stats.scanErrors }), to: "/patches?tab=devices", action: t("fewUpdates.openUpdateDevices") }
      : { key: "errors", ok: true, text: t("fewUpdates.noScanErrors") },
    noPolicy > 0 || policies === 0
      ? { key: "policy", ok: false, text: t("fewUpdates.noPolicy", { count: noPolicy }), to: "/patches?tab=policies", action: t("fewUpdates.openPolicies") }
      : { key: "policy", ok: true, text: t("fewUpdates.allPolicy") },
  ];
  if (on("windows-update") && rows) {
    checks.push(
      wsus + deferral > 0
        ? { key: "conflicts", ok: false, text: t("fewUpdates.conflicts", { count: wsus + deferral }), to: "/patches?tab=settings", action: t("fewUpdates.openTakeover") }
        : { key: "conflicts", ok: true, text: t("fewUpdates.noConflicts") },
    );
  }
  if (auto) {
    checks.push(
      auto.settings.catchUp
        ? { key: "catchUp", ok: true, text: t("fewUpdates.catchUpOn") }
        : { key: "catchUp", ok: false, text: t("fewUpdates.catchUpOff"), to: "/patches?tab=autoApproval", action: t("fewUpdates.openAutoApproval") },
    );
  }
  checks.push({ key: "approval", ok: null, text: t("fewUpdates.approvalDelay"), to: "/patches?tab=updates", action: t("fewUpdates.openUpdates") });
  const problems = checks.filter((c) => c.ok === false).length;

  return (
    <Card
      title={
        <span className="inline-flex items-center gap-2">
          <Stethoscope className="size-4 text-primary" />
          {t("fewUpdates.title")}
        </span>
      }
      description={problems ? t("fewUpdates.problems", { count: problems }) : t("fewUpdates.allGood")}
    >
      <ul className="grid gap-x-8 gap-y-3 lg:grid-cols-2">
        {checks.map((c) => (
          <li key={c.key} className="flex gap-2.5 text-sm">
            {c.ok === true ? (
              <CircleCheck className="mt-0.5 size-4 shrink-0 text-success" />
            ) : c.ok === false ? (
              <CircleAlert className="mt-0.5 size-4 shrink-0 text-warning" />
            ) : (
              <Info className="mt-0.5 size-4 shrink-0 text-primary" />
            )}
            <span>
              {c.text}
              {c.to && c.ok !== true && (
                <>
                  {" "}
                  <Link to={c.to} className="font-medium whitespace-nowrap text-primary hover:underline">
                    {c.action}
                  </Link>
                </>
              )}
            </span>
          </li>
        ))}
      </ul>
    </Card>
  );
}
