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
)

// Message types sent by the hub.
const (
	TypeWelcome = "welcome"
	TypeRefused = "refused"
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
	AgentVersion  string `json:"agentVersion"`
	ProtocolMajor int    `json:"protocolMajor"`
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
	CPU       float64     `json:"cpu"` // percent, 0-100
	MemUsed   uint64      `json:"memUsed"`
	MemTotal  uint64      `json:"memTotal"`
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
	CPU          float64           `json:"cpu"` // percent of one host (0-100 * cores normalised to 0-100)
	Mem          uint64            `json:"mem"`
	MemLimit     uint64            `json:"memLimit"`
	NetRx        float64           `json:"netRx"` // bytes/s
	NetTx        float64           `json:"netTx"`
	BlkRead      float64           `json:"blkRead"` // bytes/s
	BlkWrite     float64           `json:"blkWrite"`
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
