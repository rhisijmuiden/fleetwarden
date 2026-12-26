import { Suspense, lazy, useEffect, useState } from "react";
import {
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
} from "react-router";
import { useTranslation } from "react-i18next";
import { useAuth } from "./auth";
import { Sidebar } from "./components/Sidebar";
import { Topbar } from "./components/Topbar";
import { useDockItems } from "./components/ModuleBar";
import { useShellCounts } from "./components/shellCounts";
import { InfoDialog } from "./components/InfoDialog";
import { Spinner } from "./components/ui";
import { Dashboard } from "./pages/Dashboard";
import { Placeholder } from "./pages/Placeholder";
import { Login } from "./pages/Login";
import { ForcePasswordChange } from "./pages/ForcePasswordChange";
import { ForceTotpSetup } from "./pages/ForceTotpSetup";
import { TotpBanner } from "./components/TotpBanner";
import { PageTips } from "./components/PageTips";
import { Profile } from "./pages/Profile";
import { ModuleHome } from "./pages/ModuleHome";
import { AuthorizeAssistant } from "./pages/AuthorizeAssistant";
import { Mcp } from "./pages/admin/Mcp";
import { Users } from "./pages/admin/Users";
import { Authentication } from "./pages/admin/Authentication";
import { Mail } from "./pages/admin/Mail";
import { Branding } from "./pages/admin/Branding";
import { Settings } from "./pages/admin/Settings";
import { ReverseProxy } from "./pages/admin/ReverseProxy";
import { Audit } from "./pages/admin/Audit";
import { Backup } from "./pages/admin/backup/Backup";
import { Devices } from "./pages/devices/Devices";
import { DeviceDetail } from "./pages/devices/DeviceDetail";
import { Groups } from "./pages/devices/Groups";
import { Assets } from "./pages/assets/Assets";
import { AgentUpdates } from "./pages/admin/AgentUpdates";
import { Appliance } from "./pages/admin/Appliance";
import { Gateways } from "./pages/admin/Gateways";
import { IntegrationEditor, Integrations } from "./pages/admin/Integrations";
import { Distribution } from "./pages/admin/Distribution";
import { Sites } from "./pages/admin/Sites";
import { Patches } from "./pages/patches/Patches";
import { Drivers } from "./pages/drivers/Drivers";
import { Vulnerabilities } from "./pages/vulnerabilities/Vulnerabilities";
import { VulnDetail } from "./pages/vulnerabilities/VulnDetail";
import { Software } from "./pages/software/Software";
import { PackageBuilder } from "./pages/software/Builder";
import { DeploymentDetail, Deployments } from "./pages/software/Deployments";
import { Remote } from "./pages/remote/Remote";
import { RemoteViewer } from "./pages/remote/Viewer";
import { Reports } from "./pages/reports/Reports";
import { Alerts } from "./pages/alerts/Alerts";
import { Security } from "./pages/security/Security";
import { DeviceManagement } from "./pages/devicemgmt/DeviceManagement";
import { Servers } from "./pages/servers/Servers";
import {
  ConfigDetail,
  ConfigEditor,
  Configurations,
} from "./pages/configurations/Configurations";
import { ConfigProfiles, ProfileEditor } from "./pages/configurations/Profiles";
import { Browsers } from "./pages/browsers/Browsers";
import { BrowserProfileEditor } from "./pages/browsers/ProfileEditor";
import { EndpointPolicies, EndpointPolicyDetail } from "./pages/endpoint/Policies";
import { PolicyWizard } from "./pages/endpoint/PolicyWizard";
import { PowerPage } from "./pages/power/Power";
import { SelfService } from "./pages/selfservice/SelfService";
import { OSDeploy } from "./pages/osdeploy/OSDeploy";
import { navigation } from "./nav";
import { Modules } from "./pages/admin/Modules";
import { IntuneDevices } from "./pages/intune/IntuneDevices";
import { IntuneSettingsPage } from "./pages/intune/IntuneSettings";
import { patchModules, useModules, type ModuleKey } from "./modules";
import { useTheme } from "./useTheme";
import type { Permission } from "./api";

