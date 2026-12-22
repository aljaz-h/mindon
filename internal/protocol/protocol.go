// Package protocol defines the messages exchanged between agents and the hub.
//
// Every message is a JSON envelope with a type and a payload, so the encoding
// can move to MessagePack later without changing the message shapes.
package protocol

import (
	"encoding/json"
	"fmt"
	"time"
)

// Version is the envelope version.
const Version = 1

// Message types sent by the agent.
const (
	TypeHello             = "hello"
	TypeMetricsHost       = "metrics.host"
	TypeMetricsContainers = "metrics.containers"
	TypeDockerEvent       = "docker.event"
	TypeLogsChunk         = "logs.chunk"
	TypeActionResult      = "action.result"
	TypeExecOutput        = "exec.output"
	TypeExecExit          = "exec.exit"
)

// Message types sent by the hub.
const (
	TypeWelcome         = "welcome"
	TypeRefused         = "refused"
	TypeLogsSubscribe   = "logs.subscribe"
	TypeLogsUnsubscribe = "logs.unsubscribe"
	TypeActionRun       = "action.run"
	TypeExecStart       = "exec.start"
	TypeExecInput       = "exec.input"
	TypeExecResize      = "exec.resize"
	TypeExecClose       = "exec.close"
	TypeAgentUpdate     = "agent.update"
)

// Features an agent can advertise in Hello.
const (
	FeatureLogs    = "logs"
	FeatureActions = "actions"
	FeatureExec    = "exec"
	// FeatureUpdate: the agent runs as a binary it may replace (agent.update).
	FeatureUpdate = "update"
)

// Envelope wraps every message on the wire.
type Envelope struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	TS      int64           `json:"ts"` // unix milliseconds
	Payload json.RawMessage `json:"payload,omitempty"`
}

// New builds an envelope for a payload, stamped with the current time.
func New(typ string, payload any) (Envelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("encode %s payload: %w", typ, err)
	}
	return Envelope{V: Version, Type: typ, TS: time.Now().UnixMilli(), Payload: raw}, nil
}

// Decode unmarshals the envelope payload into v.
func (e Envelope) Decode(v any) error {
	if err := json.Unmarshal(e.Payload, v); err != nil {
		return fmt.Errorf("decode %s payload: %w", e.Type, err)
	}
	return nil
}

// Hello is the first message an agent sends after connecting.
type Hello struct {
	AgentVersion  string   `json:"agentVersion"`
	ProtocolMajor int      `json:"protocolMajor"`
	Features      []string `json:"features,omitempty"`
	SystemInfo
}

// SystemInfo describes the machine an agent runs on.
type SystemInfo struct {
	Hostname  string `json:"hostname"`
	OS        string `json:"os"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpuModel"`
	Cores     int    `json:"cores"`
	RAMBytes  uint64 `json:"ramBytes"`
	IP        string `json:"ip"`
	BootTime  int64  `json:"bootTime"` // unix seconds
	HasDocker bool   `json:"hasDocker"`
	// DockerVersion is the daemon's version (agents 0.8+).
	DockerVersion string `json:"dockerVersion,omitempty"`
}

// Welcome is the hub's answer to Hello. Key is only set right after
// enrollment: the agent must store it and use it for every later connection.
type Welcome struct {
	SystemID   string `json:"systemId"`
	Key        string `json:"key,omitempty"`
	HubVersion string `json:"hubVersion"`
}

// Refused tells the agent why the hub closed the connection.
type Refused struct {
	Reason string `json:"reason"`
}

