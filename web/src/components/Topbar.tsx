// The one bar at the top: logo and name, the area dock, then search, version,
// theme, language and the account menu.
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { Info, LogOut, Menu, Moon, PanelLeft, Search, Sun, UserRound } from "lucide-react";
import { useAuth } from "../auth";
import { useBranding } from "../branding";
import { fetchVersion, type VersionInfo } from "../api";
import { ModuleBar } from "./ModuleBar";
import { languages } from "../i18n";
import type { Theme } from "../useTheme";
import type { ShellCounts } from "./shellCounts";

type Props = {
  theme: Theme;
  onToggleTheme: () => void;
  onInfo: () => void;
  /** Desktop: the left menu is hidden and can be shown again. */
  menuCollapsed: boolean;
  onExpandMenu: () => void;
  onOpenDrawer: () => void;
  counts: ShellCounts;
};

const iconButton =
  "grid size-9 shrink-0 place-items-center rounded-full text-topbar-fg outline-none transition-colors hover:bg-topbar-active hover:text-fg focus-visible:ring-2 focus-visible:ring-primary";

function useVersion() {
  const [v, setV] = useState<VersionInfo | null>(null);
  useEffect(() => {
    const ctrl = new AbortController();
    fetchVersion(ctrl.signal)
      .then(setV)
      .catch(() => undefined);
    return () => ctrl.abort();
  }, []);
  return v;
}

/** Version and channel in short form, such as "v1.4.2 · test". */
export function versionLabel(v: VersionInfo): string {
  const num = v.version.startsWith("v") || !/^\d/.test(v.version) ? v.version : `v${v.version}`;
  return `${num} · ${v.channel}`;
}

function SearchBox() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [q, setQ] = useState("");
  const input = useRef<HTMLInputElement>(null);
  // "/" jumps to the search box, unless you are typing somewhere.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey || el.closest("input,textarea,select,[contenteditable=true]")) return;
      e.preventDefault();
      input.current?.focus();
    };
    document.addEventListener("keydown", key);
    return () => document.removeEventListener("keydown", key);
  }, []);
  return (
    <form
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        const s = q.trim();
        navigate(s ? `/devices?search=${encodeURIComponent(s)}` : "/devices");
        setQ("");
        input.current?.blur();
      }}
      className="group relative hidden xl:block"
    >
      <label htmlFor="fw-search" className="sr-only">
        {t("app.search")}
      </label>
      <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
      <input
        ref={input}
        id="fw-search"
        type="search"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        placeholder={t("app.searchPlaceholder")}
        className="h-9 w-52 rounded-full border border-line bg-surface pr-9 pl-9 text-[13px] text-fg outline-none placeholder:text-muted focus-visible:border-primary focus-visible:ring-2 focus-visible:ring-primary/25 2xl:w-64"
      />
      <kbd
        className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 rounded border border-line px-1.5 font-mono text-[10.5px] leading-4 text-muted group-focus-within:hidden"
        aria-hidden
      >
        /
      </kbd>
    </form>
  );
}