// xterm.js is only loaded for the terminal tab.
const TerminalViewer = lazy(() =>
  import("./pages/remote/Terminal").then((m) => ({
    default: m.TerminalViewer,
  })),
);

const adminPages: {
  path: string;
  perm: Permission;
  element: React.ReactNode;
  module?: ModuleKey | ModuleKey[];
}[] = [
  { path: "/admin/modules", perm: "settings.manage", element: <Modules /> },
  {
    path: "/admin/integrations",
    perm: "settings.manage",
    element: <Integrations />,
  },
  { path: "/admin/mcp", perm: "settings.manage", element: <Mcp />, module: "mcp" },
  // Static path, so it wins over /admin/integrations/:id below.
  { path: "/admin/integrations/intune", perm: "intune.view", element: <IntuneSettingsPage />, module: "intune" },
  { path: "/intune", perm: "intune.view", element: <IntuneDevices />, module: "intune" },
  {
    path: "/admin/integrations/new",
    perm: "settings.manage",
    element: <IntegrationEditor />,
  },
  {
    path: "/admin/integrations/:id",
    perm: "settings.manage",
    element: <IntegrationEditor />,
  },
  { path: "/devices", perm: "devices.view", element: <Devices /> },
  { path: "/devices/:id", perm: "devices.view", element: <DeviceDetail /> },
  { path: "/groups", perm: "devices.view", element: <Groups /> },
  { path: "/asset-management", perm: "devices.view", element: <Assets />, module: "assets" },
  { path: "/patches", perm: "devices.view", element: <Patches />, module: patchModules },
  { path: "/drivers", perm: "devices.view", element: <Drivers />, module: "drivers" },
  {
    path: "/vulnerabilities",
    perm: "devices.view",
    element: <Vulnerabilities />, module: "security"
  },
  {
    path: "/vulnerabilities/:cve",
    perm: "devices.view",
    element: <VulnDetail />, module: "security"
  },
  { path: "/software", perm: "devices.view", element: <Software />, module: "software" },
  { path: "/software/packages/:id", perm: "software.manage", element: <PackageBuilder />, module: "software" },
  { path: "/deployments", perm: "devices.view", element: <Deployments />, module: "software" },
  {
    path: "/deployments/:id",
    perm: "devices.view",
    element: <DeploymentDetail />, module: "software"
  },
  {
    path: "/endpoint-management",
    perm: "devices.view",
    element: <EndpointPolicies />,
    module: "endpoint-management",
  },
  {
    path: "/endpoint-management/new",
    perm: "config.manage",
    element: <PolicyWizard key="new" />,
    module: "endpoint-management",
  },
  {
    path: "/endpoint-management/:id",
    perm: "devices.view",
    element: <EndpointPolicyDetail />,
    module: "endpoint-management",
  },
  {
    path: "/endpoint-management/:id/edit",
    perm: "config.manage",
    element: <PolicyWizard key="edit" />,
    module: "endpoint-management",
  },
  {
    path: "/configurations",
    perm: "devices.view",
    element: <Configurations />, module: "configurations"
  },
  { path: "/browsers", perm: "devices.view", element: <Browsers /> },
  {
    path: "/browsers/profiles/new",
    perm: "config.manage",
    element: <BrowserProfileEditor key="new" />,
  },
  {
    path: "/browsers/profiles/:id",
    perm: "devices.view",
    element: <BrowserProfileEditor key="edit" />,
  },
  {
    path: "/configurations/new",
    perm: "config.manage",
    element: <ConfigEditor />, module: "configurations"
  },
  {
    path: "/configurations/profiles",
    perm: "devices.view",
    element: <ConfigProfiles />, module: "configurations"
  },
  {
    path: "/configurations/profiles/new",
    perm: "config.manage",
    element: <ProfileEditor key="new" />, module: "configurations"
  },
  {
    path: "/configurations/profiles/:id",
    perm: "devices.view",
    element: <ProfileEditor />, module: "configurations"
  },
  {
    path: "/configurations/:id",
    perm: "devices.view",
    element: <ConfigDetail />, module: "configurations"
  },
  {
    path: "/configurations/:id/edit",
    perm: "config.manage",
    element: <ConfigEditor key="edit" />, module: "configurations"
  },
  { path: "/power", perm: "devices.view", element: <PowerPage />, module: "power" },
  { path: "/os-deployment", perm: "devices.view", element: <OSDeploy />, module: "osdeploy" },
  { path: "/remote", perm: "remote.control", element: <Remote />, module: "remote" },
  { path: "/selfservice", perm: "devices.view", element: <SelfService />, module: "selfservice" },
  { path: "/reports", perm: "devices.view", element: <Reports /> },
  { path: "/alerts", perm: "devices.view", element: <Alerts /> },
  { path: "/security", perm: "devices.view", element: <Security />, module: "security" },
  { path: "/device-management", perm: "devices.view", element: <DeviceManagement />, module: "devicemgmt" },
  { path: "/servers", perm: "devices.view", element: <Servers />, module: "windows-server" },
  { path: "/admin/users", perm: "users.manage", element: <Users /> },
  {
    path: "/admin/authentication",
    perm: "settings.manage",
    element: <Authentication />,
  },
  { path: "/admin/mail", perm: "settings.manage", element: <Mail /> },
  { path: "/admin/backup", perm: "backup.manage", element: <Backup /> },
  { path: "/admin/appliance", perm: "system.update", element: <Appliance /> },
  {
    path: "/admin/agent-updates",
    perm: "agents.manage",
    element: <AgentUpdates />,
  },
  { path: "/admin/gateways", perm: "settings.manage", element: <Gateways /> },
  { path: "/admin/sites", perm: "settings.manage", element: <Sites /> },
  {
    path: "/admin/distribution",
    perm: "settings.manage",
    element: <Distribution />,
  },
  { path: "/admin/branding", perm: "settings.manage", element: <Branding /> },
  { path: "/admin/audit", perm: "audit.view", element: <Audit /> },
  { path: "/admin/settings", perm: "settings.manage", element: <Settings /> },
  {
    path: "/admin/reverse-proxy",
    perm: "settings.manage",
    element: <ReverseProxy />,
  },
];

