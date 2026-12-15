// Device detail > Intune: the Intune and Autopilot record matched to this device,
// plus the hardware hash and Autopilot registration (part 2).
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2, CloudOff, ExternalLink, Fingerprint, Pencil, RefreshCw, Send, Trash2, TriangleAlert } from "lucide-react";
import { ApiError, intuneApi, type Device, type DeviceIntuneInfo } from "../../api";
import { Alert, Badge, Button, Card, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { ComplianceBadge, intuneDeviceUrl } from "./util";
import { GroupTagDialog, ImportStatusBadge, ImportTimeline, RegisterDialog, RemoveAutopilotDialog } from "./autopilot";
import { useIntuneAccess } from "./enroll";
import { ActionsCard, MdmCard } from "./DeviceMdm";

const emptyInfo: DeviceIntuneInfo = { inIntune: false, hashPresent: false, hashCollectedAt: null, hashError: "", entraDeviceId: "", lastImport: null };

export function DeviceIntuneTab({ device }: { device: Device }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const { autopilot: allowed, enroll, actions, settings } = useIntuneAccess();
  const [row, setRow] = useState<DeviceIntuneInfo | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [dialog, setDialog] = useState<"" | "register" | "tag" | "remove">("");

  const load = useCallback(() => {
    intuneApi
      .device(device.id)
      .then((r) => setRow({ ...emptyInfo, ...r, inIntune: r.inIntune ?? !!(r.intuneId || r.autopilotId) }))
      .catch((e) => {
        // Servers before part 2 answer 404 when the device is not in Intune.
        if (e instanceof ApiError && (e.code === "not_in_intune" || e.status === 404)) setRow(emptyInfo);
        else setError(errorText(e));
      });
  }, [device.id]);
  useEffect(() => {
    setRow(null);
    load();
  }, [load]);
  // Follow a running registration.
  const pending = row?.lastImport?.status === "pending";
  useEffect(() => {
    if (!pending) return;
    const id = setInterval(load, 20000);
    return () => clearInterval(id);
  }, [pending, load]);

  if (error) return <Alert tone="danger">{error}</Alert>;
  if (row === null) return <Spinner />;

  const lang = i18n.language;
  const when = (iso: string | null | undefined) => (iso ? `${formatDate(iso, lang)} (${timeAgo(iso, lang)})` : "");
  const autopilotId = row.inIntune ? row.autopilotId || "" : "";
  const done = (msg: string) => {
    setDialog("");
    setNotice(msg);
    load();
  };

  // Part 3 servers send mdm on the device or ownership with the settings; older ones get no MDM card.
  const part3 = row.mdm !== undefined || !!settings?.ownership;
  const mdmCard = part3 && device.platform === "windows" && <MdmCard device={device} row={row} canEnroll={enroll} onDone={done} />;
  const registration = <RegistrationCard device={device} row={row} allowed={allowed && !autopilotId} canCollect={allowed} onRegister={() => setDialog("register")} />;

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {!row.inIntune ? (
        <>
          {mdmCard}
          {registration}
          <Card>
            <div className="flex flex-wrap items-start gap-4">
              <CloudOff className="size-8 shrink-0 text-muted" strokeWidth={1.5} aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="font-medium">{t("intune.device.notInIntune")}</p>
                <p className="mt-1 max-w-prose text-sm text-muted">{t("intune.device.notInIntuneText", { serial: device.serial || "–" })}</p>
                <Link
                  to="/intune?filter=intune-only"
                  className="mt-3 inline-block rounded-sm text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                >
                  {t("intune.device.showUnlinked")}
                </Link>
              </div>
            </div>
          </Card>
        </>
      ) : (
        <>
          <div className="grid gap-6 lg:grid-cols-2">
            <Card
              title={t("intune.device.managed")}
              description={row.intuneId ? undefined : t("intune.device.autopilotOnly")}
              actions={
                row.intuneId && (
                  <a
                    href={intuneDeviceUrl(row.intuneId)}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1.5 rounded-sm text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                  >
                    {t("intune.device.openInIntune")}
                    <ExternalLink className="size-3.5" aria-hidden />
                    <span className="sr-only">{t("intune.opensNewTab")}</span>
                  </a>
                )
              }
            >
              {row.intuneId ? (
                <Facts
                  rows={[
                    [t("intune.cols.compliance"), <ComplianceBadge state={row.complianceState ?? ""} />],
                    [t("intune.cols.name"), row.deviceName],
                    [t("intune.cols.user"), row.userPrincipalName],
                    [t("intune.cols.lastSync"), when(row.lastSyncDateTime)],
                    [t("intune.device.enrolled"), when(row.enrolledDateTime)],
                    [t("intune.device.agent"), row.managementAgent],
                    [t("intune.cols.os"), row.osVersion && <span className="font-mono text-xs">{row.osVersion}</span>],
                    [t("intune.device.intuneId"), <Mono v={row.intuneId} />],
                    [t("intune.device.entraId"), row.azureAdDeviceId && <Mono v={row.azureAdDeviceId} />],
                  ]}
                />
              ) : (
                <p className="text-sm text-muted">{t("intune.device.noManagedDevice")}</p>
              )}
            </Card>
            <Card
              title={t("intune.device.autopilot")}
              actions={
                allowed &&
                autopilotId && (
                  <>
                    <Button size="sm" variant="secondary" icon={<Pencil className="size-3.5" />} onClick={() => setDialog("tag")}>
                      {t("intune.registration.changeTag")}
                    </Button>
                    <Button size="sm" variant="ghost" className="text-danger hover:text-danger" icon={<Trash2 className="size-3.5" />} onClick={() => setDialog("remove")}>
                      {t("intune.registration.remove.button")}
                    </Button>
                  </>
                )
              }
            >
              {autopilotId ? (
                <Facts
                  rows={[
                    [t("intune.cols.groupTag"), row.groupTag ? <Badge>{row.groupTag}</Badge> : t("intune.device.noGroupTag")],
                    [t("intune.device.enrollmentState"), row.enrollmentState && t(`intune.enrollment.${row.enrollmentState}`, { defaultValue: row.enrollmentState })],
                    [t("intune.cols.serial"), <Mono v={row.serial ?? ""} />],
                    [t("intune.cols.model"), [row.manufacturer, row.model].filter(Boolean).join(" ")],
                    [t("intune.device.autopilotId"), <Mono v={autopilotId} />],
                  ]}
                />
              ) : (
                <p className="text-sm text-muted">{t("intune.device.noAutopilot")}</p>
              )}
            </Card>
          </div>
          {mdmCard}
          {actions && row.intuneId && <ActionsCard device={device} onDone={done} />}
          {registration}
        </>
      )}

      <RegisterDialog
        open={dialog === "register"}
        mode="register"
        ids={[device.id]}
        known={[{ id: device.id, hostname: device.hostname, platform: device.platform, groupId: device.groupId, groupName: device.groupName, inAutopilot: !!autopilotId }]}
        onClose={() => setDialog("")}
        onDone={done}
      />
      <GroupTagDialog
        target={dialog === "tag" && autopilotId ? { autopilotId, name: device.hostname, groupTag: row.groupTag ?? "", assignedUser: row.assignedUser ?? row.lastImport?.assignedUser ?? "" } : null}
        onClose={() => setDialog("")}
        onDone={done}
      />
      <RemoveAutopilotDialog
        target={dialog === "remove" && autopilotId ? { autopilotId, name: device.hostname, serial: row.serial || device.serial } : null}
        onClose={() => setDialog("")}
        onDone={done}
      />
    </div>
  );
}

