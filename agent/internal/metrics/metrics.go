// Package metrics muestrea el sistema (Linux, macOS, Windows) con gopsutil y
// produce el mismo JSON que el agente Python original, para el dashboard.
package metrics

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"sort"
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
	"github.com/shirou/gopsutil/v4/sensors"
)

// Solo se muestrea mientras alguien mire el dashboard (ahorra CPU en el NAS).
const idleAfter = 60 * time.Second

type Static struct {
	Hostname string `json:"hostname"`
	Model    string `json:"model,omitempty"`
	OS       string `json:"os"`
	Kernel   string `json:"kernel"`
	Arch     string `json:"arch"`
	CPUs     int    `json:"cpus"`
}

type Snapshot struct {
	Time     float64    `json:"time"`
	Interval float64    `json:"interval"`
	Static   Static     `json:"static"`
	Uptime   float64    `json:"uptime_s"`
	Load     []float64  `json:"load"`
	CPU      CPU        `json:"cpu"`
	CPUFreq  []CPUFreq  `json:"cpufreq"`
	Memory   Memory     `json:"memory"`
	Temps    []Temp     `json:"temps"`
	Net      []NetIf    `json:"net"`
	Disks    []Disk     `json:"disks"`
	DiskIO   []DiskIO   `json:"diskio"`
	Power    []struct{} `json:"power"`
	Procs    Procs      `json:"procs"`
}

