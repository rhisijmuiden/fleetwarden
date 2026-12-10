import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { Cpu, Eye, KeyRound, Lock, LockOpen, Pencil, Search, ShieldQuestion, TriangleAlert } from "lucide-react";
import { get, type BIOSFilter, type BIOSPassword, type BIOSPolicy, type BIOSRow, type BIOSStats } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Input, PageHeader, Select, Spinner, formatDate, useErrorText } from "../../components/ui";
import { PlatformBadge, timeAgo } from "../devices/util";
import { GroupSettings } from "./Settings";
import { BIOSStateBadge, PasswordStateBadge, PolicyBadge, PolicyDialog, RevealDialog, stateTone, vendorName } from "./util";

type Tab = "overview" | "policies" | "settings" | "passwords";

export function DeviceManagement() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const [params, setParams] = useSearchParams();
  const tabs: Tab[] = can("bios.passwords") ? ["overview", "policies", "settings", "passwords"] : ["overview", "policies", "settings"];
  const tab: Tab = tabs.includes(params.get("tab") as Tab) ? (params.get("tab") as Tab) : "overview";
  return (
    <div className="space-y-6">
      <PageHeader title={t("bios.title")} description={t("bios.subtitle")} />
      <div className="flex gap-1 border-b border-line" role="tablist">
        {tabs.map((k) => (
          <button
            key={k}
            role="tab"
            aria-selected={tab === k}
            onClick={() => setParams(k === "overview" ? {} : { tab: k })}
            className={`-mb-px border-b-2 px-4 py-2 text-sm font-medium ${tab === k ? "border-primary text-fg" : "border-transparent text-muted hover:text-fg"}`}
          >
            {t(`bios.tabs.${k}`)}
          </button>
        ))}
      </div>
      {tab === "policies" ? <Policies /> : tab === "settings" ? <GroupSettings /> : tab === "passwords" ? <Passwords /> : <Overview />}
    </div>
  );
}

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

