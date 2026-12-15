// Shapes of the OS deployment API (internal/store/osdeploy.go, internal/server/osdeploy.go).

export type OSDStatus = {
  missingTools: string[];
  clientAvailable: boolean;
  serverUrl: string;
  importDir: string;
  waiting: number;
  active: number;
};

export type OSDEdition = {
  index: number;
  name: string;
  description: string;
  edition: string; // EditionID, e.g. Professional or ServerStandard
  arch: string;
  build: string;
  languages: string;
  size: number;
};

export type OSDSourceState = "importing" | "ready" | "failed";

export type OSDSource = {
  id: number;
  name: string;
  fileName: string;
  state: OSDSourceState;
  error: string;
  imageFile: string;
  imageSize: number;
  imageSha256: string;
  editions: OSDEdition[];
  arch: string;
  build: string;
  createdBy: string;
  createdAt: string;
  inUse: number;
};

export type OSDImportFiles = { dir: string; files: { name: string; size: number; modified: string }[] };

export type OSDDriverUsage = "pe" | "os";

export type OSDDriver = {
  id: number;
  name: string;
  usage: OSDDriverUsage;
  manufacturer: string;
  model: string;
  fileName: string;
  sha256: string;
  size: number;
  notes: string;
  createdAt: string;
};

export type OSDJoinType = "workgroup" | "domain";
export type OSDPasswordMode = "random" | "fixed";

export type OSDProfile = {
  id: number;
  name: string;
  description: string;
  sourceId: number;
  sourceName: string;
  imageIndex: number;
  editionName: string;
  groupId: number | null;
  groupName: string;
  hostnameTemplate: string;
  uiLanguage: string;
  userLocale: string;
  inputLocale: string;
  timeZone: string;
  joinType: OSDJoinType;
  workgroup: string;
  domain: string;
  domainOu: string;
  domainUser: string;
  hasDomainPassword: boolean;
  adminUser: string;
  adminPasswordMode: OSDPasswordMode;
  hasAdminPassword: boolean;
  hasProductKey: boolean;
  organization: string;
  driverIds: number[];
  inWizard: boolean;
  serverFeatures: string[];
  /** Intune part 3: OOBE runs so Windows Autopilot takes over; no local account. Cannot be combined with a domain join. */
  autopilotHandover?: boolean;
  createdAt: string;
  updatedAt: string;
};

/** Secrets: null keeps the stored value, "" clears it, a value sets it. */
export type OSDProfileReq = Omit<OSDProfile, "id" | "sourceName" | "editionName" | "groupName" | "hasDomainPassword" | "hasAdminPassword" | "hasProductKey" | "createdAt" | "updatedAt"> & {
  domainPassword: string | null;
  adminPassword: string | null;
  productKey: string | null;
};

export type OSDMediaState = "building" | "ready" | "failed";

export type OSDMedia = {
  id: number;
  name: string;
  sourceId: number | null;
  sourceName: string;
  keyPrefix: string;
  serverUrl: string;
  autoApprove: boolean;
  wizard: boolean;
  trustRegistrations: boolean;
  allowShell: boolean;
  caPem: string;
  driverIds: number[];
  state: OSDMediaState;
  error: string;
  isoSize: number;
  isoSha256: string;
  createdBy: string;
  createdAt: string;
  builtAt: string | null;
  expiresAt: string | null;
  revokedAt: string | null;
  lastUsedAt: string | null;
};

export type OSDRegistration = {
  id: number;
  mac: string;
  serial: string;
  uuid: string;
  hostname: string;
  profileId: number;
  profileName: string;
  groupId: number | null;
  groupName: string;
  driverIds: number[];
  notes: string;
  once: boolean;
  usedAt: string | null;
  createdBy: string;
  createdAt: string;
};

export type OSDRegistrationReq = {
  mac: string;
  serial: string;
  uuid: string;
  hostname: string;
  profileId: number;
  groupId: number | null;
  driverIds: number[];
  notes: string;
  once: boolean;
};

export type OSDImportResult = { imported: number; errors: { row: number; error: string }[] };

export type OSDDisk = { number: number; model: string; sizeBytes: number; bus: string; removable: boolean };

export type OSDHardware = {
  macs: string[] | null;
  serial: string;
  uuid: string;
  manufacturer: string;
  model: string;
  firmware: string;
  memoryBytes: number;
  disks: OSDDisk[] | null;
  clientVersion: string;
};

export type OSDState = "wizard" | "pending" | "approved" | "installing" | "rebooting" | "completed" | "failed" | "rejected" | "canceled";

