import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import {
  ArrowDown,
  ArrowUp,
  ChevronsUpDown,
  Cloud,
  CloudUpload,
  Columns3,
  Download,
  FileCog,
  FolderInput,
  Layers,
  FileDown,
  ListFilter,
  MonitorSmartphone,
  Plane,
  Plus,
  RefreshCw,
  ScanSearch,
  Search,
  Sparkles,
  TerminalSquare,
  X,
} from "lucide-react";
import { get, post, type BulkAction, type BulkResult, type Device, type DeviceGroup, type DeviceList, type DeviceSort, type GroupRules, type PowerActionKind } from "../../api";
import { useAuth } from "../../auth";
import { patchModules, useModules, type ModuleKey } from "../../modules";
import { Alert, Button, Input, Modal, PageHeader, Select, Spinner, formatDate, useErrorText } from "../../components/ui";
import { useGroups } from "../../components/GroupScope";
import { PowerDialog, actionIcon } from "../power/PowerDialog";
import { AddClient } from "./AddClient";
import { GroupForm } from "./Groups";
import { AssignPolicyDialog, BulkBar, DynamicChip, GroupSelect, ResultToast, barButton, downloadCsv, useAssignKinds, type Notice } from "./bulk";
import { MenuButton, Popover, type MenuItem } from "./popover";
import { filtersToRules, isIpOrCidr, platformName, useFacets } from "./rules";
import { IntuneCell } from "../intune/util";
import { RegisterDialog } from "../intune/autopilot";
import { EnrollDialog, useIntuneAccess } from "../intune/enroll";
import { KindIcon, StatusDot, timeAgo } from "./util";
import { useManagedByText, useSiteOptions } from "../../components/Sites";

const pageSize = 100;
/** The bulk API takes at most this many ids. */
const maxBulk = 5000;

type ColKey =
  | "device"
  | "status"
  | "os"
  | "osVersion"
  | "osBuild"
  | "ip"
  | "group"
  | "user"
  | "kind"
  | "model"
  | "agentVersion"
  | "patchMissing"
  | "intune"
  | "lastSeen"
  | "enrolled"
  | "site"
  | "managedBy";
type Column = { key: ColKey; sort?: DeviceSort; on: boolean; module?: ModuleKey[]; firstDesc?: boolean; className?: string };

const columns: Column[] = [
  { key: "device", sort: "hostname", on: true },
  { key: "status", sort: "status", on: true },
  { key: "os", sort: "os", on: true },
  { key: "osVersion", sort: "osVersion", on: false },
  { key: "osBuild", sort: "osBuild", on: true },
  { key: "ip", sort: "ip", on: true },
  { key: "group", sort: "group", on: true },
  { key: "user", sort: "user", on: true },
  { key: "kind", on: false },
  { key: "model", sort: "model", on: false },
  { key: "agentVersion", sort: "agentVersion", on: false },
  { key: "site", sort: "site", on: false },
  { key: "managedBy", on: false },
  { key: "patchMissing", sort: "patchMissing", on: true, module: patchModules, firstDesc: true, className: "text-right" },
  { key: "intune", on: true, module: ["intune"] },
  { key: "lastSeen", sort: "lastSeen", on: true, firstDesc: true },
  { key: "enrolled", sort: "enrolled", on: false, firstDesc: true },
];

const columnsKey = "fw.devices.columns";
function useColumns() {
  const [visible, setVisible] = useState<ColKey[]>(() => {
    try {
      const saved = JSON.parse(localStorage.getItem(columnsKey) ?? "null");
      if (Array.isArray(saved)) return saved.filter((k) => columns.some((c) => c.key === k));
    } catch {
      /* fall back to the defaults */
    }
    return columns.filter((c) => c.on).map((c) => c.key);
  });
  const set = (next: ColKey[]) => {
    const withDevice = next.includes("device") ? next : ["device" as ColKey, ...next];
    setVisible(withDevice);
    localStorage.setItem(columnsKey, JSON.stringify(withDevice));
  };
  const reset = () => {
    localStorage.removeItem(columnsKey);
    setVisible(columns.filter((c) => c.on).map((c) => c.key));
  };
  return { visible, set, reset };
}

/** URL parameters that filter the list; the same names go to the API. */
const filterKeys = ["search", "group", "platform", "status", "kind", "osName", "osVersion", "osBuild", "subnet", "domainJoined", "manufacturer", "model", "software", "site"] as const;
type FilterKey = (typeof filterKeys)[number];
const moreFilterKeys: FilterKey[] = ["site", "osVersion", "domainJoined", "manufacturer", "model"];

