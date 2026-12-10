import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { Activity, RotateCcw, Search, Server, ServerOff } from "lucide-react";
import { get, type ServerFilter, type ServerRow } from "../../api";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Card, Input, PageHeader, Select, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";

function Tile({
  label,
  value,
  sub,
  tone,
  icon,
  active,
  onClick,
}: {
  label: string;
  value: ReactNode;
  sub?: string;
  tone: "success" | "warning" | "danger" | "neutral";
  icon: ReactNode;
  active: boolean;
  onClick: () => void;
}) {
  const tones = { success: "text-success", warning: "text-warning", danger: "text-danger", neutral: "text-fg" };
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={`rounded-lg border bg-surface p-4 text-left transition-colors hover:border-primary/50 ${active ? "border-primary ring-1 ring-primary" : "border-line"}`}
    >
      <div className="flex items-center gap-2 text-xs font-medium text-muted uppercase">
        {icon}
        {label}
      </div>
      <div className={`mt-2 text-2xl font-semibold tabular-nums ${tones[tone]}`}>{value}</div>
      {sub && <div className="mt-0.5 text-xs text-muted">{sub}</div>}
    </button>
  );
}

export function Servers() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const groups = useGroups();
  const [params, setParams] = useSearchParams();
  const filter = (params.get("filter") ?? "") as ServerFilter;
  const [search, setSearch] = useState("");
  const [group, setGroup] = useState("");
  const [all, setAll] = useState<ServerRow[] | null>(null);
  const [rows, setRows] = useState<ServerRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    get<ServerRow[]>("/servers")
      .then(setAll)
      .catch((e) => setError(errorText(e)));
    const q = new URLSearchParams();
    if (filter) q.set("filter", filter);
    if (search.trim()) q.set("search", search.trim());
    if (group) q.set("group", group);
    get<ServerRow[]>(`/servers?${q}`)
      .then((r) => {
        setRows(r);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [filter, search, group]);
  useEffect(() => {
    const id = setTimeout(load, 200);
    const iv = setInterval(load, 30000);
    return () => {
      clearTimeout(id);
      clearInterval(iv);
    };
  }, [load]);

  const setFilter = (f: ServerFilter) => setParams(f === filter || !f ? {} : { filter: f });
  const reboot = all?.filter((r) => r.pendingReboot).length ?? 0;
  const down = all?.filter((r) => r.servicesDown > 0).length ?? 0;
  const unreported = all?.filter((r) => !r.collectedAt).length ?? 0;

  return (
    <div className="space-y-6">
      <PageHeader title={t("servers.title")} description={t("servers.subtitle")} />
      {error && <Alert tone="danger">{error}</Alert>}
      {all && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <Tile label={t("servers.tiles.servers")} value={all.length} sub={t("servers.tiles.serversSub")} tone="neutral"
            icon={<Server className="size-3.5" />} active={filter === ""} onClick={() => setFilter("")} />
          <Tile label={t("servers.tiles.reboot")} value={reboot} sub={t("servers.tiles.rebootSub")} tone={reboot ? "warning" : "success"}
            icon={<RotateCcw className="size-3.5" />} active={filter === "reboot"} onClick={() => setFilter("reboot")} />
          <Tile label={t("servers.tiles.services")} value={down} sub={t("servers.tiles.servicesSub")} tone={down ? "danger" : "success"}
            icon={<Activity className="size-3.5" />} active={filter === "services"} onClick={() => setFilter("services")} />
          <Tile label={t("servers.tiles.unreported")} value={unreported} sub={t("servers.tiles.unreportedSub")} tone="neutral"
            icon={<ServerOff className="size-3.5" />} active={filter === "unreported"} onClick={() => setFilter("unreported")} />
        </div>
      )}

      <Card
        title={filter ? t(`servers.filters.${filter}`) : t("servers.all")}
        description={filter ? undefined : t("servers.allHint")}
        actions={
          <div className="flex flex-wrap gap-2">
            <div className="relative">
              <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted" />
              <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("servers.search")} className="w-56 pl-8"
                aria-label={t("servers.search")} />
            </div>
            <div className="w-44">
              <Select value={group} onChange={(e) => setGroup(e.target.value)} aria-label={t("devices.group")}>
                <option value="">{t("reports.allGroups")}</option>
                {groups?.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </Select>
            </div>
          </div>
        }
      >
        {!rows ? (
          <Spinner />
        ) : rows.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted">{filter || search ? t("servers.noneMatch") : t("servers.none")}</p>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[900px] text-sm">
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th className="px-5 py-2.5 font-medium">{t("servers.col.server")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("servers.col.edition")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("servers.col.roles")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("servers.col.restart")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("servers.col.services")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("servers.col.started")}</th>
                  <th className="px-5 py-2.5 font-medium">{t("servers.col.reported")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((r) => (
                  <tr key={r.deviceId} className="hover:bg-surface-muted/50">
                    <td className="px-5 py-2.5">
                      <Link to={`/devices/${r.deviceId}?tab=server`} className="font-medium hover:text-primary">
                        {r.hostname}
                      </Link>
                      <div className="mt-0.5 text-xs text-muted">
                        {r.groupName}
                        {r.domain && ` · ${r.domain}`}
                      </div>
                    </td>
                    <td className="px-3 py-2.5">
                      <div>{r.osName.replace(/^Microsoft /, "") || "–"}</div>
                      {r.osBuild && <div className="text-xs text-muted">{t("servers.build", { build: r.osBuild })}</div>}
                    </td>
                    <td className="px-3 py-2.5">
                      {r.roles.length === 0 ? (
                        <span className="text-muted">{r.collectedAt ? t("servers.noRoles") : "–"}</span>
                      ) : (
                        <div className="flex max-w-xs flex-wrap gap-1">
                          {r.roles.slice(0, 4).map((role) => (
                            <Badge key={role} tone="primary">
                              {role}
                            </Badge>
                          ))}
                          {r.roles.length > 4 && <Badge>+{r.roles.length - 4}</Badge>}
                        </div>
                      )}
                    </td>
                    <td className="px-3 py-2.5">
                      {!r.collectedAt ? "–" : r.pendingReboot ? <Badge tone="warning">{t("servers.device.restartPending")}</Badge> : <span className="text-muted">{t("servers.no")}</span>}
                    </td>
                    <td className="px-3 py-2.5">
                      {r.watched === 0 ? (
                        <span className="text-muted">–</span>
                      ) : r.servicesDown > 0 ? (
                        <Badge tone="danger">{t("servers.servicesDown", { count: r.servicesDown })}</Badge>
                      ) : (
                        <Badge tone="success">{t("servers.servicesOk", { count: r.watched })}</Badge>
                      )}
                    </td>
                    <td className="px-3 py-2.5 text-xs text-muted">{r.bootTime ? timeAgo(r.bootTime, i18n.language) : "–"}</td>
                    <td className="px-5 py-2.5 text-xs text-muted" title={formatDate(r.collectedAt, i18n.language)}>
                      {r.collectedAt ? timeAgo(r.collectedAt, i18n.language) : t("servers.notReported")}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}
