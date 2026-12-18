// The light menu on the left: the pages of the area you are in (Fleet or a
// module) and the administration block. On phones it is a drawer that also
// lists the areas of the dock.
import { useEffect, useRef } from "react";
import { Link, useLocation } from "react-router";
import { useTranslation } from "react-i18next";
import { Compass, PanelLeftClose, X, type LucideIcon } from "lucide-react";
import { useAuth } from "../auth";
import { useModules } from "../modules";
import { adminNav, fleetNav, type NavItem } from "../nav";
import { bestMatch, inArea } from "../moduleNav";
import { useVisibleAreas, type DockItem } from "./ModuleBar";
import { badgeText, type ShellCounts } from "./shellCounts";

type Props = {
  /** Desktop: the menu is hidden. */
  collapsed: boolean;
  onCollapse: () => void;
  /** Phones and tablets: the drawer is open. */
  mobileOpen: boolean;
  onMobileClose: () => void;
  counts: ShellCounts;
  dock: DockItem[];
};

type MenuLink = { to: string; label: string; icon?: LucideIcon; badge?: number };
type MenuGroup = { label: string; links: MenuLink[] };

/** The groups for the current page: the area's pages, then administration. */
function useMenu(counts: ShellCounts): MenuGroup[] {
  const { t } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const { pathname } = useLocation();
  const area = useVisibleAreas().find((a) => inArea(a, pathname));
  const allowed = (i: NavItem) => (!i.perm || can(i.perm)) && on(i.module) && i.phase === undefined;
  const toLink = (i: NavItem): MenuLink => ({ to: i.path, label: t(i.label), icon: i.icon, badge: i.badge === "alerts" && counts.alerts > 0 ? counts.alerts : undefined });

  const groups: MenuGroup[] = area
    ? [
        {
          label: t(`areas.${area.id}.label`),
          links: [
            { to: `/start/${area.id}`, label: t("areas.startPage"), icon: Compass },
            ...area.pages
              .filter((p) => (!p.perm || can(p.perm)) && (!p.module || on(p.module)))
              .map((p) => ({ to: p.to, label: t(p.label), badge: p.to === "/selfservice" && counts.selfservice > 0 ? counts.selfservice : undefined })),
          ],
        },
      ]
    : fleetNav.map((g) => ({ label: t(g.label), links: g.items.filter(allowed).map(toLink) }));
  groups.push({ label: t(adminNav.label), links: adminNav.items.filter(allowed).map(toLink) });
  return groups.filter((g) => g.links.length > 0);
}

