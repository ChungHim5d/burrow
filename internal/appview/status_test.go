package appview

import (
	"errors"
	"testing"

	"Burrow/internal/mole"
)

func optF(v float64) mole.Opt[float64] { return mole.Opt[float64]{Value: v, OK: true} }
func optS(v string) mole.Opt[string]   { return mole.Opt[string]{Value: v, OK: true} }

func TestStatusConversionFromTestdata(t *testing.T) {
	samples := parseStatusFixture(t, "status.ndjson")
	if len(samples) < 2 {
		t.Fatalf("need at least 2 samples, got %d", len(samples))
	}
	st := NewStatusState()
	st.Apply(samples[0])
	p := st.Payload()
	if p.Status == nil {
		t.Fatal("status is nil after Apply")
	}
	if p.Status.TopProcesses != nil {
		t.Fatalf("first sample top_processes should stay nil, got %v", p.Status.TopProcesses)
	}
	if len(p.Status.Disks) == 0 || p.Status.Disks[0].Mount != "C" {
		t.Fatalf("mount C:\\ should convert to C, got %+v", p.Status.Disks)
	}
	if p.Status.HealthScore == nil || *p.Status.HealthScore != 92 {
		t.Fatalf("health score = %v, want 92", p.Status.HealthScore)
	}
	if p.Status.Memory.Used == nil || *p.Status.Memory.Used != 4294967296 {
		t.Fatalf("memory used = %v", p.Status.Memory.Used)
	}
	if p.Status.CPU.CoreCount == nil || *p.Status.CPU.CoreCount != 8 {
		t.Fatalf("core count = %v, want 8", p.Status.CPU.CoreCount)
	}
	if len(p.Status.Network) != 1 || p.Status.Network[0].Name == nil || *p.Status.Network[0].Name != "以太网" {
		t.Fatalf("network = %+v, want 以太网 (non-virtual)", p.Status.Network)
	}
	if len(p.Recent.CPU) != 1 || len(p.Recent.Memory) != 1 || len(p.Recent.Network) != 1 {
		t.Fatalf("recent graphs not appended: %+v", p.Recent)
	}

	// Find a sample that has top_processes so the table conversion is checked.
	found := false
	for _, s := range samples[1:] {
		if s.TopProcesses.OK {
			st.Apply(s)
			p = st.Payload()
			if p.Status.TopProcesses == nil {
				t.Fatal("top_processes known but converted to nil")
			}
			if len(p.Status.TopProcesses) == 0 {
				t.Fatal("top_processes known but empty")
			}
			// Mole's cpu is a percentage of one logical processor (12.5 with
			// logical_cpu 8 in the fixture): divide so it matches Task Manager.
			if len(p.Status.TopProcesses) == 0 || p.Status.TopProcesses[0].CPU == nil {
				t.Fatalf("first process CPU is Unknown: %+v", p.Status.TopProcesses)
			}
			if got, want := *p.Status.TopProcesses[0].CPU, 12.5/8.0; got != want {
				t.Fatalf("process cpu = %v, want %v (raw divided by logical_cpu)", got, want)
			}
			for _, pr := range p.Status.TopProcesses {
				if pr.Name == "" || pr.CPU == nil || pr.MemoryBytes == nil {
					t.Fatalf("incomplete process %+v", pr)
				}
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no sample with top_processes in testdata")
	}
}

func TestStatusNullsBecomeUnknown(t *testing.T) {
	samples := parseStatusFixture(t, "status-null.ndjson")
	st := NewStatusState()
	st.Apply(samples[0])
	p := st.Payload()
	s := p.Status
	if s.TopProcesses != nil {
		t.Fatal("null top_processes must stay nil (loading line, not empty table)")
	}
	if s.Memory.Used != nil || s.Memory.UsedPercent != nil {
		t.Fatalf("null memory must be nil, got %+v", s.Memory)
	}
	if s.CPU.CoreCount == nil || *s.CPU.CoreCount != 8 {
		t.Fatalf("core_count null should fall back to logical_cpu 8, got %v", s.CPU.CoreCount)
	}
	if s.Disks[0].Mount != "C" {
		t.Fatalf("mount = %q", s.Disks[0].Mount)
	}
	if s.Disks[0].Used != nil {
		t.Fatal("null disk used must be nil")
	}
	if len(s.Network) != 1 || s.Network[0].RxRateMBS != nil || s.Network[0].TxRateMBS == nil {
		t.Fatalf("null rx must stay nil: %+v", s.Network)
	}
	if len(p.Recent.Memory) != 0 {
		t.Fatalf("unknown memory must not add a graph point: %v", p.Recent.Memory)
	}
}

func TestStatusErrorMissing(t *testing.T) {
	st := NewStatusState()
	st.SetError(errors.Join(errors.New("x"), mole.ErrNotInstalled))
	p := st.Payload()
	if !p.Missing || p.Error == "" {
		t.Fatalf("expected missing + error, got %+v", p)
	}
	st.SetError(errors.New("bad output"))
	p = st.Payload()
	if p.Missing || p.Error == "" {
		t.Fatalf("expected error without missing, got %+v", p)
	}
}

func TestMountLabel(t *testing.T) {
	cases := map[string]string{
		`C:\`:  "C",
		`c:`:   "c",
		`D:\`:  "D",
		`E:`:   "E",
		`/mnt`: "/mnt",
	}
	for in, want := range cases {
		if got := MountLabel(in); got != want {
			t.Errorf("MountLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func net(name string, rx, tx float64) mole.Network {
	return mole.Network{Name: optS(name), RxRateMBS: optF(rx), TxRateMBS: optF(tx)}
}

func TestNetworkPickerStickyAndVirtual(t *testing.T) {
	var p NetworkPicker
	sample := func() []NetworkView {
		return p.Pick([]mole.Network{
			net("Ethernet 3", 2.0, 0.1),
			net("Ethernet 4", 0.5, 0.0),
			net("vEthernet (WSL (Hyper-V firewall))", 50.0, 20.0),
			net("VMware Network Adapter VMnet8", 40.0, 0.0),
		}, true)
	}
	got := sample()
	if len(got) != 1 || *got[0].Name != "Ethernet 3" {
		t.Fatalf("first pick = %+v, want Ethernet 3", got)
	}

	// Virtual adapters busy: must stay on the non-virtual adapter.
	got = p.Pick([]mole.Network{
		net("Ethernet 3", 0.1, 0.0),
		net("Ethernet 4", 0.0, 0.0),
		net("vEthernet (WSL (Hyper-V firewall))", 90.0, 20.0),
	}, true)
	if len(got) != 1 || *got[0].Name != "Ethernet 3" {
		t.Fatalf("virtual adapter must not be chosen: %+v", got)
	}

	// Ethernet 4 becomes clearly busier: first sample only challenges.
	busy4 := []mole.Network{
		net("Ethernet 3", 0.1, 0.0),
		net("Ethernet 4", 5.0, 0.0),
	}
	got = p.Pick(busy4, true)
	if *got[0].Name != "Ethernet 3" {
		t.Fatalf("switched after one sample (no hysteresis): %+v", got)
	}
	got = p.Pick(busy4, true)
	if *got[0].Name != "Ethernet 4" {
		t.Fatalf("did not switch after two clearly busy samples: %+v", got)
	}

	// Small fluctuation must not switch back.
	got = p.Pick([]mole.Network{
		net("Ethernet 3", 3.0, 0.0),
		net("Ethernet 4", 5.0, 0.0),
	}, true)
	if *got[0].Name != "Ethernet 4" {
		t.Fatalf("switched on small fluctuation: %+v", got)
	}

	// Single spike below threshold resets the challenger.
	spike := []mole.Network{net("Ethernet 4", 1.0, 0.0), net("Ethernet 3", 20.0, 0.0)}
	_ = p.Pick(spike, true)
	got = p.Pick([]mole.Network{net("Ethernet 4", 0.0, 0.0), net("Ethernet 3", 0.1, 0.0)}, true)
	if *got[0].Name != "Ethernet 4" {
		t.Fatalf("switched on a single spike: %+v", got)
	}

	// All adapters virtual: fall back to the busiest one rather than none.
	var p2 NetworkPicker
	got = p2.Pick([]mole.Network{
		net("vEthernet (Default Switch)", 1.0, 0.0),
		net("VMware Network Adapter VMnet1", 4.0, 0.0),
	}, true)
	if len(got) != 1 || *got[0].Name != "VMware Network Adapter VMnet1" {
		t.Fatalf("fallback to busiest virtual = %+v", got)
	}

	// Null network field: empty result, no panic.
	if got := p.Pick(nil, false); got != nil {
		t.Fatalf("ok=false should return nil, got %+v", got)
	}
}

func TestRecentGraphsCapped(t *testing.T) {
	st := NewStatusState()
	base := parseStatusFixture(t, "status.ndjson")[0]
	for i := 0; i < recentMax+10; i++ {
		base.CPU.Usage = optF(float64(i))
		st.Apply(base)
	}
	p := st.Payload()
	if len(p.Recent.CPU) != recentMax {
		t.Fatalf("cpu graph len = %d, want %d", len(p.Recent.CPU), recentMax)
	}
	if p.Recent.CPU[0] != 10 || p.Recent.CPU[recentMax-1] != float64(recentMax+9) {
		t.Fatalf("graph should keep the newest %d values, got %v", recentMax, p.Recent.CPU)
	}
	// Payload copies must not alias internal state.
	p.Recent.CPU[0] = -1
	p2 := st.Payload()
	if p2.Recent.CPU[0] == -1 {
		t.Fatal("payload slices alias internal state")
	}
}

func TestProcessCPUUnknownWithoutLogicalCPU(t *testing.T) {
	samples := parseStatusFixture(t, "status.ndjson")
	st := NewStatusState()
	base := samples[1]
	if !base.TopProcesses.OK {
		t.Fatal("fixture sample 1 should have top_processes")
	}
	// Missing logical_cpu: process CPU must be Unknown (nil), not raw cpu.
	missing := base
	missing.CPU.Logical = mole.Opt[int]{}
	st.Apply(missing)
	p := st.Payload()
	for _, pr := range p.Status.TopProcesses {
		if pr.CPU != nil {
			t.Fatalf("cpu = %v with missing logical_cpu, want Unknown", *pr.CPU)
		}
	}
	// Zero logical_cpu is also unusable.
	zero := base
	zero.CPU.Logical = mole.Opt[int]{Value: 0, OK: true}
	st.Apply(zero)
	p = st.Payload()
	for _, pr := range p.Status.TopProcesses {
		if pr.CPU != nil {
			t.Fatalf("cpu = %v with zero logical_cpu, want Unknown", *pr.CPU)
		}
	}
}
