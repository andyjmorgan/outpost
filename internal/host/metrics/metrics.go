// Package metrics samples the host (uptime, load, CPU, memory, network, disks, top processes)
// with gopsutil and answers host.metrics.*: a snapshot, and subscriptions that send host.metrics
// notifications on their connection until unsubscribed or the socket drops. Nothing samples while
// no subscription exists.
package metrics

import (
	"context"
	"os/user"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// TopN is how many processes each ranking (cpu, mem) keeps.
const TopN = 10

// Filesystems that are not storage a user cares about (pseudo filesystems, read-only images).
var skipFS = map[string]bool{
	"squashfs": true, "tmpfs": true, "devtmpfs": true, "proc": true, "sysfs": true, "cgroup": true, "cgroup2": true,
	"overlay": true, "devfs": true, "autofs": true, "nullfs": true, "ramfs": true, "efivarfs": true, "tracefs": true,
	"debugfs": true, "securityfs": true, "fusectl": true, "configfs": true, "pstore": true, "bpf": true, "mqueue": true,
	"hugetlbfs": true, "nsfs": true, "binfmt_misc": true, "fuse.snapfuse": true, "fuse.portal": true,
}

// storage says whether a mount is storage a user would recognise. macOS marks what Finder
// hides as nobrowse: the system's own volumes (including /System/Volumes/Data, which shares /'s
// container and so repeats its numbers) and cryptex mounts such as simulator runtimes. A local
// read-only mount other than / is a mounted .dmg there, and always looks full. Linux's options
// never say local, so a read-only volume there, or a read-only network share anywhere, stays.
func storage(p disk.PartitionStat) bool {
	if skipFS[p.Fstype] || strings.HasPrefix(p.Mountpoint, "/snap/") {
		return false
	}
	ro, local := false, false
	for _, o := range p.Opts {
		switch o {
		case "nobrowse":
			return false
		case "ro":
			ro = true
		case "local":
			local = true
		}
	}
	return !ro || !local || p.Mountpoint == "/"
}

type procTimes struct {
	total float64 // user + system CPU seconds
	at    time.Time
}

// Sampler takes samples; CPU percentages are deltas from its previous sample.
type Sampler struct {
	mu       sync.Mutex
	lastAll  *cpu.TimesStat
	lastCore []cpu.TimesStat
	procs    map[int32]procTimes
	users    map[string]string
}

// NewSampler returns a sampler without a previous sample.
func NewSampler() *Sampler {
	return &Sampler{procs: map[int32]procTimes{}, users: map[string]string{}}
}

func busy(t cpu.TimesStat) (total float64) {
	return t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
}

func pct(part, total float64) float64 {
	if total <= 0 {
		return 0
	}
	v := part / total * 100
	return float64(int(v*10+0.5)) / 10
}

// cpuSample returns percentages since the previous call; on the first it measures over warmup.
func (s *Sampler) cpuSample(ctx context.Context, warmup time.Duration) wire.HostMetricsCPU {
	out := wire.HostMetricsCPU{Cores: []float64{}}
	if s.lastAll == nil {
		s.readCPU(ctx)
		t := time.NewTimer(warmup)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
		}
	}
	prevAll, prevCore := s.lastAll, s.lastCore
	s.readCPU(ctx)
	if prevAll != nil && s.lastAll != nil {
		d := func(a, b float64) float64 { return max(a-b, 0) }
		cur := *s.lastAll
		total := d(busy(cur), busy(*prevAll))
		out.User = pct(d(cur.User+cur.Nice, prevAll.User+prevAll.Nice), total)
		out.System = pct(d(cur.System+cur.Irq+cur.Softirq, prevAll.System+prevAll.Irq+prevAll.Softirq), total)
		out.Iowait = pct(d(cur.Iowait, prevAll.Iowait), total)
		out.Idle = pct(d(cur.Idle, prevAll.Idle), total)
		for i, c := range s.lastCore {
			if i < len(prevCore) {
				out.Cores = append(out.Cores, pct(d(c.Idle, prevCore[i].Idle), d(busy(c), busy(prevCore[i]))))
			}
		}
	}
	return out
}

func (s *Sampler) readCPU(ctx context.Context) {
	if all, err := cpu.TimesWithContext(ctx, false); err == nil && len(all) > 0 {
		s.lastAll = &all[0]
	}
	if cores, err := cpu.TimesWithContext(ctx, true); err == nil {
		s.lastCore = cores
	}
}

func (s *Sampler) username(p *process.Process) string {
	uids, err := p.Uids()
	if err != nil || len(uids) == 0 {
		name, _ := p.Username()
		return name
	}
	uid := strconv.Itoa(int(uids[0]))
	if name, ok := s.users[uid]; ok {
		return name
	}
	name := uid
	if u, err := user.LookupId(uid); err == nil {
		name = u.Username
	}
	s.users[uid] = name
	return name
}

// Sample takes one sample. warmup is how long the first CPU measurement runs.
func (s *Sampler) Sample(ctx context.Context, warmup time.Duration) wire.HostMetrics {
	return s.sample(ctx, warmup, true)
}