export function App() {
  const { me, loading, can } = useAuth();
  const { on, loaded } = useModules();
  const location = useLocation();
  const { t } = useTranslation();
  const { theme, toggle } = useTheme();
  // The left menu can be hidden on wide screens (remembered); on phones it is a drawer.
  const [collapsed, setCollapsed] = useState(() => readCollapsed());
  const [drawer, setDrawer] = useState(false);
  const [infoOpen, setInfoOpen] = useState(false);
  const counts = useShellCounts();
  const dock = useDockItems(counts);
  const collapse = (v: boolean) => {
    setCollapsed(v);
    try {
      localStorage.setItem(collapsedKey, v ? "1" : "0");
    } catch {
      // no storage: the choice lasts for this visit
    }
  };
  const navigate = useNavigate();
  // A link that needs a sign-in (such as the device link in a ticket) opens
  // after the sign-in, also after SSO, which always returns to "/".
  useEffect(() => {
    if (loading) return;
    if (!me) {
      if (location.pathname !== "/login" && location.pathname !== "/")
        setReturnTo(location.pathname + location.search);
      return;
    }
    if (me.mustChangePassword || me.totpRequired) return;
    const to = takeReturnTo();
    if (to && to !== location.pathname + location.search)
      navigate(to, { replace: true });
  }, [loading, me]);

  if (loading || (me && !me.mustChangePassword && !loaded)) return <Spinner />;
  if (!me) {
    return location.pathname === "/login" ? (
      <Login />
    ) : (
      <Navigate to="/login" replace state={{ from: location.pathname }} />
    );
  }
  if (me.mustChangePassword) return <ForcePasswordChange />;
  if (me.totpRequired) return <ForceTotpSetup />;
  if (location.pathname === "/login") return <Navigate to="/" replace />;
  // The remote control viewer and the terminal fill their own tab, without the menu.
  if (
    location.pathname.startsWith("/remote/connect/") &&
    can("remote.control") &&
    on("remote")
  ) {
    return (
      <Routes>
        <Route path="/remote/connect/:deviceId" element={<RemoteViewer />} />
      </Routes>
    );
  }
  if (
    location.pathname.startsWith("/remote/terminal/") &&
    can("remote.terminal") &&
    on("remote")
  ) {
    return (
      <Routes>
        <Route
          path="/remote/terminal/:deviceId"
          element={
            <Suspense fallback={<Spinner />}>
              <TerminalViewer />
            </Suspense>
          }
        />
      </Routes>
    );
  }

  const planned = navigation
    .flatMap((g) => g.items)
    .filter(
      (i) => i.phase !== undefined && (!i.perm || can(i.perm)) && on(i.module),
    );
  return (
    <div className="flex h-full flex-col">
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-surface focus:px-3 focus:py-2"
      >
        {t("app.skipToContent")}
      </a>
      <Topbar
        theme={theme}
        onToggleTheme={toggle}
        onInfo={() => setInfoOpen(true)}
        menuCollapsed={collapsed}
        onExpandMenu={() => collapse(false)}
        onOpenDrawer={() => setDrawer(true)}
        counts={counts}
      />
      <div className="flex min-h-0 flex-1">
        <Sidebar
          collapsed={collapsed}
          onCollapse={() => collapse(true)}
          mobileOpen={drawer}
          onMobileClose={() => setDrawer(false)}
          counts={counts}
          dock={dock}
        />
        <main id="main" className="min-w-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6 sm:py-8 lg:px-10">
          <div className="mx-auto w-full max-w-[160rem]">
            <TotpBanner />
            <PageTips />
            <Routes>
              <Route path="/" element={<Dashboard />} />
              <Route path="/profile" element={<Profile />} />
              <Route path="/start/:id" element={<ModuleHome />} />
              <Route
                path="/authorize-assistant"
                element={<AuthorizeAssistant />}
              />
              {adminPages
                .filter((p) => can(p.perm) && on(p.module))
                .map((p) => (
                  <Route key={p.path} path={p.path} element={p.element} />
                ))}
              {planned.map((i) => (
                <Route
                  key={i.path}
                  path={i.path}
                  element={<Placeholder title={i.label} phase={i.phase!} />}
                />
              ))}
              <Route
                path="*"
                element={<p className="text-muted">{t("notFound")}</p>}
              />
            </Routes>
          </div>
        </main>
      </div>
      <InfoDialog open={infoOpen} onClose={() => setInfoOpen(false)} />
    </div>
  );
}

const collapsedKey = "fw:menuCollapsed";
function readCollapsed(): boolean {
  try {
    return localStorage.getItem(collapsedKey) === "1";
  } catch {
    return false;
  }
}

const returnKey = "fw:returnTo";
function setReturnTo(path: string) {
  try {
    sessionStorage.setItem(returnKey, path);
  } catch {
    // no storage: the user lands on the dashboard
  }
}
function takeReturnTo(): string | null {
  try {
    const v = sessionStorage.getItem(returnKey);
    sessionStorage.removeItem(returnKey);
    // Only paths inside the app.
    return v && v.startsWith("/") && !v.startsWith("//") ? v : null;
  } catch {
    return null;
  }
}