export function Devices() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const errorText = useErrorText();
  const [params, setParams] = useSearchParams();
  const [data, setData] = useState<DeviceList | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [allMatching, setAllMatching] = useState(false);
  const [selectingAll, setSelectingAll] = useState(false);
  const [moving, setMoving] = useState(false);
  const [assigning, setAssigning] = useState(false);
  const [power, setPower] = useState<PowerActionKind | null>(null);
  const [confirmCmd, setConfirmCmd] = useState<BulkAction | null>(null);
  const [cmdBusy, setCmdBusy] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [saveAsGroup, setSaveAsGroup] = useState<{ rules: GroupRules; skipped: string[] } | null>(null);
  const [adding, setAdding] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [reload, setReload] = useState(0);
  const groups = useGroups(reload);
  const facets = useFacets(reload);
  const sites = useSiteOptions();
  const cols = useColumns();
  const assignKinds = useAssignKinds();
  const manage = can("devices.manage");
  const powerOn = can("power.control") && on("power");
  // Intune bulk actions: enroll (part 3), Autopilot registration and CSV export (part 2).
  const { autopilot, enroll } = useIntuneAccess();
  const [intuneDialog, setIntuneDialog] = useState<"" | "enroll" | "register" | "export">("");

  const f = Object.fromEntries(filterKeys.map((k) => [k, params.get(k) ?? ""])) as Record<FilterKey, string>;
  const sort = (params.get("sort") as DeviceSort | null) ?? "hostname";
  const dir = params.get("dir") === "desc" ? "desc" : "asc";
  const page = Number(params.get("page") ?? "0");
  const [searchInput, setSearchInput] = useState(f.search);

  const setParam = (k: string, v: string) => setMany({ [k]: v });
  const setMany = (changes: Record<string, string>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(changes)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    if (!("page" in changes)) next.delete("page");
    setParams(next, { replace: true });
  };

  // Debounce the search box into the URL.
  useEffect(() => {
    const id = setTimeout(() => searchInput.trim() !== f.search && setParam("search", searchInput.trim()), 300);
    return () => clearTimeout(id);
  }, [searchInput]);
  useEffect(() => setSearchInput(f.search), [f.search]);

  const filterQuery = useMemo(() => {
    const q = new URLSearchParams();
    for (const k of filterKeys) if (f[k]) q.set(k, f[k]);
    return q;
  }, [params]);
  const filterString = filterQuery.toString();

  const query = useMemo(() => {
    const q = new URLSearchParams(filterQuery);
    q.set("limit", String(pageSize));
    q.set("offset", String(page * pageSize));
    q.set("sort", sort);
    q.set("dir", dir);
    return q.toString();
  }, [filterString, page, sort, dir]);

  const load = useCallback(() => {
    get<DeviceList>(`/devices?${query}`)
      .then((d) => {
        // Rows that did not change keep their object, so only changed rows render again.
        setData((prev) => keepUnchanged(prev, d));
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [query]);
  useEffect(load, [load, reload]);
  // Online status changes all the time; refresh quietly (not while the tab is hidden).
  useEffect(() => {
    const id = setInterval(() => !document.hidden && load(), 15000);
    return () => clearInterval(id);
  }, [load]);

  // A selection belongs to one result: other filters start a new one.
  useEffect(() => {
    setSelected(new Set());
    setAllMatching(false);
  }, [filterString]);

  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const pageSelected = items.filter((d) => selected.has(d.id)).length;
  const allOnPage = items.length > 0 && pageSelected === items.length;
  const headerBox = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (headerBox.current) headerBox.current.indeterminate = pageSelected > 0 && !allOnPage;
  }, [pageSelected, allOnPage]);

  const toggleAll = () => {
    const next = new Set(selected);
    for (const d of items) {
      if (allOnPage) next.delete(d.id);
      else next.add(d.id);
    }
    setSelected(next);
    setAllMatching(false);
  };
  const toggle = useCallback((id: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    setAllMatching(false);
  }, []);
  const filterByGroup = useCallback(
    (id: number) =>
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("group", String(id));
          next.delete("page");
          return next;
        },
        { replace: true },
      ),
    [setParams],
  );
  const clearSelection = () => {
    setSelected(new Set());
    setAllMatching(false);
  };

  // Fetches the ids of every matching device, page by page.
  const selectAllMatching = async () => {
    setSelectingAll(true);
    try {
      const ids = new Set<string>();
      let offset = 0;
      while (offset < Math.min(total, maxBulk)) {
        const q = new URLSearchParams(filterQuery);
        q.set("limit", "500");
        q.set("offset", String(offset));
        q.set("sort", sort);
        q.set("dir", dir);
        const r = await get<DeviceList>(`/devices?${q}`);
        r.items.forEach((d) => ids.add(d.id));
        if (r.items.length === 0) break;
        offset += r.items.length;
      }
      setSelected(ids);
      setAllMatching(ids.size >= total);
    } catch (e) {
      setNotice({ tone: "danger", title: t("bulk.selectFailed"), detail: errorText(e) });
    } finally {
      setSelectingAll(false);
    }
  };

  const sortBy = (c: Column) => {
    if (!c.sort) return;
    if (c.sort === sort) setMany({ sort: c.sort === "hostname" && dir === "desc" ? "" : c.sort, dir: dir === "asc" ? "desc" : "" });
    else setMany({ sort: c.sort === "hostname" ? "" : c.sort, dir: c.firstDesc ? "desc" : "" });
  };

  const ids = [...selected];
  const runCommand = async (action: BulkAction) => {
    setCmdBusy(true);
    try {
      const r = await post<BulkResult>("/devices/bulk", { ids, action });
      setNotice({ tone: r.done > 0 ? "success" : "warning", title: t(`bulk.commandDone.${action}`, { count: r.done }), result: r });
      setConfirmCmd(null);
      setReload((x) => x + 1);
    } catch (e) {
      setConfirmCmd(null);
      setNotice({ tone: "danger", title: t(`bulk.commandFailed`), detail: errorText(e) });
    } finally {
      setCmdBusy(false);
    }
  };

  const exportCsv = async (selection: boolean) => {
    setExporting(true);
    try {
      const q = new URLSearchParams(filterQuery);
      q.set("sort", sort);
      q.set("dir", dir);
      // "All matching" exports by filter; a hand-picked selection posts its ids.
      await downloadCsv(q, selection && !allMatching ? ids : undefined);
    } catch (e) {
      setNotice({ tone: "danger", title: t("bulk.exportFailed"), detail: errorText(e) });
    } finally {
      setExporting(false);
    }
  };

  const commandItems: MenuItem[] = [];
  if (manage) {
    commandItems.push({
      key: "inventory",
      label: t("bulk.commands.inventory"),
      hint: t("bulk.commandHints.inventory"),
      icon: <RefreshCw className="size-4" />,
      onSelect: () => setConfirmCmd("inventory"),
    });
    commandItems.push({
      key: "fullScan",
      label: t("bulk.commands.fullScan"),
      hint: t("bulk.commandHints.fullScan"),
      icon: <ScanSearch className="size-4" />,
      onSelect: () => setConfirmCmd("fullScan"),
    });
    if (on(patchModules))
      commandItems.push({
        key: "patchScan",
        label: t("bulk.commands.patchScan"),
        hint: t("bulk.commandHints.patchScan"),
        icon: <ScanSearch className="size-4" />,
        onSelect: () => setConfirmCmd("patchScan"),
      });
    if (on("configurations"))
      commandItems.push({
        key: "configApply",
        label: t("bulk.commands.configApply"),
        hint: t("bulk.commandHints.configApply"),
        icon: <FileCog className="size-4" />,
        onSelect: () => setConfirmCmd("configApply"),
      });
  }
  if (powerOn) {
    if (commandItems.length) commandItems.push({ key: "sep", separator: true, label: t("bulk.powerHeading") });
    for (const a of ["restart", "shutdown", "wake"] as PowerActionKind[]) {
      const Icon = actionIcon[a];
      commandItems.push({ key: a, label: t(`power.actions.${a}`), icon: <Icon className="size-4" />, danger: a === "shutdown", onSelect: () => setPower(a) });
    }
  }

  const intuneItems: MenuItem[] = [];
  if (enroll) intuneItems.push({ key: "enroll", label: t("intune.enroll.bulk"), hint: t("intune.enroll.bulkHint"), icon: <CloudUpload className="size-4" />, onSelect: () => setIntuneDialog("enroll") });
  if (autopilot) {
    if (intuneItems.length) intuneItems.push({ key: "sep-ap", separator: true, label: t("intune.sources.autopilot") });
    intuneItems.push({ key: "register", label: t("intune.registration.bulkRegister"), icon: <Plane className="size-4" />, onSelect: () => setIntuneDialog("register") });
    intuneItems.push({ key: "export", label: t("intune.registration.bulkExport"), icon: <FileDown className="size-4" />, onSelect: () => setIntuneDialog("export") });
  }
  const selectedRows = items.filter((d) => selected.has(d.id));
  const intuneDone = (title: string) => {
    setIntuneDialog("");
    setNotice({ tone: "success", title });
    setReload((r) => r + 1);
  };

  const visibleCols = useMemo(() => columns.filter((c) => cols.visible.includes(c.key) && (!c.module || on(c.module))), [cols.visible, on]);
  const groupById = useMemo(() => new Map((groups ?? []).map((g) => [g.id, g])), [groups]);
  const activeFilters = filterKeys.filter((k) => f[k]);
  const ruleable = activeFilters.filter((k) => !["search", "group", "status", "software", "site"].includes(k));
  const moreActive = moreFilterKeys.filter((k) => f[k]).length;
  const filterLabel = (k: FilterKey): string => {
    const v = f[k];
    switch (k) {
      case "group":
        return groupById.get(Number(v))?.name ?? v;
      case "platform":
        return platformName(v);
      case "status":
        return t(`devices.${v}`, { defaultValue: v });
      case "kind":
        return t(`devices.kinds.${v}`, { defaultValue: v });
      case "domainJoined":
        return v === "true" ? t("rules.joined") : t("rules.notJoined");
      case "site":
        return v === "none" ? t("devices.unknownSite") : ((sites ?? []).find((x) => String(x.id) === v)?.name ?? t("devices.siteNumber", { id: v }));
      default:
        return v;
    }
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("devices.title")}
        description={t("devices.subtitle")}
        actions={
          <>
            <Button variant="secondary" icon={<RefreshCw className="size-4" />} onClick={() => setReload((r) => r + 1)}>
              {t("common.refresh")}
            </Button>
            {manage && (
              <Button icon={<Plus className="size-4" />} onClick={() => setAdding(true)}>
                {t("addClient.button")}
              </Button>
            )}
          </>
        }
      />
      {error && <Alert tone="danger">{error}</Alert>}

      <section className="rounded-lg border border-line bg-surface shadow-card" aria-label={t("devices.listLabel")}>
        {/* Toolbar: search, filters, columns, export */}
        <div className="space-y-3 border-b border-line px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[220px] flex-1 sm:max-w-md">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
              <Input
                type="search"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder={t("devices.searchPlaceholder")}
                className="pl-9"
                aria-label={t("devices.search")}
              />
            </div>
            <div className="ml-auto flex items-center gap-2">
              <ColumnChooser visible={cols.visible} onChange={cols.set} onReset={cols.reset} />
              <Button variant="secondary" icon={<Download className="size-4" />} loading={exporting && selected.size === 0} onClick={() => exportCsv(false)} disabled={total === 0}>
                <span className="hidden sm:inline">{t("bulk.exportList")}</span>
                <span className="sr-only sm:hidden">{t("bulk.exportList")}</span>
              </Button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t("devices.filters")}>
            <FilterSelect label={t("devices.group")} value={f.group} onChange={(v) => setParam("group", v)}>
              <option value="">{t("devices.allGroups")}</option>
              <GroupOptions groups={groups ?? []} />
            </FilterSelect>
            <FilterSelect label={t("devices.platform")} value={f.platform} onChange={(v) => setParam("platform", v)}>
              <option value="">{t("devices.allPlatforms")}</option>
              <option value="windows">Windows</option>
              <option value="linux">Linux</option>
              <option value="macos">macOS</option>
            </FilterSelect>
            <FilterSelect label={t("devices.status")} value={f.status} onChange={(v) => setParam("status", v)}>
              <option value="">{t("devices.anyStatus")}</option>
              <option value="online">{t("devices.online")}</option>
              <option value="offline">{t("devices.offline")}</option>
            </FilterSelect>
            <FilterSelect label={t("devices.kind")} value={f.kind} onChange={(v) => setParam("kind", v)}>
              <option value="">{t("devices.anyKind")}</option>
              {(["workstation", "server", "hypervisor"] as const).map((k) => (
                <option key={k} value={k}>
                  {t(`devices.kinds.${k}`)}
                </option>
              ))}
            </FilterSelect>
            <FilterSelect label={t("devices.os")} value={f.osName} onChange={(v) => setMany({ osName: v, osBuild: "" })}>
              <option value="">{t("devices.anyOs")}</option>
              {withCurrent(facets?.osNames, f.osName).map((o) => (
                <option key={o.value} value={o.value}>
                  {o.value} ({o.count})
                </option>
              ))}
            </FilterSelect>
            <FilterSelect label={t("devices.build")} value={f.osBuild} onChange={(v) => setParam("osBuild", v)}>
              <option value="">{t("devices.anyBuild")}</option>
              {withCurrent(
                facets?.osBuilds.filter((b) => !f.osName || b.osName.toLowerCase() === f.osName.toLowerCase()),
                f.osBuild,
              ).map((o) => (
                <option key={o.value + ("osName" in o ? o.osName : "")} value={o.value}>
                  {"osName" in o && o.osName ? t("devices.buildOption", { build: o.value, os: o.osName, count: o.count }) : o.value}
                </option>
              ))}
            </FilterSelect>
            <SubnetFilter value={f.subnet} suggestions={facets?.subnets.map((s) => s.value) ?? []} onApply={(v) => setParam("subnet", v)} />
            <Popover
              label={t("devices.moreFilters")}
              className="w-[min(340px,calc(100vw-32px))] p-4"
              trigger={({ open, id, toggle, ref }) => (
                <button ref={ref} type="button" aria-expanded={open} aria-controls={open ? id : undefined} onClick={toggle} className={filterButton(moreActive > 0)}>
                  <ListFilter className="size-4" />
                  {t("devices.moreFilters")}
                  {moreActive > 0 && <span className="rounded-full bg-primary px-1.5 text-[11px] leading-4 font-semibold text-primary-contrast">{moreActive}</span>}
                </button>
              )}
            >
              {() => (
                <div className="space-y-3">
                  <MoreField label={t("devices.site")}>
                    {(id) => (
                      <Select id={id} value={f.site} onChange={(e) => setParam("site", e.target.value)}>
                        <option value="">{t("devices.allSites")}</option>
                        <option value="none">{t("devices.unknownSite")}</option>
                        {(sites ?? []).map((x) => (
                          <option key={x.id} value={x.id}>
                            {x.name}
                          </option>
                        ))}
                        {f.site && f.site !== "none" && !(sites ?? []).some((x) => String(x.id) === f.site) && <option value={f.site}>{t("devices.siteNumber", { id: f.site })}</option>}
                      </Select>
                    )}
                  </MoreField>
                  <MoreField label={t("devices.osVersion")}>
                    {(id) => (
                      <Select id={id} value={f.osVersion} onChange={(e) => setParam("osVersion", e.target.value)}>
                        <option value="">{t("devices.anyValue")}</option>
                        {withCurrent(
                          facets?.osVersions.filter((v) => !f.osName || v.osName.toLowerCase() === f.osName.toLowerCase()),
                          f.osVersion,
                        ).map((o) => (
                          <option key={o.value + ("osName" in o ? o.osName : "")} value={o.value}>
                            {"osName" in o && o.osName ? t("devices.buildOption", { build: o.value, os: o.osName, count: o.count }) : o.value}
                          </option>
                        ))}
                      </Select>
                    )}
                  </MoreField>
                  <MoreField label={t("devices.domain")}>
                    {(id) => (
                      <Select id={id} value={f.domainJoined} onChange={(e) => setParam("domainJoined", e.target.value)}>
                        <option value="">{t("devices.anyValue")}</option>
                        <option value="true">{t("rules.joined")}</option>
                        <option value="false">{t("rules.notJoined")}</option>
                      </Select>
                    )}
                  </MoreField>
                  <MoreField label={t("devices.manufacturer")}>
                    {(id) => (
                      <Select id={id} value={f.manufacturer} onChange={(e) => setParam("manufacturer", e.target.value)}>
                        <option value="">{t("devices.anyValue")}</option>
                        {withCurrent(facets?.manufacturers, f.manufacturer).map((o) => (
                          <option key={o.value} value={o.value}>
                            {o.value} ({o.count})
                          </option>
                        ))}
                      </Select>
                    )}
                  </MoreField>
                  <MoreField label={t("devices.model")}>
                    {(id) => (
                      <Select id={id} value={f.model} onChange={(e) => setParam("model", e.target.value)}>
                        <option value="">{t("devices.anyValue")}</option>
                        {withCurrent(facets?.models, f.model).map((o) => (
                          <option key={o.value} value={o.value}>
                            {o.value} ({o.count})
                          </option>
                        ))}
                      </Select>
                    )}
                  </MoreField>
                </div>
              )}
            </Popover>
          </div>

          {activeFilters.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
              <span className="mr-1 text-xs text-muted">{t("devices.activeFilters")}</span>
              {activeFilters.map((k) => (
                <span key={k} className="inline-flex h-7 items-center gap-1 rounded-full border border-line bg-surface-muted pr-1 pl-2.5 text-xs">
                  <span className="text-muted">{t(`devices.filterNames.${k}`)}</span>
                  <span className={`font-medium ${k === "subnet" || k === "osBuild" ? "font-mono" : ""}`}>{filterLabel(k)}</span>
                  <button
                    type="button"
                    onClick={() => setParam(k, "")}
                    aria-label={t("devices.removeFilter", { name: t(`devices.filterNames.${k}`), value: filterLabel(k) })}
                    className="grid size-5 place-items-center rounded-full text-muted outline-none hover:bg-line hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
                  >
                    <X className="size-3" />
                  </button>
                </span>
              ))}
              <button
                type="button"
                onClick={() => {
                  setSearchInput("");
                  setMany(Object.fromEntries(filterKeys.map((k) => [k, ""])));
                }}
                className="ml-1 rounded-md px-1.5 py-1 text-xs font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
              >
                {t("devices.clearFilters")}
              </button>
              {can("groups.manage") && (
                <Button
                  size="sm"
                  variant="secondary"
                  className="ml-auto"
                  icon={<Sparkles className="size-4 text-primary" />}
                  disabled={ruleable.length === 0}
                  title={ruleable.length === 0 ? t("devices.saveAsGroupNone") : t("devices.saveAsGroupHint")}
                  onClick={() => setSaveAsGroup(filtersToRules(filterQuery))}
                >
                  {t("devices.saveAsGroup")}
                </Button>
              )}
            </div>
          )}
        </div>

        {!data ? (
          <Spinner />
        ) : items.length === 0 ? (
          <div className="grid place-items-center px-4 py-16 text-center">
            <MonitorSmartphone className="size-10 text-muted" strokeWidth={1.5} />
            <p className="mt-3 font-medium">{activeFilters.length ? t("devices.noMatch") : t("devices.empty")}</p>
            {!activeFilters.length && <p className="mt-1 max-w-sm text-sm text-muted">{t("devices.emptyHint")}</p>}
            {!activeFilters.length && manage && (
              <Button className="mt-4" icon={<Plus className="size-4" />} onClick={() => setAdding(true)}>
                {t("addClient.button")}
              </Button>
            )}
          </div>
        ) : (
          <div className={`max-h-[max(28rem,calc(100dvh-22rem))] overflow-auto overscroll-x-contain ${selected.size > 0 ? "pb-16" : ""}`}>
            <table className="w-full min-w-[960px] border-separate border-spacing-0 text-sm">
              <caption className="sr-only">{t("devices.tableCaption", { count: total })}</caption>
              <thead>
                <tr className="text-left text-xs text-muted">
                  <th scope="col" className={`${headCell} left-0 z-20 w-12 min-w-12 max-w-12 pr-0 pl-4`}>
                    <input ref={headerBox} type="checkbox" className="size-4 cursor-pointer accent-primary" checked={allOnPage} onChange={toggleAll} aria-label={t("devices.selectAll")} />
                  </th>
                  {visibleCols.map((c) => {
                    const active = c.sort === sort;
                    return (
                      <th
                        key={c.key}
                        scope="col"
                        aria-sort={c.sort ? (active ? (dir === "asc" ? "ascending" : "descending") : "none") : undefined}
                        className={`${headCell} ${c.key === "device" ? "left-12 z-20 min-w-44" : "z-10"} ${c.className ?? ""}`}
                      >
                        {c.sort ? (
                          <button
                            type="button"
                            onClick={() => sortBy(c)}
                            className={`group/sort -mx-1.5 inline-flex items-center gap-1 rounded px-1.5 py-1 font-medium whitespace-nowrap outline-none hover:text-fg focus-visible:ring-2 focus-visible:ring-primary ${active ? "text-fg" : ""}`}
                          >
                            {t(`devices.columns.${c.key}`)}
                            {active ? (
                              dir === "asc" ? (
                                <ArrowUp className="size-3.5 text-primary" aria-hidden />
                              ) : (
                                <ArrowDown className="size-3.5 text-primary" aria-hidden />
                              )
                            ) : (
                              <ChevronsUpDown className="size-3.5 opacity-0 transition-opacity group-hover/sort:opacity-60 group-focus-visible/sort:opacity-60" aria-hidden />
                            )}
                          </button>
                        ) : (
                          <span className="font-medium whitespace-nowrap">{t(`devices.columns.${c.key}`)}</span>
                        )}
                      </th>
                    );
                  })}
                </tr>
              </thead>
              <tbody>
                {items.map((d) => (
                  <DeviceRow key={d.id} d={d} sel={selected.has(d.id)} cols={visibleCols} lang={i18n.language} onToggle={toggle} onGroup={filterByGroup} />
                ))}
              </tbody>
            </table>
          </div>
        )}
        {data && total > 0 && (
          <footer className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-4 py-2.5 text-sm text-muted">
            <span className="tabular-nums">{t("devices.pageInfo", { from: page * pageSize + 1, to: Math.min(total, (page + 1) * pageSize), total })}</span>
            {total > pageSize && (
              <div className="flex gap-2">
                <Button variant="secondary" size="sm" disabled={page === 0} onClick={() => setParam("page", String(page - 1))}>
                  {t("devices.previous")}
                </Button>
                <Button variant="secondary" size="sm" disabled={(page + 1) * pageSize >= total} onClick={() => setParam("page", String(page + 1))}>
                  {t("devices.next")}
                </Button>
              </div>
            )}
          </footer>
        )}
      </section>

      {selected.size > 0 && (
        <BulkBar
          count={selected.size}
          total={Math.min(total, maxBulk)}
          allMatching={allMatching}
          selectingAll={selectingAll}
          onSelectAllMatching={total > items.length ? selectAllMatching : null}
          onClear={clearSelection}
        >
          {manage && (
            <button type="button" className={barButton} onClick={() => setMoving(true)} aria-label={t("devices.moveTo")}>
              <FolderInput className="size-4" />
              <span className="hidden md:inline">{t("devices.moveTo")}</span>
            </button>
          )}
          {assignKinds.length > 0 && (
            <button type="button" className={barButton} onClick={() => setAssigning(true)} aria-label={t("assign.button")}>
              <Layers className="size-4" />
              <span className="hidden md:inline">{t("assign.button")}</span>
            </button>
          )}
          {commandItems.length > 0 && (
            <MenuButton label={t("bulk.commandsButton")} icon={<TerminalSquare className="size-4" />} items={commandItems} side="top" buttonClassName={barButton} iconOnlyBelow="md" />
          )}
          {intuneItems.length > 0 && <MenuButton label={t("intune.bulkMenu")} icon={<Cloud className="size-4" />} items={intuneItems} side="top" buttonClassName={barButton} iconOnlyBelow="md" />}
          <button type="button" className={barButton} onClick={() => exportCsv(true)} disabled={exporting} aria-label={t("bulk.exportSelection")}>
            <Download className="size-4" />
            <span className="hidden md:inline">{t("bulk.exportShort")}</span>
          </button>
        </BulkBar>
      )}

      <ResultToast notice={notice} onClose={() => setNotice(null)} />

      {enroll && (
        <EnrollDialog
          open={intuneDialog === "enroll"}
          ids={ids}
          known={selectedRows.map((d) => ({ id: d.id, hostname: d.hostname, platform: d.platform, online: d.online, enrolled: !!(d.intune?.enrolled || d.intune?.mdmEnrolled), inAutopilot: !!d.intune?.autopilot }))}
          onClose={() => setIntuneDialog("")}
          onDone={intuneDone}
        />
      )}
      {autopilot && (
        <RegisterDialog
          open={intuneDialog === "register" || intuneDialog === "export"}
          mode={intuneDialog === "export" ? "export" : "register"}
          ids={ids}
          known={selectedRows.map((d) => ({ id: d.id, hostname: d.hostname, platform: d.platform, groupId: d.groupId, groupName: d.groupName, inAutopilot: !!d.intune?.autopilot }))}
          onClose={() => setIntuneDialog("")}
          onDone={intuneDone}
        />
      )}

      <MoveDialog
        open={moving}
        ids={ids}
        onClose={() => setMoving(false)}
        onDone={() => {
          setMoving(false);
          setNotice({ tone: "success", title: t("bulk.moved", { count: ids.length }) });
          clearSelection();
          setReload((r) => r + 1);
        }}
      />
      <AssignPolicyDialog
        open={assigning}
        ids={ids}
        onClose={() => setAssigning(false)}
        onDone={(n) => {
          setAssigning(false);
          setNotice(n);
        }}
      />
      <Modal
        open={!!confirmCmd}
        onClose={() => setConfirmCmd(null)}
        title={confirmCmd ? t(`bulk.commands.${confirmCmd}`) : ""}
        footer={
          <>
            <Button variant="secondary" onClick={() => setConfirmCmd(null)}>
              {t("common.cancel")}
            </Button>
            <Button loading={cmdBusy} onClick={() => confirmCmd && runCommand(confirmCmd)}>
              {confirmCmd ? t(`bulk.commandRun.${confirmCmd}`, { count: ids.length }) : ""}
            </Button>
          </>
        }
      >
        <p className="text-sm">{confirmCmd && t(`bulk.commandConfirm.${confirmCmd}`, { count: ids.length })}</p>
        <p className="text-sm text-muted">{t("bulk.offlineNote")}</p>
      </Modal>
      <PowerDialog
        action={power}
        deviceIds={ids}
        label={t("bulk.devicesLabel", { count: ids.length })}
        onClose={() => setPower(null)}
        onDone={(message) => {
          setPower(null);
          setNotice({ tone: "success", title: message });
        }}
      />
      {saveAsGroup && (
        <GroupForm
          editing="new"
          prefill={saveAsGroup}
          onClose={() => setSaveAsGroup(null)}
          onSaved={() => {
            setSaveAsGroup(null);
            setNotice({ tone: "success", title: t("groups.dynamicSaved") });
            setReload((r) => r + 1);
          }}
        />
      )}
      <AddClient
        open={adding}
        onClose={() => {
          setAdding(false);
          setReload((r) => r + 1);
        }}
      />
    </div>
  );
}