// Light takes a sample without the disks and the process list, which cost the most to read.
// It is what the machine keeps as history while nobody is watching.
func (s *Sampler) Light(ctx context.Context, warmup time.Duration) wire.HostMetrics {
	return s.sample(ctx, warmup, false)
}

func (s *Sampler) sample(ctx context.Context, warmup time.Duration, full bool) wire.HostMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := wire.HostMetrics{
		Load: []float64{0, 0, 0}, Net: []wire.HostMetricsNet{}, Disks: []wire.HostMetricsDisk{}, Top: []wire.HostMetricsProcess{},
	}
	m.CPU = s.cpuSample(ctx, warmup)
	// After any warmup: the network counters read next are rated against this time.
	m.At = time.Now().UTC().Format(time.RFC3339Nano)
	if up, err := host.UptimeWithContext(ctx); err == nil {
		m.UptimeSeconds = int64(up)
	}
	if l, err := load.AvgWithContext(ctx); err == nil {
		m.Load = []float64{l.Load1, l.Load5, l.Load15}
	}
	var total uint64
	if v, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		total = v.Total
		m.Memory = wire.HostMetricsMemory{Total: int64(v.Total), Used: int64(v.Used), Free: int64(v.Free),
			Cached: int64(v.Cached), Buffers: int64(v.Buffers)}
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		m.Memory.SwapTotal, m.Memory.SwapUsed = int64(sw.Total), int64(sw.Used)
	}
	if ifaces, err := net.IOCountersWithContext(ctx, true); err == nil {
		for _, i := range ifaces {
			if i.Name == "lo" || strings.HasPrefix(i.Name, "lo0") {
				continue
			}
			m.Net = append(m.Net, wire.HostMetricsNet{Iface: i.Name, RxBytes: int64(i.BytesRecv), TxBytes: int64(i.BytesSent)})
		}
		sort.Slice(m.Net, func(a, b int) bool { return m.Net[a].Iface < m.Net[b].Iface })
	}
	if !full {
		return m
	}
	if parts, err := disk.PartitionsWithContext(ctx, false); err == nil {
		seen := map[string]bool{}
		for _, p := range parts {
			if seen[p.Mountpoint] || !storage(p) {
				continue
			}
			u, err := disk.UsageWithContext(ctx, p.Mountpoint)
			if err != nil || u.Total == 0 {
				continue
			}
			seen[p.Mountpoint] = true
			m.Disks = append(m.Disks, wire.HostMetricsDisk{Mount: p.Mountpoint, FS: p.Fstype, Total: int64(u.Total), Used: int64(u.Used)})
		}
		sort.Slice(m.Disks, func(a, b int) bool { return m.Disks[a].Mount < m.Disks[b].Mount })
	}
	m.Processes, m.Top = s.top(ctx, total)
	return m
}

func (s *Sampler) top(ctx context.Context, memTotal uint64) (int64, []wire.HostMetricsProcess) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return 0, []wire.HostMetricsProcess{}
	}
	now := time.Now()
	type row struct {
		p   *process.Process
		cpu float64
		rss uint64
	}
	rows := make([]row, 0, len(procs))
	seen := make(map[int32]procTimes, len(procs))
	for _, p := range procs {
		t, err := p.TimesWithContext(ctx)
		if err != nil {
			continue
		}
		cur := procTimes{total: t.User + t.System, at: now}
		seen[p.Pid] = cur
		var c float64
		if prev, ok := s.procs[p.Pid]; ok && now.After(prev.at) {
			c = max(cur.total-prev.total, 0) / now.Sub(prev.at).Seconds() * 100
		} else if created, err := p.CreateTimeWithContext(ctx); err == nil {
			if life := now.Sub(time.UnixMilli(created)).Seconds(); life > 0 {
				c = cur.total / life * 100
			}
		}
		var rss uint64
		if mi, err := p.MemoryInfoWithContext(ctx); err == nil {
			rss = mi.RSS
		}
		rows = append(rows, row{p, c, rss})
	}
	s.procs = seen
	pick := map[int32]bool{}
	var out []wire.HostMetricsProcess
	add := func(r row) {
		if pick[r.p.Pid] {
			return
		}
		pick[r.p.Pid] = true
		name, _ := r.p.NameWithContext(ctx)
		var memPct float64
		if memTotal > 0 {
			memPct = pct(float64(r.rss), float64(memTotal))
		}
		out = append(out, wire.HostMetricsProcess{PID: int64(r.p.Pid), Name: name, CPU: float64(int(r.cpu*10+0.5)) / 10,
			Mem: memPct, RSS: int64(r.rss), User: s.username(r.p)})
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].cpu > rows[b].cpu })
	for i := 0; i < len(rows) && i < TopN; i++ {
		add(rows[i])
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].rss > rows[b].rss })
	for i := 0; i < len(rows) && i < TopN; i++ {
		add(rows[i])
	}
	if out == nil {
		out = []wire.HostMetricsProcess{}
	}
	return int64(len(procs)), out
}
