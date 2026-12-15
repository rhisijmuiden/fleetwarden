import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { get, type Device, type DeviceBrowserState } from "../../api";
import { Card } from "../../components/ui";
import { ConfigStateBadge, useStateMessage } from "../configurations/util";
import { timeAgo } from "../devices/util";
import { BrowserMark } from "./Browsers";

// The browser profiles that reach a device, on its configurations tab.
export function DeviceBrowserProfiles({ device }: { device: Device }) {
  const { t, i18n } = useTranslation();
  const stateMessage = useStateMessage();
  const [items, setItems] = useState<DeviceBrowserState[] | null>(null);
  useEffect(() => {
    const load = () =>
      get<{ items: DeviceBrowserState[] }>(`/devices/${device.id}/browser-profiles`)
        .then((v) => setItems(v.items))
        .catch(() => setItems([]));
    load();
    const id = setInterval(load, 15000);
    return () => clearInterval(id);
  }, [device.id]);
  if (!items || items.length === 0) return null;
  return (
    <Card title={t("browsers.deviceTitle")} description={t("browsers.deviceHint")}>
      <div className="-mx-5 -my-5 divide-y divide-line">
        {items.map((d) => {
          const st = d.state !== "pending" && d.revision < d.currentRevision ? "pending" : d.state;
          return (
            <div key={d.profileId} className="flex flex-wrap items-center gap-3 px-5 py-3 text-sm">
              <BrowserMark browser={d.browser} size="sm" />
              <Link to={`/browsers/profiles/${d.profileId}`} className="font-medium hover:text-primary">
                {d.profileName}
              </Link>
              <ConfigStateBadge state={st} />
              <span className="min-w-0 flex-1 truncate text-muted" title={stateMessage(d)}>
                {stateMessage(d)}
              </span>
              <span className="text-xs text-muted">{d.reportedAt ? timeAgo(d.reportedAt, i18n.language) : "–"}</span>
            </div>
          );
        })}
      </div>
    </Card>
  );
}
