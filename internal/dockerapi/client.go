// Package dockerapi is a small client for the Docker Engine API over a unix
// socket. It covers only what Mindon needs and works with Podman's
// Docker-compatible socket too. Using it instead of the official SDK keeps the
// agent binary small (see docs/decisions.md).
package dockerapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

// DefaultSocket is the usual location of the Docker socket.
const DefaultSocket = "/var/run/docker.sock"

// Client talks to a Docker-compatible API.
type Client struct {
	http   *http.Client
	stream *http.Client
	base   string
	path   string
}

// New returns a client for the unix socket at path.
func New(path string) *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
	tr := &http.Transport{DialContext: dial, MaxIdleConns: 16, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second}
	return &Client{
		http:   &http.Client{Transport: tr, Timeout: 15 * time.Second},
		stream: &http.Client{Transport: tr},
		base:   "http://docker",
		path:   path,
	}
}

// SocketAvailable reports whether a socket file exists at path.
func SocketAvailable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	return c.do(ctx, c.http, http.MethodGet, path, nil, out)
}

// Info is a subset of GET /info.
type Info struct {
	Name            string `json:"Name"`
	OperatingSystem string `json:"OperatingSystem"`
	KernelVersion   string `json:"KernelVersion"`
	Architecture    string `json:"Architecture"`
	NCPU            int    `json:"NCPU"`
	MemTotal        uint64 `json:"MemTotal"`
	ServerVersion   string `json:"ServerVersion"`
}

// Info returns daemon and host information.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	return info, c.getJSON(ctx, "/info", &info)
}

// Port is a published container port.
type Port struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

// Container is an entry of GET /containers/json.
type Container struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []Port            `json:"Ports"`
}

// Name returns the container name without the leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		return c.ID[:min(12, len(c.ID))]
	}
	n := c.Names[0]
	if len(n) > 0 && n[0] == '/' {
		n = n[1:]
	}
	return n
}

// Containers lists all containers, running or not.
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	var out []Container
	return out, c.getJSON(ctx, "/containers/json?all=1", &out)
}

// Inspect is a subset of GET /containers/{id}/json.
type Inspect struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Image        string `json:"Image"` // image ID the container was created from
	RestartCount int    `json:"RestartCount"`
	Config       struct {
		Image string `json:"Image"` // the reference it was created with, e.g. nginx:1.27
		Tty   bool   `json:"Tty"`
	} `json:"Config"`
	State struct {
		Status     string `json:"Status"`
		OOMKilled  bool   `json:"OOMKilled"`
		ExitCode   int    `json:"ExitCode"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

// StartedAtUnix parses State.StartedAt, returning 0 when unset.
func (i Inspect) StartedAtUnix() int64 {
	t, err := time.Parse(time.RFC3339Nano, i.State.StartedAt)
	if err != nil || t.Year() < 2000 {
		return 0
	}
	return t.Unix()
}

// Inspect returns details of one container.
func (c *Client) Inspect(ctx context.Context, id string) (Inspect, error) {
	var out Inspect
	return out, c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", &out)
}

// ImageInfo is a subset of GET /images/{id}/json.
type ImageInfo struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
	Config      struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// ImageInspect returns details of a local image.
func (c *Client) ImageInspect(ctx context.Context, id string) (ImageInfo, error) {
	var out ImageInfo
	return out, c.getJSON(ctx, "/images/"+url.PathEscape(id)+"/json", &out)
}

// Stats is a subset of GET /containers/{id}/stats.
type Stats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IOServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

// MemUsed returns memory use the way `docker stats` shows it (page cache excluded).
func (s Stats) MemUsed() uint64 {
	u := s.MemoryStats.Usage
	for _, k := range []string{"inactive_file", "total_inactive_file"} {
		if v, ok := s.MemoryStats.Stats[k]; ok && v < u {
			return u - v
		}
	}
	return u
}

// NetTotals returns cumulative received and sent bytes over all interfaces.
func (s Stats) NetTotals() (rx, tx uint64) {
	for _, n := range s.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	return rx, tx
}

// BlkTotals returns cumulative read and written bytes.
func (s Stats) BlkTotals() (r, w uint64) {
	for _, e := range s.BlkioStats.IOServiceBytesRecursive {
		switch e.Op {
		case "read", "Read":
			r += e.Value
		case "write", "Write":
			w += e.Value
		}
	}
	return r, w
}

// Stats returns a single resource-usage sample without waiting for a second one.
func (c *Client) Stats(ctx context.Context, id string) (Stats, error) {
	var out Stats
	return out, c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", &out)
}

// Event is one message from GET /events.
type Event struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

// Events streams container events until ctx is cancelled or the connection
// drops. It returns the error that ended the stream.
func (c *Client) Events(ctx context.Context, fn func(Event)) error {
	filters := url.QueryEscape(`{"type":["container"]}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/events?filters="+filters, nil)
	if err != nil {
		return err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return fmt.Errorf("docker events: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("docker events: %s", resp.Status)
	}
	dec := json.NewDecoder(bufio.NewReader(resp.Body))
	for {
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("docker events: %w", err)
		}
		fn(ev)
	}
}

// DiskUsage is a subset of GET /system/df.
type DiskUsage struct {
	LayersSize int64 `json:"LayersSize"`
	Images     []struct {
		Size       int64 `json:"Size"`
		SharedSize int64 `json:"SharedSize"`
		Containers int64 `json:"Containers"`
	} `json:"Images"`
	Containers []struct {
		SizeRw int64 `json:"SizeRw"`
	} `json:"Containers"`
	BuildCache []struct {
		Size   int64 `json:"Size"`
		InUse  bool  `json:"InUse"`
		Shared bool  `json:"Shared"`
	} `json:"BuildCache"`
}

// DiskUsage asks the daemon how much space images, containers and the build
// cache take. Volumes are left out: sizing them can take minutes.
func (c *Client) DiskUsage(ctx context.Context) (DiskUsage, error) {
	var du DiskUsage
	return du, c.getJSON(ctx, "/system/df?type=image&type=container&type=build-cache", &du)
}