/** The new list with the row objects of prev that did not change; prev itself when nothing changed. */
function keepUnchanged(prev: DeviceList | null, next: DeviceList): DeviceList {
  if (!prev) return next;
  const old = new Map(prev.items.map((d) => [d.id, d]));
  let same = prev.total === next.total && prev.items.length === next.items.length;
  const items = next.items.map((d, i) => {
    const o = old.get(d.id);
    if (o && JSON.stringify(o) === JSON.stringify(d)) {
      if (prev.items[i] !== o) same = false;
      return o;
    }
    same = false;
    return d;
  });
  return same ? prev : { ...next, items };
}

/** One row of the list; renders again only when its device, selection or columns change. */
const DeviceRow = memo(function DeviceRow({
  d,
  sel,
  cols,
  lang,
  onToggle,
  onGroup,
}: {
  d: Device;
  sel: boolean;
  cols: Column[];
  lang: string;
  onToggle: (id: string) => void;
  onGroup: (id: number) => void;
}) {
  const { t } = useTranslation();
  const bg = sel ? "bg-[color-mix(in_srgb,var(--fw-primary)_7%,var(--fw-surface))]" : "bg-surface group-hover/row:bg-[color-mix(in_srgb,var(--fw-surface-muted)_65%,var(--fw-surface))]";
  return (
    <tr className="group/row" aria-selected={sel}>
      <td className={`${bodyCell} ${bg} sticky left-0 z-[5] w-12 min-w-12 max-w-12 pr-0 pl-4 ${sel ? "shadow-[inset_3px_0_0_var(--fw-primary)]" : ""}`}>
        <input type="checkbox" className="size-4 cursor-pointer accent-primary" checked={sel} onChange={() => onToggle(d.id)} aria-label={t("devices.selectOne", { name: d.hostname })} />
      </td>
      {cols.map((c) => (
        <td key={c.key} className={`${bodyCell} ${bg} ${c.key === "device" ? "sticky left-12 z-[5]" : ""} ${c.className ?? ""}`}>
          <Cell col={c.key} d={d} lang={lang} onGroup={onGroup} />
        </td>
      ))}
    </tr>
  );
});

