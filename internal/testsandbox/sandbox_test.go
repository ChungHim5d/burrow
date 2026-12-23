package testsandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxEnvPointsInsideRoot(t *testing.T) {
	sb := New(t)
	if err := sb.CheckEnv(); err != nil {
		t.Fatalf("CheckEnv: %v", err)
	}
	for _, p := range []string{sb.Home, sb.AppData, sb.LocalAppData, sb.Temp, sb.MoPath} {
		if err := sb.Check(p); err != nil {
			t.Fatalf("inside path %s rejected: %v", p, err)
		}
	}
	if _, err := os.Stat(sb.MoPath); err != nil {
		t.Fatalf("fake mo not installed: %v", err)
	}
}

func TestGuardRejectsOutsideAndRealProfile(t *testing.T) {
	sb := New(t)
	outside := sb.OutsideDir(t)
	if err := sb.Check(outside); err == nil {
		t.Fatalf("path outside sandbox root must be rejected: %s", outside)
	}
	if err := sb.Check(filepath.Join(outside, "x.txt")); err == nil {
		t.Fatal("file outside sandbox root must be rejected")
	}
	if sb.realProfile != "" {
		if err := sb.Check(sb.realProfile); err == nil {
			t.Fatalf("real profile %s must be rejected", sb.realProfile)
		}
		parent := filepath.Dir(sb.realProfile)
		if err := sb.Check(parent); err == nil {
			t.Fatalf("path containing the real profile (%s) must be rejected", parent)
		}
		if err := sb.Check(filepath.Join(sb.realProfile, ".config", "mole", "whitelist.txt")); err == nil {
			t.Fatal("real whitelist.txt path must be rejected")
		}
	}
	if err := sb.Check(""); err == nil {
		t.Fatal("empty path must be rejected")
	}
}

func TestGuardPanicAbortsTest(t *testing.T) {
	sb := New(t)
	outside := filepath.Join(sb.OutsideDir(t), "escape.txt")
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("GuardPanic must panic on a path outside the sandbox")
		}
		if !strings.Contains(r.(string), "SANDBOX GUARD ABORT") {
			t.Fatalf("panic message = %v", r)
		}
	}()
	sb.GuardPanic("write", outside)
}

func TestGuardRejectsJunctionEscape(t *testing.T) {
	sb := New(t)
	outside := sb.OutsideDir(t)
	link := filepath.Join(sb.Root, "link")
	// mklink /J needs cmd; junctions need no special privilege.
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, outside)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
	if err := sb.Check(filepath.Join(link, "file.txt")); err == nil {
		t.Fatal("junction escaping the sandbox root must be rejected")
	}
}

func TestFakeMoLogsAndRefusesOutsideRoot(t *testing.T) {
	sb := New(t)
	// Version is supported.
	out, err := exec.Command(sb.MoPath, "--version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Mole version") {
		t.Fatalf("fake mo --version: %v %s", err, out)
	}
	// Real clean without BURROW_SANDBOX_ROOT exits 99.
	cmd := exec.Command(sb.MoPath, "clean")
	cmd.Env = []string{"FAKEMO_CONFIG=" + sb.ConfigPath, "FAKEMO_LOG=" + sb.LogPath, "USERPROFILE=" + sb.Home}
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 99 {
		t.Fatalf("real clean without sandbox root: err=%v, want exit 99", err)
	}
	// Real clean with a target outside the root exits 99.
	if err := sb.SetMoConfig(MoConfig{RealDelete: []string{filepath.Join(sb.OutsideDir(t), "not-sandbox.txt")}}); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(sb.MoPath, "clean")
	cmd.Env = append(os.Environ(), sb.MoEnv()...)
	cmd.Env = append(cmd.Env, "BURROW_SANDBOX_ROOT="+sb.Root)
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 99 {
		t.Fatalf("real clean with outside target: err=%v, want exit 99", err)
	}
	calls := sb.Calls()
	if len(calls) < 3 || calls[0].Args[0] != "--version" || calls[1].Args[0] != "clean" {
		t.Fatalf("calls not logged: %+v", calls)
	}
}

func TestFakeRecycleBinAndRegistryStayInSandbox(t *testing.T) {
	sb := New(t)
	f := filepath.Join(sb.Root, "junk.txt")
	if err := sb.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rb := NewFakeRecycle(sb)
	names, err := rb.Recycle([]string{f})
	if err != nil || len(names) != 1 {
		t.Fatalf("recycle: %v %v", names, err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("recycled file still present")
	}
	if _, err := rb.Recycle([]string{filepath.Join(sb.OutsideDir(t), "outside.txt")}); err == nil {
		t.Fatal("fake recycle must refuse paths outside the sandbox")
	}
	reg := NewFakeRegistry()
	reg.Data[`HKCU\Software\Demo`] = map[string]string{"DisplayName": "Demo"}
	if v, ok, _ := reg.GetString(`HKCU\Software\Demo`, "DisplayName"); !ok || v != "Demo" {
		t.Fatalf("registry get = %q %v", v, ok)
	}
	_ = reg.DeleteKey(`HKCU\Software\Demo`)
	if _, ok, _ := reg.GetString(`HKCU\Software\Demo`, "DisplayName"); ok {
		t.Fatal("registry key not deleted")
	}
}
