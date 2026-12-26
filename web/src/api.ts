// Typed client for the FleetWarden API. Every state-changing request carries
// the X-Requested-With header the server requires (CSRF protection).

export type Permission =
  | "dashboard.view"
  | "devices.view"
  | "devices.manage"
  | "users.manage"
  | "settings.manage"
  | "audit.view"
  | "system.update"
  | "backup.manage"
  | "groups.manage"
  | "agents.manage"
  | "patches.manage"
  | "patches.approve"
  | "software.manage"
  | "software.deploy"
  | "remote.control"
  | "remote.terminal"
  | "reports.manage"
  | "alerts.manage"
  | "config.manage"
  | "drivers.manage"
  | "power.control"
  | "power.manage"
  | "remote.manage"
  | "assets.manage"
  | "vulns.manage"
  | "security.keys"
  | "bios.manage"
  | "bios.passwords"
  | "selfservice.manage"
  | "selfservice.handle"
  | "osdeploy.manage"
  | "osdeploy.deploy"
  | "intune.view"
  | "intune.manage"
  | "intune.register"
  | "intune.actions";

export type Role = "administrator" | "technician" | "readonly";

export type User = {
  id: number;
  username: string;
  displayName: string;
  email: string;
  source: "local" | "entra";
  mustChangePassword: boolean;
  totpEnabled: boolean;
  role: Role;
  language: "en" | "nl";
  disabled: boolean;
  breakGlass: boolean;
  scoped: boolean;
  scopeGroups: number[];
  createdAt: string;
  lastLoginAt: string | null;
};

// totpRequired: an administrator requires 2FA and this account has not set it up yet.
export type Me = User & { permissions: Permission[]; totpRequired: boolean };

export type VersionInfo = {
  version: string;
  commit: string;
  channel: "production" | "test" | string;
  buildDate: string;
  goVersion: string;
  platform: string;
};

export type Branding = {
  productName: string;
  primaryColor: string;
  primaryColorDark: string;
  sidebarColor: string;
  style: string; // house style key: pulse or classic
  hasLogo: boolean;
  hasFavicon: boolean;
  revision: number;
};

export type AuthConfig = {
  ssoEnabled: boolean;
  localLoginAllowed: boolean;
  productName: string;
};

export type AuthSettings = {
  ssoEnabled: boolean;
  tenantId: string;
  clientId: string;
  clientSecret?: string;
  clientSecretSet: boolean;
  redirectUri: string;
  breakGlassNetworks: string[];
  clientIp: string;
  requireTotp: boolean;
  localWithoutTotp: number;
};

export type RoleMapping = {
  id: number;
  claim: "group" | "role";
  value: string;
  role: Role;
  createdAt: string;
  scoped: boolean;
  groups: number[];
};

export type Channel = "production" | "test";

export type DeviceGroup = {
  id: number;
  name: string;
  description: string;
  updateRing: number;
  agentChannel: Channel | null;
  windowStart: number | null;
  windowEnd: number | null;
  patchPolicyId: number | null;
  remoteConsent: RemoteConsentSetting;
  /** Remote control may connect when nobody answers the consent prompt. */
  remoteUnattended: boolean;
  /** Scan interval overrides in minutes; null uses the default from Settings. */
  inventoryMinutes: number | null;
  patchScanMinutes: number | null;
  createdAt: string;
  /** Static: devices whose own group this is. Dynamic: devices that match the rules. */
  deviceCount: number;
  onlineCount: number;
  /** A dynamic group has rules; its members follow from them, devices cannot be moved into it. */
  dynamic: boolean;
  rules: GroupRules | null;
  /** Lower wins when several dynamic groups set a patch policy. */
  rulePriority: number;
};

// ---- dynamic group rules (contract: migration 0054) ----
export type RuleField =
  | "subnet"
  | "localIp"
  | "remoteIp"
  | "platform"
  | "kind"
  | "osName"
  | "osVersion"
  | "osBuild"
  | "hostname"
  | "domain"
  | "domainJoined"
  | "ou"
  | "manufacturer"
  | "model"
  | "loggedInUser"
  | "agentVersion";
export type RuleOp = "in" | "notIn" | "eq" | "ne" | "contains" | "notContains" | "startsWith" | "endsWith" | "regex" | "versionGte" | "versionLte" | "versionGt" | "versionLt" | "versionEq";
export type RuleCondition = { field: RuleField; op: RuleOp; value: string };
export type GroupRules = { match: "all" | "any"; conditions: RuleCondition[] };
export type RulePreview = {
  count: number;
  sample: { id: string; hostname: string; osName: string; osBuild: string; ip: string }[];
};

/** ScanSettings are the server-wide agent scan intervals, in minutes. */
export type ScanSettings = {
  inventoryMinutes: number;
  patchScanMinutes: number;
};

export type Platform = "windows" | "linux";

export type RemoteConsentSetting = "auto" | "direct" | "notify" | "ask";

/** A chat between a technician and the user signed on to a device. */
export type ChatMessage = {
  id: number;
  sender: "tech" | "user";
  name: string;
  body: string;
  createdAt: string;
};
export type Chat = {
  id: number;
  deviceId: string;
  helpRequestId: number | null;
  startedBy: string;
  operator: string;
  username: string;
  startedAt: string;
  endedAt: string | null;
  endedBy: string;
  deliveredAt: string | null;
  /** Trays that show the chat right now. */
  trays: number;
  messages: ChatMessage[];
};
export type ChatView = { chat: Chat | null; online: boolean };
export type RemoteState =
  | "pending"
  | "consent"
  | "connecting"
  | "active"
  | "ended"
  | "denied"
  | "failed";

export type RemoteSession = {
  id: string;
  deviceId: string;
  hostname: string;
  groupId: number;
  userId: number | null;
  operator: string;
  kind: "desktop" | "terminal";
  consent: "direct" | "notify" | "ask";
  state: RemoteState;
  reason: string;
  remoteIp: string;
  createdAt: string;
  connectedAt: string | null;
  endedAt: string | null;
  bytesDown: number;
  bytesUp: number;
};

export type RemoteSessionList = { items: RemoteSession[]; total: number };

export type Disk = {
  name: string;
  model: string;
  sizeBytes: number;
  media: string;
};
export type Volume = {
  mount: string;
  fileSystem: string;
  sizeBytes: number;
  freeBytes: number;
};
export type NetIface = { name: string; mac: string; ips: string[] | null };
export type Hardware = {
  manufacturer: string;
  model: string;
  serial: string;
  bios: string;
  cpu: string;
  cpuCores: number;
  cpuThreads: number;
  memoryBytes: number;
  disks: Disk[] | null;
  volumes: Volume[] | null;
  network: NetIface[] | null;
  gpus?: string[] | null;
  virtual: boolean;
};

export type Device = {
  id: string;
  groupId: number;
  groupName: string;
  hostname: string;
  platform: Platform;
  arch: string;
  agentVersion: string;
  osName: string;
  osVersion: string;
  osBuild: string;
  kind: "workstation" | "server" | "hypervisor";
  domain: string;
  domainJoined: boolean;
  ou: string;
  manufacturer: string;
  model: string;
  serial: string;
  cpu: string;
  cpuCores: number;
  memoryBytes: number;
  loggedInUser: string;
  remoteIp: string;
  localIps: string[];
  bootTime: string | null;
  hardware?: Hardware;
  enrolledAt: string;
  lastSeenAt: string;
  inventoryAt: string | null;
  notes: string;
  online: boolean;
  connectedVia?: string; // name of the secure gateway of the current connection
  siteId?: number | null; // site matched from the device's addresses; null = unknown site
  siteName?: string;
  managedBy?: ManagedBy | null; // how the agent is connected now; null when offline
  channelEncrypted?: boolean; // the agent's session is end-to-end encrypted (false when offline)
  updateVersion: string;
  updateState: UpdateState | "";
  updateMessage: string;
  updateAt: string | null;
  patchScanAt: string | null;
  patchScanError: string;
  patchSource: string;
  patchCluster: string;
  patchRebootPending: boolean;
  patchMissing: number;
  /** Only while the Intune module is on and the device matches an Intune row. */
  intune?: DeviceIntuneSummary;
  /** Static group plus every dynamic group the device matches. */
  groupIds: number[];
  dynamicGroups: GroupRef[];
  /** First local IP, else the IP it connects from. */
  ip: string;
};

export type ManagedBy = { kind: "server" | "satellite" | "gateway"; id?: number; name?: string };

export type GroupRef = { id: number; name: string };
export type DeviceList = { items: Device[]; total: number };
export type DeviceSort = "hostname" | "status" | "os" | "osVersion" | "osBuild" | "group" | "ip" | "user" | "model" | "lastSeen" | "enrolled" | "agentVersion" | "patchMissing" | "site";
export type Facet = { value: string; count: number };
export type DeviceFacets = {
  osNames: Facet[];
  osBuilds: (Facet & { osName: string })[];
  osVersions: (Facet & { osName: string })[];
  kinds: Facet[];
  manufacturers: Facet[];
  models: Facet[];
  subnets: Facet[];
};
export type BulkAction = "inventory" | "fullScan" | "patchScan" | "configApply" | "move";
export type BulkResult = { done: number; skipped: number; offline: number };
export type AssignPolicyKind = "endpoint" | "configProfile" | "browserProfile" | "softwareSet";
export type AssignPolicyRequest = {
  ids: string[];
  kind: AssignPolicyKind;
  policyId: number;
  groupId?: number;
  dryRun?: boolean;
};
/**
 * Groups the policy gets (added: of those, the ones it did not have yet), devices that will receive it and how
 * many of those are not selected. applied is false for a dry run and when every group already had the policy.
 */
export type AssignPolicyResult = { groups: GroupRef[]; added: GroupRef[]; devices: number; extraDevices: number; applied: boolean };
export type DeviceStats = {
  total: number;
  online: number;
  platform: Record<string, number>;
};

export type SoftwareRow = {
  name: string;
  version: string;
  publisher: string;
  installedOn: string | null;
  source: string;
  sizeBytes: number;
};

export type EnrollmentToken = {
  id: number;
  prefix: string;
  description: string;
  groupId: number;
  groupName: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string | null;
  revokedAt: string | null;
  maxUses: number | null;
  uses: number;
  lastUsedAt: string | null;
};

export type InstallPackage = {
  platform: Platform;
  arch: string;
  kind: "msi" | "deb";
  version: string;
  url: string;
  name: string;
};

export type UpdateState =
  | "sent"
  | "downloading"
  | "installing"
  | "completed"
  | "failed"
  | "rolled-back";

export type AgentPackage = {
  version: string;
  platform: Platform;
  arch: string;
  kind: "msi" | "deb";
  name: string;
  sha256: string;
  size: number;
  source: "bundled" | "github" | "upload" | "release";
  added: string;
};

export type AgentRelease = {
  version: string;
  prerelease: boolean;
  source: AgentPackage["source"];
  added: string;
  packages: AgentPackage[];
  deletable: boolean;
  devices: number;
};

export type RolloutStatus =
  | "active"
  | "paused"
  | "completed"
  | "cancelled"
  | "superseded";

export type Rollout = {
  id: number;
  version: string;
  channel: Channel;
  status: RolloutStatus;
  maxFailures: number;
  automatic: boolean;
  allGroups: boolean;
  message: string;
  createdBy: string;
  createdAt: string;
};

export type AgentUpdateSettings = {
  mode: "server";
  maxFailures: number;
  lastCheck: string;
  lastError: string;
};

export type AgentStats = {
  devices: number;
  updated: number;
  inProgress: number;
  failed: number;
  pending: number;
};