export function Topbar({ theme, onToggleTheme, onInfo, menuCollapsed, onExpandMenu, onOpenDrawer, counts }: Props) {
  const { t, i18n } = useTranslation();
  const { me, logout, setLanguage } = useAuth();
  const { branding, logoUrl } = useBranding();
  const version = useVersion();
  const [open, setOpen] = useState(false);
  const menu = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!menu.current?.contains(e.target as Node)) setOpen(false);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  const name = me?.displayName || me?.username || "";
  const initials = name
    .split(/[\s@.]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]?.toUpperCase())
    .join("");
  const vLabel = version ? versionLabel(version) : null;

  return (
    <header className="relative z-30 flex h-16 shrink-0 items-center gap-2 border-b border-line/70 bg-topbar px-3 backdrop-blur-xl sm:gap-3 lg:px-4">
      <button type="button" onClick={onOpenDrawer} aria-label={t("app.openMenu")} className={`${iconButton} lg:hidden`}>
        <Menu className="size-5" strokeWidth={1.8} />
      </button>
      {menuCollapsed && (
        <button type="button" onClick={onExpandMenu} aria-label={t("app.expandMenu")} title={t("app.expandMenu")} className={`${iconButton} hidden lg:grid`}>
          <PanelLeft className="size-[18px]" strokeWidth={1.8} />
        </button>
      )}
      <Link to="/" className="flex min-w-0 shrink-0 items-center gap-2.5 rounded-lg pr-1 outline-none focus-visible:ring-2 focus-visible:ring-primary">
        <img src={logoUrl} alt="" className="size-8 shrink-0 object-contain" />
        <span className="max-w-[150px] truncate text-[15px] font-semibold tracking-[-0.01em] text-fg max-sm:max-w-[120px]">{branding.productName}</span>
      </Link>

      <div className="hidden min-w-0 flex-1 md:flex">
        <ModuleBar counts={counts} />
      </div>
      <div className="flex-1 md:hidden" />

      <SearchBox />
      <Link to="/devices" aria-label={t("app.search")} title={t("app.search")} className={`${iconButton} xl:hidden max-sm:hidden`}>
        <Search className="size-[18px]" strokeWidth={1.8} />
      </Link>
      <button
        type="button"
        onClick={onInfo}
        title={t("nav.info")}
        aria-label={vLabel ? `${t("nav.info")}: ${vLabel}` : t("nav.info")}
        className="hidden h-8 shrink-0 items-center gap-1.5 rounded-full border border-line bg-surface px-3 font-mono text-[11.5px] text-muted outline-none transition-colors hover:border-primary/40 hover:text-fg focus-visible:ring-2 focus-visible:ring-primary lg:flex"
      >
        <Info className="size-3.5" strokeWidth={2} />
        {vLabel ?? t("nav.info")}
      </button>
      <button
        type="button"
        onClick={onToggleTheme}
        aria-label={theme === "dark" ? t("app.themeLight") : t("app.themeDark")}
        title={theme === "dark" ? t("app.themeLight") : t("app.themeDark")}
        className={iconButton}
      >
        {theme === "dark" ? <Sun className="size-[18px]" strokeWidth={1.8} /> : <Moon className="size-[18px]" strokeWidth={1.8} />}
      </button>
      <label className="sr-only" htmlFor="lang">
        {t("app.language")}
      </label>
      <select
        id="lang"
        value={i18n.resolvedLanguage}
        onChange={(e) => setLanguage(e.target.value as "en" | "nl")}
        className="h-8 shrink-0 cursor-pointer appearance-none rounded-full border border-line bg-surface px-2.5 text-center font-mono text-[11.5px] font-medium text-fg uppercase outline-none hover:border-primary/40 focus-visible:ring-2 focus-visible:ring-primary max-sm:hidden"
      >
        {languages.map((l) => (
          <option key={l.code} value={l.code} title={l.label}>
            {l.code.toUpperCase()}
          </option>
        ))}
      </select>
      {me && (
        <div className="relative" ref={menu}>
          <button
            type="button"
            onClick={() => setOpen((o) => !o)}
            aria-haspopup="menu"
            aria-expanded={open}
            aria-label={t("app.account", { name })}
            title={name}
            className="grid size-9 place-items-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
          >
            <span className="grid size-8 place-items-center rounded-full bg-primary-soft text-[12px] font-semibold text-primary-text ring-1 ring-primary-soft-border">{initials}</span>
          </button>
          {open && (
            <div role="menu" className="absolute right-0 z-40 mt-2 w-64 overflow-hidden rounded-xl border border-line bg-surface shadow-pop">
              <div className="border-b border-line px-4 py-3">
                <p className="truncate text-sm font-medium">{name}</p>
                <p className="truncate text-xs text-muted">
                  {me.username} · {t(`roles.${me.role}`)}
                </p>
              </div>
              <div className="p-1.5">
                <Link
                  role="menuitem"
                  to="/profile"
                  onClick={() => setOpen(false)}
                  className="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm outline-none hover:bg-surface-muted focus-visible:bg-surface-muted"
                >
                  <UserRound className="size-4 text-muted" />
                  {t("app.profile")}
                </Link>
                <button
                  role="menuitem"
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onInfo();
                  }}
                  className="flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-sm outline-none hover:bg-surface-muted focus-visible:bg-surface-muted"
                >
                  <Info className="size-4 text-muted" />
                  <span className="flex-1">{t("nav.info")}</span>
                  {vLabel && <span className="font-mono text-[11px] text-muted">{vLabel}</span>}
                </button>
                {/* The language picker leaves the bar on phones. */}
                <div className="flex items-center gap-2.5 px-3 py-2 text-sm sm:hidden">
                  <span className="flex-1">{t("app.language")}</span>
                  {languages.map((l) => (
                    <button
                      key={l.code}
                      type="button"
                      role="menuitemradio"
                      aria-checked={i18n.resolvedLanguage === l.code}
                      onClick={() => setLanguage(l.code as "en" | "nl")}
                      className={`h-7 rounded-full px-2.5 font-mono text-[11px] uppercase ${i18n.resolvedLanguage === l.code ? "bg-dock-active text-dock-active-fg" : "border border-line"}`}
                    >
                      {l.code}
                    </button>
                  ))}
                </div>
                <button
                  role="menuitem"
                  type="button"
                  onClick={() => void logout()}
                  className="flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-sm outline-none hover:bg-surface-muted focus-visible:bg-surface-muted"
                >
                  <LogOut className="size-4 text-muted" />
                  {t("app.signOut")}
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </header>
  );
}