const headCell = "sticky top-0 border-b border-line bg-surface px-3 py-2 font-medium";
const bodyCell = "border-b border-line px-3 py-2.5 align-middle transition-colors";

const filterButton = (active: boolean) =>
  `inline-flex h-8 items-center gap-1.5 rounded-md border px-2.5 text-sm font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-1 focus-visible:ring-offset-surface ${
    active ? "border-primary/40 bg-primary/5 text-primary" : "border-line bg-surface text-fg hover:bg-surface-muted"
  }`;

function FilterSelect({ label, value, onChange, children }: { label: string; value: string; onChange: (v: string) => void; children: ReactNode }) {
  return (
    <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} className={`${filterButton(!!value)} max-w-[11rem] cursor-pointer truncate pr-7`}>
      {children}
    </select>
  );
}

function GroupOptions({ groups }: { groups: DeviceGroup[] }) {
  const { t } = useTranslation();
  const statics = groups.filter((g) => !g.dynamic);
  const dynamics = groups.filter((g) => g.dynamic);
  if (dynamics.length === 0)
    return (
      <>
        {statics.map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
          </option>
        ))}
      </>
    );
  return (
    <>
      <optgroup label={t("groups.staticGroups")}>
        {statics.map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
          </option>
        ))}
      </optgroup>
      <optgroup label={t("groups.dynamicGroups")}>
        {dynamics.map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
          </option>
        ))}
      </optgroup>
    </>
  );
}

