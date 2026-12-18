// The dock in the top bar: the main navigation. Fleet first, then one item per
// module area that is on. An item opens its area; the pages of the area show in
// the menu on the left. Items that do not fit go under "More".
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router";
import { useTranslation } from "react-i18next";
import { ChevronDown, LayoutDashboard, Settings2, type LucideIcon } from "lucide-react";
import { useAuth } from "../auth";
import { useModules } from "../modules";
import { areas, inArea, type Area } from "../moduleNav";
import { isFleetPath } from "../nav";
import { badgeText, type ShellCounts } from "./shellCounts";

export function useVisibleAreas(): Area[] {
  const { can } = useAuth();
  const { on } = useModules();
  return areas.filter((a) => can(a.perm) && on(a.modules));
}

export type DockItem = { id: string; label: string; to: string; icon: LucideIcon; active: boolean; badge?: number; dot?: boolean };

/** The dock items for the current page: Fleet and the visible module areas. */
export function useDockItems(counts: ShellCounts): DockItem[] {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const visible = useVisibleAreas();
  return [
    { id: "fleet", label: t("nav.fleet"), to: "/", icon: LayoutDashboard, active: isFleetPath(pathname), dot: counts.alerts > 0 },
    ...visible.map((a) => ({
      id: a.id,
      label: t(`areas.${a.id}.label`),
      to: `/start/${a.id}`,
      icon: a.icon,
      active: inArea(a, pathname),
      badge: a.id === "selfservice" && counts.selfservice > 0 ? counts.selfservice : undefined,
    })),
  ];
}

const pill =
  "relative flex h-8 shrink-0 items-center gap-1.5 rounded-full px-3.5 text-[13px] font-medium whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-1 focus-visible:ring-offset-dock";

function Badge({ n, onDark }: { n: number; onDark: boolean }) {
  return (
    <span className={`rounded-full px-1.5 font-mono text-[10.5px] leading-4 font-semibold tabular-nums ${onDark ? "bg-dock-active-fg text-dock-active" : "bg-primary text-primary-contrast"}`}>
      {badgeText(n)}
    </span>
  );
}

function PillContent({ item }: { item: DockItem }) {
  return (
    <>
      {item.label}
      {item.badge ? <Badge n={item.badge} onDark={item.active} /> : null}
      {item.dot && <span className="size-1.5 rounded-full bg-herd-vulnerable" aria-hidden />}
    </>
  );
}

export function ModuleBar({ counts }: { counts: ShellCounts }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const location = useLocation();
  const items = useDockItems(counts);
  const [open, setOpen] = useState(false);
  const [fit, setFit] = useState(items.length);
  const wrap = useRef<HTMLElement>(null);
  const measure = useRef<HTMLDivElement>(null);
  const moreRef = useRef<HTMLDivElement>(null);

  // Close on navigation, outside click and Escape.
  useEffect(() => setOpen(false), [location.pathname, location.search]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!moreRef.current?.contains(e.target as Node)) setOpen(false);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  // Show as many items as fit; the rest go under "More".
  const labels = items.map((i) => i.label + (i.badge ?? "")).join("|");
  useLayoutEffect(() => {
    const el = wrap.current;
    const m = measure.current;
    if (!el || !m) return;
    const calc = () => {
      const widths = Array.from(m.children).map((c) => (c as HTMLElement).offsetWidth + 2);
      const avail = el.clientWidth - 10; // the dock's own padding and ring
      const moreWidth = 96;
      let used = 0;
      let n = 0;
      for (const w of widths) {
        const last = n === widths.length - 1;
        if (used + w > avail - (last ? 0 : moreWidth)) break;
        used += w;
        n++;
      }
      setFit(n);
    };
    calc();
    const ro = new ResizeObserver(calc);
    ro.observe(el);
    return () => ro.disconnect();
  }, [labels]);

  // The active item never hides under More: it swaps with the last visible one.
  let shown = items.slice(0, fit);
  let more = items.slice(fit);
  const activeHidden = more.find((i) => i.active);
  if (activeHidden && shown.length > 0) {
    const last = shown[shown.length - 1];
    shown = [...shown.slice(0, -1), activeHidden];
    more = [last, ...more.filter((i) => i !== activeHidden)];
  }

  return (
    <nav ref={wrap} aria-label={t("areas.barLabel")} className="relative flex min-w-0 flex-1 justify-center">
      {/* Hidden copy to measure the items, clipped so it never widens the page. */}
      <div aria-hidden className="pointer-events-none invisible absolute inset-0 overflow-hidden">
        <div ref={measure} className="absolute flex w-max">
          {items.map((i) => (
            <span key={i.id} className={pill}>
              <PillContent item={i} />
            </span>
          ))}
        </div>
      </div>
      <div className="flex max-w-full items-center gap-0.5 rounded-full bg-dock p-1 shadow-dock ring-1 ring-line">
        {shown.map((i) => (
          <Link
            key={i.id}
            to={i.to}
            aria-current={i.active ? "page" : undefined}
            title={i.dot ? t("nav.alertsOpen", { count: counts.alerts }) : undefined}
            className={`${pill} ${i.active ? "bg-dock-active text-dock-active-fg shadow-sm" : "text-topbar-fg hover:bg-topbar-active hover:text-fg"}`}
          >
            <PillContent item={i} />
          </Link>
        ))}
        {more.length > 0 && (
          <div className="relative" ref={moreRef}>
            <button
              type="button"
              aria-expanded={open}
              aria-haspopup="menu"
              onClick={() => setOpen((o) => !o)}
              className={`${pill} text-topbar-fg hover:bg-topbar-active hover:text-fg ${open ? "bg-topbar-active" : ""}`}
            >
              {t("areas.more")}
              <ChevronDown className={`size-3.5 transition-transform ${open ? "rotate-180" : ""}`} />
            </button>
            {open && (
              <div role="menu" className="absolute top-full right-0 z-40 mt-2 w-64 rounded-xl border border-line bg-surface p-1.5 shadow-pop">
                {more.map((i) => (
                  <Link
                    key={i.id}
                    to={i.to}
                    role="menuitem"
                    className="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm hover:bg-surface-muted focus-visible:bg-surface-muted focus-visible:outline-none"
                  >
                    <i.icon className="size-4 text-muted" strokeWidth={1.8} />
                    <span className="flex-1">{i.label}</span>
                    {i.badge ? <Badge n={i.badge} onDark={false} /> : null}
                  </Link>
                ))}
                {can("settings.manage") && (
                  <Link
                    to="/admin/modules"
                    role="menuitem"
                    className="mt-1 flex items-center gap-2 border-t border-line px-3 pt-2.5 pb-1.5 text-xs text-muted hover:text-fg focus-visible:text-fg focus-visible:outline-none"
                  >
                    <Settings2 className="size-3.5" />
                    {t("areas.manageModules")}
                  </Link>
                )}
              </div>
            )}
          </div>
        )}
      </div>
    </nav>
  );
}
