// The module bar in the top bar: one tab per module area that is on. A tab
// opens a menu with the module's start page and its pages.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router";
import { useTranslation } from "react-i18next";
import { ChevronDown, Compass, MoreHorizontal, Settings2 } from "lucide-react";
import { useAuth } from "../auth";
import { useModules } from "../modules";
import { areaPaths, areas, type Area, type AreaLink } from "../moduleNav";

export function useVisibleAreas(): Area[] {
  const { can } = useAuth();
  const { on } = useModules();
  return areas.filter((a) => can(a.perm) && on(a.modules));
}

function isActive(a: Area, path: string) {
  return areaPaths(a).some((p) => path === p || path.startsWith(p + "/"));
}

export function ModuleBar() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const location = useLocation();
  const visible = useVisibleAreas();
  const [open, setOpen] = useState<string | null>(null);
  const [fit, setFit] = useState(visible.length);
  const wrap = useRef<HTMLDivElement>(null);
  const measure = useRef<HTMLDivElement>(null);

  // Close on navigation, outside click and Escape.
  useEffect(() => setOpen(null), [location.pathname, location.search]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(null);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(null);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  // Show as many tabs as fit; the rest go under "More".
  useLayoutEffect(() => {
    const el = wrap.current;
    const m = measure.current;
    if (!el || !m) return;
    const calc = () => {
      const widths = Array.from(m.children).map((c) => (c as HTMLElement).offsetWidth + 4);
      const avail = el.clientWidth;
      let used = 0;
      let n = 0;
      for (const w of widths) {
        if (used + w > avail - (n < widths.length - 1 ? 96 : 0)) break;
        used += w;
        n++;
      }
      setFit(n === widths.length ? n : Math.max(0, n));
    };
    calc();
    const ro = new ResizeObserver(calc);
    ro.observe(el);
    return () => ro.disconnect();
  }, [visible.length, t]);

  if (visible.length === 0) return <div className="flex-1" />;
  const shown = visible.slice(0, fit);
  const more = visible.slice(fit);
  const tabBase =
    "relative flex h-16 items-center gap-2 px-3 text-sm font-medium whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-inset";

  return (
    <nav ref={wrap} aria-label={t("areas.barLabel")} className="relative flex min-w-0 flex-1 items-stretch">
      {/* Hidden copy to measure the tabs, clipped so it never widens the page. */}
      <div aria-hidden className="pointer-events-none invisible absolute inset-0 overflow-hidden">
        <div ref={measure} className="absolute flex w-max">
          {visible.map((a) => (
            <span key={a.id} className={tabBase}>
              <a.icon className="size-4" />
              {t(`areas.${a.id}.label`)}
              <ChevronDown className="size-3.5" />
            </span>
          ))}
        </div>
      </div>
      {shown.map((a) => {
        const active = isActive(a, location.pathname);
        return (
          <div key={a.id} className="relative">
            <button
              type="button"
              aria-expanded={open === a.id}
              aria-haspopup="menu"
              onClick={() => setOpen((o) => (o === a.id ? null : a.id))}
              className={`${tabBase} ${active ? "text-topbar-fg" : "text-topbar-fg/70 hover:bg-topbar-active hover:text-topbar-fg"} ${open === a.id ? "bg-topbar-active" : ""}`}
            >
              <a.icon className="size-4" style={{ color: active ? `var(--fw-module-${a.tint}, var(--fw-primary))` : undefined }} strokeWidth={1.9} />
              {t(`areas.${a.id}.label`)}
              <ChevronDown className={`size-3.5 transition-transform ${open === a.id ? "rotate-180" : ""}`} />
              {active && <span className="absolute inset-x-3 bottom-0 h-0.5 rounded-full bg-topbar-indicator" />}
            </button>
            {open === a.id && <AreaMenu area={a} onClose={() => setOpen(null)} canSee={(p: AreaLink) => (!p.perm || can(p.perm)) && (!p.module || on(p.module))} />}
          </div>
        );
      })}
      {more.length > 0 && (
        <div className="relative">
          <button
            type="button"
            aria-expanded={open === "__more"}
            onClick={() => setOpen((o) => (o === "__more" ? null : "__more"))}
            className={`${tabBase} text-topbar-fg/70 hover:bg-topbar-active hover:text-topbar-fg`}
          >
            <MoreHorizontal className="size-4" />
            {t("areas.more")}
          </button>
          {open === "__more" && (
            <div role="menu" className="absolute top-full left-0 z-40 mt-1 w-64 rounded-lg border border-line bg-surface p-1.5 shadow-xl">
              {more.map((a) => (
                <Link key={a.id} to={`/start/${a.id}`} role="menuitem" className="flex items-center gap-2.5 rounded-md px-3 py-2 text-sm hover:bg-surface-muted">
                  <a.icon className="size-4" style={{ color: `var(--fw-module-${a.tint}, var(--fw-primary))` }} />
                  {t(`areas.${a.id}.label`)}
                </Link>
              ))}
            </div>
          )}
        </div>
      )}
    </nav>
  );
}

function AreaMenu({ area, onClose, canSee }: { area: Area; onClose: () => void; canSee: (p: AreaLink) => boolean }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const location = useLocation();
  const here = location.pathname + location.search;
  return (
    <div role="menu" className="absolute top-full left-0 z-40 mt-1 w-80 overflow-hidden rounded-lg border border-line bg-surface shadow-xl">
      <Link
        to={`/start/${area.id}`}
        role="menuitem"
        onClick={onClose}
        className="flex gap-3 border-b border-line bg-surface-muted/60 px-4 py-3 hover:bg-surface-muted"
      >
        <span
          className="grid size-9 shrink-0 place-items-center rounded-lg text-white"
          style={{ background: `var(--fw-module-${area.tint}, var(--fw-primary))` }}
        >
          <Compass className="size-4.5" />
        </span>
        <span className="min-w-0">
          <span className="block text-sm font-semibold">{t("areas.startPage")}</span>
          <span className="block text-xs text-muted">{t(`areas.${area.id}.tagline`)}</span>
        </span>
      </Link>
      <div className="p-1.5">
        {area.pages.filter(canSee).map((p) => (
          <Link
            key={p.to}
            to={p.to}
            role="menuitem"
            onClick={onClose}
            className={`block rounded-md px-3 py-2 text-sm hover:bg-surface-muted ${here === p.to ? "font-medium text-primary" : ""}`}
          >
            {t(p.label)}
          </Link>
        ))}
      </div>
      {can("settings.manage") && (
        <Link
          to="/admin/modules"
          role="menuitem"
          onClick={onClose}
          className="flex items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-muted hover:bg-surface-muted hover:text-fg"
        >
          <Settings2 className="size-3.5" />
          {t("areas.manageModules")}
        </Link>
      )}
    </div>
  );
}