// HostMetrics is one sample of host-level metrics.
type HostMetrics struct {
	CPU      float64 `json:"cpu"` // percent, 0-100
	MemUsed  uint64  `json:"memUsed"`
	MemTotal uint64  `json:"memTotal"`
	// MemCache is reclaimable memory in use as page cache and buffers
	// (available minus free): used + cache + free = total. Agents 0.8+.
	MemCache  uint64      `json:"memCache,omitempty"`
	SwapUsed  uint64      `json:"swapUsed"`
	SwapTotal uint64      `json:"swapTotal"`
	DiskRead  float64     `json:"diskRead"`  // bytes/s
	DiskWrite float64     `json:"diskWrite"` // bytes/s
	NetRx     float64     `json:"netRx"`     // bytes/s
	NetTx     float64     `json:"netTx"`     // bytes/s
	TempMax   *float64    `json:"tempMax,omitempty"`
	Load1     float64     `json:"load1"`
	Load5     float64     `json:"load5"`
	Load15    float64     `json:"load15"`
	Uptime    uint64      `json:"uptime"` // seconds
	Disks     []DiskUsage `json:"disks"`
	// Detail holds finer series for the detail charts (agents 0.8+), keyed
	// like "cpu|user", "core|0", "disk|sda|util", "fs|/data|used",
	// "net|eth0|rx", "net|eth0|rxTotal" or "gpu|0|util". Rates are per second, percents
	// 0-100, totals are counters.
	Detail map[string]float64 `json:"detail,omitempty"`
	// Docker is how much disk Docker uses, sent every 15 minutes at most.
	Docker *DockerDisk `json:"docker,omitempty"`
	// GPUs are the NVIDIA cards nvidia-smi lists (agents 0.10+).
	GPUs []GPU `json:"gpus,omitempty"`
	// DiskHealth is what the disks say about themselves (SMART), when the
	// agent was allowed to ask. Read every 30 minutes, sent with every sample.
	DiskHealth []DiskHealth `json:"diskHealth,omitempty"`
}

// GPU is one graphics card. Values the card doesn't report are nil.
type GPU struct {
	Index    int      `json:"index"`
	Name     string   `json:"name"`
	Util     *float64 `json:"util,omitempty"` // percent
	MemUsed  uint64   `json:"memUsed"`
	MemTotal uint64   `json:"memTotal"`
	Temp     *float64 `json:"temp,omitempty"`  // °C
	Power    *float64 `json:"power,omitempty"` // watts
}

// Disk health verdicts.
const (
	DiskOK      = "ok"
	DiskWarn    = "warn"    // wearing out, or has bad sectors
	DiskFailing = "failing" // the drive itself predicts failure
	DiskUnknown = "unknown" // could not be read, see Error
)

// DiskHealth is one drive's health.
type DiskHealth struct {
	Name    string   `json:"name"` // sda, nvme0
	Type    string   `json:"type"` // sata, nvme
	Model   string   `json:"model,omitempty"`
	Serial  string   `json:"serial,omitempty"`
	Status  string   `json:"status"`
	Reasons []string `json:"reasons,omitempty"`
	// Asleep: the disk was in standby and left there; the rest is from the
	// last time it was awake.
	Asleep       bool     `json:"asleep,omitempty"`
	Temp         *float64 `json:"temp,omitempty"` // °C
	Wear         *float64 `json:"wear,omitempty"` // percent of rated life used
	PowerOnHours uint64   `json:"powerOnHours,omitempty"`
	Written      uint64   `json:"written,omitempty"` // bytes
	Errors       uint64   `json:"errors,omitempty"`  // bad sectors or media errors
	Error        string   `json:"error,omitempty"`   // why it could not be read
	At           int64    `json:"at,omitempty"`      // unix ms
}

// DockerDisk is Docker's own disk use and what pruning would free.
type DockerDisk struct {
	Images                int64 `json:"images"`
	ImagesReclaimable     int64 `json:"imagesReclaimable"`
	Containers            int64 `json:"containers"`
	BuildCache            int64 `json:"buildCache"`
	BuildCacheReclaimable int64 `json:"buildCacheReclaimable"`
	At                    int64 `json:"at"` // unix ms
}