export type AgentUpdates = {
  settings: AgentUpdateSettings;
  serverVersion: string;
  supported: boolean;
  rollout: Rollout | null;
  stats: AgentStats;
  release: AgentRelease | null;
  problems: {
    deviceId: string;
    hostname: string;
    from: string;
    version: string;
    state: UpdateState;
    message: string;
    at: string | null;
  }[];
  versions: Record<string, number>;
};

export type InstallInfo = {
  token: string;
  serverUrl: string;
  usable: boolean;
  windowsCommand: string;
  linuxCommand: string;
  msiexecCommand: string;
  downloads: InstallPackage[];
};

export type PatchCategory =
  | "security"
  | "critical"
  | "cumulative"
  | "definition"
  | "driver"
  | "feature"
  | "other";
export type ApprovalMode = "auto" | "manual" | "never";
export type Approval = { mode: ApprovalMode; delayDays: number };
export type RebootPolicy = "never" | "automatic" | "prompt" | "deadline";

export type UserScreenMode = "off" | "window" | "fullscreen";
export type UserScreenLock = "never" | "feature" | "reboot" | "always";

// What the logged-on user sees (per patch policy).
export type UserScreen = {
  notifyActivity: boolean;
  screen: UserScreenMode;
  lock: UserScreenLock;
  restartMaxHours: number;
  restartWarnMinutes: number;
  restartFinalMinutes: number;
};

export type PatchPolicy = {
  id: number;
  name: string;
  description: string;
  enabled: boolean;
  windowDays: number; // bit 0 = Sunday
  windowStart: number; // minutes after midnight
  windowMinutes: number;
  timeZone: string;
  approvals: Record<PatchCategory, Approval>;
  reboot: RebootPolicy;
  notifyUsers: boolean;
  maxPostpones: number;
  postponeMinutes: number;
  countdownSeconds: number;
  takeOver: boolean;
  drivers: boolean;
  firmware: boolean;
  wakeForWindow: boolean;
  shutdownAfter: boolean;
  scanHours: number;
  userScreen: UserScreen;
  rules: PatchRules;
  createdAt: string;
  updatedAt: string;
  groups: { id: number; name: string }[];
  nextWindow: string | null;
  windowOpen: boolean;
  nextReboot: string | null;
};

export type PatchSchedule = "weekly" | "patchTuesday";
export type RebootUpdates = "window" | "install" | "immediate";

// Extra rules of a policy (patch group).
export type PatchRules = {
  schedule: PatchSchedule;
  patchTuesdayOffset: number;
  continuous: boolean;
  continuousCategories: PatchCategory[];
  rebootUpdates: RebootUpdates;
  scheduledReboot: boolean;
  rebootDay: number; // 0 = Sunday
  rebootTime: number; // minutes after midnight
  exclusions: string[];
  useTestDevices: boolean;
};

export type PatchPolicies = {
  policies: PatchPolicy[];
  defaults: PatchPolicy;
  categories: PatchCategory[];
  serverTimeZone: string;
};

export type PatchRow = {
  updateId: string;
  title: string;
  kb: string;
  category: PatchCategory;
  severity: string;
  sizeBytes: number;
  releasedAt: string | null;
  currentVersion: string;
  newVersion: string;
  reboot: boolean;
  firstSeenAt: string;
  decision: "" | "approved" | "declined";
  approved: boolean;
  approvedFrom: string | null;
};

export type PatchState =
  | "sent"
  | "waiting-user"
  | "postponed"
  | "installing"
  | "rebooting"
  | "completed"
  | "failed";

export type PatchRun = {
  id: number;
  deviceId: string;
  hostname: string;
  policyId: number | null;
  trigger: "window" | "manual";
  state: PatchState;
  message: string;
  updates: string[];
  results: { id: string; ok: boolean; error?: string }[];
  installed: number;
  failed: number;
  rebootRequired: boolean;
  postpones: number;
  postponedUntil: string | null;
  progress: number;
  restartAt: string | null;
  restartBy: string | null;
  requestedBy: string;
  startedAt: string;
  updatedAt: string;
  finishedAt: string | null;
};

export type DevicePatches = {
  policy: PatchPolicy | null;
  serverTimeZone: string;
  scanAt: string | null;
  scanError: string;
  source: string;
  cluster: string;
  rebootPending: boolean;
  updates: PatchRow[];
  runs: PatchRun[];
  testDevice: boolean;
};

export type AutoApprovalSettings = {
  enabled: boolean;
  testDevices: string[];
  testGroups: number[];
  categories: PatchCategory[];
  minSuccess: number;
  waitHours: number;
  stopOnFailure: boolean;
  fallbackDays: number;
  catchUp: boolean;
  catchUpHours: number;
};

export type TestDevice = {
  id: string;
  hostname: string;
  platform: string;
  groupId: number;
  groupName: string;
  lastSeenAt: string | null;
  patchScanAt: string | null;
  missing: number;
  direct: boolean;
};

export type PilotState = "testing" | "failed" | "passed" | "fallback" | "notNeeded";

export type PilotUpdate = {
  updateId: string;
  title: string;
  kb: string;
  category: PatchCategory;
  platform: string;
  devices: number;
  firstSeenAt: string;
  state: PilotState;
  ok: number;
  failed: number;
  releaseAt: string | null;
  released: boolean;
  testNeeded: boolean;
};

export type AutoApproval = {
  settings: AutoApprovalSettings;
  testDevices: TestDevice[];
  updates: PilotUpdate[];
};

export type UpdateSummary = {
  updateId: string;
  title: string;
  kb: string;
  category: PatchCategory;
  severity: string;
  platform: Platform;
  releasedAt: string | null;
  firstSeenAt: string;
  devices: number;
  decision: "" | "approved" | "declined";
  decidedBy: string;
};

export type PatchStats = {
  devices: number;
  managed: number;
  scanned: number;
  upToDate: number;
  missing: number;
  security: number;
  rebootPending: number;
  scanErrors: number;
  runsOpen: number;
  runsFailed: number;
};

export type WUConflict = "wsus" | "intune" | "deferral" | "gpo-auto";

export type PatchDeviceRow = {
  id: string;
  hostname: string;
  platform: Platform;
  online: boolean;
  groupId: number;
  groupName: string;
  policyId: number | null;
  policyName: string;
  scanAt: string | null;
  scanError: string;
  source: string;
  osBuild: string;
  osVersion: string;
  conflicts: WUConflict[];
  rebootPending: boolean;
  critical: number;
  security: number;
  other: number;
  runState: PatchState | "";
  lastRunState: PatchState | "";
  lastRunAt: string | null;
};

export type WUSettings = {
  microsoftUpdate: boolean;
  hideCheckForUpdates: boolean;
  pinProduct: "" | "Windows 11" | "Windows 10";
  pinVersion: string;
  conflicts: "report" | "override";
  source: "microsoft" | "cache";
  cacheOnly: boolean;
  cacheAheadHours: number;
  cacheMaxGb: number;
  cacheCleanupDays: number;
  cacheBandwidthKbps: number;
  offlineScan: "off" | "fallback" | "always";
  offlineGroups: number[];
};

export type ScanCabView = {
  on: boolean;
  size: number;
  date: string | null;
  downloadedAt: string | null;
  checkedAt: string | null;
  error: string;
  checking: boolean;
};

export type WUCacheUpdate = {
  updateId: string;
  title: string;
  kb: string;
  category: string;
  devices: number;
  files: number;
  ready: number;
  failed: number;
  pending: number;
  bytes: number;
  error: string;
  neededAt: string | null;
};

export type WUCacheDist = {
  id: number;
  name: string;
  online: boolean;
  files: number;
  pendingFiles: number;
  pendingBytes: number;
  lastSyncAt: string | null;
  syncError: string;
  inSync: boolean;
};

export type WUCacheView = {
  enabled: boolean;
  stats: { files: number; ready: number; queued: number; downloading: number; failed: number; bytes: number; bytesServed: number };
  maxBytes: number;
  updates: WUCacheUpdate[];
  distributionServers: WUCacheDist[];
  scanCab: ScanCabView;
};

export type PatchPause = {
  until: string | null;
  at: string | null;
  by: string;
  reason: string;
  active: boolean;
};

export type PatchSummary = {
  stats: PatchStats;
  runs: PatchRun[];
  policies: number;
};

export type MailConfig = {
  enabled: boolean;
  host: string;
  port: number;
  security: "starttls" | "tls" | "none";
  auth: "none" | "plain" | "login" | "xoauth2";
  username: string;
  password?: string;
  oauthTenant: string;
  oauthClientId: string;
  oauthSecret?: string;
  fromName: string;
  fromAddress: string;
  heloName: string;
  passwordSet?: boolean;
  oauthSecretSet?: boolean;
};

export type MailLogEntry = {
  id: number;
  createdAt: string;
  kind: string;
  to: string;
  subject: string;
  status: "queued" | "sent" | "failed";
  attempts: number;
  nextAttemptAt: string;
  lastError: string;
  sentAt: string | null;
};

export type AuditEntry = {
  id: number;
  at: string;
  actorId: number | null;
  actor: string;
  ip: string;
  action: string;
  target: string;
  success: boolean;
  details: Record<string, unknown>;
};

export type Release = {
  version: string;
  channel: string;
  publishedAt: string;
  url: string;
  notes: string;
};

export type UpdateStatus = {
  id: string;
  state:
    | ""
    | "downloading"
    | "backup"
    | "installing"
    | "verifying"
    | "rolling-back"
    | "completed"
    | "rolled-back"
    | "failed";
  fromVersion: string;
  toVersion: string;
  message: string;
  startedAt: string;
  updatedAt: string;
};

export type UpdateView = {
  current: VersionInfo;
  channel: "production" | "test";
  latest: Release | null;
  updateAvailable: boolean;
  checkError?: string;
  status: UpdateStatus;
  pending: boolean;
  checkedAt: string;
};

// Admin > Appliance: the Debian system the FleetWarden server itself runs on
// (not managed endpoints). See docs/appliance-contract.md.
export type ApplianceAction = "check" | "upgrade" | "reboot";
export type ApplianceMode = "all" | "security";
export type ApplianceRunState = "checking" | "upgrading" | "rebooting" | "completed" | "failed";

export type ApplianceStatus = {
  id: string;
  action: ApplianceAction;
  mode: ApplianceMode;
  state: ApplianceRunState | "";
  message: string;
  requestedBy: string;
  startedAt: string;
  updatedAt: string;
  upgraded: number;
};

export type ApplianceUpgradable = {
  package: string;
  installed: string;
  candidate: string;
  origin: string;
  security: boolean;
};

export type ApplianceState = {
  checkedAt: string;
  release: string;
  virtualization: string;
  container: boolean;
  rebootRequired: boolean;
  rebootPackages: string[];
  upgradable: ApplianceUpgradable[];
  error: string;
};

export type ApplianceSettings = {
  autoSecurity: boolean;
  autoTime: string; // HH:MM, server local time
  autoReboot: boolean;
  lastAutoRun?: string;
};

export type ApplianceView = {
  supported: boolean;
  unsupportedReason: "" | "not_debian" | "helper_missing";
  os: { name: string; release: string; kernel: string; virtualization: string; container: boolean };
  packages: number;
  state: ApplianceState | null;
  status: ApplianceStatus;
  running: boolean;
  pending: boolean;
  settings: ApplianceSettings;
  summary: { upgradable: number; security: number; cves: number; cvesFixable: number; critical: number; high: number; kev: number };
  cveSourceSyncedAt: string | null;
  history: ApplianceStatus[];
};

