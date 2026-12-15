// Administration > Modules: switch parts of FleetWarden on or off.
import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import {
  Bot,
  Boxes,
  CheckCircle2,
  ChevronRight,
  Cloud,
  Cpu,
  Globe,
  HardDrive,
  LifeBuoy,
  Lock,
  MonitorPlay,
  Package,
  Power,
  Server,
  ShieldCheck,
  ShieldEllipsis,
  SlidersHorizontal,
  Wrench,
  type LucideIcon,
} from "lucide-react";
import { Alert, Badge, Button, Card, Modal, PageHeader, Spinner, useErrorText } from "../../components/ui";
import { integrationModules, useModules, type ModuleKey } from "../../modules";

const icons: Partial<Record<ModuleKey, LucideIcon>> = {
  "windows-update": ShieldCheck,
  "linux-updates": Server,
  software: Package,
  remote: MonitorPlay,
  manage: Wrench,
  configurations: SlidersHorizontal,
  "endpoint-management": SlidersHorizontal,
  browsers: Globe,
  drivers: Cpu,
  devicemgmt: Cpu,
  security: ShieldEllipsis,
  osdeploy: HardDrive,
  power: Power,
  assets: Boxes,
  selfservice: LifeBuoy,
  mcp: Bot,
  intune: Cloud,
};

// Where a module's start page (or main page) lives.
const links: Partial<Record<ModuleKey, string>> = {
  "windows-update": "/start/updates",
  "linux-updates": "/start/updates",
  software: "/start/software",
  remote: "/start/remote",
  manage: "/devices",
  configurations: "/start/configurations",
  drivers: "/start/drivers",
  security: "/start/security",
  power: "/start/power",
  assets: "/start/assets",
  selfservice: "/start/selfservice",
  mcp: "/admin/mcp",
  intune: "/admin/integrations/intune",
};

type Profile = "all" | "remote" | "patching" | "custom";
const profileModules: Record<Exclude<Profile, "custom">, ModuleKey[] | "all"> = {
  all: "all",
  remote: ["remote", "manage"],
  patching: ["windows-update", "linux-updates", "software", "security", "drivers", "configurations"],
};

const core = ["devices", "groups", "agents", "users", "reports", "mail", "backup", "network", "audit"] as const;

