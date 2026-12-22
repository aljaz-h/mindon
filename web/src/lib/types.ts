export type Role = "admin" | "editor" | "viewer";

export interface User {
  id: number;
  username: string;
  /** Optional; empty when the account has none. */
  email: string;
  name: string;
  role: Role;
  createdAt: number;
  totpEnabled: boolean;
  sso: boolean;
  hasPassword: boolean;
  lastLoginAt: number;
  /** Set on a password someone else chose: the app asks for a new one before anything else. */
  mustChangePassword: boolean;
}

export interface Me {
  user: User;
  csrf: string;
  demo: boolean;
  version?: string;
}

export interface SetupStatus {
  needsSetup: boolean;
  demo: boolean;
  /** A fresh hub prints a one-time code in its log that creating the admin needs. */
  setupCodeRequired?: boolean;
  sso?: { name: string; passwordHidden: boolean };
}

export interface ApiKey {
  id: number;
  userId: number;
  userEmail?: string;
  name: string;
  prefix: string;
  role: Role;
  createdAt: number;
  lastUsedAt: number;
  expiresAt: number;
}

export interface BackupRun {
  id: number;
  startedAt: number;
  finishedAt: number;
  target: "folder" | "s3";
  name: string;
  size: number;
  ok: boolean;
  error: string;
}

export interface BackupSettings {
  enabled: boolean;
  everyHours: number;
  keep: number;
  target: "folder" | "s3";
  folder: string;
  s3: { endpoint: string; region: string; bucket: string; prefix: string; accessKey: string; secretKey?: string; pathStyle: boolean };
  secretSet?: boolean;
}

export interface UpdateInfo {
  current: string;
  latest?: { version: string; url: string; published: number };
  newer: boolean;
  checkedAt: number;
  enabled: boolean;
}

export interface DiskUsage {
  device: string;
  mount: string;
  fsType: string;
  total: number;
  used: number;
}

export interface HostMetrics {
  cpu: number;
  memUsed: number;
  memTotal: number;
  memCache?: number;
  docker?: DockerDisk;
  gpus?: Gpu[];
  diskHealth?: DiskHealth[];
  swapUsed: number;
  swapTotal: number;
  diskRead: number;
  diskWrite: number;
  netRx: number;
  netTx: number;
  tempMax?: number | null;
  load1: number;
  load5: number;
  load15: number;
  uptime: number;
  disks: DiskUsage[] | null;
}

/** An NVIDIA card; values it doesn't report are missing. */
export interface Gpu {
  index: number;
  name: string;
  util?: number;
  memUsed: number;
  memTotal: number;
  temp?: number;
  power?: number;
}

/** A drive's own health report (SMART). */
export interface DiskHealth {
  name: string;
  type: "sata" | "nvme";
  model?: string;
  serial?: string;
  status: "ok" | "warn" | "failing" | "unknown";
  reasons?: string[];
  asleep?: boolean;
  temp?: number;
  wear?: number;
  powerOnHours?: number;
  written?: number;
  errors?: number;
  error?: string;
  at?: number;
}

export type SystemStatus = "pending" | "online" | "offline";

export interface ContainerCounts {
  total: number;
  running: number;
  stopped: number;
  restarting: number;
  unhealthy: number;
}

export interface System {
  id: string;
  name: string;
  tags: string;
  isLocal: boolean;
  hostname: string;
  os: string;
  kernel: string;
  arch: string;
  cpuModel: string;
  cores: number;
  ramBytes: number;
  ip: string;
  agentVersion: string;
  hasDocker: boolean;
  bootTime: number;
  status: SystemStatus;
  lastSeenAt: number;
  createdAt: number;
  actionsEnabled: boolean;
  logStorage: boolean;
  agentFeatures: string[] | null;
  dockerVersion?: string;
  paused?: boolean;
}

export interface SystemView extends System {
  hostTs: number;
  host: HostMetrics | null;
  containers: ContainerCounts;
}

export interface LiveContainer {
  id: number;
  dockerId: string;
  name: string;
  image: string;
  state: string;
  status: string;
  health?: string;
  restartCount: number;
  created: number;
  startedAt: number;
  labels?: Record<string, string> | null;
  ports?: string[] | null;
  /** The reference the container was created with (agents 0.6+). */
  imageRef?: string;
  imageId?: string;
  /** Registry digests of the local image, like nginx@sha256:…. */
  repoDigests?: string[] | null;
  imageVersion?: string;
  cpu: number;
  mem: number;
  memLimit: number;
  netRx: number;
  netTx: number;
  blkRead: number;
  blkWrite: number;
}

