package appview

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"Burrow/internal/mole"
)

// StatusView matches window.DATA.status used by the frontend.
type StatusView struct {
	HealthScore    *float64      `json:"health_score"`
	HealthScoreMsg *string       `json:"health_score_msg"`
	Uptime         *string       `json:"uptime"`
	CPU            CPUView       `json:"cpu"`
	Memory         MemoryView    `json:"memory"`
	Disks          []DiskView    `json:"disks"`
	Network        []NetworkView `json:"network"`
	TopProcesses   []ProcessView `json:"top_processes"` // nil means Mole has not sent the list yet
}

// CPUView is status.cpu.
type CPUView struct {
	Usage     *float64 `json:"usage"`
	CoreCount *int     `json:"core_count"`
}

// MemoryView is status.memory; sizes are bytes.
type MemoryView struct {
	Used        *float64 `json:"used"`
	Total       *float64 `json:"total"`
	UsedPercent *float64 `json:"used_percent"`
}

// DiskView is one status.disks entry. Mount is the drive letter only ("C"),
// which the frontend draws as "Drive C".
type DiskView struct {
	Mount       string   `json:"mount"`
	Used        *float64 `json:"used"`
	Total       *float64 `json:"total"`
	UsedPercent *float64 `json:"used_percent"`
}

// NetworkView is the adapter chosen for the Network meter.
type NetworkView struct {
	Name      *string  `json:"name"`
	RxRateMBS *float64 `json:"rx_rate_mbs"`
	TxRateMBS *float64 `json:"tx_rate_mbs"`
}

// ProcessView is one top_processes entry.
type ProcessView struct {
	Name        string   `json:"name"`
	PID         *int     `json:"pid"`
	MemoryBytes *int64   `json:"memory_bytes"`
	CPU         *float64 `json:"cpu"`
}

// RecentView holds the short in-memory graphs.
type RecentView struct {
	CPU     []float64 `json:"cpu"`
	Memory  []float64 `json:"memory"`
	Network []float64 `json:"network"`
}

// StatusPayload is what the frontend receives when it polls status.
type StatusPayload struct {
	Status  *StatusView `json:"status"`
	Recent  RecentView  `json:"recent"`
	Drives  []DriveInfo `json:"drives"`
	Error   string      `json:"error"`
	Missing bool        `json:"missing"`
	Paused  bool        `json:"paused"`
}

const recentMax = 30

// StatusState keeps the latest converted sample and short graphs. It is safe
// for concurrent use.
type StatusState struct {
	mu      sync.Mutex
	picker  NetworkPicker
	cpu     []float64
	memory  []float64
	network []float64
	latest  *StatusView
	errMsg  string
	missing bool
	paused  bool
}

// NewStatusState returns an empty status state.
func NewStatusState() *StatusState {
	return &StatusState{}
}

// Apply converts one Mole sample and appends to the in-memory graphs.
func (s *StatusState) Apply(st mole.Status) {
	chosen := s.picker.Pick(st.Network.Value, st.Network.OK)
	view := convertStatus(st, chosen)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = &view
	s.errMsg = ""
	s.missing = false
	if view.CPU.Usage != nil && finite(*view.CPU.Usage) {
		s.cpu = appendRecent(s.cpu, *view.CPU.Usage)
	}
	if view.Memory.UsedPercent != nil && finite(*view.Memory.UsedPercent) {
		s.memory = appendRecent(s.memory, *view.Memory.UsedPercent)
	} else if view.Memory.Used != nil && view.Memory.Total != nil && *view.Memory.Total > 0 {
		s.memory = appendRecent(s.memory, *view.Memory.Used / *view.Memory.Total * 100)
	}
	if len(view.Network) > 0 && view.Network[0].RxRateMBS != nil && finite(*view.Network[0].RxRateMBS) {
		s.network = appendRecent(s.network, *view.Network[0].RxRateMBS)
	}
}

// SetError records a stream error for the frontend.
func (s *StatusState) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.errMsg = ""
		s.missing = false
		return
	}
	s.errMsg = err.Error()
	s.missing = errors.Is(err, mole.ErrNotInstalled)
}

// SetPaused notes that status collection is paused because the window is
// minimised.
func (s *StatusState) SetPaused(p bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = p
}

