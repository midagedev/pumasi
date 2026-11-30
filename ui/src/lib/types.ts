// The controller's JSON, as far as the Overview reads it. Fields the
// controller may leave out are optional; see internal/controller/state.go.

export interface Host {
  name: string;
  kind: string;
  os: string;
  cpus: number;
  memBytes: number;
  budgetCpus?: number;
  budgetMem?: number;
  usedCpus?: number;
  usedMem?: number;
  freeCpus?: number;
  freeMem?: number;
  otherCpus?: number;
  otherMem?: number;
  keepMem?: number;
  cpuShare?: number;
  cpuPressure?: number;
  memPressure?: number;
  ioPressure?: number;
  runners: number;
  reachable: boolean;
  closed?: string;
  diskFreePct?: number | null;
  seenSeconds?: number | null;
  lastDrop?: string;
  agent?: string;
  rttMs?: number;
  diskPath?: string;
}

export interface Runner {
  name: string;
  class: string;
  host: string;
  state: string;
  job?: string;
  ageSeconds?: number;
  cpuNow?: number;
  memBytes?: number;
  estCpus?: number;
  estMem?: number;
  heldCpus?: number;
  heldMem?: number;
  ahead?: string;
  givesWay?: boolean;
  estRuns?: number;
  watched?: boolean;
  memLimit?: number;
  slot?: string;
}

export interface Expect {
  inSeconds: number;
  host?: string;
  after?: string;
  afterRunner?: string;
  afterWith?: number;
}

export interface WaitingJob {
  id: string;
  class: string;
  repo?: string;
  workflow?: string;
  job: string;
  runId?: number;
  waitedSeconds: number;
  reason?: string;
  position?: number;
  level?: string;
  expedited?: boolean;
  expect?: Expect;
  githubJobId?: number;
  ranked?: string;
}

export interface Waiting {
  class: string;
  jobs: number;
  reason?: string;
  order?: number;
  priority?: string;
  oldestSeconds?: number;
}

export interface Incident {
  key: string;
  kind: string;
  subject?: string;
  openedAt: string;
  resolvedAt?: string;
  detail: string;
  action?: string;
}

export interface Overflow {
  class: string;
  take: number;
  held: number;
  after?: string;
}

export interface Size {
  repo: string;
  workflow: string;
  job: string;
  platform?: string;
  estCpus: number;
  estMem: number;
  lastCpus?: number;
  lastMem?: number;
  topCpus?: number;
  topMem?: number;
  runs: number;
  over?: number;
}

export interface ClassInfo {
  name: string;
  labels?: string[];
  os?: string;
  driver?: string;
  hosts?: string[];
  overflow?: boolean;
  after?: string;
  cpus?: number;
  memory?: number;
  docker?: string;
  limitMem?: number;
  reserve?: number;
  maxDurationSeconds?: number;
}

export interface TakenBack {
  class: string;
  job: string;
  leftAt?: string;
}

/** A job GitHub holds for an overflow class's labels that no runner has
 * taken (pumasi does not hold it: no id, reason, place or expected start). */
export interface UntakenJob {
  class: string;
  classes?: string[];
  labels?: string[];
  repo?: string;
  workflow?: string;
  job?: string;
  runId?: number;
  githubJobId?: number;
  waitedSeconds?: number;
}

export interface Mode {
  name: string;
  until?: string | null;
  by?: string;
}

export interface State {
  controller: boolean;
  incidents: Incident[];
  recentIncidents?: Incident[];
  overflow?: Overflow[];
  warnings?: string[];
  hosts: Host[];
  runners: Runner[];
  waiting?: Waiting[];
  waitingJobs?: WaitingJob[];
  mode?: Mode;
  takenBack?: TakenBack[];
  /** absent on a controller older than the field; [] when none */
  untaken?: UntakenJob[];
  /** when GitHub last answered in full; absent when never asked */
  untakenAt?: string;
  /** why the answer is not fresh, or what it leaves out */
  untakenNote?: string;
  sizes?: Size[];
  classes?: ClassInfo[];
  url?: string;
  demo?: boolean;
  api?: string[];
  limits?: Limits;
}

export interface Limits {
  psiCpu: number;
  psiMemory: number;
  psiIo: number;
  diskMinFree: number;
  waitAlertSeconds: number;
}

export interface FinishedJob {
  runner: string;
  class: string;
  host: string;
  job: string;
  repo?: string;
  runId?: number;
  state: string;
  result: string;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  waitSec: number;
  runSec: number;
  memPeak?: number;
  memWorkPeak?: number;
  estMem?: number;
  oomKills?: number;
  cpuSec?: number;
  exitCode?: number | null;
}

export interface Series {
  t: number[];
  hostCpus: Record<string, number[]>;
  waiting: number[];
  waitMedianSec?: number[];
}

export interface Finding {
  level: "problem" | "wait" | "note";
  kind: string;
  subject?: string;
  class?: string;
  host?: string;
  runner?: string;
  job?: string;
  text: string;
  next?: Step[];
}

/** Step: a finding's next step: a command to run, or a config key to set, where and why. */
export interface Step {
  run?: string;
  config?: string;
  where?: string;
  why?: string;
}

export interface StationJob {
  id?: number;
  name: string;
  status: string;
  conclusion?: string;
  runner?: string;
  pumasi: boolean;
  host?: string;
  queued?: string;
  started?: string;
  completed?: string;
  url?: string;
}

export interface Station {
  id: string;
  name: string;
  needs?: string[];
  depth: number;
  status: string;
  jobs: StationJob[];
}

export interface Line {
  repo: string;
  runId: number;
  attempt?: number;
  workflow: string;
  path?: string;
  branch?: string;
  sha?: string;
  url?: string;
  status: string;
  conclusion?: string;
  edges: "workflow" | "learned" | "none";
  edgesNote?: string;
  stations: Station[];
  waiting: number;
  error?: string;
}

export interface LinesView {
  at: string;
  lines: Line[];
  note?: string;
}