export interface ContainerRow extends LiveContainer {
  systemId: string;
  systemName: string;
  /** When the server last sent its containers (unix ms); 0 if not yet. */
  updatedAt?: number;
}

export type Severity = "info" | "ok" | "warn" | "bad";

export interface MindonEvent {
  id: number;
  ts: number;
  systemId?: string;
  containerId?: number;
  source: string;
  kind: string;
  severity: Severity;
  text: string;
  ref?: string;
}

export interface Overview {
  systems: SystemView[];
  events: MindonEvent[];
  incidents: IncidentRow[];
  totals: {
    servers: number;
    online: number;
    pending: number;
    containers: ContainerCounts;
  };
}

export interface SystemDetail extends SystemView {
  disks: DiskUsage[];
  containerList: LiveContainer[];
  events: MindonEvent[];
  agentConnected: boolean;
  logOverrides: Record<string, "on" | "off">;
}

export interface HostSeries {
  ts: number[];
  cpu: number[];
  memUsed: number[];
  memTotal: number[];
  diskRead: number[];
  diskWrite: number[];
  netRx: number[];
  netTx: number[];
  temp: (number | null)[];
  diskUsed: number[];
  diskTotal: number[];
  /** Page cache and buffers; zeros from agents older than 0.8. */
  memCache?: number[];
}

/** A Docker container that had a container's name. */
export interface ContainerInstance {
  dockerId: string;
  image: string;
  state: string;
  created: number; // unix seconds
  firstSeen: number; // unix ms
  lastSeen: number; // unix ms
  current: boolean;
}

/** One container's history. */
export interface ContainerSeries {
  ts: number[];
  cpu: number[];
  mem: number[];
  memLimit: number[];
  netRx: number[];
  netTx: number[];
  blkRead: number[];
  blkWrite: number[];
}

/** Every container of a server on one time axis (null = no sample). */
export interface SystemContainerSeries {
  ts: number[];
  containers: { id: number; name: string; cpu: (number | null)[]; mem: (number | null)[]; net?: (number | null)[] }[];
}

/** Detail series keyed like "cpu|user", "core|0", "disk|sda|util", "fs|/|used", "net|eth0|rx", "gpu|0|util". */
export interface DetailSeries {
  ts: number[];
  series: Record<string, (number | null)[]>;
}

export type DetailGroup = "cpu" | "disk" | "fs" | "net" | "gpu";

/** Docker's own disk use, from `docker system df`. */
export interface DockerDisk {
  images: number;
  imagesReclaimable: number;
  containers: number;
  buildCache: number;
  buildCacheReclaimable: number;
  at: number;
}

export type RangeName = "1h" | "12h" | "24h" | "7d" | "30d";

export interface Enrollment {
  systemId: string;
  token: string;
  tokenRedacted: string;
  expiresAt: number;
  hubUrl: string;
  insecure: boolean;
  snippets: { compose: string; oneliner: string; systemd: string };
}

export interface ContainerDetail extends LiveContainer {
  systemId: string;
  systemName: string;
  logStorage: "inherit" | "on" | "off";
  storesLogs: boolean;
  actionsEnabled: boolean;
  agentActions: boolean;
  agentOnline: boolean;
  lastAlert: MindonEvent | null;
}

export type ContainerAction = "start" | "stop" | "restart" | "remove" | "pull_recreate";

export interface ActionResult {
  ok: boolean;
  message?: string;
  error?: string;
  newDockerId?: string;
}

export interface StoredLine {
  containerId: number;
  ts: number;
  s: "out" | "err";
  l?: "error" | "warn" | "info" | "debug" | "";
  m: string;
}

export interface LogSearchResult {
  lines: StoredLine[];
  more: boolean;
  partial: boolean;
  tookMs: number;
}

export interface LogSettings {
  retentionDays: number;
  dailyCapMB: number;
  days: { day: string; bytes: number; capped: boolean }[] | null;
  following: number;
}

export interface LogAlert {
  id: number;
  name: string;
  systemId: string;
  containerName: string;
  pattern: string;
  threshold: number;
  windowSec: number;
  cooldownSec: number;
  enabled: boolean;
  lastFiredAt: number;
  createdAt: number;
}

export interface AuditEntry {
  id: number;
  ts: number;
  userEmail: string;
  ip: string;
  action: string;
  target: string;
  detail: string;
  ok: boolean;
}

// Uptime monitors (Phase 3).

export type MonitorType = "http" | "tcp" | "ping" | "dns" | "ssl" | "domain" | "push" | "docker";
export type MonitorStatus = "pending" | "up" | "down" | "maintenance" | "paused";

