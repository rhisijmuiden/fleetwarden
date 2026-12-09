import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2, Disc3, FileUp, FolderInput, Loader2, Pause, Pencil, Server, Trash2, Upload, X } from "lucide-react";
import { ApiError, del, get, patch, post } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Field, Input, Modal, Spinner, formatDate } from "../../components/ui";
import { Bar, Empty, formatBytes, useOsdError } from "./util";
import { isServerEdition, type OSDImportFiles, type OSDSource } from "./types";

export function SourcesTab() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [list, setList] = useState<OSDSource[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [rename, setRename] = useState<OSDSource | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [uploadOpen, setUploadOpen] = useState(false);
  const manage = can("osdeploy.manage");

  const load = useCallback(() => {
    get<OSDSource[]>("/osdeploy/sources")
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(load, [load]);
  const importing = (list ?? []).some((s) => s.state === "importing");
  useEffect(() => {
    if (!importing) return;
    const id = setInterval(load, 4000);
    return () => clearInterval(id);
  }, [importing, load]);

  const remove = (s: OSDSource) => {
    if (!confirm(t("osd.sources.confirmDelete", { name: s.name }))) return;
    setError(null);
    del(`/osdeploy/sources/${s.id}`)
      .then(() => {
        setNotice(t("osd.sources.deleted", { name: s.name }));
        load();
      })
      .catch((e) => setError(errorText(e)));
  };

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold">{t("osd.sources.title")}</h2>
          <p className="max-w-2xl text-sm text-muted">{t("osd.sources.hint")}</p>
        </div>
        {manage && !uploadOpen && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" icon={<FolderInput className="size-4" />} onClick={() => setImportOpen(true)}>
              {t("osd.sources.importServer")}
            </Button>
            <Button icon={<Upload className="size-4" />} onClick={() => setUploadOpen(true)}>
              {t("osd.sources.upload")}
            </Button>
          </div>
        )}
      </div>

      {manage && uploadOpen && (
        <IsoUploader
          onClose={() => setUploadOpen(false)}
          onDone={(s) => {
            setUploadOpen(false);
            setNotice(t("osd.sources.uploaded", { name: s.name }));
            load();
          }}
        />
      )}

      {list.length === 0 && !uploadOpen ? (
        <Empty
          icon={<Disc3 className="size-5" />}
          title={t("osd.sources.empty")}
          action={
            manage && (
              <Button icon={<Upload className="size-4" />} onClick={() => setUploadOpen(true)}>
                {t("osd.sources.upload")}
              </Button>
            )
          }
        >
          {t("osd.sources.emptyHint")}
        </Empty>
      ) : (
        <div className="space-y-3">
          {list.map((s) => (
            <article key={s.id} className="rounded-lg border border-line bg-surface shadow-card">
              <div className="flex flex-wrap items-start gap-4 px-5 py-4">
                <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                  {s.state === "importing" ? <Loader2 className="size-5 animate-spin" /> : <Disc3 className="size-5" />}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="font-semibold">{s.name}</h3>
                    {s.state === "ready" && <Badge tone="success">{t("osd.sources.states.ready")}</Badge>}
                    {s.state === "importing" && <Badge tone="primary">{t("osd.sources.states.importing")}</Badge>}
                    {s.state === "failed" && <Badge tone="danger">{t("osd.sources.states.failed")}</Badge>}
                  </div>
                  <p className="mt-0.5 truncate font-mono text-xs text-muted">{s.fileName}</p>
                  {s.state === "importing" && <p className="mt-1 text-xs text-muted">{t("osd.sources.importingHint")}</p>}
                  {s.state === "failed" && s.error && <p className="mt-1 text-xs break-words text-danger">{s.error}</p>}
                </div>
                <dl className="grid grid-cols-3 gap-x-6 text-xs sm:text-right">
                  <div>
                    <dt className="text-muted">{t("osd.sources.build")}</dt>
                    <dd className="font-mono">{s.build || "–"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">{t("osd.sources.arch")}</dt>
                    <dd className="font-mono">{s.arch || "–"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">{t("osd.sources.size")}</dt>
                    <dd className="tabular-nums">{s.imageSize ? formatBytes(s.imageSize, i18n.language) : "–"}</dd>
                  </div>
                </dl>
                {manage && (
                  <div className="flex gap-0.5">
                    <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setRename(s)} aria-label={t("osd.sources.rename")} title={t("osd.sources.rename")} />
                    <Button
                      size="sm"
                      variant="ghost"
                      icon={<Trash2 className="size-4" />}
                      onClick={() => remove(s)}
                      disabled={s.state === "importing" || s.inUse > 0}
                      aria-label={t("common.delete")}
                      title={s.inUse > 0 ? t("osd.errors.source_in_use") : t("common.delete")}
                    />
                  </div>
                )}
              </div>
              {s.editions.length > 0 && (
                <div className="border-t border-line px-5 py-3">
                  <p className="mb-2 text-xs font-medium text-muted uppercase">{t("osd.sources.editions", { count: s.editions.length })}</p>
                  <ul className="flex flex-wrap gap-1.5">
                    {s.editions.map((e) => {
                      const server = isServerEdition(e);
                      return (
                        <li
                          key={e.index}
                          className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${server ? "border-primary/30 bg-primary/5" : "border-line"}`}
                          title={`${e.description}\n${e.edition} · ${e.arch} · ${e.languages}`}
                        >
                          {server && <Server className="size-3 text-primary" />}
                          <span>{e.name}</span>
                          <span className="font-mono text-muted">#{e.index}</span>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              )}
              <div className="flex flex-wrap gap-x-4 gap-y-1 border-t border-line px-5 py-2.5 text-xs text-muted">
                <span>{t("osd.sources.usedBy", { count: s.inUse })}</span>
                <span>{t("osd.sources.added", { date: formatDate(s.createdAt, i18n.language), by: s.createdBy || "–" })}</span>
              </div>
            </article>
          ))}
        </div>
      )}

      {rename && (
        <RenameDialog
          s={rename}
          onClose={() => setRename(null)}
          onSaved={() => {
            setRename(null);
            load();
          }}
        />
      )}
      {importOpen && (
        <ImportServerDialog
          onClose={() => setImportOpen(false)}
          onStarted={(s) => {
            setImportOpen(false);
            setNotice(t("osd.sources.importStarted", { name: s.name }));
            load();
          }}
        />
      )}
    </div>
  );
}

// ---- resumable chunked upload ----

type Upload = { id: string; chunkSize: number };
type ChunkResult = { status: number; body: { received?: number; error?: string; detail?: string } };

function putChunk(id: string, offset: number, chunk: Blob, onProgress: (loaded: number) => void, signal: AbortSignal): Promise<ChunkResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", `/api/v1/osdeploy/uploads/${id}?offset=${offset}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("X-Requested-With", "fleetwarden");
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    const abort = () => xhr.abort();
    signal.addEventListener("abort", abort);
    xhr.onabort = () => reject(new DOMException("aborted", "AbortError"));
    xhr.onerror = () => reject(new ApiError(0, "network"));
    xhr.onload = () => {
      signal.removeEventListener("abort", abort);
      let body = {};
      try {
        body = JSON.parse(xhr.responseText);
      } catch {
        /* empty body */
      }
      resolve({ status: xhr.status, body });
    };
    xhr.send(chunk);
  });
}

const sleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    const id = setTimeout(resolve, ms);
    signal.addEventListener("abort", () => {
      clearTimeout(id);
      reject(new DOMException("aborted", "AbortError"));
    });
  });

const resumeKey = (f: File) => `fw.osd.upload:${f.name}:${f.size}:${f.lastModified}`;

type Phase = "idle" | "uploading" | "retrying" | "finishing" | "done" | "error";

function IsoUploader({ onClose, onDone }: { onClose: () => void; onDone: (s: OSDSource) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const input = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState("");
  const [phase, setPhase] = useState<Phase>("idle");
  const [sent, setSent] = useState(0);
  const [speed, setSpeed] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [resumed, setResumed] = useState(false);
  const ctrl = useRef<AbortController | null>(null);
  const upload = useRef<Upload | null>(null);

  // Stop sending when the panel goes away; the upload can be resumed by picking the same file.
  useEffect(() => () => ctrl.current?.abort(), []);
  const busy = phase === "uploading" || phase === "retrying" || phase === "finishing";
  useEffect(() => {
    if (!busy) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [busy]);

  const pick = (f: File | undefined) => {
    if (!f) return;
    setError(null);
    if (!f.name.toLowerCase().endsWith(".iso")) {
      setError(t("osd.errors.not_an_iso"));
      return;
    }
    setFile(f);
    setName(f.name.replace(/\.iso$/i, ""));
    setSent(0);
    setPhase("idle");
  };

  const start = async () => {
    if (!file) return;
    const ac = new AbortController();
    ctrl.current = ac;
    setError(null);
    setPhase("uploading");
    setResumed(false);
    try {
      // Resume an upload of the same file that was cut off earlier.
      let up: Upload | null = null;
      let offset = 0;
      const saved = localStorage.getItem(resumeKey(file));
      if (saved) {
        try {
          const prev = JSON.parse(saved) as Upload;
          const probe = await putChunk(prev.id, 0, new Blob([]), () => undefined, ac.signal);
          if (probe.status === 409 || probe.status === 200) {
            up = prev;
            offset = probe.body.received ?? 0;
            setResumed(offset > 0);
          }
        } catch (e) {
          if (e instanceof DOMException) throw e;
        }
      }
      if (!up) {
        up = await post<Upload>("/osdeploy/uploads", { name: file.name, size: file.size });
        localStorage.setItem(resumeKey(file), JSON.stringify(up));
      }
      upload.current = up;
      setSent(offset);

      // Speed over a sliding window of samples.
      const samples: { at: number; bytes: number }[] = [{ at: performance.now(), bytes: offset }];
      const sample = (bytes: number) => {
        const now = performance.now();
        samples.push({ at: now, bytes });
        while (samples.length > 2 && now - samples[0].at > 8000) samples.shift();
        const first = samples[0];
        if (now - first.at > 500) setSpeed(((bytes - first.bytes) / (now - first.at)) * 1000);
      };

      let failures = 0;
      while (offset < file.size) {
        const end = Math.min(file.size, offset + up.chunkSize);
        const base = offset;
        let res: ChunkResult;
        try {
          res = await putChunk(up.id, base, file.slice(base, end), (loaded) => {
            setSent(base + loaded);
            sample(base + loaded);
          }, ac.signal);
        } catch (e) {
          if (e instanceof DOMException) throw e;
          res = { status: 0, body: {} };
        }
        if (res.status === 200 && typeof res.body.received === "number") {
          offset = res.body.received;
          failures = 0;
          setPhase("uploading");
        } else if (res.status === 409 && typeof res.body.received === "number") {
          // The server has a different amount than we thought: continue from there.
          offset = res.body.received;
        } else if (res.status === 404) {
          localStorage.removeItem(resumeKey(file));
          throw new ApiError(404, "upload_expired");
        } else if (res.status >= 400 && res.status < 500 && res.status !== 408 && res.status !== 429) {
          throw new ApiError(res.status, res.body.error ?? `http_${res.status}`, res.body.detail);
        } else {
          // Network error, timeout, proxy hiccup or 5xx: back off and retry the chunk.
          failures++;
          if (failures > 6) throw new ApiError(res.status, res.body.error ?? "network");
          setPhase("retrying");
          await sleep(Math.min(30000, 1000 * 2 ** (failures - 1)), ac.signal);
          // Ask where the server is before sending again.
          const probe = await putChunk(up.id, 0, new Blob([]), () => undefined, ac.signal).catch((e) => {
            if (e instanceof DOMException) throw e;
            return null;
          });
          if (probe && typeof probe.body.received === "number") offset = probe.body.received;
        }
        setSent(offset);
      }
      setPhase("finishing");
      const src = await post<OSDSource>(`/osdeploy/uploads/${up.id}/finish`, { name: name.trim() });
      localStorage.removeItem(resumeKey(file));
      setPhase("done");
      onDone(src);
    } catch (e) {
      if (e instanceof DOMException && e.name === "AbortError") return;
      setPhase("error");
      setError(errorText(e));
    }
  };

  const pause = () => {
    ctrl.current?.abort();
    setPhase("idle");
  };

  const cancel = () => {
    ctrl.current?.abort();
    const up = upload.current;
    if (file) localStorage.removeItem(resumeKey(file));
    if (up) void del(`/osdeploy/uploads/${up.id}`).catch(() => undefined);
    upload.current = null;
    onClose();
  };

  const total = file?.size ?? 0;
  const frac = total ? sent / total : 0;
  const eta = speed > 0 ? (total - sent) / speed : 0;

  return (
    <section className="rounded-lg border border-primary/30 bg-surface shadow-card" aria-label={t("osd.sources.upload")}>
      <header className="flex items-center gap-3 border-b border-line px-5 py-3">
        <Upload className="size-4 text-primary" />
        <h3 className="flex-1 text-sm font-semibold">{t("osd.sources.upload")}</h3>
        <button
          type="button"
          onClick={busy || sent > 0 ? cancel : onClose}
          aria-label={t("common.close")}
          className="grid size-8 place-items-center rounded-md text-muted outline-none hover:bg-surface-muted hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
        >
          <X className="size-4" />
        </button>
      </header>
      <div className="space-y-4 px-5 py-4">
        {error && <Alert tone="danger">{error}</Alert>}
        {!file ? (
          <div
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              pick(e.dataTransfer.files[0]);
            }}
            className="flex flex-col items-center gap-3 rounded-lg border-2 border-dashed border-line px-4 py-10 text-center"
          >
            <span className="grid size-12 place-items-center rounded-full bg-primary/10 text-primary">
              <FileUp className="size-6" />
            </span>
            <div>
              <p className="font-medium">{t("osd.sources.drop")}</p>
              <p className="mt-1 text-xs text-muted">{t("osd.sources.dropHint")}</p>
            </div>
            <Button variant="secondary" size="sm" onClick={() => input.current?.click()}>
              {t("osd.sources.choose")}
            </Button>
            <input ref={input} type="file" accept=".iso" className="hidden" onChange={(e) => pick(e.target.files?.[0])} />
          </div>
        ) : (
          <>
            <div className="flex items-center gap-3 rounded-md bg-surface-muted/60 px-3 py-2.5">
              <Disc3 className="size-5 shrink-0 text-primary" />
              <div className="min-w-0 flex-1">
                <p className="truncate font-mono text-sm">{file.name}</p>
                <p className="text-xs text-muted">{formatBytes(file.size, i18n.language)}</p>
              </div>
              {phase === "idle" && sent === 0 && (
                <Button size="sm" variant="ghost" onClick={() => setFile(null)}>
                  {t("osd.sources.other")}
                </Button>
              )}
            </div>
            <Field label={t("osd.fields.name")} hint={t("osd.sources.nameHint")}>
              {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} disabled={busy} maxLength={120} />}
            </Field>
            {(sent > 0 || busy) && (
              <div className="space-y-2" aria-live="polite">
                <Bar value={phase === "finishing" || phase === "done" ? 1 : frac} tone={phase === "done" ? "success" : "primary"} label={t("osd.sources.progress")} />
                <div className="flex flex-wrap justify-between gap-2 text-xs text-muted tabular-nums">
                  <span>
                    {formatBytes(sent, i18n.language)} / {formatBytes(total, i18n.language)} · {Math.floor(frac * 100)}%
                  </span>
                  <span>
                    {phase === "uploading" && speed > 0 && t("osd.sources.speed", { speed: formatBytes(speed, i18n.language), eta: formatDuration(eta) })}
                    {phase === "retrying" && <span className="text-warning">{t("osd.sources.retrying")}</span>}
                    {phase === "finishing" && (
                      <span className="inline-flex items-center gap-1">
                        <Loader2 className="size-3 animate-spin" />
                        {t("osd.sources.finishing")}
                      </span>
                    )}
                    {phase === "done" && (
                      <span className="inline-flex items-center gap-1 text-success">
                        <CheckCircle2 className="size-3" />
                        {t("osd.sources.done")}
                      </span>
                    )}
                    {phase === "idle" && sent > 0 && t("osd.sources.paused")}
                  </span>
                </div>
                {resumed && <p className="text-xs text-muted">{t("osd.sources.resumed")}</p>}
              </div>
            )}
            <div className="flex flex-wrap justify-end gap-2">
              {busy ? (
                <>
                  {phase !== "finishing" && (
                    <Button variant="secondary" icon={<Pause className="size-4" />} onClick={pause}>
                      {t("osd.sources.pause")}
                    </Button>
                  )}
                  <Button variant="danger" onClick={cancel} disabled={phase === "finishing"}>
                    {t("osd.sources.cancelUpload")}
                  </Button>
                </>
              ) : (
                <>
                  <Button variant="secondary" onClick={sent > 0 ? cancel : onClose}>
                    {sent > 0 ? t("osd.sources.cancelUpload") : t("common.cancel")}
                  </Button>
                  <Button icon={<Upload className="size-4" />} onClick={start}>
                    {sent > 0 ? t("osd.sources.resume") : t("osd.sources.start")}
                  </Button>
                </>
              )}
            </div>
            <p className="text-xs text-muted">{t("osd.sources.keepOpen")}</p>
          </>
        )}
      </div>
    </section>
  );
}

function formatDuration(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "–";
  const s = Math.round(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h > 0) return `${h}:${String(m).padStart(2, "0")} h`;
  if (m > 0) return `${m}:${String(s % 60).padStart(2, "0")} min`;
  return `${s} s`;
}

function RenameDialog({ s, onClose, onSaved }: { s: OSDSource; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const [name, setName] = useState(s.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    patch(`/osdeploy/sources/${s.id}`, { name: name.trim() })
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t("osd.sources.rename")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-rename" loading={busy} disabled={!name.trim()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="osd-rename" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} autoFocus maxLength={120} />}</Field>
      </form>
    </Modal>
  );
}

function ImportServerDialog({ onClose, onStarted }: { onClose: () => void; onStarted: (s: OSDSource) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const [data, setData] = useState<OSDImportFiles | null>(null);
  const [file, setFile] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const load = () => {
    setData(null);
    get<OSDImportFiles>("/osdeploy/import-files")
      .then(setData)
      .catch((e) => setError(errorText(e)));
  };
  useEffect(load, []);
  const submit = () => {
    setBusy(true);
    setError(null);
    post<OSDSource>("/osdeploy/sources/import", { file, name: name.trim() })
      .then(onStarted)
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.sources.importServer")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button onClick={submit} loading={busy} disabled={!file} icon={<FolderInput className="size-4" />}>
            {t("osd.sources.importStart")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {!data && !error && <Spinner />}
      {data && (
        <>
          <p className="text-sm text-muted">{t("osd.sources.importHint")}</p>
          <code className="block rounded-md bg-surface-muted px-3 py-2 font-mono text-xs break-all">{data.dir}</code>
          {data.files.length === 0 ? (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-dashed border-line px-4 py-4 text-sm text-muted">
              {t("osd.sources.noImportFiles")}
              <Button size="sm" variant="secondary" onClick={load}>
                {t("common.refresh")}
              </Button>
            </div>
          ) : (
            <div className="max-h-64 space-y-1 overflow-y-auto rounded-md border border-line p-1.5" role="radiogroup" aria-label={t("osd.sources.importFile")}>
              {data.files.map((f) => (
                <label key={f.name} className={`flex cursor-pointer items-center gap-3 rounded-md px-3 py-2 text-sm ${file === f.name ? "bg-primary/5" : "hover:bg-surface-muted"}`}>
                  <input
                    type="radio"
                    name="isofile"
                    className="size-4 accent-primary"
                    checked={file === f.name}
                    onChange={() => {
                      setFile(f.name);
                      setName(f.name.replace(/\.iso$/i, ""));
                    }}
                  />
                  <span className="min-w-0 flex-1 truncate font-mono">{f.name}</span>
                  <span className="text-xs text-muted tabular-nums">{formatBytes(f.size, i18n.language)}</span>
                  <span className="hidden text-xs text-muted sm:inline">{formatDate(f.modified, i18n.language)}</span>
                </label>
              ))}
            </div>
          )}
          {file && <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={120} />}</Field>}
          <p className="text-xs text-muted">{t("osd.sources.importNote")}</p>
        </>
      )}
    </Modal>
  );
}
