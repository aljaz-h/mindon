package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// SaveHostMetrics writes one host sample and refreshes the system's disks.
func (s *Store) SaveHostMetrics(ctx context.Context, systemID string, ts int64, m protocol.HostMetrics) error {
	var used, total uint64
	for _, d := range m.Disks {
		used += d.Used
		total += d.Total
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metrics_host_raw (system_id, ts, cpu, mem_used, mem_total, swap, disk_read, disk_write, net_rx, net_tx, temp_max, disk_used, disk_total, mem_cache)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			systemID, ts, m.CPU, int64(m.MemUsed), int64(m.MemTotal), int64(m.SwapUsed), m.DiskRead, m.DiskWrite, m.NetRx, m.NetTx, m.TempMax, int64(used), int64(total), int64(m.MemCache))
		if err != nil {
			return fmt.Errorf("insert host metrics: %w", err)
		}
		if len(m.Disks) == 0 {
			return nil
		}
		for _, d := range m.Disks {
			if _, err := tx.ExecContext(ctx, `INSERT INTO disks (system_id, device, mount, fs_type, total, used, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(system_id, device) DO UPDATE SET mount = excluded.mount, fs_type = excluded.fs_type, total = excluded.total, used = excluded.used, updated_at = excluded.updated_at`,
				systemID, d.Device, d.Mount, d.FSType, int64(d.Total), int64(d.Used), ts); err != nil {
				return fmt.Errorf("upsert disk: %w", err)
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM disks WHERE system_id = ? AND updated_at < ?`, systemID, ts)
		return err
	})
}

// Disk is a filesystem of a system.
type Disk struct {
	Device string `json:"device"`
	Mount  string `json:"mount"`
	FSType string `json:"fsType"`
	Total  int64  `json:"total"`
	Used   int64  `json:"used"`
}

// Disks lists a system's filesystems.
func (s *Store) Disks(ctx context.Context, systemID string) ([]Disk, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT device, mount, fs_type, total, used FROM disks WHERE system_id = ? ORDER BY mount`, systemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Disk{}
	for rows.Next() {
		var d Disk
		if err := rows.Scan(&d.Device, &d.Mount, &d.FSType, &d.Total, &d.Used); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Retention controls how long each resolution is kept.
type Retention struct {
	Raw    time.Duration
	Minute time.Duration
	Hour   time.Duration
	Events time.Duration
}

// DefaultRetention matches the spec: raw 24h, 1m 7d, 1h 365d.
var DefaultRetention = Retention{Raw: 24 * time.Hour, Minute: 7 * 24 * time.Hour, Hour: 365 * 24 * time.Hour, Events: 30 * 24 * time.Hour}

const (
	minuteMs = int64(time.Minute / time.Millisecond)
	hourMs   = int64(time.Hour / time.Millisecond)
	// Agents buffer up to 10 minutes while disconnected, so rollups look back
	// further than one bucket and rewrite recent buckets.
	lateData = 15 * minuteMs
)

const hostRollupSelect = `SELECT system_id, (ts / %[1]d) * %[1]d AS b,
	avg(cpu), max(%[2]s), avg(mem_used), max(%[3]s), max(mem_total), avg(swap), avg(disk_read), avg(disk_write),
	avg(net_rx), avg(net_tx), max(temp_max), avg(disk_used), max(disk_total), avg(mem_cache)
	FROM %[4]s WHERE ts >= ? AND ts < ? GROUP BY system_id, b`

const containerRollupSelect = `SELECT container_id, (ts / %[1]d) * %[1]d AS b,
	avg(cpu), max(%[2]s), avg(mem), max(%[3]s), max(mem_limit), avg(net_rx), avg(net_tx), avg(blk_r), avg(blk_w)
	FROM %[4]s WHERE ts >= ? AND ts < ? GROUP BY container_id, b`

// Rollup aggregates raw samples into 1-minute buckets and 1-minute buckets
// into 1-hour buckets. It is idempotent and safe to run at any interval.
func (s *Store) Rollup(ctx context.Context, at time.Time) error {
	nowMs := at.UnixMilli()
	if err := s.rollupLevel(ctx, "rollup_1m", minuteMs, (nowMs/minuteMs)*minuteMs,
		"metrics_host_raw", "metrics_host_1m", "cpu", "mem_used",
		"metrics_container_raw", "metrics_container_1m", "cpu", "mem"); err != nil {
		return fmt.Errorf("1m rollup: %w", err)
	}
	if err := s.rollupLevel(ctx, "rollup_1h", hourMs, (nowMs/hourMs)*hourMs,
		"metrics_host_1m", "metrics_host_1h", "cpu_max", "mem_max",
		"metrics_container_1m", "metrics_container_1h", "cpu_max", "mem_max"); err != nil {
		return fmt.Errorf("1h rollup: %w", err)
	}
	if err := s.rollupDetail(ctx, (nowMs/hourMs)*hourMs); err != nil {
		return fmt.Errorf("detail rollup: %w", err)
	}
	return nil
}

func (s *Store) rollupLevel(ctx context.Context, key string, bucket, upto int64,
	hostSrc, hostDst, hostCPUMax, hostMemMax, ctrSrc, ctrDst, ctrCPUMax, ctrMemMax string) error {
	from := int64(0)
	if v, err := s.GetKV(ctx, key); err == nil {
		last, _ := strconv.ParseInt(v, 10, 64)
		// Rewrite the last buckets to pick up late samples.
		from = ((last - lateData) / bucket) * bucket
		if bucket > lateData {
			from = last - bucket
		}
	}
	if from < 0 {
		from = 0
	}
	if upto <= from {
		return nil
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		q := `INSERT OR REPLACE INTO ` + hostDst + ` ` + fmt.Sprintf(hostRollupSelect, bucket, hostCPUMax, hostMemMax, hostSrc)
		if _, err := tx.ExecContext(ctx, q, from, upto); err != nil {
			return err
		}
		q = `INSERT OR REPLACE INTO ` + ctrDst + ` ` + fmt.Sprintf(containerRollupSelect, bucket, ctrCPUMax, ctrMemMax, ctrSrc)
		if _, err := tx.ExecContext(ctx, q, from, upto); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, strconv.FormatInt(upto, 10))
		return err
	})
}

// Prune deletes data older than the retention periods, plus pending systems
// whose enrollment expired and containers gone for longer than raw retention.
func (s *Store) Prune(ctx context.Context, at time.Time, r Retention) error {
	n := at.UnixMilli()
	stmts := []struct {
		q   string
		arg int64
	}{
		{`DELETE FROM metrics_host_raw WHERE ts < ?`, n - r.Raw.Milliseconds()},
		{`DELETE FROM metrics_container_raw WHERE ts < ?`, n - r.Raw.Milliseconds()},
		{`DELETE FROM metrics_host_1m WHERE ts < ?`, n - r.Minute.Milliseconds()},
		{`DELETE FROM metrics_container_1m WHERE ts < ?`, n - r.Minute.Milliseconds()},
		{`DELETE FROM metrics_host_1h WHERE ts < ?`, n - r.Hour.Milliseconds()},
		{`DELETE FROM metrics_container_1h WHERE ts < ?`, n - r.Hour.Milliseconds()},
		{`DELETE FROM metrics_detail_1m WHERE ts < ?`, n - r.Minute.Milliseconds()},
		{`DELETE FROM metrics_detail_1h WHERE ts < ?`, n - r.Hour.Milliseconds()},
		{`DELETE FROM container_instances WHERE state = 'removed' AND last_seen < ?`, n - r.Events.Milliseconds()},
		{`DELETE FROM events WHERE ts < ?`, n - r.Events.Milliseconds()},
		{`DELETE FROM sessions WHERE expires_at < ?`, n},
		{`DELETE FROM systems WHERE status = 'pending' AND id IN (SELECT system_id FROM enrollment_tokens WHERE used_at IS NULL AND expires_at < ?)`, n},
		{`DELETE FROM containers WHERE state = 'removed' AND last_seen_at < ?`, n - r.Minute.Milliseconds()},
	}
	for _, st := range stmts {
		if _, err := s.W.ExecContext(ctx, st.q, st.arg); err != nil {
			return fmt.Errorf("prune: %w", err)
		}
	}
	return nil
}

// Range is a chart time range.
type Range struct {
	Name     string
	Span     time.Duration
	Table    string // host table; container table derived by name
	BucketMs int64  // 0 = no grouping
}

// Ranges are the time ranges offered in the UI. Ranges within raw retention
// read raw data so the newest samples show up without waiting for a rollup.
var Ranges = map[string]Range{
	"1h":  {"1h", time.Hour, "raw", 0},
	"12h": {"12h", 12 * time.Hour, "raw", minuteMs},
	"24h": {"24h", 24 * time.Hour, "raw", 2 * minuteMs},
	"7d":  {"7d", 7 * 24 * time.Hour, "1m", 10 * minuteMs},
	"30d": {"30d", 30 * 24 * time.Hour, "1h", hourMs},
}

// HostSeries holds chart data in columns, ready for uPlot.
type HostSeries struct {
	TS        []int64    `json:"ts"`
	CPU       []float64  `json:"cpu"`
	MemUsed   []float64  `json:"memUsed"`
	MemTotal  []float64  `json:"memTotal"`
	DiskRead  []float64  `json:"diskRead"`
	DiskWrite []float64  `json:"diskWrite"`
	NetRx     []float64  `json:"netRx"`
	NetTx     []float64  `json:"netTx"`
	Temp      []*float64 `json:"temp"`
	DiskUsed  []float64  `json:"diskUsed"`
	DiskTotal []float64  `json:"diskTotal"`
	MemCache  []float64  `json:"memCache"`
}

// HostSeries returns host metrics for a range ending at `at`.
func (s *Store) HostSeries(ctx context.Context, systemID string, r Range, at time.Time) (HostSeries, error) {
	out := HostSeries{TS: []int64{}, CPU: []float64{}, MemUsed: []float64{}, MemTotal: []float64{}, DiskRead: []float64{}, DiskWrite: []float64{},
		NetRx: []float64{}, NetTx: []float64{}, Temp: []*float64{}, DiskUsed: []float64{}, DiskTotal: []float64{}, MemCache: []float64{}}
	from := at.Add(-r.Span).UnixMilli()
	table := "metrics_host_" + r.Table
	bucket := r.BucketMs
	if bucket == 0 {
		bucket = 1
	}
	q := fmt.Sprintf(`SELECT (ts / %[1]d) * %[1]d AS b, avg(cpu), avg(mem_used), max(mem_total), avg(disk_read), avg(disk_write),
		avg(net_rx), avg(net_tx), max(temp_max), avg(disk_used), max(disk_total), coalesce(avg(mem_cache), 0)
		FROM %[2]s WHERE system_id = ? AND ts >= ? GROUP BY b ORDER BY b`, bucket, table)
	if err := s.appendHost(ctx, &out, q, systemID, from); err != nil {
		return out, err
	}
	// Rolled-up tables lag behind; fill the tail from the next finer table.
	if r.Table != "raw" {
		finer := map[string]string{"1m": "metrics_host_raw", "1h": "metrics_host_1m"}[r.Table]
		tail := from
		if n := len(out.TS); n > 0 {
			tail = out.TS[n-1] + bucket
		}
		q := fmt.Sprintf(`SELECT (ts / %[1]d) * %[1]d AS b, avg(cpu), avg(mem_used), max(mem_total), avg(disk_read), avg(disk_write),
			avg(net_rx), avg(net_tx), max(temp_max), avg(disk_used), max(disk_total), coalesce(avg(mem_cache), 0)
			FROM %[2]s WHERE system_id = ? AND ts >= ? GROUP BY b ORDER BY b`, bucket, finer)
		if err := s.appendHost(ctx, &out, q, systemID, tail); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) appendHost(ctx context.Context, out *HostSeries, q, systemID string, from int64) error {
	rows, err := s.R.QueryContext(ctx, q, systemID, from)
	if err != nil {
		return fmt.Errorf("host series: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ts int64
		var cpu, mu, mt, dr, dw, rx, tx, du, dt, mc float64
		var temp sql.NullFloat64
		if err := rows.Scan(&ts, &cpu, &mu, &mt, &dr, &dw, &rx, &tx, &temp, &du, &dt, &mc); err != nil {
			return err
		}
		out.TS = append(out.TS, ts)
		out.CPU = append(out.CPU, cpu)
		out.MemUsed = append(out.MemUsed, mu)
		out.MemTotal = append(out.MemTotal, mt)
		out.DiskRead = append(out.DiskRead, dr)
		out.DiskWrite = append(out.DiskWrite, dw)
		out.NetRx = append(out.NetRx, rx)
		out.NetTx = append(out.NetTx, tx)
		if temp.Valid {
			v := temp.Float64
			out.Temp = append(out.Temp, &v)
		} else {
			out.Temp = append(out.Temp, nil)
		}
		out.DiskUsed = append(out.DiskUsed, du)
		out.DiskTotal = append(out.DiskTotal, dt)
		out.MemCache = append(out.MemCache, mc)
	}
	return rows.Err()
}

// ContainerSeries holds a container's chart data in columns.
type ContainerSeries struct {
	TS       []int64   `json:"ts"`
	CPU      []float64 `json:"cpu"`
	Mem      []float64 `json:"mem"`
	MemLimit []float64 `json:"memLimit"`
	NetRx    []float64 `json:"netRx"`
	NetTx    []float64 `json:"netTx"`
	BlkRead  []float64 `json:"blkRead"`
	BlkWrite []float64 `json:"blkWrite"`
}

// ContainerSeries returns a container's metrics for a range ending at `at`.
func (s *Store) ContainerSeries(ctx context.Context, containerID int64, r Range, at time.Time) (ContainerSeries, error) {
	out := ContainerSeries{TS: []int64{}, CPU: []float64{}, Mem: []float64{}, MemLimit: []float64{}, NetRx: []float64{}, NetTx: []float64{}, BlkRead: []float64{}, BlkWrite: []float64{}}
	bucket := r.BucketMs
	if bucket == 0 {
		bucket = 1
	}
	q := fmt.Sprintf(`SELECT (ts / %[1]d) * %[1]d AS b, avg(cpu), avg(mem), max(mem_limit), avg(net_rx), avg(net_tx), avg(blk_r), avg(blk_w)
		FROM metrics_container_%[2]s WHERE container_id = ? AND ts >= ? GROUP BY b ORDER BY b`, bucket, r.Table)
	rows, err := s.R.QueryContext(ctx, q, containerID, at.Add(-r.Span).UnixMilli())
	if err != nil {
		return out, fmt.Errorf("container series: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ts int64
		var cpu, mem, lim, rx, tx, br, bw float64
		if err := rows.Scan(&ts, &cpu, &mem, &lim, &rx, &tx, &br, &bw); err != nil {
			return out, err
		}
		out.TS = append(out.TS, ts)
		out.CPU = append(out.CPU, cpu)
		out.Mem = append(out.Mem, mem)
		out.MemLimit = append(out.MemLimit, lim)
		out.NetRx = append(out.NetRx, rx)
		out.NetTx = append(out.NetTx, tx)
		out.BlkRead = append(out.BlkRead, br)
		out.BlkWrite = append(out.BlkWrite, bw)
	}
	return out, rows.Err()
}

// HostPoint is one raw host sample, for incident correlation.
type HostPoint struct {
	TS        int64   `json:"ts"`
	CPU       float64 `json:"cpu"`
	MemPct    float64 `json:"memPct"`
	DiskPct   float64 `json:"diskPct"`
	MemUsed   float64 `json:"memUsed"`
	MemTotal  float64 `json:"memTotal"`
	DiskUsed  float64 `json:"diskUsed"`
	DiskTotal float64 `json:"diskTotal"`
}

// HostWindow returns raw host samples in [from, to] (unix ms).
func (s *Store) HostWindow(ctx context.Context, systemID string, from, to int64) ([]HostPoint, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT ts, cpu, mem_used, mem_total, disk_used, disk_total FROM metrics_host_raw
		WHERE system_id = ? AND ts BETWEEN ? AND ? ORDER BY ts`, systemID, from, to)
	if err != nil {
		return nil, fmt.Errorf("host window: %w", err)
	}
	defer rows.Close()
	out := []HostPoint{}
	for rows.Next() {
		var p HostPoint
		if err := rows.Scan(&p.TS, &p.CPU, &p.MemUsed, &p.MemTotal, &p.DiskUsed, &p.DiskTotal); err != nil {
			return nil, err
		}
		if p.MemTotal > 0 {
			p.MemPct = p.MemUsed / p.MemTotal * 100
		}
		if p.DiskTotal > 0 {
			p.DiskPct = p.DiskUsed / p.DiskTotal * 100
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ContainerPoint is one raw container sample.
type ContainerPoint struct {
	TS       int64   `json:"ts"`
	CPU      float64 `json:"cpu"`
	Mem      float64 `json:"mem"`
	MemLimit float64 `json:"memLimit"`
}

// ContainerWindow returns raw samples of a container in [from, to].
func (s *Store) ContainerWindow(ctx context.Context, containerID int64, from, to int64) ([]ContainerPoint, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT ts, cpu, mem, mem_limit FROM metrics_container_raw
		WHERE container_id = ? AND ts BETWEEN ? AND ? ORDER BY ts`, containerID, from, to)
	if err != nil {
		return nil, fmt.Errorf("container window: %w", err)
	}
	defer rows.Close()
	out := []ContainerPoint{}
	for rows.Next() {
		var p ContainerPoint
		if err := rows.Scan(&p.TS, &p.CPU, &p.Mem, &p.MemLimit); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SystemContainerSeries is every container of one system on a shared time
// axis, for stacked "all containers" charts. A container with no sample in a
// bucket has null there.
type SystemContainerSeries struct {
	TS         []int64          `json:"ts"`
	Containers []ContainerTrack `json:"containers"`
}

// ContainerTrack is one container's CPU (percent of the server), memory (bytes) and
// network traffic (bytes per second, in and out together).
type ContainerTrack struct {
	ID   int64      `json:"id"`
	Name string     `json:"name"`
	CPU  []*float64 `json:"cpu"`
	Mem  []*float64 `json:"mem"`
	Net  []*float64 `json:"net"`
}

// stackBuckets are the bucket sizes stacked charts may use; the smallest that
// keeps a range at or under about 300 points is picked, so 80 containers stay
// a small response.
var stackBuckets = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute,
	10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour}

func stackBucket(r Range) int64 {
	b := stackBuckets[len(stackBuckets)-1]
	for _, c := range stackBuckets {
		if r.Span/c <= 300 {
			b = c
			break
		}
	}
	return max(b.Milliseconds(), r.BucketMs)
}

// SystemContainerSeries returns CPU and memory of all containers of a system
// for a range ending at `at`.
func (s *Store) SystemContainerSeries(ctx context.Context, systemID string, r Range, at time.Time) (SystemContainerSeries, error) {
	out := SystemContainerSeries{TS: []int64{}, Containers: []ContainerTrack{}}
	bucket := stackBucket(r)
	from := at.Add(-r.Span).UnixMilli()
	type cell struct{ cpu, mem, net float64 }
	cells := map[int64]map[int64]cell{} // bucket → container → value
	names := map[int64]string{}
	read := func(table string, since int64) (int64, error) {
		q := fmt.Sprintf(`SELECT m.container_id, c.name, (m.ts / %[1]d) * %[1]d AS b, avg(m.cpu), avg(m.mem), avg(m.net_rx + m.net_tx)
			FROM metrics_container_%[2]s m JOIN containers c ON c.id = m.container_id
			WHERE c.system_id = ? AND m.ts >= ? GROUP BY m.container_id, b`, bucket, table)
		rows, err := s.R.QueryContext(ctx, q, systemID, since)
		if err != nil {
			return 0, fmt.Errorf("system container series: %w", err)
		}
		defer rows.Close()
		last := int64(0)
		for rows.Next() {
			var id, b int64
			var name string
			var cpu, mem, net float64
			if err := rows.Scan(&id, &name, &b, &cpu, &mem, &net); err != nil {
				return 0, err
			}
			if cells[b] == nil {
				cells[b] = map[int64]cell{}
			}
			cells[b][id] = cell{cpu, mem, net}
			names[id] = name
			last = max(last, b)
		}
		return last, rows.Err()
	}
	last, err := read(r.Table, from)
	if err != nil {
		return out, err
	}
	// Rolled-up tables lag behind; fill the tail from the next finer table.
	if finer := map[string]string{"1m": "raw", "1h": "1m"}[r.Table]; finer != "" {
		tail := from
		if last > 0 {
			tail = last + bucket
		}
		if _, err := read(finer, tail); err != nil {
			return out, err
		}
	}
	for b := range cells {
		out.TS = append(out.TS, b)
	}
	slices.Sort(out.TS)
	ids := make([]int64, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int { return strings.Compare(names[a], names[b]) })
	for _, id := range ids {
		t := ContainerTrack{ID: id, Name: names[id], CPU: make([]*float64, len(out.TS)), Mem: make([]*float64, len(out.TS)), Net: make([]*float64, len(out.TS))}
		for i, b := range out.TS {
			if c, ok := cells[b][id]; ok {
				cpu, mem, net := math.Round(c.cpu*100)/100, math.Round(c.mem), math.Round(c.net)
				t.CPU[i], t.Mem[i], t.Net[i] = &cpu, &mem, &net
			}
		}
		out.Containers = append(out.Containers, t)
	}
	return out, nil
}