// Payload returns a copy of the latest state.
func (s *StatusState) Payload() StatusPayload {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := StatusPayload{
		Recent: RecentView{
			CPU:     append([]float64{}, s.cpu...),
			Memory:  append([]float64{}, s.memory...),
			Network: append([]float64{}, s.network...),
		},
		Error:   s.errMsg,
		Missing: s.missing,
		Paused:  s.paused,
	}
	if p.Recent.CPU == nil {
		p.Recent.CPU = []float64{}
	}
	if p.Recent.Memory == nil {
		p.Recent.Memory = []float64{}
	}
	if p.Recent.Network == nil {
		p.Recent.Network = []float64{}
	}
	if s.latest != nil {
		cp := *s.latest
		cp.Disks = append([]DiskView{}, s.latest.Disks...)
		cp.Network = append([]NetworkView{}, s.latest.Network...)
		if s.latest.TopProcesses != nil {
			cp.TopProcesses = append([]ProcessView{}, s.latest.TopProcesses...)
		} else {
			cp.TopProcesses = nil
		}
		p.Status = &cp
	}
	return p
}

func appendRecent(values []float64, v float64) []float64 {
	values = append(values, v)
	if len(values) > recentMax {
		values = append([]float64{}, values[len(values)-recentMax:]...)
	}
	return values
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func convertStatus(st mole.Status, net []NetworkView) StatusView {
	v := StatusView{
		HealthScore:    optFloat(st.HealthScore),
		HealthScoreMsg: optText(st.HealthScoreMsg),
		Uptime:         optText(st.Uptime),
		CPU: CPUView{
			Usage: optFloat(st.CPU.Usage),
		},
		Memory: MemoryView{
			Used:        optFloat(st.Memory.Used),
			Total:       optFloat(st.Memory.Total),
			UsedPercent: optFloat(st.Memory.UsedPercent),
		},
		Disks:   []DiskView{},
		Network: []NetworkView{},
	}
	if st.CPU.CoreCount.OK {
		v.CPU.CoreCount = intPtr(st.CPU.CoreCount.Value)
	} else if st.CPU.Logical.OK {
		v.CPU.CoreCount = intPtr(st.CPU.Logical.Value)
	}
	if net == nil {
		net = []NetworkView{}
	}
	v.Network = net

	if st.Disks.OK {
		cIndex := -1
		for _, d := range st.Disks.Value {
			if !d.Mount.OK || strings.TrimSpace(d.Mount.Value) == "" {
				continue
			}
			dv := DiskView{
				Mount:       MountLabel(d.Mount.Value),
				Used:        optFloat(d.Used),
				Total:       optFloat(d.Total),
				UsedPercent: optFloat(d.UsedPercent),
			}
			if dv.Mount == "C" && cIndex < 0 {
				cIndex = len(v.Disks)
			}
			v.Disks = append(v.Disks, dv)
		}
		if cIndex > 0 {
			// Keep C: first: the status screen shows the system drive.
			cDisk := v.Disks[cIndex]
			rest := make([]DiskView, 0, len(v.Disks))
			rest = append(rest, cDisk)
			rest = append(rest, v.Disks[:cIndex]...)
			rest = append(rest, v.Disks[cIndex+1:]...)
			v.Disks = rest
		}
	}

	if st.TopProcesses.OK {
		// Mole reports top_processes[].cpu as a percentage of one logical
		// processor. Divide by logical_cpu so the screen matches Task Manager;
		// without logical_cpu the percentage is Unknown rather than a guess.
		logical := 0
		if st.CPU.Logical.OK && st.CPU.Logical.Value > 0 {
			logical = st.CPU.Logical.Value
		}
		procs := make([]ProcessView, 0, len(st.TopProcesses.Value))
		for _, p := range st.TopProcesses.Value {
			name := mole.Unknown
			if p.Name.OK && strings.TrimSpace(p.Name.Value) != "" {
				name = p.Name.Value
			}
			pv := ProcessView{Name: name}
			if p.PID.OK && p.PID.Value > 0 {
				pv.PID = intPtr(p.PID.Value)
			}
			if logical > 0 && p.CPU.OK && finite(p.CPU.Value) {
				normalized := p.CPU.Value / float64(logical)
				pv.CPU = &normalized
			}
			if p.MemoryBytes.OK {
				m := p.MemoryBytes.Value
				pv.MemoryBytes = &m
			}
			procs = append(procs, pv)
		}
		v.TopProcesses = procs
	} else {
		v.TopProcesses = nil
	}
	return v
}

// MountLabel turns Mole's disk mount ("C:\" or "C:") into "C" for display.
func MountLabel(mount string) string {
	m := strings.TrimSpace(mount)
	m = strings.TrimRight(m, `\/`)
	if len(m) == 2 && m[1] == ':' {
		return m[:1]
	}
	return m
}

// NetworkPicker chooses one adapter and stays on it until another one is
// clearly busier for two samples in a row (hysteresis), so the meter does not
// flicker between adapters.
type NetworkPicker struct {
	current         string
	challenger      string
	challengerCount int
}

var virtualMarkers = []string{
	"vethernet", "virtual", "vmware", "vbox", "hyper-v", "hyperv", "loopback",
	"teredo", "isatap", "pseudo", "bluetooth", "wintun", "wireguard", "tailscale",
	"zerotier", "openvpn", "tap-windows", "tap adapter", "npcap", "docker", "vpn",
	"wi-fi direct", "wan miniport", "kernel debug", "bridge", "utun", "hamachi",
	"radmin", "mullvad", "nordlynx", "tunnel",
}

// IsVirtualAdapter reports whether an adapter name looks like a virtual one.
func IsVirtualAdapter(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	for _, m := range virtualMarkers {
		if strings.Contains(n, m) {
			return true
		}
	}
	return false
}

type adapterScore struct {
	idx   int
	key   string
	score float64
}

func adapterScores(nets []mole.Network) []adapterScore {
	out := make([]adapterScore, 0, len(nets))
	for i, n := range nets {
		name := ""
		if n.Name.OK {
			name = strings.TrimSpace(n.Name.Value)
		}
		key := name
		if key == "" {
			key = fmt.Sprintf("#%d", i)
		}
		score := 0.0
		if n.RxRateMBS.OK && finite(n.RxRateMBS.Value) {
			score += n.RxRateMBS.Value
		}
		if n.TxRateMBS.OK && finite(n.TxRateMBS.Value) {
			score += n.TxRateMBS.Value
		}
		out = append(out, adapterScore{idx: i, key: key, score: score})
	}
	return out
}

// Pick returns the chosen adapter as a one-element slice, or nil when Mole
// sent no adapters. ok is false when the network field was null/missing.
func (p *NetworkPicker) Pick(nets []mole.Network, ok bool) []NetworkView {
	if !ok || len(nets) == 0 {
		return nil
	}
	scores := adapterScores(nets)
	candidates := make([]adapterScore, 0, len(scores))
	for i, s := range scores {
		name := ""
		if nets[i].Name.OK {
			name = strings.TrimSpace(nets[i].Name.Value)
		}
		if name == "" {
			continue
		}
		if IsVirtualAdapter(name) {
			continue
		}
		candidates = append(candidates, s)
	}
	if len(candidates) == 0 {
		// Every named adapter looked virtual, or none had a name: fall back
		// to all adapters so the meter still has data.
		candidates = scores
	}
	if len(candidates) == 0 {
		return nil
	}

	var chosen adapterScore
	found := false
	for _, c := range candidates {
		if c.key == p.current {
			chosen, found = c, true
			break
		}
	}
	if !found {
		chosen = busiest(candidates, "")
		p.current = chosen.key
		p.challenger = ""
		p.challengerCount = 0
	} else {
		other := busiest(candidates, chosen.key)
		if other.score > chosen.score*1.5+0.5 {
			if p.challenger == other.key {
				p.challengerCount++
			} else {
				p.challenger = other.key
				p.challengerCount = 1
			}
			if p.challengerCount >= 2 {
				chosen = other
				p.current = chosen.key
				p.challenger = ""
				p.challengerCount = 0
			}
		} else {
			p.challenger = ""
			p.challengerCount = 0
		}
	}

	n := nets[chosen.idx]
	return []NetworkView{{
		Name:      optText(n.Name),
		RxRateMBS: optFloat(n.RxRateMBS),
		TxRateMBS: optFloat(n.TxRateMBS),
	}}
}

func busiest(cands []adapterScore, skipKey string) adapterScore {
	var best adapterScore
	have := false
	for _, c := range cands {
		if c.key == skipKey {
			continue
		}
		if !have || c.score > best.score {
			best, have = c, true
		}
	}
	return best
}
