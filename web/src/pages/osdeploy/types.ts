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
  createdAt: string;
  updatedAt: string;
};

/** Secrets: null keeps the stored value, "" clears it, a value sets it. */
export type OSDProfileReq = Omit<
  OSDProfile,
  "id" | "sourceName" | "editionName" | "groupName" | "hasDomainPassword" | "hasAdminPassword" | "hasProductKey" | "createdAt" | "updatedAt"
> & { domainPassword: string | null; adminPassword: string | null; productKey: string | null };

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
};

export const steps = ["partition", "download", "apply", "drivers", "finish", "reboot"] as const;
export const waitingStates: OSDState[] = ["wizard", "pending"];
export const activeStates: OSDState[] = ["wizard", "pending", "approved", "installing", "rebooting"];

/** Mirrors osdeploy.IsServer: an edition ID that starts with Server, or a name with "Windows Server". */
export function isServerEdition(e: Pick<OSDEdition, "edition" | "name">): boolean {
  return e.edition.toLowerCase().startsWith("server") || e.name.toLowerCase().includes("windows server");
}