export type ApplianceCVE = {
  cve: string;
  package: string;
  sourcePackage: string;
  installed: string;
  fixedVersion: string;
  fixAvailable: boolean;
  urgency: string;
  severity: "critical" | "high" | "medium" | "low" | "unknown";
  cvss: number;
  kev: boolean;
  summary: string;
};

export type ApplianceCVEList = { items: ApplianceCVE[]; total: number };

export type LocationType = "local" | "ftp" | "ftps" | "sftp" | "onedrive";

export type BackupRun = {
  id: number;
  locationId: number | null;
  locationName: string;
  trigger: "schedule" | "manual";
  actor: string;
  kind: "" | "auto" | "full" | "incremental";
  chain: string;
  snapshot: string;
  status: "running" | "succeeded" | "failed";
  startedAt: string;
  finishedAt: string | null;
  sizeBytes: number;
  uploadedBytes: number;
  error: string;
};

// A location as the server returns it: secrets are never sent back.
export type BackupLocation = {
  id: number;
  name: string;
  enabled: boolean;
  type: LocationType;
  host: string;
  port: number;
  username: string;
  implicitTls: boolean;
  tlsFingerprint: string;
  hostKey: string;
  hostKeyFingerprint: string;
  sshAuth: "password" | "key";
  publicKey: string;
  tenantId: string;
  clientId: string;
  driveUser: string;
  path: string;
  passwordSet: boolean;
  clientSecretSet: boolean;
  lastRun: BackupRun | null;
  createdAt: string;
};

export type LocationTest = {
  ok: boolean;
  error?: string;
  trust?: {
    kind: "ssh" | "tls";
    fingerprint: string;
    value: string;
    mismatch: boolean;
  };
  repository: "none" | "ok" | "wrong_passphrase" | "unknown";
  snapshots: number;
};

export type BackupSchedule = {
  enabled: boolean;
  intervalHours: number;
  startTime: string;
  fullEveryDays: number;
  keepFull: number;
};

export type BackupConfig = {
  passphraseSet: boolean;
  schedule: BackupSchedule;
  nextRun: string | null;
  timeZone: string;
  instanceId: string;
};

export type LocationProgress = {
  name: string;
  state: "waiting" | "running" | "succeeded" | "failed";
  done: number;
  total: number;
  kind: string;
  error?: string;
};

export type BackupProgress = {
  running: boolean;
  trigger: string;
  startedAt: string;
  phase: "dump" | "upload" | "done" | "";
  locations: Record<string, LocationProgress> | null;
};

export type Snapshot = {
  chain: string;
  id: string;
  kind: "full" | "incremental";
  time: string;
  instance: string;
};

export type SnapshotDetails = Snapshot & {
  host: string;
  version: string;
  size: number;
  chunks: number;
  newChunks: number;
  restorable: boolean;
};

export type RestoreStatus = {
  id: string;
  state: "applying" | "completed" | "failed";
  message: string;
  snapshot: string;
  requestedBy: string;
  startedAt: string;
  updatedAt: string;
};

export type RestoreView = {
  state: "" | "preparing" | "requested" | "failed";
  message: string;
  snapshot: string;
  done: number;
  total: number;
  pending: boolean;
  last: RestoreStatus | null;
};

// ---- software deployment ----

export type PackageSource = "winget" | "upload" | "apt" | "url" | "script" | "m365";
export type InstallerKind =
  | "msi"
  | "exe"
  | "inno"
  | "nullsoft"
  | "burn"
  | "apt"
  | "deb"
  | "zip"
  | "script"
  | "odt";

export type DetectRuleType = "program" | "file" | "registry" | "msi" | "script";
export type DetectOp = "" | "eq" | "ge" | "has";

export type DetectRule = {
  type: DetectRuleType;
  name?: string;
  path?: string;
  key?: string;
  value?: string;
  data?: string;
  productCode?: string;
  version?: string;
  op?: DetectOp;
  script?: string;
};

export type PackageRequirements = { arch?: string[]; minOsBuild?: number; minFreeMb?: number };

export type Supersede = { packageId: number; uninstall: boolean };

export type I18nText = { en?: string; nl?: string };

// What a library package fixes: open program CVEs on devices.
export type PackageFix = { packageId: number; cves: number; devices: number; severity: string; kev: boolean; top: string[] };

export type SetCompliance = { devices: number; compliant: number; pending: number; failed: number };
export type SoftwareSetView = {
  id: number;
  name: string;
  description: string;
  packageIds: number[];
  groupIds: number[];
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  packages: { id: number; name: string; platform: Platform; source: PackageSource }[];
  groups: { id: number; name: string }[];
  compliance: SetCompliance;
  deployments: Deployment[];
};

// Microsoft 365 Apps from the Office CDN (Office Deployment Tool).
export type OfficeUpdates = "microsoft" | "fleetwarden";
export type OfficeConfig = {
  products: string[];
  channel: string;
  arch: "64" | "32";
  languages: string[];
  excludeApps: string[];
  removeMsi: boolean;
  sharedComputer: boolean;
  forceAppShutdown: boolean;
  updates: OfficeUpdates;
  version: string;
  delayDays: number;
  target?: string;
};
export type OfficeRelease = { version: string; name: string; available: string };
export type OfficeReleasesView = {
  channels: { channel: string; releases: OfficeRelease[] }[];
  fetchedAt: string | null;
  error: string;
  products: string[];
  apps: string[];
};

export type TemplateOption = {
  key: string;
  type: "bool" | "select" | "text";
  label: I18nText;
  hint?: I18nText;
  default: string;
  choices?: { value: string; label: I18nText }[];
  args?: string;
};

export type SoftwareTemplate = {
  key: string;
  name: string;
  publisher: string;
  category: string;
  description: I18nText;
  notes?: I18nText;
  website?: string;
  builtin: boolean;
  source: PackageSource;
  wingetId?: string;
  downloadUrl?: string;
  installerKind?: InstallerKind;
  installArgs?: string;
  detectName?: string;
  detectRules?: DetectRule[];
  requirements: PackageRequirements;
  options?: TemplateOption[];
  office?: OfficeConfig;
};

export type TemplateExport = { format: string; version: number; templates: SoftwareTemplate[] };

export type SoftwarePackage = {
  id: number;
  name: string;
  publisher: string;
  description: string;
  platform: Platform;
  source: PackageSource;
  wingetId: string;
  version: string;
  fileSha256: string;
  fileName: string;
  fileSize: number;
  installerKind: InstallerKind | "";
  installArgs: string;
  aptPackage: string;
  detectName: string;
  productCode: string;
  anyHash: boolean;
  timeoutMinutes: number;
  category: string;
  templateKey: string;
  downloadUrl: string;
  installCommand: string;
  script: string;
  preScript: string;
  postScript: string;
  uninstallArgs: string;
  successCodes: number[];
  rebootCodes: number[];
  detectRules: DetectRule[];
  requirements: PackageRequirements;
  dependencies: number[];
  supersedes: Supersede[];
  office?: OfficeConfig | null;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  installed: number;
};

export type CatalogStatus = {
  packages: number;
  updatedAt: string | null;
  checkedAt: string | null;
  error: string;
};

export type PackagesView = {
  packages: SoftwarePackage[];
  kinds: Record<Platform, InstallerKind[]>;
  defaultArgs: Record<string, string>;
  catalog: CatalogStatus;
  maxUploadMiB: number;
};

export type CatalogHit = {
  id: string;
  name: string;
  moniker?: string;
  version: string;
};
export type CatalogSearch = { status: CatalogStatus; results: CatalogHit[] };

export type CatalogPackage = {
  id: string;
  name: string;
  publisher: string;
  description: string;
  license: string;
  homepage: string;
  version: string;
  versions: string[];
  choice: {
    installer: {
      kind: InstallerKind;
      url: string;
      sha256: string;
      args?: string;
      fileName?: string;
    };
    detect: { name: string; productCode?: string; version?: string };
    type: string;
    architecture: string;
    scope: string;
  } | null;
  choiceError: string;
  installers: {
    architecture: string;
    type: string;
    scope: string;
    locale: string;
  }[];
};

export type UploadResult = {
  sha256: string;
  size: number;
  name: string;
  kind: InstallerKind;
};

export type JobCounts = {
  total: number;
  pending: number;
  running: number;
  completed: number;
  skipped: number;
  failed: number;
  cancelled: number;
  reboot: number;
};

export type Deployment = {
  id: number;
  name: string;
  action: "install" | "uninstall" | "browsers";
  packageId: number | null;
  platform: Platform;
  uninstallName: string;
  uninstallVersion: string;
  uninstallArgs: string;
  uninstallPurge: boolean;
  browsers: BrowserKey[];
  groupIds: number[];
  ongoing: boolean;
  startAt: string;
  expireDays: number;
  requestedBy: string;
  createdAt: string;
  cancelledAt: string | null;
  groups: { id: number; name: string }[];
  counts: JobCounts;
};

export type JobState =
  | "pending"
  | "sent"
  | "downloading"
  | "installing"
  | "uninstalling"
  | "waiting"
  | "completed"
  | "skipped"
  | "failed"
  | "cancelled"
  | "expired";

export type SoftwareJob = {
  id: number;
  deploymentId: number;
  deploymentName: string;
  action: "install" | "uninstall" | "browsers";
  deviceId: string;
  hostname: string;
  groupId: number;
  state: JobState;
  message: string;
  exitCode: number | null;
  output: string;
  rebootRequired: boolean;
  version: string;
  attempts: number;
  createdAt: string;
  sentAt: string | null;
  updatedAt: string;
  finishedAt: string | null;
};

export type DeploymentView = {
  deployment: Deployment;
  package: SoftwarePackage | null;
  jobs: SoftwareJob[];
};

export type BrowserKey = "chrome" | "edge" | "firefox";
export type BrowserReport = {
  catalog: CatalogStatus;
  browsers: {
    key: BrowserKey;
    name: string;
    latest: string;
    esr?: string;
    devices: number;
    upToDate: number;
  }[];
  devices: {
    deviceId: string;
    hostname: string;
    groupId: number;
    groupName: string;
    lastSeen: string | null;
    online: boolean;
    outdated: boolean;
    browsers: Partial<
      Record<
        BrowserKey,
        { version: string; edition?: string; upToDate: boolean }
      >
    >;
  }[];
};

// ---- reports ----

export type ReportKind = "compliance" | "patches" | "software" | "assets";

export type ReportSettings = {
  offlineDays: number;
  patchGraceDays: number;
  diskFreePercent: number;
  ignoredSoftware: string[];
  expiringDays: number;
};

export type LowVolume = {
  mount: string;
  freePercent: number;
  freeBytes: number;
};

export type ComplianceDevice = {
  id: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: Platform;
  online: boolean;
  lastSeenAt: string;
  stale: boolean;
  notScanned: boolean;
  security: number;
  outdated: number;
  lowDisk: LowVolume[];
  lowestDisk: LowVolume | null;
  compliant: boolean;
  software: string[] | null;
};

export type ComplianceGroup = {
  groupId: number;
  name: string;
  devices: number;
  compliant: number;
  stale: number;
  patches: number;
  software: number;
  disk: number;
  score: number;
  notScanned: number;
};

export type ComplianceReport = {
  generated: string;
  scope: string;
  settings: ReportSettings;
  catalog: boolean;
  devices: number;
  compliant: number;
  score: number;
  stale: number;
  patches: number;
  notScanned: number;
  software: number;
  disk: number;
  groups: ComplianceGroup[];
  rows: ComplianceDevice[];
};