export function Modules() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const { modules, save } = useModules();
  // The change waiting for confirmation: switching modules off.
  const [pending, setPending] = useState<{ changes: Partial<Record<ModuleKey, boolean>>; off: ModuleKey[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ tone: "success" | "danger"; text: string } | null>(null);

  // Integrations (such as Intune) need their own setup, so profiles leave them as they are.
  const profiled = modules.filter((m) => !integrationModules.includes(m.key));
  const profileChanges = (p: Exclude<Profile, "custom">) => {
    const want = profileModules[p];
    return Object.fromEntries(profiled.map((m) => [m.key, want === "all" || want.includes(m.key)])) as Record<ModuleKey, boolean>;
  };
  const current: Profile = useMemo(() => {
    for (const p of ["all", "remote", "patching"] as const) {
      const want = profileModules[p];
      if (profiled.every((m) => m.enabled === (want === "all" || want.includes(m.key)))) return p;
    }
    return "custom";
  }, [modules]);

  const apply = async (changes: Partial<Record<ModuleKey, boolean>>) => {
    setBusy(true);
    setMsg(null);
    try {
      await save(changes);
      setMsg({ tone: "success", text: t("common.saved") });
      setPending(null);
    } catch (e) {
      setMsg({ tone: "danger", text: errorText(e) });
    } finally {
      setBusy(false);
    }
  };
  // Switching off asks first; switching on happens at once.
  const request = (changes: Partial<Record<ModuleKey, boolean>>) => {
    const off = modules.filter((m) => m.enabled && changes[m.key] === false).map((m) => m.key);
    if (off.length > 0) setPending({ changes, off });
    else void apply(changes);
  };

  if (modules.length === 0) return <Spinner />;
  const onCount = modules.filter((m) => m.enabled).length;

  return (
    <div className="space-y-6">
      <PageHeader title={t("modules.title")} description={t("modules.subtitle")} />
      {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}

      <Card title={t("modules.profiles.title")} description={t("modules.profiles.subtitle")}>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          {(["all", "remote", "patching", "custom"] as Profile[]).map((p) => {
            const active = current === p;
            return (
              <button
                key={p}
                type="button"
                disabled={p === "custom" || busy}
                onClick={() => p !== "custom" && request(profileChanges(p))}
                className={`rounded-lg border p-3 text-left transition-colors disabled:cursor-default ${active ? "border-primary bg-primary/5" : "border-line bg-surface hover:bg-surface-muted"}`}
              >
                <span className="flex items-center gap-2 text-sm font-medium">
                  {active ? <CheckCircle2 className="size-4 text-primary" /> : <span className="size-4 rounded-full border border-line" />}
                  {t(`modules.profiles.${p}`)}
                </span>
                <span className="mt-1 block pl-6 text-xs text-muted">{t(`modules.profiles.${p}Hint`)}</span>
              </button>
            );
          })}
        </div>
      </Card>

      <div>
        <h2 className="mb-3 text-sm font-semibold text-muted uppercase">{t("modules.count", { on: onCount, total: modules.length })}</h2>
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {modules.map((m) => {
            const Icon = icons[m.key] ?? Package;
            const link = links[m.key];
            return (
              <div
                key={m.key}
                className={`flex flex-col rounded-lg border bg-surface p-4 shadow-card ${m.enabled ? "border-line" : "border-dashed border-line"}`}
              >
                <div className="flex items-start gap-3">
                  <span className={`grid size-10 shrink-0 place-items-center rounded-lg ${m.enabled ? "bg-primary/10 text-primary" : "bg-surface-muted text-muted"}`}>
                    <Icon className="size-5" strokeWidth={1.8} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <h3 className="truncate text-sm font-semibold">{t(`modules.names.${m.key}`)}</h3>
                      {m.enabled ? <Badge tone="success">{t("modules.on")}</Badge> : <Badge>{t("modules.off")}</Badge>}
                    </div>
                    <p className="mt-1 text-xs text-muted">{t(`modules.descriptions.${m.key}`)}</p>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={m.enabled}
                    aria-label={t(`modules.names.${m.key}`)}
                    disabled={busy}
                    onClick={() => request({ [m.key]: !m.enabled })}
                    className={`relative mt-0.5 inline-flex h-5 w-9 shrink-0 rounded-full transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${m.enabled ? "bg-primary" : "bg-line"}`}
                  >
                    <span className={`absolute top-0.5 size-4 rounded-full bg-white shadow transition-transform ${m.enabled ? "translate-x-4" : "translate-x-0.5"}`} />
                  </button>
                </div>
                <div className="mt-auto flex items-center justify-between pt-3 text-xs">
                  <span className="text-muted">{m.enabled ? "" : t("modules.kept")}</span>
                  {m.enabled && link && (
                    <Link to={link} className="inline-flex items-center gap-0.5 font-medium text-primary hover:underline">
                      {t("modules.open")} <ChevronRight className="size-3.5" />
                    </Link>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      <Card title={t("modules.core.title")} description={t("modules.core.subtitle")}>
        <div className="flex flex-wrap gap-2">
          {core.map((c) => (
            <span key={c} className="inline-flex items-center gap-1.5 rounded-full bg-surface-muted px-2.5 py-1 text-xs">
              <Lock className="size-3 text-muted" /> {t(`modules.core.${c}`)}
            </span>
          ))}
        </div>
      </Card>

      <Modal
        open={!!pending}
        onClose={() => setPending(null)}
        wide
        title={t("modules.confirm.title", { count: pending?.off.length ?? 0, name: pending?.off.length === 1 ? t(`modules.names.${pending.off[0]}`) : "" })}
        footer={
          <>
            <Button variant="secondary" onClick={() => setPending(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" loading={busy} onClick={() => pending && void apply(pending.changes)}>
              {t("modules.confirm.button")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("modules.confirm.intro")}</p>
        <ul className="space-y-2 text-sm">
          {pending?.off.map((k) => (
            <li key={k} className="flex gap-2">
              <ChevronRight className="mt-0.5 size-4 shrink-0 text-muted" />
              <span>
                <span className="font-medium">{t(`modules.names.${k}`)}</span>: {t(`modules.effects.${k}`)}
              </span>
            </li>
          ))}
        </ul>
        <Alert tone="info">{t("modules.confirm.kept")}</Alert>
      </Modal>
    </div>
  );
}
