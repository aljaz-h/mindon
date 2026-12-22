package agent

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

const (
	gpuEvery   = 15 * time.Second
	gpuTimeout = 10 * time.Second
	// gpuRetry is how long to wait after nvidia-smi fails or is missing.
	gpuRetry = 10 * time.Minute
)

// gpuCache reads NVIDIA GPUs with nvidia-smi in the background: without
// persistence mode one call can take seconds, so it never runs in a sample.
type gpuCache struct {
	mu      sync.Mutex
	last    []protocol.GPU
	at      time.Time
	next    time.Time
	running bool
}

var gpuFields = []string{"index", "name", "utilization.gpu", "memory.used", "memory.total", "temperature.gpu", "power.draw"}

func (c *Collector) gpus() []protocol.GPU {
	g := &c.gpu
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.running && !time.Now().Before(g.next) {
		g.running = true
		go func() {
			list, err := readGPUs(context.Background())
			g.mu.Lock()
			defer g.mu.Unlock()
			g.running = false
			if err != nil {
				g.next = time.Now().Add(gpuRetry)
				if !errors.Is(err, exec.ErrNotFound) {
					c.log.Warn("reading NVIDIA GPUs failed, trying again in 10 minutes", "err", err)
				}
				return
			}
			g.last, g.at, g.next = list, time.Now(), time.Now().Add(gpuEvery)
		}()
	}
	if time.Since(g.at) > time.Minute {
		return nil // the driver stopped answering: no stale numbers
	}
	return g.last
}

func readGPUs(ctx context.Context) ([]protocol.GPU, error) {
	bin, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil, exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, gpuTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--query-gpu="+strings.Join(gpuFields, ","), "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil, fmt.Errorf("nvidia-smi: %w", err)
	}
	return parseGPUs(string(out))
}

// parseGPUs reads nvidia-smi's CSV. Values a card doesn't report come as
// "[N/A]" or "[Not Supported]" and stay unset.
func parseGPUs(out string) ([]protocol.GPU, error) {
	r := csv.NewReader(strings.NewReader(out))
	r.TrimLeadingSpace = true
	r.LazyQuotes = true
	r.FieldsPerRecord = len(gpuFields)
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("nvidia-smi output: %w", err)
	}
	num := func(s string) *float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil
		}
		return &v
	}
	list := make([]protocol.GPU, 0, len(rows))
	for _, f := range rows {
		idx, err := strconv.Atoi(strings.TrimSpace(f[0]))
		if err != nil {
			return nil, fmt.Errorf("nvidia-smi output: bad index %q", f[0])
		}
		g := protocol.GPU{Index: idx, Name: strings.TrimSpace(f[1]), Util: num(f[2]), Temp: num(f[5]), Power: num(f[6])}
		if v := num(f[3]); v != nil {
			g.MemUsed = uint64(*v) << 20
		}
		if v := num(f[4]); v != nil {
			g.MemTotal = uint64(*v) << 20
		}
		list = append(list, g)
	}
	return list, nil
}

// gpuDetail adds the GPUs to the detail series.
func gpuDetail(list []protocol.GPU, out map[string]float64) {
	for _, g := range list {
		k := "gpu|" + strconv.Itoa(g.Index) + "|"
		if g.Util != nil {
			out[k+"util"] = *g.Util
		}
		if g.MemTotal > 0 {
			out[k+"mem"] = float64(g.MemUsed)
		}
		if g.Temp != nil {
			out[k+"temp"] = *g.Temp
		}
		if g.Power != nil {
			out[k+"power"] = *g.Power
		}
	}
}