export type PatchesReport = {
  generated: string;
  scope: string;
  devices: number;
  scanned: number;
  upToDate: number;
  devicesMissing: number;
  devicesSecurity: number;
  rebootPending: number;
  updates: {
    updateId: string;
    title: string;
    kb: string;
    category: PatchCategory;
    severity: string;
    releasedAt: string | null;
    firstSeenAt: string;
    devices: number;
  }[];
  rows: {
    id: string;
    hostname: string;
    groupName: string;
    platform: Platform;
    online: boolean;
    missing: number;
    security: number;
    rebootPending: boolean;
    patchScanAt: string | null;
  }[];
};

export type OutdatedProgram = {
  name: string;
  version: string;
  publisher: string;
  packageId: string;
  package: string;
  latest: string;
};

export type SoftwareReport = {
  generated: string;
  scope: string;
  catalog: CatalogStatus;
  devices: number;
  devicesOutdated: number;
  installs: number;
  matched: number;
  ignored: string[];
  packages: {
    packageId: string;
    libraryId: number | null;
    name: string;
    latest: string;
    versions: string[];
    devices: number;
  }[];
  rows: {
    id: string;
    hostname: string;
    groupName: string;
    online: boolean;
    programs: OutdatedProgram[];
  }[];
};

export type ReportSchedule = {
  id: number;
  name: string;
  enabled: boolean;
  reports: ReportKind[];
  groupIds: number[];
  frequency: "daily" | "weekly" | "monthly";
  weekday: number;
  monthDay: number;
  sendAt: number;
  timeZone: string;
  recipients: string[];
  language: "en" | "nl";
  formats: ("pdf" | "csv")[];
  nextRunAt: string | null;
  lastRunAt: string | null;
  lastError: string;
  createdBy: string;
};

export type InstalledSoftware = {
  name: string;
  publisher: string;
  platform: Platform;
  source: string;
  versions: string[];
  devices: number;
};
export type InstalledDevice = {
  deviceId: string;
  hostname: string;
  groupId: number;
  version: string;
};

export type GatewayState = "connected" | "connecting" | "error" | "disabled";
export type GatewayStatus = {
  version: string;
  protocol: number;
  startedAt: string;
  connectedAt: string;
  hostname: string;
  listen: string[];
  tlsMode: "proxy" | "files" | "acme";
  requests: number;
  activeSockets: number;
  rejected: number;
  updatable: boolean;
  update?: {
    state: "downloading" | "installing" | "completed" | "failed";
    message: string;
    fromVersion: string;
    toVersion: string;
    updatedAt: string;
  };
};
export type Gateway = {
  id: number;
  name: string;
  address: string;
  publicUrl: string;
  enabled: boolean;
  version: string;
  lastConnectedAt: string | null;
  lastError: string;
  lastErrorAt: string | null;
  createdBy: string;
  createdAt: string;
  fingerprint: string;
  state: GatewayState;
  stateSince: string | null;
  error: string;
  agents: number;
  status: GatewayStatus | null;
};
export type GatewaysView = {
  gateways: Gateway[];
  directAgents: number;
  serverUrl: string;
  tunnelPort: number;
  endpoints: string[];
  version: string;
  channel: string;
};
export type GatewayCheck = {
  name: "tunnel" | "publicUrl";
  ok: boolean;
  code?: string;
  detail?: string;
};
export type GatewayOption = { id: number; name: string; publicUrl: string };

export type DistributionState = "pending" | "online" | "offline" | "disabled";
export type DistributionStatus = {
  version: string;
  hostname: string;
  port: number;
  addresses: string[];
  certSha256: string;
  startedAt: string;
  manifest: string;
  files: number;
  bytes: number;
  pendingFiles: number;
  pendingBytes: number;
  downloading?: string;
  lastSyncAt?: string;
  syncError?: string;
  diskFree: number;
  diskTotal: number;
  servedFiles: number;
  servedBytes: number;
  misses: number;
  refused: number;
  updatable: boolean;
  update?: {
    state: string;
    message: string;
    fromVersion: string;
    toVersion: string;
    updatedAt: string;
  };
  bandwidthKbps: number;
  reportedAt: string;
  recent?: { sha256: string; device: string; bytes: number; at: string }[];
};
export type DistributionServer = {
  id: number;
  name: string;
  enabled: boolean;
  url: string;
  networks: string[];
  groupIds: number[];
  bandwidthKbps: number;
  enrolled: boolean;
  tokenExpiresAt: string | null;
  certSha256: string;
  hostname: string;
  version: string;
  updateVersion: string;
  enrolledAt: string | null;
  lastSeenAt: string | null;
  createdBy: string;
  createdAt: string;
  state: DistributionState;
  agents: number;
  status: DistributionStatus | null;
  siteId: number | null;
  siteName: string;
  relay: boolean; // contact point for the agents at its site
  tunnel?: DistributionTunnel | null;
};
export type DistributionTunnel = { connected: boolean; since: string | null; agents: number; sockets: number; requests: number };

// Sites: physical locations with their own subnets (docs/dev/sites-contract.md).
export type SiteSatellite = { id: number; name: string; state: DistributionState };
export type Site = {
  id: number;
  name: string;
  description: string;
  subnets: string[];
  serverLocation: boolean;
  devices: number;
  satellites: SiteSatellite[];
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};
export type SiteList = { sites: Site[]; unassignedDevices: number };
// Without settings.manage GET /sites names the sites only (id, name, device count).
export type SiteSummary = Pick<Site, "id" | "name" | "devices">;
export type SiteSummaryList = { sites: SiteSummary[]; unassignedDevices: number };
export type SiteBody = { name: string; description: string; subnets: string[]; serverLocation: boolean };
export type SitePreview = { devices: number; moves: number; sample: { id: string; hostname: string; ip: string; fromSite: string | null }[] };
export type DistributionList = {
  servers: DistributionServer[];
  manifestFiles: number;
  manifestBytes: number;
  manifest: string;
  version: string;
  channel: string;
  serverUrl: string;
  port: number;
};
export type DistributionToken = {
  server: DistributionServer;
  token: string;
  expires: string;
  command: string;
};

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    public detail?: string,
  ) {
    super(detail ? `${code}: ${detail}` : code);
  }
}

// Called when any request finds the session gone, so the app can show the login page.
let onUnauthenticated: (() => void) | null = null;
export function setUnauthenticatedHandler(fn: (() => void) | null) {
  onUnauthenticated = fn;
}

export async function api<T = unknown>(
  method: string,
  path: string,
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const headers: Record<string, string> = { "X-Requested-With": "fleetwarden" };
  let payload: BodyInit | undefined;
  if (body instanceof FormData) {
    payload = body; // the browser sets the multipart boundary
  } else if (body instanceof Blob) {
    payload = body;
    headers["Content-Type"] = body.type || "application/octet-stream";
  } else if (body !== undefined) {
    payload = JSON.stringify(body);
    headers["Content-Type"] = "application/json";
  }
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers,
    body: payload,
    signal,
    credentials: "same-origin",
  });
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new ApiError(
      res.status,
      data.error ?? `http_${res.status}`,
      // Graph failures (502 graph_error) carry Microsoft's text in "message".
      data.detail ?? (res.status === 502 ? data.message : undefined),
    );
    if (
      res.status === 401 &&
      err.code === "unauthenticated" &&
      !path.startsWith("/auth/")
    )
      onUnauthenticated?.();
    throw err;
  }
  return data as T;
}

export const get = <T>(path: string, signal?: AbortSignal) =>
  api<T>("GET", path, undefined, signal);
export const post = <T>(path: string, body?: unknown) =>
  api<T>("POST", path, body ?? {});
export const put = <T>(path: string, body?: unknown) =>
  api<T>("PUT", path, body ?? {});
export const patch = <T>(path: string, body?: unknown) =>
  api<T>("PATCH", path, body ?? {});
export const del = <T>(path: string) => api<T>("DELETE", path);

// Plain-text GET (logs). Errors come back as ApiError like the JSON helpers.
export async function getText(path: string, signal?: AbortSignal): Promise<string> {
  const res = await fetch(`/api/v1${path}`, { headers: { "X-Requested-With": "fleetwarden" }, signal, credentials: "same-origin" });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    if (res.status === 401) onUnauthenticated?.();
    throw new ApiError(res.status, data.error ?? `http_${res.status}`, data.detail);
  }
  return res.text();
}

export async function fetchVersion(signal?: AbortSignal): Promise<VersionInfo> {
  return get<VersionInfo>("/version", signal);
}

// uploadFile sends a file as the raw request body (name in X-File-Name) and
// reports the progress from 0 to 1.
export function uploadFile<T>(
  path: string,
  file: File,
  onProgress?: (p: number) => void,
): Promise<T> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/v1${path}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("X-Requested-With", "fleetwarden");
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("X-File-Name", file.name);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress?.(e.loaded / e.total);
    };
    xhr.onerror = () => reject(new ApiError(0, "network"));
    xhr.onload = () => {
      let data: { error?: string; detail?: string } = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        /* empty body */
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data as T);
      else if (xhr.status === 413)
        reject(new ApiError(413, "installer_too_large"));
      else
        reject(
          new ApiError(
            xhr.status,
            data.error ?? `http_${xhr.status}`,
            data.detail,
          ),
        );
    };
    xhr.send(file);
  });
}

export type AlertKind =
  | "offline"
  | "disk"
  | "warranty"
  | "threat"
  | "antivirus"
  | "firewall"
  | "encryption"
  | "service";

export const securityAlertKinds: AlertKind[] = [
  "threat",
  "antivirus",
  "firewall",
  "encryption",
];
export type DeviceKind = "workstation" | "server" | "hypervisor";

export type AlertRule = {
  id: number;
  name: string;
  enabled: boolean;
  kind: AlertKind;
  threshold: number; // minutes offline, percentage free space, or days before the warranty ends
  groupIds: number[];
  deviceKinds: DeviceKind[];
  recipients: string[];
  language: "en" | "nl";
  notifyResolved: boolean;
  openAlerts: number;
  createdBy: string;
};

export type FleetAlert = {
  id: number;
  ruleId: number;
  ruleName: string;
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  kind: AlertKind;
  subject: string;
  text: string;
  openedAt: string;
  resolvedAt: string | null;
  acknowledgedAt: string | null;
  acknowledgedBy: string;
};

// ---- configuration management ----

export type ConfigType =
  | "browser"
  | "registry"
  | "script"
  | "drives"
  | "printers"
  | "desktop"
  | "power"
  | "admins"
  | "firewall"
  | "devicecontrol"
  | "workstation"
  | "bitlocker";
export type StartupMode = "" | "newtab" | "restore" | "urls";

export type BrowserSettings = {
  browsers: BrowserKey[];
  homepage?: string;
  showHomeButton?: boolean | null;
  startupMode?: StartupMode;
  startupUrls?: string[];
  passwordManager?: boolean | null;
  chromeExtensions?: string[];
  edgeExtensions?: string[];
  firefoxExtensions?: string[];
  extra?: Partial<Record<BrowserKey, Record<string, unknown>>>;
};

export type RegistryType =
  | "string"
  | "expandstring"
  | "multistring"
  | "dword"
  | "qword"
  | "delete";
export type RegistryValue = {
  hive: "HKLM" | "HKCU";
  key: string;
  name: string;
  type: RegistryType;
  value?: string;
};
export type RegistrySettings = { values: RegistryValue[]; keep?: boolean };

export type ScriptShell = "powershell" | "cmd" | "bash" | "sh";
export type ScriptTrigger = "once" | "startup" | "logon" | "interval";
export type ScriptSettings = {
  shell: ScriptShell;
  content: string;
  runAs: "system" | "user";
  trigger: ScriptTrigger;
  intervalMinutes?: number;
  timeoutMinutes: number;
};

