// Live counts for the menus: open alerts and what waits in self-service.
// Polled once for the whole shell (top bar dock and left menu).
import { useEffect, useState } from "react";
import { get } from "../api";
import { useAuth } from "../auth";
import { useModules } from "../modules";

export type ShellCounts = { alerts: number; selfservice: number };

function usePoll(enabled: boolean, path: string, pick: (r: never) => number, event: string) {
  const [n, setN] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const load = () =>
      get<never>(path)
        .then((r) => setN(pick(r)))
        .catch(() => {});
    load();
    const id = setInterval(load, 60_000);
    window.addEventListener(event, load);
    return () => {
      clearInterval(id);
      window.removeEventListener(event, load);
    };
  }, [enabled]);
  return n;
}

export function useShellCounts(): ShellCounts {
  const { can } = useAuth();
  const { on } = useModules();
  // Open, unacknowledged alerts.
  const alerts = usePoll(can("devices.view"), "/alerts/count", (r: { open: number }) => r.open, "fw:alerts");
  // Install requests to approve and new help requests.
  const selfservice = usePoll(can("devices.view") && on("selfservice"), "/selfservice/count", (r: { pendingRequests: number; openHelp: number }) => r.pendingRequests + r.openHelp, "fw:selfservice");
  return { alerts, selfservice };
}

/** A count for a badge: 99+ above 99. */
export const badgeText = (n: number) => (n > 99 ? "99+" : String(n));