/** Facet values plus the current value, so a filter from a link still shows. */
function withCurrent<T extends { value: string; count: number }>(list: T[] | undefined, current: string): (T | { value: string; count: number })[] {
  const l: (T | { value: string; count: number })[] = list ?? [];
  if (current && !l.some((x) => x.value === current)) return [{ value: current, count: 0 }, ...l];
  return l;
}

function MoreField({ label, children }: { label: string; children: (id: string) => ReactNode }) {
  const id = `more-${label.replace(/\W/g, "")}`;
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-xs font-medium text-muted">
        {label}
      </label>
      {children(id)}
    </div>
  );
}

function SubnetFilter({ value, suggestions, onApply }: { value: string; suggestions: string[]; onApply: (v: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  const [invalid, setInvalid] = useState(false);
  useEffect(() => {
    setText(value);
    setInvalid(false);
  }, [value]);
  const apply = () => {
    const v = text.trim();
    if (v === value) return;
    // The list filters on one range (GET /devices?subnet=); lists of ranges are for group rules.
    if (v && !isIpOrCidr(v)) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    onApply(v);
  };
  return (
    <div className="relative">
      <input
        type="text"
        inputMode="decimal"
        spellCheck={false}
        list="subnet-suggestions"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          if (invalid) setInvalid(false);
        }}
        onBlur={apply}
        onKeyDown={(e) => e.key === "Enter" && apply()}
        placeholder={t("devices.subnetPlaceholder")}
        aria-label={t("devices.subnet")}
        aria-invalid={invalid}
        aria-describedby={invalid ? "subnet-error" : undefined}
        className={`${filterButton(!!value)} w-44 cursor-text font-mono text-[13px] placeholder:font-sans placeholder:text-sm placeholder:font-normal placeholder:text-muted/80 ${invalid ? "border-danger text-danger focus-visible:ring-danger" : ""}`}
      />
      <datalist id="subnet-suggestions">
        {suggestions.map((s) => (
          <option key={s} value={s} />
        ))}
      </datalist>
      {invalid && (
        <p id="subnet-error" role="alert" className="absolute top-full left-0 z-10 mt-1 rounded-md bg-danger px-2 py-1 text-xs whitespace-nowrap text-white shadow-pop">
          {t("devices.subnetInvalid")}
        </p>
      )}
    </div>
  );
}