export type DriveMapping = { letter: string; path: string; label?: string };
export type DriveSettings = { drives: DriveMapping[] };
export type PrinterKind = "shared" | "ip";
export type PrinterConfig = {
  kind: PrinterKind;
  path?: string;
  scope?: "device" | "user";
  name?: string;
  address?: string;
  protocol?: "raw" | "lpr";
  port?: number;
  queue?: string;
  driver?: string;
  driverInf?: string;
  default?: boolean;
};
export type PrinterSettings = { printers: PrinterConfig[] };
export type WallpaperStyle =
  | "fill"
  | "fit"
  | "stretch"
  | "center"
  | "tile"
  | "span";
export type DesktopSettings = {
  wallpaper?: string;
  wallpaperStyle?: WallpaperStyle;
  lockMinutes?: number;
};
export type PowerSettings = {
  monitorAc?: number | null;
  monitorDc?: number | null;
  sleepAc?: number | null;
  sleepDc?: number | null;
  hibernateAc?: number | null;
  hibernateDc?: number | null;
};
// LocalGroupKey names a built-in local group; the agent finds it by its
// well-known SID, so it works in every language of Windows.
export type LocalGroupKey =
  | "administrators"
  | "users"
  | "remoteDesktopUsers"
  | "remoteManagementUsers"
  | "backupOperators"
  | "networkConfigurationOperators"
  | "eventLogReaders"
  | "performanceLogUsers"
  | "performanceMonitorUsers"
  | "distributedComUsers"
  | "hyperVAdministrators";
// GroupMembers adds accounts to one local group. name is only set for
// "custom": the agent makes that group when it does not exist and never removes it.
export type GroupMembers = { group: LocalGroupKey | "custom"; name?: string; members: string[] };
// AdminSettings: members are the members of Administrators.
export type AdminSettings = { members: string[]; groups?: GroupMembers[] };
export type FirewallProtocol = "any" | "tcp" | "udp" | "icmpv4" | "icmpv6";
export type FirewallProfile = "domain" | "private" | "public";
export type FirewallRule = {
  name: string;
  direction: "in" | "out";
  action: "allow" | "block";
  protocol: FirewallProtocol;
  localPorts?: string;
  remotePorts?: string;
  remoteAddresses?: string;
  program?: string;
  profiles?: FirewallProfile[];
};
export type FirewallSettings = { rules: FirewallRule[] };
// Endpoint Management: device control and the look of the workstation.
export type DeviceAccess = "" | "readonly" | "block" | "encrypted";
export type StorageClass = "removableStorage" | "phones" | "optical";
export type DeviceControlSettings = {
  removableStorage?: DeviceAccess;
  phones?: DeviceAccess;
  optical?: DeviceAccess;
  blockExecute?: boolean;
  disableAutorun?: boolean;
};
export type DesktopIconKey = "thisPc" | "recycleBin" | "userFiles" | "network" | "controlPanel";
export type WorkstationSettings = {
  theme?: "" | "light" | "dark";
  taskbarAlign?: "" | "left" | "center";
  search?: "" | "hidden" | "icon" | "box";
  hideTaskView?: boolean;
  hideWidgets?: boolean;
  disableCopilot?: boolean;
  showExtensions?: boolean;
  icons?: Partial<Record<DesktopIconKey, boolean>>;
  shortcuts?: Shortcut[];
};
export type Shortcut = { name: string; target: string; arguments?: string; icon?: string };
export type BitLockerSettings = {
  encryptOs?: boolean;
  encryptFixed?: boolean;
  method?: "xts_aes128" | "xts_aes256";
  usedSpaceOnly?: boolean;
};
export type SecurityBaselineSettings = {
  defenderRealtime?: boolean;
  puaProtection?: boolean;
  cloudProtection?: boolean;
  smartScreen?: boolean;
  firewallOn?: boolean;
  disableLlmnr?: boolean;
  disableSmb1?: boolean;
};
export type WorkstationStep = DesktopSettings & { look: WorkstationSettings };

// Remote Desktop step (Windows). enabled false turns Remote Desktop off and
// keeps it off; the other fields are then ignored.
export type RdpProfile = "domain" | "private" | "public";
export type RemoteDesktopSettings = {
  enabled: boolean;
  requireNla?: boolean;
  users?: string[]; // members of the local Remote Desktop Users group
  allowFrom?: string; // firewall remote addresses; empty: every address
  profiles?: RdpProfile[]; // empty: all
  noDrives?: boolean;
  noClipboard?: boolean;
  idleMinutes?: number; // 0: never
};

// Microsoft Defender Antivirus step (Windows). Empty or false fields are not managed.
export type DefenderScanDay = "" | "daily" | "monday" | "tuesday" | "wednesday" | "thursday" | "friday" | "saturday" | "sunday" | "never";
export type DefenderSettings = {
  realtime?: boolean;
  behavior?: boolean;
  scanDownloads?: boolean;
  scriptScanning?: boolean;
  pua?: "" | "block" | "audit";
  cloudLevel?: "" | "default" | "high" | "highPlus" | "zeroTolerance";
  networkProtection?: "" | "block" | "audit";
  scanDay?: DefenderScanDay;
  scanType?: "quick" | "full"; // required when scanDay is set and not "never"
  scanTime?: string; // HH:MM, required when scanDay is set and not "never"
  quickScanTime?: string; // HH:MM, an extra daily quick scan
  cpuLimit?: number; // 5..100 percent; 0 or empty: not managed
  updateFirst?: boolean;
  catchUp?: boolean;
  scanArchives?: boolean;
  scanRemovable?: boolean;
  scanEmail?: boolean;
  scanWhenInUse?: boolean;
  updateHours?: number; // 1..24
  exactTime?: boolean;
  excludePaths?: string[];
  excludeExtensions?: string[];
  excludeProcesses?: string[];
  lockLocal?: boolean;
  hideVirusArea?: boolean;
  quietNotices?: boolean;
};

export type ConfigSettings =
  | DeviceControlSettings
  | BitLockerSettings
  | WorkstationSettings
  | BrowserSettings
  | RegistrySettings
  | ScriptSettings
  | DriveSettings
  | PrinterSettings
  | DesktopSettings
  | PowerSettings
  | AdminSettings
  | FirewallSettings;

export type Configuration = {
  id: number;
  name: string;
  description: string;
  type: ConfigType;
  platform: Platform;
  settings: ConfigSettings | null; // null for users who may not see them
  enabled: boolean;
  groupIds: number[]; // the groups it reaches through its profiles
  profileIds: number[];
  priority: number;
  revision: number;
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
  devices: number;
  applied: number;
  failed: number;
  repaired: number;
  policyId: number | null; // made by an Endpoint Management policy
};

export type ConfigProfile = {
  id: number;
  name: string;
  description: string;
  enabled: boolean;
  groupIds: number[];
  configIds: number[];
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
  devices: number;
  policyId: number | null;
};

export type ConfigList = {
  items: Configuration[];
  reapplyMinutes: number;
  types: Record<Platform, ConfigType[]>;
  shells: Record<Platform, ScriptShell[]>;
};

export type ConfigState =
  | "pending"
  | "applied"
  | "failed"
  | "waiting"
  | "unsupported"
  | "disabled";

export type DeviceConfigState = {
  deviceId: string;
  hostname: string;
  groupId: number;
  domainJoined: boolean;
  online: boolean;
  configurationId: number;
  configurationName: string;
  type: ConfigType;
  currentRevision: number;
  revision: number;
  state: ConfigState;
  message: string;
  /** Stable code next to message: paused_intune:<area> | partly_paused_intune:<area> (Intune part 3); "" otherwise. */
  code?: string;
  repairedTotal: number;
  repairedAt: string | null;
  appliedAt: string | null;
  reportedAt: string | null;
  runAt: string | null;
  runExitCode: number | null;
  runOutput: string;
  runError: string;
};

export type ConfigView = {
  configuration: Configuration;
  devices: DeviceConfigState[];
};

export type ConfigRun = {
  id: number;
  deviceId: string;
  hostname: string;
  configurationId: number;
  revision: number;
  at: string;
  user: string;
  exitCode: number;
  output: string;
  error: string;
  durationMs: number;
};

export type DeviceConfigsView = {
  items: DeviceConfigState[];
  runs: ConfigRun[];
};

// ---- endpoint management ----

export type PolicyStepKey = string;
// PolicyDeviceKind is the kind of device a policy targets; "" is every device.
export type PolicyDeviceKind = "" | "workstation" | "server";
export type PolicyStep = { key: PolicyStepKey; module: string; platforms: Platform[]; kinds: PolicyDeviceKind[]; available: boolean };
export type AccessLevels = Record<string, Partial<Record<StorageClass, DeviceAccess[]>>>;

export type EndpointPolicy = {
  id: number;
  name: string;
  description: string;
  platform: Platform;
  deviceKind: PolicyDeviceKind;
  template: string;
  answers: Record<PolicyStepKey, unknown>; // empty for users who may not see settings
  enabled: boolean;
  groupIds: number[];
  priority: number;
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
  profileId: number | null;
  configIds: number[];
  devices: number;
  compliant: number;
  failed: number;
  repaired: number;
};

export type EndpointPolicyList = { items: EndpointPolicy[]; steps: PolicyStep[]; levels: AccessLevels };

export type PolicyDeviceState = {
  deviceId: string;
  hostname: string;
  groupId: number;
  online: boolean;
  state: "compliant" | "failed" | "pending" | "disabled";
  applied: number;
  total: number;
  repaired: number;
  message: string;
  reportedAt: string | null;
};

export type EndpointPolicyView = { policy: EndpointPolicy; devices: PolicyDeviceState[]; steps: PolicyStep[]; levels: AccessLevels };

export type PolicyPreviewItem = { key: string; step: PolicyStepKey; name: string; type: ConfigType; settings: unknown };

export type ServerHardeningSettings = {
  smbSigning?: boolean;
  ntlmv2Only?: boolean;
  restrictAnonymous?: boolean;
  legacyTlsOff?: boolean;
  rdpNla?: boolean;
  spoolerOff?: boolean;
};

// ---- drivers and firmware ----

export type DriverState =
  | "available"
  | "queued"
  | "downloading"
  | "ready"
  | "failed"
  | "rejected";
export type DriverKind = "driver" | "firmware";

export type DriverSource =
  | "windows-update"
  | "fwupd"
  | "dell"
  | "hp"
  | "lenovo"
  | "upload";
export type DriverInstaller =
  | ""
  | "inf"
  | "fwupd"
  | "dell"
  | "hp"
  | "lenovo"
  | "exe";
export type DriverTarget = { manufacturer: string; model: string };

export type DriverFile = {
  name: string;
  url: string;
  size?: number;
  sha256?: string;
  sha1?: string;
  stored?: string;
};

export type DriverUpdate = {
  id: number;
  source: DriverSource;
  sourceId: string;
  kind: DriverKind;
  platform: Platform;
  title: string;
  vendor: string;
  class: string;
  version: string;
  releasedAt: string | null;
  sizeBytes: number;
  hardwareId: string;
  description: string;
  reboot: boolean;
  files: DriverFile[];
  state: DriverState;
  error: string;
  storedBytes: number;
  attempts: number;
  decidedBy: string;
  decidedAt: string | null;
  storedAt: string | null;
  firstSeenAt: string;
  lastSeenAt: string;
  installer: DriverInstaller;
  command: string;
  exitCodes: number[];
  critical: boolean;
  target: DriverTarget;
  devices: number;
};

