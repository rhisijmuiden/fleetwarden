// Small shared pieces for sites and satellite servers (docs/dev/sites-contract.md):
// the list of sites for selects and filters, the state dot of a satellite and
// the "Managed by" text of a device.
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { get, type DistributionState, type ManagedBy, type SiteSummary, type SiteSummaryList } from "../api";
import { useAuth } from "../auth";

// The site list is shared: the device list filter, the satellite server dialog
// and the Sites page use one GET /sites (contract: devices.view) instead of
// each fetching it again. Only ids and names are read from it here, which do
// not depend on the user's scope; users without settings.manage get no more
// than ids, names and device counts.
const sitesFresh = 30_000;
let sitesCache: { at: number; sites: SiteSummary[] } | null = null;
let sitesLoading: Promise<SiteSummary[]> | null = null;

function loadSites(): Promise<SiteSummary[]> {
  if (sitesCache && Date.now() - sitesCache.at < sitesFresh) return Promise.resolve(sitesCache.sites);
  sitesLoading ??= get<SiteSummaryList>("/sites")
    .then((l) => {
      primeSites(l);
      return l.sites ?? [];
    })
    .finally(() => {
      sitesLoading = null;
    });
  return sitesLoading;
}

// primeSites hands a freshly loaded list to the other users of the site list.
export function primeSites(l: SiteSummaryList) {
  sitesCache = { at: Date.now(), sites: l.sites ?? [] };
}

// useSiteOptions loads the sites when the user may read them (devices.view);
// null while loading or when not allowed. A change of reload asks again (a
// recent list is reused).
export function useSiteOptions(reload = 0): SiteSummary[] | null {
  const { can } = useAuth();
  const allowed = can("devices.view");
  const [sites, setSites] = useState<SiteSummary[] | null>(() => (allowed && sitesCache ? sitesCache.sites : null));
  useEffect(() => {
    if (!allowed) return;
    let live = true;
    loadSites()
      .then((s) => live && setSites(s))
      .catch(() => live && setSites(null));
    return () => {
      live = false;
    };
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