type CPU struct {
	Total float64   `json:"total"`
	Cores []float64 `json:"cores"`
}
type CPUFreq struct {
	CPUs   string `json:"cpus"`
	CurMHz *int   `json:"cur_mhz"`
	MaxMHz *int   `json:"max_mhz"`
	Gov    string `json:"governor,omitempty"`
}
type Memory struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
	Cached    uint64 `json:"cached"`
	SwapTotal uint64 `json:"swap_total"`
	SwapUsed  uint64 `json:"swap_used"`
}
type Temp struct {
	Name string  `json:"name"`
	C    float64 `json:"c"`
}
type NetIf struct {
	Name    string  `json:"name"`
	State   string  `json:"state"`
	RxBps   float64 `json:"rx_bps"`
	TxBps   float64 `json:"tx_bps"`
	RxTotal uint64  `json:"rx_total"`
	TxTotal uint64  `json:"tx_total"`
}
type Disk struct {
	Device string `json:"device"`
	Mount  string `json:"mount"`
	FS     string `json:"fs"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
	Free   uint64 `json:"free"`
}
type DiskIO struct {
	Name  string  `json:"name"`
	Read  float64 `json:"read_bps"`
	Write float64 `json:"write_bps"`
}
type Proc struct {
	PID   int32   `json:"pid"`
	Name  string  `json:"name"`
	User  string  `json:"user"`
	State string  `json:"state"`
	CPU   float64 `json:"cpu"`
	RSS   uint64  `json:"rss"`
	Mem   float64 `json:"mem"`
}
type Procs struct {
	Count int    `json:"count"`
	Top   []Proc `json:"top"`
}

type prevSample struct {
	t     time.Time
	net   map[string][2]uint64
	disk  map[string][2]uint64
	procs map[int32]float64 // segundos de CPU acumulados
}

type Collector struct {
	Interval time.Duration
	TopN     int
	Log      *slog.Logger

	static     Static
	mu         sync.Mutex
	snap       *Snapshot
	lastAccess time.Time
	prev       *prevSample
	wake       chan struct{}
	users      map[int32]string
}

func New(interval time.Duration, topN int) *Collector {
	return &Collector{Interval: interval, TopN: topN, static: staticInfo(), wake: make(chan struct{}, 1),
		users: map[int32]string{}}
}

func (c *Collector) StaticInfo() Static { return c.static }

func (c *Collector) Start() {
	go c.loop()
}

// Snapshot devuelve la ultima muestra (nil si aun no hay) y reactiva el muestreo.
func (c *Collector) Snapshot() *Snapshot {
	c.mu.Lock()
	c.lastAccess = time.Now()
	s := c.snap
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return s
}

func (c *Collector) loop() {
	for {
		c.mu.Lock()
		idle := time.Since(c.lastAccess) > idleAfter
		c.mu.Unlock()
		if idle {
			c.prev = nil // al volver, las tasas empiezan de cero en vez de promediar minutos
			<-c.wake
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil && c.Log != nil {
					c.Log.Error("error al muestrear", "panic", r)
				}
			}()
			s := c.sample()
			c.mu.Lock()
			c.snap = s
			c.mu.Unlock()
		}()
		time.Sleep(c.Interval)
	}
}

func staticInfo() Static {
	s := Static{Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), OS: runtime.GOOS}
	s.Hostname, _ = os.Hostname()
	if hi, err := host.Info(); err == nil {
		s.OS = strings.TrimSpace(hi.Platform + " " + hi.PlatformVersion)
		s.Kernel = hi.KernelVersion
		if s.OS == "" {
			s.OS = hi.OS
		}
	}
	s.Model = model()
	return s
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

func (c *Collector) sample() *Snapshot {
	ctx := context.Background()
	now := time.Now()
	prev := c.prev
	var dt float64
	if prev != nil {
		dt = now.Sub(prev.t).Seconds()
	}
	rate := func(cur, old uint64) float64 {
		if dt <= 0 || cur < old {
			return 0
		}
		return float64(cur-old) / dt
	}

	s := &Snapshot{Time: float64(now.UnixNano()) / 1e9, Interval: c.Interval.Seconds(), Static: c.static,
		Power: []struct{}{}, Temps: []Temp{}, CPUFreq: []CPUFreq{}, Disks: []Disk{}, DiskIO: []DiskIO{}, Net: []NetIf{}}

	if up, err := host.UptimeWithContext(ctx); err == nil {
		s.Uptime = float64(up)
	}
	if l, err := load.AvgWithContext(ctx); err == nil && runtime.GOOS != "windows" {
		s.Load = []float64{l.Load1, l.Load5, l.Load15}
	} else {
		s.Load = []float64{}
	}

	// CPU: porcentaje desde la llamada anterior (gopsutil guarda el estado con interval=0).
	if tot, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(tot) > 0 {
		s.CPU.Total = round1(tot[0])
	}
	if cores, err := cpu.PercentWithContext(ctx, 0, true); err == nil {
		for _, v := range cores {
			s.CPU.Cores = append(s.CPU.Cores, round1(v))
		}
	}
	if s.CPU.Cores == nil {
		s.CPU.Cores = []float64{}
	}
	s.CPUFreq = cpuFreq()

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		s.Memory = Memory{Total: vm.Total, Used: vm.Total - vm.Available, Available: vm.Available,
			Cached: vm.Cached + vm.Buffers}
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		s.Memory.SwapTotal, s.Memory.SwapUsed = sw.Total, sw.Used
	}

	if temps, err := sensors.TemperaturesWithContext(ctx); err == nil || len(temps) > 0 {
		seen := map[string]bool{}
		for _, t := range temps {
			if t.Temperature <= 0 || t.Temperature > 150 || seen[t.SensorKey] {
				continue
			}
			seen[t.SensorKey] = true
			s.Temps = append(s.Temps, Temp{Name: t.SensorKey, C: round1(t.Temperature)})
		}
		sort.Slice(s.Temps, func(i, j int) bool { return s.Temps[i].Name < s.Temps[j].Name })
		if len(s.Temps) > 16 {
			s.Temps = s.Temps[:16]
		}
	}

	cur := &prevSample{t: now, net: map[string][2]uint64{}, disk: map[string][2]uint64{}, procs: map[int32]float64{}}

	states := ifaceStates()
	if ios, err := net.IOCountersWithContext(ctx, true); err == nil {
		for _, io := range ios {
			if skipNet(io.Name) {
				continue
			}
			cur.net[io.Name] = [2]uint64{io.BytesRecv, io.BytesSent}
			n := NetIf{Name: io.Name, State: states[io.Name], RxTotal: io.BytesRecv, TxTotal: io.BytesSent}
			if prev != nil {
				if p, ok := prev.net[io.Name]; ok {
					n.RxBps, n.TxBps = rate(io.BytesRecv, p[0]), rate(io.BytesSent, p[1])
				}
			}
			s.Net = append(s.Net, n)
		}
		sort.Slice(s.Net, func(i, j int) bool { return s.Net[i].Name < s.Net[j].Name })
	}

	if parts, err := disk.PartitionsWithContext(ctx, false); err == nil {
		seen := map[string]bool{}
		for _, p := range parts {
			if seen[p.Device] || !realFS(p) {
				continue
			}
			u, err := disk.UsageWithContext(ctx, p.Mountpoint)
			if err != nil || u.Total == 0 {
				continue
			}
			seen[p.Device] = true
			s.Disks = append(s.Disks, Disk{Device: p.Device, Mount: p.Mountpoint, FS: p.Fstype,
				Total: u.Total, Used: u.Used, Free: u.Free})
		}
	}
	if ios, err := disk.IOCountersWithContext(ctx); err == nil {
		for name, io := range ios {
			if skipDisk(name) {
				continue
			}
			cur.disk[name] = [2]uint64{io.ReadBytes, io.WriteBytes}
			d := DiskIO{Name: name}
			if prev != nil {
				if p, ok := prev.disk[name]; ok {
					d.Read, d.Write = rate(io.ReadBytes, p[0]), rate(io.WriteBytes, p[1])
				}
			}
			s.DiskIO = append(s.DiskIO, d)
		}
		sort.Slice(s.DiskIO, func(i, j int) bool { return s.DiskIO[i].Name < s.DiskIO[j].Name })
	}

	s.Procs = c.procs(ctx, prev, cur, dt, s.Memory.Total)
	c.prev = cur
	return s
}

func (c *Collector) procs(ctx context.Context, prev, cur *prevSample, dt float64, memTotal uint64) Procs {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return Procs{Top: []Proc{}}
	}
	type cand struct {
		p   *process.Process
		cpu float64
		rss uint64
	}
	cands := make([]cand, 0, len(ps))
	for _, p := range ps {
		t, err := p.TimesWithContext(ctx)
		if err != nil {
			continue
		}
		total := t.User + t.System
		cur.procs[p.Pid] = total
		var pct float64
		if prev != nil && dt > 0 {
			if old, ok := prev.procs[p.Pid]; ok && total >= old {
				pct = (total - old) / dt * 100
			}
		}
		var rss uint64
		if mi, err := p.MemoryInfoWithContext(ctx); err == nil {
			rss = mi.RSS
		}
		cands = append(cands, cand{p, pct, rss})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].cpu != cands[j].cpu {
			return cands[i].cpu > cands[j].cpu
		}
		return cands[i].rss > cands[j].rss
	})
	if len(cands) > c.TopN {
		cands = cands[:c.TopN]
	}
	top := make([]Proc, 0, len(cands))
	for _, k := range cands {
		pr := Proc{PID: k.p.Pid, CPU: round1(k.cpu), RSS: k.rss}
		pr.Name, _ = k.p.NameWithContext(ctx)
		pr.User = c.username(ctx, k.p)
		if st, err := k.p.StatusWithContext(ctx); err == nil && len(st) > 0 {
			pr.State = st[0]
		}
		if memTotal > 0 {
			pr.Mem = round1(100 * float64(k.rss) / float64(memTotal))
		}
		top = append(top, pr)
	}
	return Procs{Count: len(ps), Top: top}
}

// username con cache por PID (en Windows resolver el usuario es caro).
func (c *Collector) username(ctx context.Context, p *process.Process) string {
	if u, ok := c.users[p.Pid]; ok {
		return u
	}
	u, err := p.UsernameWithContext(ctx)
	if err != nil {
		u = "?"
	}
	if i := strings.LastIndex(u, `\`); i >= 0 {
		u = u[i+1:]
	}
	if len(c.users) > 4096 {
		c.users = map[int32]string{}
	}
	c.users[p.Pid] = u
	return u
}

var skipNetPrefixes = []string{"lo", "veth", "br-", "docker", "virbr", "awdl", "llw", "utun", "anpi", "gif", "stf",
	"ap1", "bridge", "isatap", "teredo", "loopback", "pseudo"}

func skipNet(name string) bool {
	n := strings.ToLower(name)
	for _, p := range skipNetPrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func skipDisk(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "md"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	// Solo discos completos en Linux (sin particiones).
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/sys/block/" + name); err != nil {
			return true
		}
		return strings.Contains(name, "boot")
	}
	return false
}

var realFSTypes = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true,
	"vfat": true, "exfat": true, "f2fs": true, "zfs": true, "ntfs": true, "ntfs3": true, "fuseblk": true,
	"apfs": true, "hfs": true, "refs": true, "fat32": true, "msdos": true}

func realFS(p disk.PartitionStat) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if !realFSTypes[strings.ToLower(p.Fstype)] {
		return false
	}
	if runtime.GOOS == "darwin" {
		// APFS expone varios volumenes del sistema; basta con / y /Volumes/*.
		return p.Mountpoint == "/" || strings.HasPrefix(p.Mountpoint, "/Volumes/")
	}
	return strings.HasPrefix(p.Device, "/dev/")
}