export type VendorCatalog = {
  vendor: "dell" | "hp" | "lenovo";
  key: string;
  fetchedAt: string | null;
  error: string;
  items: number;
  devices: number;
};

export type VendorStatus = {
  settings: { dell: boolean; hp: boolean; lenovo: boolean };
  running: boolean;
  lastRun: string | null;
  lastError: string;
  catalogs: VendorCatalog[];
  unmatched: Record<string, number>;
};

export type DriverUploadReq = {
  sha256?: string;
  name?: string;
  platform: Platform;
  kind: DriverKind;
  title: string;
  version: string;
  vendor: string;
  description: string;
  reboot: boolean;
  command: string;
  manufacturer: string;
  model: string;
};

export type DriverDevice = {
  deviceId: string;
  hostname: string;
  groupName: string;
  online: boolean;
  deviceName: string;
  currentVersion: string;
  seenAt: string;
  lastSeen: string | null;
};

export type DriverDetail = DriverUpdate & { deviceList: DriverDevice[] };

export type DriverSummary = {
  stats: {
    available: number;
    queued: number;
    ready: number;
    failed: number;
    storedBytes: number;
    devices: number;
    scanned: number;
  };
  freeBytes: number | null;
  downloading: boolean;
};

export type DeviceDriverRow = DriverUpdate & {
  deviceName: string;
  fwDeviceId: string;
  currentVersion: string;
  seenAt: string;
};

export type DeviceDrivers = {
  scanAt: string | null;
  scanError: string;
  policy: PatchPolicy | null;
  drivers: DeviceDriverRow[];
};

// ---- power management ----

export type PowerActionKind = "wake" | "restart" | "shutdown";
export type PowerState =
  | "sent"
  | "waiting-user"
  | "postponed"
  | "skipped"
  | "completed"
  | "failed";
export type PowerTrigger =
  | "manual"
  | "schedule"
  | "patch-window"
  | "after-patch";

export type PowerSchedule = {
  id: number;
  name: string;
  description: string;
  enabled: boolean;
  action: PowerActionKind;
  days: number; // bit 0 = Sunday
  atMinute: number;
  timeZone: string;
  notifyUsers: boolean;
  maxPostpones: number;
  postponeMinutes: number;
  countdownSeconds: number;
  skipIfUserLoggedOn: boolean;
  onlyIfRebootPending: boolean;
  lastRunAt: string | null;
  createdAt: string;
  updatedAt: string;
  groups: { id: number; name: string }[];
  groupIds: number[];
  nextRun: string | null;
};

export type PowerSchedules = {
  schedules: PowerSchedule[];
  defaults: PowerSchedule;
  serverTimeZone: string;
};

export type PowerAction = {
  id: number;
  deviceId: string;
  hostname: string;
  action: PowerActionKind;
  trigger: PowerTrigger;
  scheduleId: number | null;
  scheduleName: string;
  state: PowerState;
  message: string;
  relays: string[];
  postpones: number;
  postponedUntil: string | null;
  requestedBy: string;
  createdAt: string;
  updatedAt: string;
  finishedAt: string | null;
};

export type PowerDevice = {
  id: string;
  hostname: string;
  groupId: number;
  platform: Platform;
  kind: string;
  online: boolean;
  loggedInUser: string;
  lastSeenAt: string;
  macs: string[];
  networks: string[];
  relays: string[];
};

export type WakeSettings = {
  serverWake: boolean;
  port: number;
  prepareWake: boolean;
};

export type PowerRequest = {
  action: PowerActionKind;
  notify?: boolean;
  maxPostpones?: number;
  postponeMinutes?: number;
  countdownSeconds?: number;
  skipIfUserLoggedOn?: boolean;
  onlyIfRebootPending?: boolean;
  deviceIds?: string[];
};

export type BulkPowerResult = {
  sent: number;
  skipped: number;
  actions: PowerAction[];
};

// ---- asset management ----

export type WarrantyState = "expired" | "expiring" | "valid" | "unknown";

export type DeviceAsset = {
  assetTag: string;
  owner: string;
  location: string;
  department: string;
  supplier: string;
  orderNumber: string;
  purchaseDate: string; // YYYY-MM-DD or ""
  warrantyEnd: string;
  updatedBy?: string;
  updatedAt?: string | null;
};

export type AssetField = Exclude<keyof DeviceAsset, "updatedBy" | "updatedAt">;

export const assetFields: AssetField[] = [
  "assetTag",
  "owner",
  "location",
  "department",
  "supplier",
  "orderNumber",
  "purchaseDate",
  "warrantyEnd",
];

export type AssetRow = DeviceAsset & {
  id: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: Platform;
  kind: string;
  manufacturer: string;
  model: string;
  serial: string;
  osName: string;
  loggedInUser: string;
  lastSeenAt: string;
  enrolledAt: string;
  online: boolean;
};

export type AssetList = {
  items: AssetRow[];
  summary: {
    total: number;
    expired: number;
    expiring: number;
    valid: number;
    unknown: number;
    expiringDays: number;
  };
};

export type ImportStatus =
  | "update"
  | "unchanged"
  | "not_found"
  | "ambiguous"
  | "invalid";

export type ImportResult = {
  columns: string[];
  ignored: string[];
  rows: {
    line: number;
    key: string;
    deviceId?: string;
    hostname?: string;
    status: ImportStatus;
    error?: string;
    changes?: Partial<Record<AssetField, string>>;
  }[];
  updated: number;
  applied: boolean;
};

export type SoftwareLicense = {
  id: number;
  name: string;
  vendor: string;
  matchName: string;
  matchPublisher: string;
  seats: number;
  hasKey: boolean;
  expiresOn: string;
  cost: number | null;
  notes: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  inUse: number;
};

export type LicenseInstall = {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  owner: string;
  lastSeenAt: string;
  program: string;
  version: string;
  publisher: string;
};

export type AssetsReport = {
  generated: string;
  scope: string;
  expiringDays: number;
  devices: number;
  expired: number;
  expiring: number;
  unknown: number;
  noOwner: number;
  licenses: (SoftwareLicense & {
    free: number;
    state: "over" | "expired" | "expiring" | "ok";
  })[];
  licensesOver: number;
  licensesEnding: number;
  seats: number;
  inUse: number;
  warranty: (AssetRow & { state: WarrantyState; daysLeft: number | null })[];
};

// ---- vulnerabilities (phase 13) ----

export type VulnSeverity = "critical" | "high" | "medium" | "low" | "none";
export type VulnKind = "os" | "update" | "package" | "program";
export type VulnFix = "patch" | "software" | "update" | "none";

export type VulnSource = {
  source: "nvd" | "kev" | "msrc" | "debian";
  syncedAt: string | null;
  checkedAt: string | null;
  error: string;
  items: number;
};

export type VulnSettings = {
  enabled: boolean;
  nvd: boolean;
  kev: boolean;
  debian: boolean;
  msrc: boolean;
  msrcMonths: number;
  autoFix: boolean;
  autoFixSeverity: "critical" | "high" | "medium";
  autoFixKev: boolean;
};

export type VulnStatus = {
  enabled: boolean;
  running: boolean;
  matching: boolean;
  step: string;
  sources: VulnSource[];
  settings?: VulnSettings;
  products?: { cpe: string; name: string; winget: string }[];
};

export type VulnSummary = {
  cves: number;
  bySeverity: Partial<Record<VulnSeverity, number>>;
  kev: number;
  devices: number;
  criticalDevices: number;
  fixable: number;
  accepted: number;
  checked: number;
  status: VulnStatus;
};

export type Vulnerability = {
  cve: string;
  title: string;
  summary: string;
  severity: VulnSeverity;
  score: number;
  kev: boolean;
  exploited: boolean;
  ransomware: boolean;
  published: string | null;
  devices: number;
  fixable: number;
  products: string[];
  kinds: VulnKind[];
  firstSeen: string;
};

export type DeviceVulnBase = {
  cve: string;
  kind: VulnKind;
  product: string;
  installedVersion: string;
  fixedVersion: string;
  fix: VulnFix;
  fixRef: string[];
};

export type VulnAffectedDevice = DeviceVulnBase & {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: Platform;
  osName: string;
  lastSeen: string;
  online: boolean;
  accepted: boolean;
  firstSeen: string;
};

export type VulnException = {
  id: number;
  cve: string;
  deviceId: string | null;
  hostname: string;
  reason: string;
  expiresAt: string | null;
  createdBy: string;
  createdAt: string;
  title: string;
  severity: VulnSeverity;
};

export type VulnDetail = {
  cve: string;
  title: string;
  summary: string;
  severity: VulnSeverity;
  score: number;
  vector: string;
  published: string | null;
  modified: string | null;
  exploited: boolean;
  kev: boolean;
  kevName: string;
  kevAdded: string | null;
  kevDue: string | null;
  ransomware: boolean;
  msrcSeverity: string;
  updates: string[];
  ranges: {
    product: string;
    version?: string;
    startIncl?: string;
    startExcl?: string;
    endIncl?: string;
    endExcl?: string;
  }[];
  devices: VulnAffectedDevice[];
  exceptions: VulnException[];
  nvdUrl: string;
};

export type DeviceVulnRow = DeviceVulnBase & {
  title: string;
  summary: string;
  severity: VulnSeverity;
  score: number;
  kev: boolean;
  exploited: boolean;
  published: string | null;
  firstSeen: string;
  accepted: boolean;
};

export type DeviceVulns = {
  vulnerabilities: DeviceVulnRow[];
  checkedAt: string | null;
  pending: boolean;
  supported: boolean;
};

export type VulnDeviceSummary = {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: Platform;
  osName: string;
  lastSeen: string;
  checkedAt: string | null;
  total: number;
  counts: Record<VulnSeverity, number>;
  kev: number;
  fixable: number;
  maxScore: number;
};

export type VulnFixResult = {
  patchRuns: number;
  deployments: { id: number; name: string; devices: number }[];
  skipped: {
    deviceId: string;
    hostname: string;
    cve?: string;
    reason: string;
  }[];
};

// ---- security status ----

export type EncryptionState =
  | "encrypted"
  | "partial"
  | "suspended"
  | "encrypting"
  | "none"
  | "unknown"
  | "";
export type AntivirusState =
  | "ok"
  | "outdated"
  | "disabled"
  | "none"
  | "unknown"
  | "";
export type FirewallSummary = "on" | "partial" | "off" | "unknown" | "";

export type SecuritySummary = {
  encryption: EncryptionState;
  antivirus: AntivirusState;
  firewall: FirewallSummary;
  threats: number;
  admins: number;
  secureBoot: boolean | null;
  tpm: boolean | null;
};

export type SecurityStats = {
  devices: number;
  reported: number;
  encryption: Record<string, number>;
  antivirus: Record<string, number>;
  firewall: Record<string, number>;
  threats: number;
  secureBootOff: number;
  keys: number;
};

export type SecurityRow = SecuritySummary & {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: string;
  kind: DeviceKind;
  osName: string;
  lastSeenAt: string | null;
  collectedAt: string | null;
  keys: number;
};

export type SecurityFilter =
  | ""
  | "unencrypted"
  | "antivirus"
  | "firewall"
  | "threats"
  | "secureboot"
  | "unreported";

export type SecureVolume = {
  mount: string;
  system: boolean;
  method: "" | "bitlocker" | "luks";
  protection: "on" | "off" | "suspended";
  status: "encrypted" | "encrypting" | "decrypting" | "decrypted" | "paused";
  percent: number;
  cipher?: string;
  protectors?: string[];
};

