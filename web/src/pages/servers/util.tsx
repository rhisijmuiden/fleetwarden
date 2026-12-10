import { useTranslation } from "react-i18next";
import type { ServerAction, ServerFeatureState, WatchedService } from "../../api";
import { Badge } from "../../components/ui";

export const actionTone: Record<ServerAction["state"], "neutral" | "primary" | "success" | "danger"> = {
  queued: "neutral",
  running: "primary",
  completed: "success",
  failed: "danger",
};

export function FeatureStateBadge({ state }: { state: ServerFeatureState }) {
  const { t } = useTranslation();
  const tone = { installed: "success", available: "neutral", removed: "neutral", "install-pending": "warning", "uninstall-pending": "warning" } as const;
  return <Badge tone={tone[state] ?? "neutral"}>{t(`servers.features.states.${state}`)}</Badge>;
}

export function ServiceStateBadge({ state }: { state: WatchedService["state"] }) {
  const { t } = useTranslation();
  if (!state) return <span className="text-muted">–</span>;
  const tone =
    state === "running"
      ? "success"
      : state === "restart_failed" || state === "failed" || state === "missing"
        ? "danger"
        : state === "stopped"
          ? "warning"
          : "neutral";
  return <Badge tone={tone}>{t(`servers.watch.states.${state}`)}</Badge>;
}