/** Hardware hash, Entra device ID and the last Autopilot import with its timeline. */
function RegistrationCard({ device, row, allowed, canCollect, onRegister }: { device: Device; row: DeviceIntuneInfo; allowed: boolean; canCollect: boolean; onRegister: () => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [collect, setCollect] = useState<{ busy: boolean; done: boolean; error: string }>({ busy: false, done: false, error: "" });
  const collectNow = () => {
    setCollect({ busy: true, done: false, error: "" });
    intuneApi
      .collectHash(device.id)
      .then(() => setCollect({ busy: false, done: true, error: "" }))
      .catch((e) => setCollect({ busy: false, done: false, error: errorText(e) }));
  };
  const lang = i18n.language;
  const imp = row.lastImport;
  const busy = imp?.status === "pending";
  const entra = row.entraDeviceId || row.azureAdDeviceId || "";

  let hash: ReactNode;
  if (row.hashPresent)
    hash = (
      <Status icon={<CheckCircle2 className="size-5 text-success" aria-hidden />} title={t("intune.registration.hash.present")}>
        {row.hashCollectedAt && (
          <time dateTime={row.hashCollectedAt} title={formatDate(row.hashCollectedAt, lang)}>
            {t("intune.registration.hash.collectedAt", { when: timeAgo(row.hashCollectedAt, lang) })}
          </time>
        )}
      </Status>
    );
  else if (row.hashError)
    hash = (
      <Status icon={<TriangleAlert className="size-5 text-warning" aria-hidden />} title={t("intune.registration.hash.error")}>
        <span className="block text-fg/90">{row.hashError}</span>
        <span className="mt-0.5 block">{t("intune.registration.hash.errorHint")}</span>
      </Status>
    );
  else
    hash = (
      <Status icon={<Fingerprint className="size-5 text-muted" aria-hidden />} title={t("intune.registration.hash.none")}>
        {t("intune.registration.hash.noneHint")}
      </Status>
    );

  const blocked = !row.hashPresent ? t("intune.registration.registerNeedsHash") : busy ? t("intune.registration.registerPending") : "";

  return (
    <Card
      title={t("intune.registration.cardTitle")}
      description={t("intune.registration.cardText")}
      actions={
        allowed && (
          <Button size="sm" icon={<Send className="size-3.5" />} disabled={!!blocked} title={blocked || undefined} onClick={onRegister}>
            {imp?.status === "error" ? t("intune.registration.registerAgain") : t("intune.registration.register")}
          </Button>
        )
      }
    >
      <div className="grid gap-x-10 gap-y-6 md:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)]">
        <div className="space-y-5">
          <div>
            <h3 className="mb-2 text-xs font-medium text-muted">{t("intune.registration.hash.title")}</h3>
            {hash}
            {canCollect && device.platform === "windows" && (
              <div className="mt-3 pl-[30px]">
                <Button size="sm" variant="secondary" icon={<RefreshCw className="size-3.5" />} loading={collect.busy} disabled={collect.done} onClick={collectNow}>
                  {t("intune.registration.hash.collectNow")}
                </Button>
                <p aria-live="polite" className={`mt-1.5 text-xs ${collect.error ? "text-danger" : "text-muted"}`}>
                  {collect.error || (collect.done ? t("intune.registration.hash.collectRequested") : "")}
                </p>
              </div>
            )}
          </div>
          <div>
            <h3 className="mb-1 text-xs font-medium text-muted">{t("intune.device.entraId")}</h3>
            <p className="text-sm">{entra ? <Mono v={entra} /> : <span className="text-muted">{t("intune.registration.noEntraId")}</span>}</p>
          </div>
          {allowed && blocked && <p className="text-xs text-muted">{blocked}</p>}
        </div>
        <div className="min-w-0 md:border-l md:border-line md:pl-10">
          <h3 className="mb-3 flex flex-wrap items-center gap-2 text-xs font-medium text-muted">
            {t("intune.registration.lastImport")}
            {imp && <ImportStatusBadge status={imp.status} />}
          </h3>
          {imp ? (
            <>
              <ImportTimeline imp={imp} />
              {(imp.groupTag || imp.assignedUser) && (
                <p className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line pt-3 text-xs text-muted">
                  {imp.groupTag && (
                    <span className="inline-flex items-center gap-1.5">
                      {t("intune.cols.groupTag")} <Badge>{imp.groupTag}</Badge>
                    </span>
                  )}
                  {imp.assignedUser && (
                    <span>
                      {t("intune.registration.assignedUser")}: <span className="text-fg">{imp.assignedUser}</span>
                    </span>
                  )}
                </p>
              )}
            </>
          ) : (
            <p className="text-sm text-muted">{device.platform === "windows" ? t("intune.registration.noImport") : t("intune.registration.skip.not_windows")}</p>
          )}
        </div>
      </div>
    </Card>
  );
}

function Status({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="flex gap-2.5">
      <span className="mt-px shrink-0">{icon}</span>
      <div className="min-w-0 text-sm">
        <p className="font-medium">{title}</p>
        {children && <div className="mt-0.5 text-xs text-muted">{children}</div>}
      </div>
    </div>
  );
}

function Mono({ v }: { v: string }) {
  return <span className="font-mono text-xs break-all">{v}</span>;
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[minmax(110px,40%)_1fr] gap-x-4 gap-y-2.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "–"}</dd>
        </div>
      ))}
    </dl>
  );
}