export type Threat = {
  name: string;
  severity: string;
  detectedAt: string;
  active: boolean;
  action: string;
  resources?: string[];
};

export type SecurityReport = {
  collectedAt: string;
  volumes: SecureVolume[];
  antivirus: {
    name: string;
    enabled: boolean;
    upToDate: boolean;
    defender?: boolean;
  }[];
  defender?: {
    mode: string;
    serviceEnabled: boolean;
    antivirusEnabled: boolean;
    realTime: boolean;
    tamperProtected: boolean;
    signatureVersion: string;
    signatureUpdatedAt?: string;
    engineVersion: string;
    quickScanAt?: string;
    fullScanAt?: string;
    threats?: Threat[];
  };
  firewall: {
    name: string;
    enabled: boolean;
    inbound?: "block" | "allow" | "";
    active?: boolean;
  }[];
  admins: {
    name: string;
    sid?: string;
    kind: "user" | "group" | "unknown";
    builtin?: boolean;
  }[];
  secureBoot?: boolean;
  tpm?: { present: boolean; ready: boolean; version?: string };
  errors?: string[];
};

export type RecoveryKey = {
  id: number;
  keyId: string;
  deviceId: string | null;
  hostname: string;
  serial: string;
  groupName: string;
  volume: string;
  firstSeenAt: string;
  lastSeenAt: string;
  removedAt: string | null;
  revealedAt: string | null;
  revealedBy: string;
};

export type SecurityActionName =
  | "defender.quickscan"
  | "defender.fullscan"
  | "defender.signatures"
  | "bitlocker.rotate";

export type SecurityAction = {
  id: number;
  deviceId: string;
  action: SecurityActionName;
  mount: string;
  state: "queued" | "running" | "completed" | "failed";
  message: string;
  requestedBy: string;
  createdAt: string;
  finishedAt: string | null;
};

export type DeviceSecurity = {
  reported: boolean;
  collectedAt: string | null;
  receivedAt: string | null;
  summary: SecuritySummary | null;
  report: SecurityReport | null;
  canKeys: boolean;
  keys: RecoveryKey[];
  actions: SecurityAction[];
};

// ---- MCP server (AI assistants) ----

export type McpLevel = "read" | "write" | "full";

export type McpTool = {
  name: string;
  title: string;
  description: string;
  group: string;
  level: McpLevel;
  permission: Permission;
};

export type McpSettings = {
  enabled: boolean;
  maxLevel: McpLevel;
  disabledTools: string[];
  oauth: boolean;
};

export type McpSettingsView = McpSettings & { url: string; tools: McpTool[] };

export type McpInfo = {
  enabled: boolean;
  maxLevel: McpLevel;
  oauth: boolean;
  url: string;
};

export type McpToken = {
  id: number;
  userId: number;
  username: string;
  name: string;
  kind: "personal" | "oauth";
  clientId: string | null;
  access: McpLevel;
  prefix: string;
  expiresAt: string | null;
  createdAt: string;
  lastUsedAt: string | null;
  lastIp: string;
  refreshExpiresAt: string | null;
};

export type McpTokenCreated = McpToken & { secret: string };

// ---- device management (BIOS) ----

export type BIOSInterface = "" | "dell-wmi" | "hp-wmi" | "lenovo-wmi" | "firmware-attributes";
export type BIOSState = "unreported" | "unsupported" | "open" | "known" | "unknown";
export type BIOSPolicyMode = "none" | "unique" | "shared" | "open";
export type BIOSActionName = "lock" | "rotate" | "unlock" | "takeover" | "settings";
export type BIOSActionState = "queued" | "running" | "completed" | "failed" | "unknown";
export type BIOSFilter = "" | "manageable" | "open" | "known" | "unknown" | "unsupported" | "unreported" | "failed";

export type BIOSStats = {
  devices: number;
  reported: number;
  manageable: number;
  locked: number;
  open: number;
  known: number;
  unknown: number;
  unsupported: number;
};

export type BIOSRow = {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  platform: string;
  kind: DeviceKind;
  manufacturer: string;
  model: string;
  bios: string;
  lastSeenAt: string | null;
  collectedAt: string | null;
  vendor: string;
  interface: BIOSInterface;
  adminPassword: boolean | null;
  powerOnPassword: boolean | null;
  state: BIOSState;
  policy: BIOSPolicyMode;
  lastAction: BIOSActionName | "";
  lastActionState: BIOSActionState | "";
};

export type BIOSSetting = { name: string; value: string; options?: string[]; readOnly?: boolean };

export type BIOSReport = {
  collectedAt: string;
  vendor: string;
  interface: BIOSInterface;
  adminPassword?: boolean;
  powerOnPassword?: boolean;
  passwordMinLength?: number;
  passwordMaxLength?: number;
  canSetFirst: boolean;
  settings: BIOSSetting[];
  pendingReboot?: boolean;
  errors?: string[];
};

export type BIOSPolicy = {
  groupId: number;
  groupName: string;
  mode: BIOSPolicyMode;
  hasSharedPassword: boolean;
  sharedVersion: number;
  rotateDays: number;
  settingsRepair: boolean;
  settingRules: number;
  updatedAt: string;
  updatedBy: string;
  devices: number;
};

export type BIOSVendor = "dell" | "hp" | "lenovo";
export type BIOSSettingRule = { vendor: BIOSVendor; name: string; value: string };
export type BIOSSettingStatus = "ok" | "differs" | "missing" | "readonly" | "invalid";
export type BIOSSettingState = { name: string; want: string; have: string; status: BIOSSettingStatus; options?: string[] };
export type BIOSSettingValue = { name: string; value: string };
export type BIOSSettingResult = { name: string; ok: boolean; code?: string; message?: string };

export type BIOSDeviceSettings = {
  deviceId: string;
  hostname: string;
  vendor: string;
  state: "ok" | "differs" | "none";
  differs: number;
  problems: number;
  locked: boolean;
  passwordKnown: boolean;
  settings: BIOSSettingState[];
};

export type BIOSSettingsView = {
  groupId: number;
  groupName: string;
  settingsRepair: boolean;
  rules: BIOSSettingRule[];
  devices: BIOSDeviceSettings[];
  known: Partial<Record<BIOSVendor, { name: string; options?: string[] }[]>>;
};

export type BIOSPassword = {
  id: number;
  deviceId: string | null;
  hostname: string;
  serial: string;
  groupName: string;
  source: "unique" | "shared" | "entered";
  sharedVersion: number;
  state: "pending" | "active" | "retired" | "failed";
  createdAt: string;
  activatedAt: string | null;
  retiredAt: string | null;
  revealedAt: string | null;
  revealedBy: string;
};

export type BIOSAction = {
  id: number;
  deviceId: string;
  action: BIOSActionName;
  trigger: "manual" | "policy";
  state: BIOSActionState;
  code: string;
  message: string;
  requestedBy: string;
  settings: BIOSSettingValue[];
  results: BIOSSettingResult[];
  createdAt: string;
  finishedAt: string | null;
};

export type DeviceBIOS = {
  reported: boolean;
  collectedAt: string | null;
  receivedAt: string | null;
  report: BIOSReport | null;
  policy: BIOSPolicy;
  hasActivePassword: boolean;
  canPasswords: boolean;
  passwords: BIOSPassword[];
  actions: BIOSAction[];
  settings: BIOSSettingState[];
};

export type McpConsent = {
  clientName: string;
  redirectHost: string;
  redirectUri: string;
  requested: McpLevel;
  maxLevel: McpLevel;
};

// ---- Windows Server ----

export type ServerFeatureType = "role" | "role-service" | "feature";
export type ServerFeatureState = "installed" | "available" | "removed" | "install-pending" | "uninstall-pending";

export type ServerFeature = {
  name: string;
  displayName: string;
  type: ServerFeatureType;
  parent?: string;
  depth: number;
  state: ServerFeatureState;
};

export type PendingReason = "cbs" | "windows-update" | "file-rename" | "computer-rename";

export type ServerReport = {
  collectedAt: string;
  features: ServerFeature[];
  pendingReboot: boolean;
  pendingReasons?: PendingReason[];
  services: { name: string; displayName?: string; state: string; startType?: string }[];
  errors?: string[];
};

export type WatchedService = {
  name: string;
  restart: boolean;
  displayName: string;
  state: "" | "running" | "stopped" | "failed" | "restart_failed" | "missing" | "starting" | "stopping" | "paused";
  lastEvent: string;
  lastMessage: string;
  changedAt: string | null;
};

export type ServerActionName = "features.install" | "features.remove";

export type ServerAction = {
  id: number;
  deviceId: string;
  action: ServerActionName;
  names: string[];
  managementTools: boolean;
  restart: boolean;
  state: "queued" | "running" | "completed" | "failed";
  message: string;
  restartNeeded: boolean;
  requestedBy: string;
  createdAt: string;
  finishedAt: string | null;
};

export type DeviceServer = {
  reported: boolean;
  collectedAt: string | null;
  receivedAt: string | null;
  report: ServerReport | null;
  watched: WatchedService[];
  actions: ServerAction[];
};

export type ServerFilter = "" | "reboot" | "services" | "unreported";

export type ServerRow = {
  deviceId: string;
  hostname: string;
  groupId: number;
  groupName: string;
  osName: string;
  osVersion: string;
  osBuild: string;
  domain: string;
  lastSeenAt: string | null;
  bootTime: string | null;
  collectedAt: string | null;
  roles: string[];
  features: number;
  pendingReboot: boolean;
  watched: number;
  servicesDown: number;
};

// ---- browser module ----

export type ManagedBrowser = "edge" | "chrome";
export type BrowserPolicyType = "bool" | "int" | "enum" | "string" | "list" | "json";
export type BrowserPolicyLevel = "mandatory" | "recommended";

export type CatalogPolicy = {
  name: string;
  category: string;
  type: BrowserPolicyType;
  caption: string;
  options?: { value: number | string; label: string }[];
  min?: number;
  max?: number;
  recommended?: boolean;
  since?: string;
  deprecated?: boolean;
  domainOnly?: boolean;
  example?: unknown;
  explain?: string;
};

export type BrowserCatalog = {
  browser: ManagedBrowser;
  version: string;
  categories: { id: string; parent?: string; name: string }[];
  policies: CatalogPolicy[];
};

export type BrowserPolicyValue = { value: unknown; level: BrowserPolicyLevel };

export type BrowserProfile = {
  id: number;
  name: string;
  description: string;
  browser: ManagedBrowser;
  policies: Record<string, BrowserPolicyValue>;
  enabled: boolean;
  groupIds: number[];
  priority: number;
  revision: number;
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
  devices: number;
  applied: number;
  failed: number;
  repaired: number;
};

export type BrowserProfileList = { items: BrowserProfile[]; versions: Record<ManagedBrowser, string> };

export type DeviceBrowserState = {
  deviceId: string;
  hostname: string;
  platform: string;
  groupId: number;
  domainJoined: boolean;
  online: boolean;
  profileId: number;
  profileName: string;
  browser: ManagedBrowser;
  currentRevision: number;
  revision: number;
  state: ConfigState;
  message: string;
  /** Stable code next to message, e.g. paused_intune:browsers. */
  code?: string;
  repairedTotal: number;
  repairedAt: string | null;
  appliedAt: string | null;
  reportedAt: string | null;
};

export type BrowserProfileView = { profile: BrowserProfile; devices: DeviceBrowserState[] };

// ---- Microsoft Intune (module "intune", docs/intune-contract.md) ----

export type IntuneAuthMethod = "secret" | "certificate";