function ColumnChooser({ visible, onChange, onReset }: { visible: ColKey[]; onChange: (v: ColKey[]) => void; onReset: () => void }) {
  const { t } = useTranslation();
  const { on } = useModules();
  const available = columns.filter((c) => !c.module || on(c.module));
  return (
    <Popover
      label={t("devices.columnsTitle")}
      align="end"
      className="w-64 p-1.5"
      trigger={({ open, id, toggle, ref }) => (
        <button
          ref={ref}
          type="button"
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          onClick={toggle}
          className="inline-flex h-9 items-center gap-2 rounded-md border border-line bg-surface px-3 text-sm font-medium text-fg outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
        >
          <Columns3 className="size-4" />
          <span className="hidden sm:inline">{t("devices.columnsButton")}</span>
          <span className="sr-only sm:hidden">{t("devices.columnsButton")}</span>
        </button>
      )}
    >
      {() => (
        <div>
          <p className="px-2 pt-1.5 pb-1 text-xs font-medium text-muted">{t("devices.columnsTitle")}</p>
          <ul className="max-h-[min(34rem,60vh)] overflow-y-auto">
            {available.map((c) => (
              <li key={c.key}>
                <label className={`flex items-center gap-2.5 rounded-md px-2 py-1.5 text-sm ${c.key === "device" ? "text-muted" : "cursor-pointer hover:bg-surface-muted"}`}>
                  <input
                    type="checkbox"
                    className="size-4 accent-primary"
                    checked={visible.includes(c.key)}
                    disabled={c.key === "device"}
                    onChange={(e) => onChange(e.target.checked ? columns.map((x) => x.key).filter((k) => k === c.key || visible.includes(k)) : visible.filter((k) => k !== c.key))}
                  />
                  {t(`devices.columns.${c.key}`)}
                </label>
              </li>
            ))}
          </ul>
          <div className="mt-1 border-t border-line px-1 pt-1">
            <button
              type="button"
              onClick={onReset}
              className="w-full rounded-md px-2 py-1.5 text-left text-sm text-primary outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary"
            >
              {t("devices.columnsReset")}
            </button>
          </div>
        </div>
      )}
    </Popover>
  );
}