function Overview() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const groups = useGroups();
  const [params, setParams] = useSearchParams();
  const filter = (params.get("filter") ?? "") as BIOSFilter;
  const [search, setSearch] = useState("");
  const [group, setGroup] = useState("");
  const [stats, setStats] = useState<BIOSStats | null>(null);
  const [rows, setRows] = useState<BIOSRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    get<BIOSStats>("/bios/summary")
      .then(setStats)
      .catch((e) => setError(errorText(e)));
    const q = new URLSearchParams();
    if (filter) q.set("filter", filter);
    if (search.trim()) q.set("search", search.trim());
    if (group) q.set("group", group);
    get<BIOSRow[]>(`/bios/devices?${q}`)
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

  const setFilter = (f: BIOSFilter) => setParams(f === filter || !f ? {} : { filter: f });
  const s = stats;

  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {s && (
        <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
          <Tile
            label={t("bios.tiles.manageable")}
            value={`${s.manageable}/${s.devices}`}
            sub={t("bios.tiles.manageableSub")}
            tone="neutral"
            icon={<Cpu className="size-3.5" />}
            active={filter === "manageable"}
            onClick={() => setFilter("manageable")}
          />
          <Tile
            label={t("bios.tiles.known")}
            value={s.known}
            sub={t("bios.tiles.knownSub")}
            tone="success"
            icon={<Lock className="size-3.5" />}
            active={filter === "known"}
            onClick={() => setFilter("known")}
          />
          <Tile
            label={t("bios.tiles.open")}
            value={s.open}
            sub={t("bios.tiles.openSub")}
            tone={s.open ? "warning" : "success"}
            icon={<LockOpen className="size-3.5" />}
            active={filter === "open"}
            onClick={() => setFilter("open")}
          />
          <Tile
            label={t("bios.tiles.unknown")}
            value={s.unknown}
            sub={t("bios.tiles.unknownSub")}
            tone={s.unknown ? "danger" : "success"}
            icon={<ShieldQuestion className="size-3.5" />}
            active={filter === "unknown"}
            onClick={() => setFilter("unknown")}
          />
          <Tile
            label={t("bios.tiles.unsupported")}
            value={s.unsupported + (s.devices - s.reported)}
            sub={t("bios.tiles.unsupportedSub")}
            tone="neutral"
            icon={<TriangleAlert className="size-3.5" />}
            active={filter === "unsupported"}
            onClick={() => setFilter("unsupported")}
          />
        </div>
      )}

      <Card
        title={filter ? t(`bios.filters.${filter}`) : t("bios.allDevices")}
        description={filter ? undefined : t("bios.allDevicesHint")}
        actions={
          <div className="flex flex-wrap gap-2">
            <div className="relative">
              <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted" />
              <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("bios.search")} className="w-56 pl-8" aria-label={t("bios.search")} />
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
          <p className="py-6 text-center text-sm text-muted">{filter ? t("bios.noneMatch") : t("bios.noDevices")}</p>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[900px] text-sm">
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th className="px-5 py-2.5 font-medium">{t("devices.device")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.col.model")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.col.state")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.col.policy")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.col.lastAction")}</th>
                  <th className="px-5 py-2.5 font-medium">{t("bios.col.reported")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((r) => (
                  <tr key={r.deviceId} className="hover:bg-surface-muted/50">
                    <td className="px-5 py-2.5">
                      <Link to={`/devices/${r.deviceId}?tab=bios`} className="font-medium hover:text-primary">
                        {r.hostname}
                      </Link>
                      <div className="mt-0.5 flex items-center gap-2 text-xs text-muted">
                        <PlatformBadge platform={r.platform} />
                        <span>{r.groupName}</span>
                      </div>
                    </td>
                    <td className="px-3 py-2.5">
                      <div>{[vendorName(r.vendor) || r.manufacturer, r.model].filter(Boolean).join(" ") || "–"}</div>
                      {r.bios && <div className="text-xs text-muted">{r.bios}</div>}
                    </td>
                    <td className="px-3 py-2.5">
                      <BIOSStateBadge state={r.state} />
                    </td>
                    <td className="px-3 py-2.5">
                      <PolicyBadge mode={r.policy} />
                    </td>
                    <td className="px-3 py-2.5">
                      {r.lastAction ? (
                        <span className="inline-flex items-center gap-2">
                          <span className="text-xs">{t(`bios.actions.${r.lastAction}`)}</span>
                          {r.lastActionState && <Badge tone={stateTone[r.lastActionState]}>{t(`bios.actionState.${r.lastActionState}`)}</Badge>}
                        </span>
                      ) : (
                        <span className="text-muted">–</span>
                      )}
                    </td>
                    <td className="px-5 py-2.5 text-xs text-muted" title={formatDate(r.collectedAt, i18n.language)}>
                      {r.collectedAt ? timeAgo(r.collectedAt, i18n.language) : t("bios.notReported")}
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

function Policies() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const [list, setList] = useState<BIOSPolicy[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [edit, setEdit] = useState<BIOSPolicy | null>(null);
  const load = useCallback(() => {
    get<BIOSPolicy[]>("/bios/policies")
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(load, [load]);
  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      <Card title={t("bios.policies.title")} description={t("bios.policies.hint")}>
        {!list ? (
          <Spinner />
        ) : (
          <ul className="-mx-5 -my-5 divide-y divide-line">
            {list.map((p) => (
              <li key={p.groupId} className="flex flex-wrap items-center gap-4 px-5 py-3.5 text-sm">
                <div className="min-w-0 flex-1">
                  <div className="font-medium">{p.groupName}</div>
                  <div className="text-xs text-muted">
                    {t("bios.policies.devices", { count: p.devices })}
                    {p.settingRules > 0 && (
                      <>
                        {" · "}
                        <Link to="/device-management?tab=settings" className="hover:underline">
                          {t("bios.policies.settingsRules", { count: p.settingRules })}
                        </Link>
                        {p.settingsRepair && ` (${t("bios.policies.repairOn")})`}
                      </>
                    )}
                  </div>
                </div>
                <div className="text-xs text-muted">
                  {p.mode === "unique" && (p.rotateDays ? t("bios.policies.rotateEvery", { count: p.rotateDays }) : t("bios.policies.noRotate"))}
                  {p.mode === "shared" && t("bios.policies.sharedVersion", { count: p.sharedVersion })}
                </div>
                <PolicyBadge mode={p.mode} />
                {p.updatedBy && (
                  <span className="hidden text-xs text-muted lg:inline">
                    {t("bios.policies.updated", { who: p.updatedBy, when: formatDate(p.updatedAt, i18n.language) })}
                  </span>
                )}
                {can("bios.manage") && (
                  <Button size="sm" variant="secondary" icon={<Pencil className="size-3.5" />} onClick={() => setEdit(p)}>
                    {t("common.edit")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Card>
      {edit && (
        <PolicyDialog
          policy={edit}
          onClose={() => setEdit(null)}
          onSaved={(p) => {
            setNotice(t("bios.policies.saved", { group: p.groupName }));
            load();
          }}
        />
      )}
    </div>
  );
}

function Passwords() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [search, setSearch] = useState("");
  const [all, setAll] = useState(false);
  const [list, setList] = useState<BIOSPassword[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [reveal, setReveal] = useState<BIOSPassword | null>(null);
  const load = useCallback(() => {
    const q = new URLSearchParams();
    if (search.trim()) q.set("search", search.trim());
    if (all) q.set("all", "1");
    get<BIOSPassword[]>(`/bios/passwords?${q}`)
      .then((r) => {
        setList(r);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [search, all]);
  useEffect(() => {
    const id = setTimeout(load, 200);
    return () => clearTimeout(id);
  }, [load]);
  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      <Card
        title={t("bios.passwords.title")}
        description={t("bios.passwords.hint")}
        actions={
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-xs text-muted">
              <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} className="accent-primary" />
              {t("bios.passwords.showOld")}
            </label>
            <div className="relative">
              <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted" />
              <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("bios.passwords.search")} className="w-64 pl-8" aria-label={t("bios.passwords.search")} />
            </div>
          </div>
        }
      >
        {!list ? (
          <Spinner />
        ) : list.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted">{t("bios.passwords.none")}</p>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[760px] text-sm">
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th className="px-5 py-2.5 font-medium">{t("devices.device")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.passwords.state")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.passwords.source")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.passwords.since")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.passwords.lastShown")}</th>
                  <th className="px-5 py-2.5" />
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {list.map((p) => (
                  <tr key={p.id}>
                    <td className="px-5 py-2.5">
                      {p.deviceId ? (
                        <Link to={`/devices/${p.deviceId}?tab=bios`} className="font-medium hover:text-primary">
                          {p.hostname}
                        </Link>
                      ) : (
                        <span className="font-medium">{p.hostname}</span>
                      )}
                      <div className="text-xs text-muted">
                        {p.serial || "–"} · {p.groupName || t("bios.passwords.deleted")}
                      </div>
                    </td>
                    <td className="px-3 py-2.5">
                      <PasswordStateBadge state={p.state} />
                    </td>
                    <td className="px-3 py-2.5">{t(`bios.source.${p.source}`)}</td>
                    <td className="px-3 py-2.5 text-xs">{formatDate(p.activatedAt ?? p.createdAt, i18n.language)}</td>
                    <td className="px-3 py-2.5 text-xs text-muted">{p.revealedAt ? `${p.revealedBy} · ${timeAgo(p.revealedAt, i18n.language)}` : "–"}</td>
                    <td className="px-5 py-2.5 text-right">
                      {p.state !== "failed" && (
                        <Button size="sm" variant="secondary" icon={<Eye className="size-3.5" />} onClick={() => setReveal(p)}>
                          {t("bios.passwords.show")}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <p className="flex items-center gap-2 text-xs text-muted">
        <KeyRound className="size-3.5" />
        {t("bios.passwords.sealedNote")}
      </p>
      {reveal && (
        <RevealDialog
          password={reveal}
          onClose={() => {
            setReveal(null);
            load();
          }}
        />
      )}
    </div>
  );
}