export type IntuneSettings = {
  enabled: boolean;
  tenantId: string;
  clientId: string;
  authMethod: IntuneAuthMethod;
  clientSecretSet: boolean;
  certificateSet: boolean;
  /** SHA-1 hex of the certificate, as Entra shows it. */
  certificateThumbprint: string;
  certificateNotAfter: string | null;
  /** The public certificate (PEM), to download the .cer again. Empty without one. */
  certificatePem: string;
  /** 5..1440 */
  syncIntervalMinutes: number;
  lastSync: string | null;
  lastSyncError: string;
  deviceCount: number;
  matchedCount: number;
  intuneOnlyCount: number;
  autopilotOnlyCount: number;
  /** Part 2: register devices in Autopilot. While false every Autopilot write answers 409 autopilot_disabled. */
  autopilotRegistration: boolean;
  /** Part 3: enroll devices from FleetWarden. Off: the enroll routes answer 409 enrollment_disabled. */
  enrollment?: boolean;
  /** Part 3: Intune remote actions. Off: 409 actions_disabled. */
  actions?: boolean;
  /** Part 3: who enforces each policy area. */
  ownership?: IntuneOwnership;
};

/** Part 3: the policy areas FleetWarden and Intune can both manage. */
export const intuneAreas = ["windowsUpdate", "bitlocker", "defender", "firewall", "configurations", "browsers"] as const;
export type IntuneArea = (typeof intuneAreas)[number];
/** report: change nothing, only show conflicts; fleetwarden: FleetWarden enforces; intune: the agent pauses the area on MDM-enrolled devices. */
export type IntuneOwner = "report" | "fleetwarden" | "intune";
export type IntuneOwnership = Record<IntuneArea, IntuneOwner>;

/** PUT body: write-only fields are sent only when filled in (empty keeps the stored value). */
export type IntuneSettingsUpdate = Pick<IntuneSettings, "enabled" | "tenantId" | "clientId" | "authMethod" | "syncIntervalMinutes"> & {
  autopilotRegistration?: boolean;
  enrollment?: boolean;
  actions?: boolean;
  ownership?: IntuneOwnership;
  clientSecret?: string;
  certificatePem?: string;
  privateKeyPem?: string;
};

export type IntuneGeneratedCertificate = { certificatePem: string; thumbprint: string; notAfter: string };

export type IntuneFeature = "import" | "autopilot-read" | "autopilot-register" | "actions";

export type IntunePermissionCheck = {
  key: string;
  /** null: cannot be checked without writing. */
  granted: boolean | null;
  feature: IntuneFeature | string;
};

export type IntuneTestResult = { ok: boolean; error: string; permissions: IntunePermissionCheck[] };

export type IntuneFilter = "all" | "matched" | "intune-only" | "autopilot-only";

export type IntuneDevice = {
  id: number;
  serial: string;
  intuneId: string;
  autopilotId: string;
  azureAdDeviceId: string;
  deviceName: string;
  manufacturer: string;
  model: string;
  osVersion: string;
  /** compliant | noncompliant | inGracePeriod | unknown | ... */
  complianceState: string;
  managementAgent: string;
  userPrincipalName: string;
  lastSyncDateTime: string | null;
  enrolledDateTime: string | null;
  groupTag: string;
  /** The user assigned in Autopilot (UPN), empty without one. */
  assignedUser?: string;
  enrollmentState: string;
  fleetDeviceId: string;
};

export type DeviceIntuneSummary = {
  enrolled: boolean;
  complianceState: string;
  lastSync: string | null;
  autopilot: boolean;
  groupTag: string;
  /** Part 3: the agent reports an MDM enrollment (may be ahead of the Intune sync). */
  mdmEnrolled?: boolean;
};

export type AutopilotImportStatus = "pending" | "complete" | "error";

/** One upload of a hardware hash to Autopilot (importedWindowsAutopilotDeviceIdentity). */
export type AutopilotImport = {
  id: number;
  deviceId: string;
  serial: string;
  groupTag: string;
  assignedUser: string;
  status: AutopilotImportStatus;
  /** Graph's message, may be empty. */
  error: string;
  /** ZtdDeviceAssignedToOtherTenant | ZtdDeviceAlreadyAssigned | ZtdDeviceDuplicated | ZtdDeviceNotFound | timeout | ... */
  errorCode: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};

export type AutopilotSkipReason = "no_hash" | "already_registered" | "not_windows" | "out_of_scope";
export type AutopilotRegisterResult = { imports: AutopilotImport[]; skipped: { deviceId: string; reason: AutopilotSkipReason | string }[] };
export type AutopilotGroupRule = { groupId: number; groupTag: string; autoRegister: boolean };

/** GET /devices/{id}/intune since part 2: always 200; the Intune fields are only meaningful while inIntune. */
export type DeviceIntuneInfo = Partial<IntuneDevice> & {
  inIntune: boolean;
  hashPresent: boolean;
  hashCollectedAt: string | null;
  /** Why the agent could not read the hash, in plain words. */
  hashError: string;
  entraDeviceId: string;
  lastImport: AutopilotImport | null;
  /** Part 3: what the agent reports about MDM enrollment. */
  mdm?: DeviceMdmState | null;
  /** Part 3: policy areas FleetWarden enforces while the device also reports MDM policies. */
  conflicts?: { area: IntuneArea | string; owner: IntuneOwner | string }[];
};

// ---- Part 3: enrollment, remote actions and policy ownership ----

export type DeviceMdmState = { enrolled: boolean; provider: string; upn: string; enrolledAt: string | null; policyAreas: string[]; /** When the agent last reported it. */ reportedAt?: string | null; /** Intune lists the PC as a managed device; false: the reported enrollment is not trusted (nothing is paused). */ inIntune?: boolean };

export type IntuneEnrollMethod = "mdm" | "autopilot-reset" | "reinstall";
export type IntuneEnrollStatus = "queued" | "running" | "enrolled" | "error";
export type IntuneEnrollStep = "policy-set" | "enrolling" | "enrolled" | "wiping" | "reinstalling";
export type IntuneEnrollJob = {
  id: number;
  deviceId: string;
  /** Not in the contract; shown when the server sends it. */
  hostname?: string;
  method: IntuneEnrollMethod;
  status: IntuneEnrollStatus;
  step: IntuneEnrollStep | "";
  /** The agent's or server's message. */
  error: string;
  /** Stable code next to error (see docs/intune-contract.md); "" for older jobs. */
  errorCode?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};
export type IntuneEnrollSkipReason = "not_windows" | "already_enrolled" | "not_entra_joined" | "not_in_autopilot" | "offline" | "out_of_scope" | "identifier_conflict" | "job_running";
export type IntuneEnrollResult = { jobs: IntuneEnrollJob[]; skipped: { deviceId: string; reason: IntuneEnrollSkipReason | string }[] };
export type IntuneAction = "sync" | "reboot" | "autopilotReset" | "retire" | "wipe";
export type IntuneConflict = { deviceId: string; hostname: string; area: IntuneArea | string; owner: IntuneOwner | string };

/** POSTs JSON and returns the response as a file (for CSV exports). */
async function postDownload(path: string, body: unknown): Promise<{ blob: Blob; filename: string }> {
  const res = await fetch(`/api/v1${path}`, {
    method: "POST",
    headers: { "X-Requested-With": "fleetwarden", "Content-Type": "application/json" },
    body: JSON.stringify(body),
    credentials: "same-origin",
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new ApiError(res.status, data.error ?? `http_${res.status}`, data.detail ?? (res.status === 502 ? data.message : undefined));
  }
  const name = /filename="?([^";]+)"?/.exec(res.headers.get("Content-Disposition") ?? "")?.[1];
  return { blob: await res.blob(), filename: name || "autopilot.csv" };
}

export const intuneApi = {
  settings: () => get<IntuneSettings>("/intune/settings"),
  saveSettings: (body: IntuneSettingsUpdate) => put<IntuneSettings>("/intune/settings", body),
  generateCertificate: () => post<IntuneGeneratedCertificate>("/intune/settings/generate-certificate"),
  test: () => post<IntuneTestResult>("/intune/test"),
  sync: () => post<void>("/intune/sync"),
  devices: (filter: IntuneFilter, q: string, page: { limit: number; offset: number }, signal?: AbortSignal) =>
    get<{ devices: IntuneDevice[]; total: number }>(`/intune/devices?${new URLSearchParams({ filter, q, limit: String(page.limit), offset: String(page.offset) })}`, signal),
  device: (deviceId: string) => get<DeviceIntuneInfo>(`/devices/${encodeURIComponent(deviceId)}/intune`),
  // Part 2: Autopilot registration
  register: (body: { deviceIds: string[]; groupTag: string; assignedUser: string }) => post<AutopilotRegisterResult>("/intune/autopilot/register", body),
  imports: (q: { deviceId?: string; status?: string; limit?: number; offset?: number }, signal?: AbortSignal) => {
    const p = new URLSearchParams();
    Object.entries(q).forEach(([k, v]) => v !== undefined && v !== "" && p.set(k, String(v)));
    return get<{ imports: AutopilotImport[]; total: number }>(`/intune/autopilot/imports?${p}`, signal);
  },
  /** assignedUser is left out when unchanged, so Autopilot keeps the user it has. */
  updateAutopilot: (autopilotId: string, body: { groupTag: string; assignedUser?: string }) => post<void>(`/intune/autopilot/${encodeURIComponent(autopilotId)}/properties`, body),
  /** Asks the agent to read the hardware hash now: 202, or 409 device_offline | not_windows | autopilot_disabled. */
  collectHash: (deviceId: string) => post<void>(`/devices/${encodeURIComponent(deviceId)}/intune/autopilot-hash`),
  removeAutopilot: (autopilotId: string) => del<void>(`/intune/autopilot/${encodeURIComponent(autopilotId)}`),
  exportCsv: (body: { deviceIds: string[]; groupTag: string }) => postDownload("/intune/autopilot/export", body),
  groupRules: () => get<{ rules: AutopilotGroupRule[] }>("/intune/autopilot/group-rules"),
  saveGroupRules: (rules: AutopilotGroupRule[]) => put<{ rules: AutopilotGroupRule[] }>("/intune/autopilot/group-rules", { rules }),
  // Part 3: enrollment, remote actions, conflicts
  /** 202; confirm is "<hostname>" (one device) or "<n> devices" for autopilot-reset. profileId: reinstall only, a profile with
   * autopilotHandover (without it the only such profile; 400 profile_required / invalid_profile). */
  enroll: (body: { deviceIds: string[]; method: IntuneEnrollMethod; confirm?: string; profileId?: number }) => post<IntuneEnrollResult>("/intune/enroll", body),
  enrollJobs: (q: { deviceId?: string; status?: string; limit?: number; offset?: number }, signal?: AbortSignal) => {
    const p = new URLSearchParams();
    Object.entries(q).forEach(([k, v]) => v !== undefined && v !== "" && p.set(k, String(v)));
    return get<{ jobs: IntuneEnrollJob[]; total: number }>(`/intune/enroll/jobs?${p}`, signal);
  },
  /** 204 */
  action: (deviceId: string, body: { action: IntuneAction; confirm?: string }) => post<void>(`/devices/${encodeURIComponent(deviceId)}/intune/actions`, body),
  conflicts: (q: { limit?: number; offset?: number; deviceId?: string }, signal?: AbortSignal) => {
    const p = new URLSearchParams();
    Object.entries(q).forEach(([k, v]) => v !== undefined && v !== "" && p.set(k, String(v)));
    return get<{ conflicts: IntuneConflict[]; total: number }>(`/intune/conflicts?${p}`, signal);
  },
};