export interface MonitorConfig {
  url?: string;
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  authType?: "" | "none" | "basic" | "bearer";
  authUser?: string;
  authPass?: string;
  authToken?: string;
  acceptedCodes?: string;
  keyword?: string;
  keywordInvert?: boolean;
  jsonPath?: string;
  jsonExpected?: string;
  ignoreTls?: boolean;
  noRedirects?: boolean;
  host?: string;
  port?: number;
  recordType?: string;
  resolver?: string;
  expected?: string;
  expiryDays?: number;
  requireHealthy?: boolean;
}

export interface CheckRecord {
  ts: number;
  ok: boolean;
  latencyMs: number | null;
  msg: string;
}

export interface Monitor {
  id: number;
  name: string;
  type: MonitorType;
  config: MonitorConfig | null;
  intervalSec: number;
  retryIntervalSec: number;
  retries: number;
  timeoutSec: number;
  enabled: boolean;
  group: string;
  tags: string[];
  systemId: string;
  containerName: string;
  channels: number[];
  status: MonitorStatus;
  failCount: number;
  lastCheckAt: number;
  lastChangeAt: number;
  lastLatencyMs: number | null;
  lastMsg: string;
  certExpiresAt: number;
  createdAt: number;
  // From the API's view.
  target?: string;
  uptime24h?: number | null;
  uptime30d?: number | null;
  latency24h?: number | null;
  recent?: CheckRecord[] | null;
  pushUrl?: string;
}

export interface MonitorDetail {
  monitor: Monitor;
  notifications: SentNotification[];
  events: MindonEvent[];
}

export interface LatencyPoint {
  ts: number;
  avg: number | null;
  max: number | null;
  up: number;
  down: number;
}

export interface Suggestion {
  key: string;
  name: string;
  type: MonitorType;
  config: MonitorConfig;
  systemId: string;
  systemName: string;
  containerName: string;
  reason: string;
}

export type ChannelType = "discord" | "telegram" | "ntfy" | "gotify" | "slack" | "email" | "webhook" | "push" | "shoutrrr";

export interface PushDevice {
  id: number;
  name: string;
  createdAt: number;
  lastSentAt: number;
}

export interface PushStatus {
  publicKey: string;
  devices: PushDevice[];
  /** An enabled push channel exists. */
  channel: boolean;
}

export interface ChannelConfig {
  webhookUrl?: string;
  username?: string;
  botToken?: string;
  chatId?: string;
  apiUrl?: string;
  serverUrl?: string;
  topic?: string;
  token?: string;
  priority?: number;
  host?: string;
  port?: number;
  password?: string;
  from?: string;
  to?: string;
  security?: string;
  url?: string;
  method?: string;
  headers?: Record<string, string>;
  bodyTemplate?: string;
  contentType?: string;
}

export interface Channel {
  id: number;
  name: string;
  type: ChannelType;
  enabled: boolean;
  isDefault: boolean;
  createdAt: number;
  config?: ChannelConfig;
  error?: string;
}

export interface SentNotification {
  id: number;
  ts: number;
  channelId: number;
  channel: string;
  monitorId: number;
  incidentId?: number;
  kind: string;
  title: string;
  ok: boolean;
  error: string;
}

export interface MaintenanceWindow {
  id: number;
  name: string;
  startsAt: number;
  endsAt: number;
  recurrence: "none" | "daily" | "weekly";
  monitors: number[];
  createdAt: number;
}

export interface StatusPage {
  id: number;
  slug: string;
  title: string;
  description: string;
  theme: "auto" | "light" | "dark";
  customDomain: string;
  published: boolean;
  groups: { name: string; monitors: number[] }[];
  createdAt: number;
}

export interface StatusIncident {
  id: number;
  pageId: number;
  title: string;
  body: string;
  status: "investigating" | "identified" | "monitoring" | "resolved";
  createdAt: number;
  updatedAt: number;
  resolvedAt: number;
}

export interface DayBar {
  day: string;
  up: number;
  down: number;
  maint: number;
  pct: number | null;
}

export interface PublicStatus {
  title: string;
  description: string;
  theme: "auto" | "light" | "dark";
  overall: "operational" | "degraded" | "outage" | "maintenance";
  groups: { name: string; monitors: { id: number; name: string; status: MonitorStatus; uptime90d: number | null; bars: DayBar[] }[] }[];
  incidents: StatusIncident[];
  updatedAt: number;
}

// Phase 4: rules, alerts and incidents.

export type AlertSeverity = "warn" | "bad";
export type IncidentStatus = "open" | "acknowledged" | "resolved";

