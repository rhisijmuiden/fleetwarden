// Which FleetWarden modules are switched on. A module that is off is hidden
// everywhere: menu, routes, device tabs, buttons and dashboard tiles.
//
// Adding a module: add its key here and in internal/modules/modules.go, and
// its name and description under "modules.<key>" in the translations.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { get, put } from "./api";
import { useAuth } from "./auth";

export type ModuleKey =
  | "windows-update"
  | "linux-updates"
  | "software"
  | "remote"
  | "manage"
  | "configurations"
  | "endpoint-management"
  | "browsers"
  | "drivers"
  | "devicemgmt"
  | "security"
  | "osdeploy"
  | "power"
  | "assets"
  | "selfservice"
  | "mcp"
  | "macos"
  | "windows-server"
  | "intune";

/** Integrations with outside systems: off by default and not part of the profiles on the Modules page. */
export const integrationModules: ModuleKey[] = ["intune"];

/** Patch management serves both update modules. */
export const patchModules: ModuleKey[] = ["windows-update", "linux-updates"];

export type ModuleState = { key: ModuleKey; enabled: boolean };
export type ModulesView = { modules: ModuleState[]; enabled: ModuleKey[] };

type ModulesContext = {
  /** Modules on the Modules page (built ones), in order. */
  modules: ModuleState[];
  loaded: boolean;
  /** Whether a module is on; with several keys, whether any of them is. */
  on: (key: ModuleKey | ModuleKey[] | undefined) => boolean;
  save: (changes: Partial<Record<ModuleKey, boolean>>) => Promise<void>;
};

const Ctx = createContext<ModulesContext | null>(null);

export function ModulesProvider({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  const [view, setView] = useState<ModulesView | null>(null);
  const signedIn = !!me && !me.mustChangePassword;

  useEffect(() => {
    if (!signedIn) {
      setView(null);
      return;
    }
    // On failure everything stays visible: the API still guards itself.
    get<ModulesView>("/modules")
      .then(setView)
      .catch(() => setView({ modules: [], enabled: [] as ModuleKey[] }));
  }, [signedIn, me?.id]);

  const on = useCallback(
    (key: ModuleKey | ModuleKey[] | undefined) => {
      if (!key || !view || view.modules.length === 0) return true;
      const keys = Array.isArray(key) ? key : [key];
      return keys.some((k) => view.enabled.includes(k));
    },
    [view],
  );

  const save = useCallback(async (changes: Partial<Record<ModuleKey, boolean>>) => {
    setView(await put<ModulesView>("/modules", { modules: changes }));
  }, []);

  const value = useMemo<ModulesContext>(
    () => ({ modules: view?.modules ?? [], loaded: view !== null || !signedIn, on, save }),
    [view, signedIn, on, save],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useModules(): ModulesContext {
  const c = useContext(Ctx);
  if (!c) throw new Error("useModules outside ModulesProvider");
  return c;
}
