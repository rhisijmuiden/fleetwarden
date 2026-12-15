import { useCallback, useEffect, useState } from "react";
import { useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ChevronDown, ChevronUp, Disc3, HardDriveDownload, Usb, Wand2 } from "lucide-react";
import { get } from "../../api";
import { Alert, Badge, PageHeader } from "../../components/ui";
import { DeploymentsTab } from "./Deployments";
import { RegistrationsTab } from "./Registrations";
import { ProfilesTab } from "./Profiles";
import { MediaTab } from "./Media";
import { SourcesTab } from "./Sources";
import { DriversTab } from "./Drivers";
import { MigrationsTab } from "./Migrations";
import type { OSDStatus } from "./types";

type Tab = "deployments" | "migrations" | "registrations" | "profiles" | "media" | "sources" | "drivers";
const tabs: Tab[] = ["deployments", "migrations", "registrations", "profiles", "media", "sources", "drivers"];

export function OSDeploy() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const tab = (tabs.includes(params.get("tab") as Tab) ? params.get("tab") : "deployments") as Tab;
  const [status, setStatus] = useState<OSDStatus | null>(null);

  const loadStatus = useCallback(() => {
    get<OSDStatus>("/osdeploy/status")
      .then(setStatus)
      .catch(() => undefined);
  }, []);
  useEffect(() => {
    loadStatus();
    const id = setInterval(loadStatus, 10000);
    return () => clearInterval(id);
  }, [loadStatus]);

  return (
    <div className="space-y-6">
      <PageHeader title={t("osd.title")} description={t("osd.subtitle")} />
      <StatusBanner status={status} />
      <HowItWorks />
      <div className="flex gap-1 overflow-x-auto border-b border-line" role="tablist" aria-label={t("osd.title")}>
        {tabs.map((k) => (
          <button
            key={k}
            role="tab"
            aria-selected={tab === k}
            onClick={() => setParams(k === "deployments" ? {} : { tab: k })}
            className={`-mb-px inline-flex items-center gap-2 border-b-2 px-4 py-2 text-sm font-medium whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-primary ${tab === k ? "border-primary text-fg" : "border-transparent text-muted hover:text-fg"}`}
          >
            {t(`osd.tabs.${k}`)}
            {k === "deployments" && status && status.waiting > 0 && (
              <span
                className="grid h-5 min-w-5 place-items-center rounded-full bg-warning px-1.5 text-[11px] font-semibold text-white tabular-nums"
                aria-label={t("osd.waitingCount", { count: status.waiting })}
              >
                {status.waiting}
              </span>
            )}
          </button>
        ))}
      </div>
      <div role="tabpanel">
        {tab === "deployments" && <DeploymentsTab onChange={loadStatus} />}
        {tab === "migrations" && <MigrationsTab />}
        {tab === "registrations" && <RegistrationsTab />}
        {tab === "profiles" && <ProfilesTab />}
        {tab === "media" && <MediaTab serverUrl={status?.serverUrl ?? ""} />}
        {tab === "sources" && <SourcesTab />}
        {tab === "drivers" && <DriversTab />}
      </div>
    </div>
  );
}

function StatusBanner({ status }: { status: OSDStatus | null }) {
  const { t } = useTranslation();
  if (!status) return null;
  const missing = status.missingTools ?? [];
  return (
    <>
      {missing.length > 0 && (
        <Alert tone="warning" title={t("osd.status.missingTitle")}>
          <p>{t("osd.status.missingText", { tools: missing.join(", ") })}</p>
          <code className="mt-2 block w-fit rounded-md bg-surface-muted px-2.5 py-1.5 font-mono text-xs">apt install wimtools xorriso 7zip cabextract</code>
        </Alert>
      )}
      {!status.clientAvailable && (
        <Alert tone="danger" title={t("osd.status.noClientTitle")}>
          {t("osd.status.noClientText")}
        </Alert>
      )}
    </>
  );
}

const howKey = "fw.osd.howto";

function HowItWorks() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(howKey) !== "closed";
    } catch {
      return true;
    }
  });
  const toggle = () => {
    setOpen((o) => {
      try {
        localStorage.setItem(howKey, o ? "closed" : "open");
      } catch {
        /* storage unavailable */
      }
      return !o;
    });
  };
  const items = [
    { icon: Disc3, key: "upload" },
    { icon: Wand2, key: "prepare" },
    { icon: Usb, key: "boot" },
  ];
  return (
    <section className="rounded-lg border border-line bg-surface shadow-card">
      <button
        type="button"
        onClick={toggle}
        aria-expanded={open}
        className="flex w-full items-center gap-3 rounded-lg px-5 py-3 text-left outline-none focus-visible:ring-2 focus-visible:ring-primary"
      >
        <HardDriveDownload className="size-4 text-primary" />
        <span className="flex-1 text-sm font-semibold">{t("osd.how.title")}</span>
        {open ? <ChevronUp className="size-4 text-muted" /> : <ChevronDown className="size-4 text-muted" />}
      </button>
      {open && (
        <ol className="grid gap-px overflow-hidden rounded-b-lg border-t border-line bg-line md:grid-cols-3">
          {items.map(({ icon: Icon, key }, i) => (
            <li key={key} className="flex gap-3 bg-surface px-5 py-4">
              <span className="grid size-8 shrink-0 place-items-center rounded-full bg-primary/10 text-primary">
                <Icon className="size-4" />
              </span>
              <div className="min-w-0">
                <p className="text-sm font-medium">
                  <Badge tone="primary">{i + 1}</Badge> <span className="ml-1">{t(`osd.how.${key}Title`)}</span>
                </p>
                <p className="mt-1 text-xs leading-relaxed text-muted">{t(`osd.how.${key}Text`)}</p>
              </div>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