export type OSDDeployment = {
  id: string;
  mediaId: number | null;
  mediaName: string;
  registrationId: number | null;
  code: string;
  state: OSDState;
  hardware: OSDHardware;
  mac: string;
  serial: string;
  uuid: string;
  manufacturer: string;
  model: string;
  hostname: string;
  profileId: number | null;
  profileName: string;
  groupId: number | null;
  groupName: string;
  disk: number;
  step: string;
  percent: number;
  message: string;
  error: string;
  deviceId: string | null;
  adminUser: string;
  hasAdminPassword: boolean;
  approvedBy: string;
  ip: string;
  createdAt: string;
  updatedAt: string;
  finishedAt: string | null;
  // Set when a profile migration belongs to this deployment.
  migrationId?: number | null;
  migrationState?: OSDMigrationState | "";
};

export const steps = ["partition", "download", "apply", "drivers", "finish", "reboot"] as const;
export const waitingStates: OSDState[] = ["wizard", "pending"];
export const activeStates: OSDState[] = ["wizard", "pending", "approved", "installing", "rebooting"];

/** Mirrors osdeploy.IsServer: an edition ID that starts with Server, or a name with "Windows Server". */
export function isServerEdition(e: Pick<OSDEdition, "edition" | "name">): boolean {
  return e.edition.toLowerCase().startsWith("server") || e.name.toLowerCase().includes("windows server");
}

// Profile migration (docs/dev/osd-migration-contract.md, internal/agentproto/migration.go).

export type OSDMigrationState =
  | "capture_queued"
  | "capturing"
  | "captured"
  | "capture_failed"
  | "restore_queued"
  | "restore_waiting"
  | "restoring"
  | "restored"
  | "restore_failed"
  | "canceled"
  | "expired";

export type OSDAccountType = "local" | "domain" | "entra" | "";

/** agentproto.MigrationOptions */
export type OSDMigrationOptions = {
  skipOneDrive: boolean;
  skipOutlookCache: boolean;
  recreateLocalAccount: boolean;
  restoreAdmin: boolean;
  limitGB?: number;
  excludes?: string[];
};

export const defaultMigrationOptions: OSDMigrationOptions = { skipOneDrive: true, skipOutlookCache: true, recreateLocalAccount: true, restoreAdmin: false, limitGB: 100 };
export const maxMigrationExcludes = 50;

/** Skip counter keys (agentproto Skip*), in display order. */
export const skipKeys = ["cloud", "oneDrive", "outlook", "excluded", "tooLarge", "locked"] as const;

/** Reasons a restore waits (agentproto Wait*). */
export const waitReasons = ["user_logged_on", "account_unknown", "account_missing", "setup_in_progress"] as const;

export type OSDMigration = {
  id: number;
  sourceDeviceId: string | null;
  sourceHostname: string;
  targetDeviceId: string | null;
  targetHostname: string;
  registrationId: number | null;
  deploymentId: string | null;
  hostname: string;
  serial: string;
  userSid: string;
  userName: string;
  accountType: OSDAccountType;
  wasAdmin: boolean;
  options: OSDMigrationOptions;
  state: OSDMigrationState;
  message: string;
  /** Waiting reason with restore_waiting; not in the contract yet, the server may put it in message instead. */
  reason?: string;
  size: number;
  bytesDone: number;
  files: number;
  filesDone: number;
  skipped: Partial<Record<string, number>> | null;
  hasPassword: boolean;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  capturedAt: string | null;
  restoredAt: string | null;
  expiresAt: string | null;
  purgedAt: string | null;
};

export type OSDMigrationReq = {
  deviceId: string;
  userSid?: string;
  profileId: number;
  hostname: string;
  groupId?: number | null;
  options: OSDMigrationOptions;
};

/** agentproto.MigrationProfile: a user profile on a device. */
export type OSDUserProfile = {
  sid: string;
  userName: string;
  accountType: OSDAccountType;
  path: string;
  lastUsed?: string | null;
  loaded: boolean;
  admin: boolean;
  main: boolean;
  sizeBytes?: number;
};

/** A capture that has not completed: a deployment of the machine waits for it. */
export const captureOpenStates: OSDMigrationState[] = ["capture_queued", "capturing", "capture_failed"];
export const migrationBusyStates: OSDMigrationState[] = ["capturing", "restoring"];
export const migrationOpenStates: OSDMigrationState[] = ["capture_queued", "capturing", "captured", "capture_failed", "restore_queued", "restore_waiting", "restoring", "restore_failed"];

/** Mirrors agentproto.ValidExclude. */
export function validExclude(p: string): boolean {
  if (!p || p.length > 260 || /[\\:\0]/.test(p) || p.startsWith("/")) return false;
  return p.split("/").every((seg) => seg !== "" && seg !== "." && seg !== ".." && !/\[[^\]]*$/.test(seg));
}
