// Tips at the top of each module page and the main pages of the left menu:
// what to check when something does not show up, and how the parts fit
// together. Texts are under "tips.<id>" in the translations. Each panel can
// be folded; that choice is remembered per panel in this browser.
import { useState } from "react";
import { useLocation } from "react-router";
import { useTranslation } from "react-i18next";
import { ChevronDown, Lightbulb } from "lucide-react";
import { areaPaths, areas } from "../moduleNav";

// Pages of the left menu with tips of their own (exact paths).
const menuTips: Record<string, string> = {
  "/devices": "devices",
  "/groups": "groups",
  "/reports": "reports",
  "/alerts": "alerts",
  "/admin/backup": "backup",
  "/admin/mail": "mail",
  "/admin/agent-updates": "agentUpdates",
  "/admin/appliance": "appliance",
};

// Module pages that are not in the area paths of the module bar.
const prefixTips: Record<string, string> = { "/browsers": "browsers" };

export function tipsFor(path: string): string | null {
  if (menuTips[path]) return menuTips[path];
  for (const [p, id] of Object.entries(prefixTips)) if (path === p || path.startsWith(p + "/")) return id;
  if (path.startsWith("/start/")) return null; // the start page explains the module itself
  for (const a of areas) {
    if (areaPaths(a).some((p) => !p.startsWith("/start/") && (path === p || path.startsWith(p + "/")))) return a.id;
  }
  return null;
}

const storageKey = (id: string) => `fw.tips.${id}`;

export function PageTips() {
  const { pathname } = useLocation();
  const id = tipsFor(pathname);
  return id ? <TipsPanel key={id} id={id} /> : null;
}

function TipsPanel({ id }: { id: string }) {
  const { t, i18n } = useTranslation();
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(storageKey(id)) !== "closed";
    } catch {
      return true;
    }
  });
  if (!i18n.exists(`tips.${id}.items`)) return null;
  const items = t(`tips.${id}.items`, { returnObjects: true }) as string[];
  if (!Array.isArray(items) || items.length === 0) return null;
  const toggle = () => {
    const next = !open;
    setOpen(next);
    try {
      localStorage.setItem(storageKey(id), next ? "open" : "closed");
    } catch {
      /* private mode */
    }
  };
  return (
    <section className="mb-6 rounded-lg border border-primary/20 bg-gradient-to-r from-primary/[0.06] to-transparent">
      <button type="button" onClick={toggle} aria-expanded={open} className="flex w-full items-center gap-2 px-4 py-2.5 text-left text-sm">
        <span className="inline-flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
          <Lightbulb className="size-3.5" />
        </span>
        <span className="font-medium">{t(`tips.${id}.title`)}</span>
        {!open && <span className="text-xs text-muted">{t("tips.count", { count: items.length })}</span>}
        <ChevronDown className={`ml-auto size-4 text-muted transition-transform ${open ? "rotate-180" : ""}`} />
      </button>
      {open && (
        <ul className="grid gap-x-8 gap-y-2 px-4 pb-4 text-sm text-fg/85 md:grid-cols-2 2xl:grid-cols-3">
          {items.map((tip, i) => (
            <li key={i} className="flex gap-2">
              <span className="mt-2 size-1.5 shrink-0 rounded-full bg-primary/60" aria-hidden />
              <span>{tip}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