function Menu({ groups, onNavigate }: { groups: MenuGroup[]; onNavigate?: () => void }) {
  const { pathname, search } = useLocation();
  const active = bestMatch(
    groups.flatMap((g) => g.links.map((l) => l.to)),
    pathname,
    search,
  );
  return (
    <>
      {groups.map((g) => (
        <div key={g.label}>
          <h2 className="mb-1.5 px-2.5 label-mono text-sidebar-fg/75">{g.label}</h2>
          <ul className="space-y-px">
            {g.links.map((l) => {
              const on = l.to === active;
              return (
                <li key={l.to}>
                  <Link
                    to={l.to}
                    onClick={onNavigate}
                    aria-current={on ? "page" : undefined}
                    className={`group flex h-9 items-center gap-2.5 rounded-lg px-2.5 text-[13.5px] outline-none transition-colors focus-visible:ring-2 focus-visible:ring-primary ${
                      on
                        ? "bg-sidebar-active font-medium text-sidebar-active-fg shadow-[0_1px_2px_rgb(11_16_32/0.06),0_0_0_1px_rgb(11_16_32/0.05)] dark:shadow-[0_0_0_1px_rgb(255_255_255/0.06)]"
                        : "text-sidebar-fg hover:bg-sidebar-active/60 hover:text-sidebar-active-fg"
                    }`}
                  >
                    <span className="grid size-[18px] shrink-0 place-items-center" aria-hidden>
                      {l.icon ? (
                        <l.icon className={`size-[17px] ${on ? "text-primary" : "opacity-75"}`} strokeWidth={1.8} />
                      ) : (
                        <span className={`size-1.5 rounded-full ${on ? "bg-primary" : "bg-current opacity-35"}`} />
                      )}
                    </span>
                    <span className="min-w-0 flex-1 truncate">{l.label}</span>
                    {l.badge ? <span className="rounded-full bg-danger/10 px-1.5 font-mono text-[11px] leading-[18px] font-semibold text-danger tabular-nums">{badgeText(l.badge)}</span> : null}
                  </Link>
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </>
  );
}

export function Sidebar({ collapsed, onCollapse, mobileOpen, onMobileClose, counts, dock }: Props) {
  const { t } = useTranslation();
  const groups = useMenu(counts);
  const location = useLocation();
  const panel = useRef<HTMLDivElement>(null);

  // The drawer closes on navigation and Escape, and takes the focus while open.
  useEffect(() => {
    if (mobileOpen) onMobileClose();
  }, [location.pathname, location.search]);
  useEffect(() => {
    if (!mobileOpen) return;
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onMobileClose();
    document.addEventListener("keydown", esc);
    panel.current?.querySelector<HTMLElement>("a,button")?.focus();
    return () => document.removeEventListener("keydown", esc);
  }, [mobileOpen]);

  return (
    <>
      {!collapsed && (
        <aside className="hidden w-60 shrink-0 flex-col border-r border-line/70 bg-sidebar lg:flex" aria-label={t("app.menu")}>
          <nav className="flex-1 space-y-6 overflow-y-auto px-3 pt-6 pb-4">
            <Menu groups={groups} />
          </nav>
          <div className="border-t border-line/70 p-3">
            <button
              type="button"
              onClick={onCollapse}
              className="flex h-8 w-full items-center gap-2.5 rounded-lg px-2.5 text-[13px] text-sidebar-fg/80 outline-none hover:bg-sidebar-active/60 hover:text-sidebar-active-fg focus-visible:ring-2 focus-visible:ring-primary"
            >
              <PanelLeftClose className="size-4" strokeWidth={1.8} />
              {t("app.collapseMenu")}
            </button>
          </div>
        </aside>
      )}

      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden" role="dialog" aria-modal="true" aria-label={t("app.menu")}>
          <button
            type="button"
            aria-label={t("app.closeMenu")}
            tabIndex={-1}
            onClick={onMobileClose}
            className="absolute inset-0 bg-ink/40 backdrop-blur-[2px] motion-safe:animate-[fade-in_150ms_ease-out]"
          />
          <div ref={panel} className="absolute inset-y-0 left-0 flex w-[300px] max-w-[85vw] flex-col bg-bg shadow-pop motion-safe:animate-[drawer-in_180ms_ease-out]">
            <div className="flex h-14 shrink-0 items-center justify-between border-b border-line px-4">
              <span className="label-mono text-muted">{t("app.menu")}</span>
              <button
                type="button"
                onClick={onMobileClose}
                aria-label={t("app.closeMenu")}
                className="grid size-9 place-items-center rounded-full text-muted outline-none hover:bg-surface-muted hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
              >
                <X className="size-4.5" />
              </button>
            </div>
            <nav className="flex-1 space-y-6 overflow-y-auto px-3 py-5">
              {/* The dock does not fit on a phone: its areas come first here. */}
              <div className="md:hidden">
                <h2 className="mb-1.5 px-2.5 label-mono text-muted">{t("areas.barLabel")}</h2>
                <div className="flex flex-wrap gap-1.5 px-1">
                  {dock.map((d) => (
                    <Link
                      key={d.id}
                      to={d.to}
                      aria-current={d.active ? "page" : undefined}
                      className={`flex h-8 items-center gap-1.5 rounded-full px-3 text-[13px] font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary ${
                        d.active ? "bg-dock-active text-dock-active-fg" : "bg-surface text-fg ring-1 ring-line"
                      }`}
                    >
                      {d.label}
                      {d.badge ? <span className="font-mono text-[11px] tabular-nums opacity-80">{badgeText(d.badge)}</span> : null}
                    </Link>
                  ))}
                </div>
              </div>
              <Menu groups={groups} />
            </nav>
          </div>
        </div>
      )}
    </>
  );
}