function Cell({ col, d, lang, onGroup }: { col: ColKey; d: Device; lang: string; onGroup: (id: number) => void }) {
  const { t } = useTranslation();
  const managedBy = useManagedByText();
  const dash = <span className="text-muted">–</span>;
  switch (col) {
    case "device":
      return (
        <Link to={`/devices/${d.id}`} className="group/link -my-1 flex items-center gap-2.5 rounded-md py-1 outline-none focus-visible:ring-2 focus-visible:ring-primary">
          <span className="grid size-8 shrink-0 place-items-center rounded-md bg-surface-muted text-muted group-hover/link:text-primary">
            <KindIcon device={d} />
          </span>
          <span className="min-w-0">
            <span className="block truncate font-mono text-[13px] font-semibold group-hover/link:text-primary">{d.hostname}</span>
            {d.domainJoined && d.domain ? <span className="block truncate text-xs text-muted">{d.domain}</span> : null}
          </span>
        </Link>
      );
    case "status":
      return <StatusDot online={d.online} />;
    case "os":
      return (
        <span className="block max-w-48 truncate" title={d.osName}>
          {d.osName || "–"}
        </span>
      );
    case "osVersion":
      return d.osVersion ? <span className="font-mono text-[13px] text-muted tabular-nums">{d.osVersion}</span> : dash;
    case "osBuild":
      return d.osBuild ? <span className="font-mono text-[13px] tabular-nums">{d.osBuild}</span> : dash;
    case "ip": {
      const ip = d.ip || d.localIps?.[0] || d.remoteIp;
      return ip ? <span className="font-mono text-[13px] tabular-nums">{ip}</span> : dash;
    }
    case "group": {
      const dyn = d.dynamicGroups ?? [];
      return (
        <div className="flex items-center gap-1 whitespace-nowrap">
          <span className="mr-0.5 max-w-36 truncate">{d.groupName}</span>
          {dyn.slice(0, 1).map((g) => (
            <DynamicChip key={g.id} name={g.name} onClick={() => onGroup(g.id)} />
          ))}
          {dyn.length > 1 && (
            <span
              className="rounded-full bg-surface-muted px-1.5 text-[11px] leading-5 font-medium text-muted"
              title={dyn
                .slice(1)
                .map((g) => g.name)
                .join(", ")}
            >
              {t("devices.moreGroups", { count: dyn.length - 1 })}
            </span>
          )}
        </div>
      );
    }
    case "user":
      return d.loggedInUser ? <span className="block max-w-44 truncate">{d.loggedInUser}</span> : dash;
    case "kind":
      return <span className="whitespace-nowrap">{t(`devices.kinds.${d.kind}`)}</span>;
    case "model":
      return d.model || d.manufacturer ? (
        <span className="block max-w-56">
          <span className="block truncate">{d.model || "–"}</span>
          <span className="block truncate text-xs text-muted">{d.manufacturer}</span>
        </span>
      ) : (
        dash
      );
    case "agentVersion":
      return d.agentVersion ? <span className="font-mono text-[13px] text-muted">{d.agentVersion}</span> : dash;
    case "patchMissing":
      if (d.patchScanAt == null && !d.patchMissing) return dash;
      return d.patchMissing > 0 ? (
        <Link
          to={`/devices/${d.id}?tab=updates`}
          title={t("devices.showMissing")}
          className={`inline-flex min-w-7 justify-center rounded-md px-1.5 py-0.5 text-xs font-semibold tabular-nums hover:ring-1 hover:ring-current ${d.patchMissing >= 10 ? "bg-danger/10 text-danger" : "bg-warning/10 text-warning"}`}
        >
          {d.patchMissing}
        </Link>
      ) : (
        <span className="text-xs text-success">{t("devices.upToDate")}</span>
      );
    case "intune":
      return <IntuneCell intune={d.intune} />;
    case "lastSeen":
      return <span className="whitespace-nowrap text-muted">{d.online ? t("devices.now") : timeAgo(d.lastSeenAt, lang)}</span>;
    case "enrolled":
      return <span className="whitespace-nowrap text-muted">{formatDate(d.enrolledAt, lang)}</span>;
    case "site":
      return d.siteName ? <span className="block max-w-[160px] truncate">{d.siteName}</span> : d.siteId === null ? <span className="text-muted">{t("devices.unknownSite")}</span> : dash;
    case "managedBy":
      return <span className="block max-w-[180px] truncate text-muted">{managedBy(d.managedBy, d.online)}</span>;
  }
}

export function MoveDialog({ open, ids, onClose, onDone }: { open: boolean; ids: string[]; onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const groups = useGroups(open ? 1 : 0);
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setError(null);
    setTarget("");
  }, [open]);
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("devices.moveTitle", { count: ids.length })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            loading={busy}
            disabled={!target}
            onClick={() => {
              setBusy(true);
              post("/devices/move", { ids, groupId: Number(target) })
                .then(onDone)
                .catch((e) => setError(errorText(e)))
                .finally(() => setBusy(false));
            }}
          >
            {t("devices.move")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <GroupSelect groups={groups ?? []} value={target} onChange={setTarget} allowDynamic={false} label={t("devices.group")} />
      {(groups ?? []).some((g) => g.dynamic) && <p className="text-xs text-muted">{t("devices.moveDynamicHint")}</p>}
    </Modal>
  );
}
