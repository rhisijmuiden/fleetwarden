// Small shared pieces for sites and satellite servers (docs/dev/sites-contract.md):
// the list of sites for selects and filters, the state dot of a satellite and
// the "Managed by" text of a device.
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { get, type DistributionState, type ManagedBy, type Site, type SiteList } from "../api";
import { useAuth } from "../auth";

// useSiteOptions loads the sites when the user may read them (settings.manage);
// null while loading or when not allowed.
export function useSiteOptions(reload = 0): Site[] | null {
  const { can } = useAuth();
  const allowed = can("settings.manage");
  const [sites, setSites] = useState<Site[] | null>(null);
  useEffect(() => {
    if (!allowed) return;
    get<SiteList>("/sites")
      .then((l) => setSites(l.sites ?? []))
      .catch(() => setSites(null));
  }, [allowed, reload]);
  return sites;
}

const dotTone: Record<DistributionState, string> = {
  online: "bg-success",
  offline: "bg-danger",
  pending: "bg-warning",
  disabled: "bg-muted/50",
};

// SatelliteDot: a coloured dot for the state of a satellite server, with the
// state in text for screen readers and as a tooltip.
export function SatelliteDot({ state }: { state: DistributionState }) {
  const { t } = useTranslation();
  const label = t(`distribution.state.${state}`);
  return (
    <span title={label} className="inline-flex">
      <span aria-hidden className={`size-2 shrink-0 rounded-full ${dotTone[state] ?? "bg-line"} ${state === "online" ? "shadow-[0_0_0_3px] shadow-success/20" : ""}`} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

// managedByText: "Management server", "Satellite sat-ams", "Gateway dmz-1" or "—".
export function useManagedByText() {
  const { t } = useTranslation();
  return (m: ManagedBy | null | undefined, online = true): string => {
    if (!m || !online) return "—";
    if (m.kind === "server") return t("sites.managedBy.server");
    if (m.kind === "satellite") return t("sites.managedBy.satellite", { name: m.name ?? "" });
    if (m.kind === "gateway") return t("sites.managedBy.gateway", { name: m.name ?? "" });
    return "—";
  };
}