export interface Incident {
  id: number;
  title: string;
  status: IncidentStatus;
  severity: AlertSeverity;
  startedAt: number;
  updatedAt: number;
  resolvedAt: number;
  ackedBy: string;
  ackedAt: number;
  silencedUntil: number;
  rootMonitorId: number;
  systemId: string;
  containerName: string;
  summary: string;
  likelyCause: string;
  causeDetail: string;
  causeEvidence: string[];
  notifiedSeverity: string;
  lastAlertAt: number;
}

/** An incident in lists and the overview banner. */
export interface IncidentRow extends Incident {
  alerts: number;
  firing: number;
  linked: string;
}

export interface Alert {
  id: number;
  ruleId: number;
  ruleName: string;
  subject: string;
  systemId: string;
  containerName: string;
  monitorId: number;
  severity: AlertSeverity;
  state: "firing" | "resolved";
  startedAt: number;
  resolvedAt: number;
  value: number | null;
  text: string;
  flapping: boolean;
  silenced: boolean;
  incidentId: number;
}

export type TimelineSource = "metrics" | "container" | "logs" | "uptime" | "alert" | "user" | "notify";

export interface IncidentEvent {
  id: number;
  incidentId: number;
  ts: number;
  source: TimelineSource;
  kind: string;
  text: string;
  detail?: string;
  ref?: string;
}

export interface LinkedItem {
  kind: "monitor" | "container" | "host";
  id: string;
  name: string;
  status: "ok" | "warn" | "bad";
  detail: string;
}

export interface IncidentDetail {
  incident: Incident;
  alerts: Alert[];
  events: IncidentEvent[];
  notifications: SentNotification[];
  linked: LinkedItem[];
  memory: { label: string; ts: number[]; values: number[]; peak: number; marker: number } | null;
  statusPages: { id: number; title: string }[];
}

export interface RuleMetric {
  scope: "system" | "container" | "monitor";
  name: string;
  label: string;
  unit: string;
  binary: boolean;
}

export interface AlertRule {
  id: number;
  name: string;
  scope: "system" | "container" | "monitor";
  systemId: string;
  containerName: string;
  monitorId: number;
  metric: string;
  operator: ">" | "<";
  threshold: number;
  forSec: number;
  severity: AlertSeverity;
  enabled: boolean;
  channels: number[];
  builtin?: string;
  createdAt: number;
}

export interface Silence {
  id: number;
  systemId: string;
  containerName: string;
  monitorId: number;
  ruleId: number;
  startsAt: number;
  endsAt: number;
  reason: string;
  createdBy: string;
  createdAt: number;
}

export interface QuietHours {
  enabled: boolean;
  from: string;
  to: string;
  tz: string;
}

// Image updates

export type ImageUpdateState = "update" | "current" | "local" | "pinned" | "ignored" | "unchecked" | "error" | "unknown";

export interface ImageUpdate {
  containerId: number;
  systemId: string;
  name: string;
  state: string;
  image: string;
  ref?: string;
  status: ImageUpdateState;
  localDigest?: string;
  remoteDigest?: string;
  localVersion?: string;
  remoteVersion?: string;
  checkedAt?: number;
  publishedAt?: number;
  error?: string;
}

export interface ImageUpdates {
  running: boolean;
  lastRun: number;
  enabled: boolean;
  items: ImageUpdate[];
}

export interface ImageUpdateSettings {
  enabled: boolean;
  everyHours: number;
  notify: boolean;
  channels: number[];
}

export interface Registry {
  id: number;
  host: string;
  username: string;
  hasSecret: boolean;
  insecure: boolean;
  createdAt: number;
}

// Start page

export interface StartGroup {
  id: number;
  name: string;
  position: number;
}

export interface StartTile {
  id: number;
  groupId: number;
  name: string;
  url: string;
  description: string;
  /** "", "si:<slug>" or "img:<sha256>" */
  icon: string;
  position: number;
  systemId: string;
  containerName: string;
  monitorId: number;
  public: boolean;
  createdAt: number;
}

export interface StartSettings {
  public: boolean;
  domain: string;
  title: string;
}

export interface StartPage {
  settings: StartSettings;
  groups: StartGroup[];
  tiles: StartTile[];
}

export interface TileSuggestion {
  key: string;
  name: string;
  url: string;
  description: string;
  group: string;
  iconHint: string;
  image: string;
  systemId: string;
  systemName: string;
  containerName: string;
  monitorId: number;
  reason: string;
}

export interface PublicTile {
  name: string;
  url: string;
  description: string;
  icon: string;
  groupId: number;
  status: "up" | "down" | "";
}

export interface PublicStart {
  title: string;
  groups: StartGroup[];
  tiles: PublicTile[];
}
