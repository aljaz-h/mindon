export type Role = "admin" | "editor" | "viewer";

export interface User {
  id: number;
  email: string;
  name: string;
  role: Role;
  createdAt: number;
}

export interface Me {
  user: User;
  csrf: string;
  demo: boolean;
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
}

export interface Overview {
  systems: SystemView[];
  events: MindonEvent[];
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