// DiskUsage is the usage of one mounted filesystem.
type DiskUsage struct {
	Device string `json:"device"`
	Mount  string `json:"mount"`
	FSType string `json:"fsType"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
}

// ContainerMetrics is one sample of all containers on a host.
type ContainerMetrics struct {
	Containers []ContainerStat `json:"containers"`
}

// ContainerStat is the state and resource use of one container.
type ContainerStat struct {
	DockerID     string            `json:"dockerId"`
	Name         string            `json:"name"`
	Image        string            `json:"image"`
	State        string            `json:"state"`  // running, exited, restarting, paused, created, dead
	Status       string            `json:"status"` // Docker's human status, e.g. "Up 3 days"
	Health       string            `json:"health,omitempty"`
	RestartCount int               `json:"restartCount"`
	Created      int64             `json:"created"`   // unix seconds
	StartedAt    int64             `json:"startedAt"` // unix seconds, 0 if never
	Labels       map[string]string `json:"labels,omitempty"`
	Ports        []string          `json:"ports,omitempty"`
	// ImageRef is the reference the container was created with (nginx:1.27);
	// Image is what Docker lists, which can be a bare image ID.
	ImageRef string `json:"imageRef,omitempty"`
	ImageID  string `json:"imageId,omitempty"`
	// RepoDigests are the registry digests of the local image
	// (nginx@sha256:…), empty for images built locally.
	RepoDigests []string `json:"repoDigests,omitempty"`
	// ImageVersion is the image's org.opencontainers.image.version label.
	ImageVersion string  `json:"imageVersion,omitempty"`
	CPU          float64 `json:"cpu"` // as Docker counts it: 100 = one core; the hub turns it into a share of the server
	Mem          uint64  `json:"mem"`
	MemLimit     uint64  `json:"memLimit"`
	NetRx        float64 `json:"netRx"` // bytes/s
	NetTx        float64 `json:"netTx"`
	BlkRead      float64 `json:"blkRead"` // bytes/s
	BlkWrite     float64 `json:"blkWrite"`
}

// DockerEvent is a container lifecycle event.
type DockerEvent struct {
	DockerID string `json:"dockerId"`
	Name     string `json:"name"`
	Image    string `json:"image"`
	Action   string `json:"action"` // start, die, oom, restart, health_status: unhealthy, ...
	ExitCode string `json:"exitCode,omitempty"`
	Time     int64  `json:"time"` // unix ms
}

// LogsSubscribe asks the agent to stream a container's logs. Since is unix
// milliseconds (0 for none); Tail is the number of past lines to send first.
type LogsSubscribe struct {
	Sub      string `json:"sub"`
	DockerID string `json:"dockerId"`
	Since    int64  `json:"since,omitempty"`
	Tail     int    `json:"tail"`
	Follow   bool   `json:"follow"`
	// Colors asks for LogLine.Color as well (agents 0.10+).
	Colors bool `json:"colors,omitempty"`
}

// LogsUnsubscribe stops a stream.
type LogsUnsubscribe struct {
	Sub string `json:"sub"`
}

// LogLine is one line of container output. Level is filled in by the hub.
type LogLine struct {
	TS     int64  `json:"ts"` // unix milliseconds
	Stream string `json:"s"`  // "out" or "err"
	Msg    string `json:"m"`
	Level  string `json:"l,omitempty"`
	// Color is Msg with its terminal colour codes left in, when it has any
	// and the subscriber asked. Everything else works on Msg.
	Color string `json:"c,omitempty"`
}

// LogsChunk carries lines of one stream. End is set when the stream stopped
// (the container exited, follow was off, or an error occurred).
type LogsChunk struct {
	Sub   string    `json:"sub"`
	Lines []LogLine `json:"lines"`
	End   bool      `json:"end,omitempty"`
	Error string    `json:"error,omitempty"`
}

// Container actions.
const (
	ActionStart   = "start"
	ActionStop    = "stop"
	ActionRestart = "restart"
	ActionRemove  = "remove"
	// ActionInspect returns `docker inspect` as JSON in Message, with
	// secret-looking environment values masked. It changes nothing, so
	// agents answer it even with actions turned off.
	ActionInspect      = "inspect"
	ActionPullRecreate = "pull_recreate"
)

// ActionRun asks the agent to change a container.
type ActionRun struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	DockerID string `json:"dockerId"`
}

// ActionResult answers ActionRun.
type ActionResult struct {
	ID          string `json:"id"`
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	Message     string `json:"message,omitempty"`
	NewDockerID string `json:"newDockerId,omitempty"`
}

// AgentUpdate asks an agent to install another release of itself. The agent
// answers with an ActionResult, then exits so its service manager starts
// the new binary.
type AgentUpdate struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

// ExecStart opens an interactive shell in a container.
type ExecStart struct {
	Session  string `json:"session"`
	DockerID string `json:"dockerId"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
}

// ExecData carries terminal input (hub to agent) or output (agent to hub).
type ExecData struct {
	Session string `json:"session"`
	Data    []byte `json:"data"`
}

// ExecResize changes the terminal size.
type ExecResize struct {
	Session string `json:"session"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

// ExecClose ends a shell session.
type ExecClose struct {
	Session string `json:"session"`
}

// ExecExit reports that a shell session ended.
type ExecExit struct {
	Session string `json:"session"`
	Code    int    `json:"code"`
	Error   string `json:"error,omitempty"`
}
