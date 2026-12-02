package bpf

import (
	"errors"
	"strings"
	"testing"
)

// errNoCmpxchg is a fake probe's refusal.
var errNoCmpxchg = errors.New("unknown atomic op code")

// TestKernelFloor (decision #50): on amd64 a release before 5.12 is
// refused, later ones pass, and one that cannot be read or parsed is not
// refused, as the load then decides; the probe is not asked. On arm64 the
// version says too little (a backported JIT), so the compare-and-exchange
// probe decides, whatever the release. A refusal names the floor, the
// architecture, the reason and the release. The probe is faked: nothing
// runs on arm64 here.
func TestKernelFloor(t *testing.T) {
	for _, c := range []struct {
		arch, release string // release "" is an unreadable file
		probe         error  // the probe's result; arm64 only
		refused       bool
	}{
		{"amd64", "5.11.22-100.fc32.x86_64\n", nil, true},
		{"amd64", "5.8.0", nil, true},
		{"amd64", "4.18.0-553.el8_10.x86_64", nil, true},
		{"amd64", "5.11-rc7", nil, true},
		{"amd64", "5.12.0", nil, false},
		{"amd64", "5.12-rc1", nil, false},
		{"amd64", "5.14.0-741.22.1.el9_9.x86_64\n", nil, false},
		{"amd64", "7.3.4-300.fc45.x86_64", nil, false},
		{"amd64", "", nil, false},
		{"amd64", "not a release", nil, false},
		{"amd64", "5.14.0", errNoCmpxchg, false}, // the probe is not asked
		{"arm64", "5.14.0-741.22.1.el9_9.aarch64", nil, false},
		{"arm64", "5.14.0-741.22.1.el9_9.aarch64", errNoCmpxchg, true},
		{"arm64", "6.12.0", errNoCmpxchg, true},
		{"arm64", "6.12.0", nil, false},
	} {
		files := map[string]string{}
		if c.release != "" {
			files[osReleasePath] = c.release
		}
		asked := false
		probe := func() error { asked = true; return c.probe }
		err := kernelFloor(fakeHintEnv(files, 0), c.arch, probe)
		if refused := err != nil; refused != c.refused {
			t.Errorf("%s %q, probe %v: refused %v (%v), want %v", c.arch, c.release, c.probe, refused, err, c.refused)
			continue
		}
		if asked != (c.arch == "arm64") {
			t.Errorf("%s %q: probe asked %v", c.arch, c.release, asked)
		}
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrKernelTooOld) {
			t.Errorf("%s %q: %v is not ErrKernelTooOld", c.arch, c.release, err)
		}
		floor, name := "5.12", "x86_64"
		if c.arch == "arm64" {
			floor, name = "5.18", "arm64"
		}
		want := "iormesh needs Linux " + floor + " or later on " + name +
			" (BPF compare-and-exchange, decision #50); this kernel is " + strings.TrimSpace(c.release)
		if err.Error() != want {
			t.Errorf("%s %q: message %q, want %q", c.arch, c.release, err, want)
		}
	}
}

// TestOpenRefusesOldKernel: Open checks the floor before it loads
// anything, so an old kernel gets the floor's message and not a verifier
// log.
func TestOpenRefusesOldKernel(t *testing.T) {
	orig := checkKernel
	t.Cleanup(func() { checkKernel = orig })
	checkKernel = func() error {
		return kernelFloor(fakeHintEnv(map[string]string{osReleasePath: "5.10.0"}, 0), "amd64",
			func() error { return nil })
	}
	tr, err := Open(Config{})
	if err == nil {
		_ = tr.Close()
		t.Fatal("Open loaded on a 5.10 kernel")
	}
	if !errors.Is(err, ErrKernelTooOld) {
		t.Fatalf("Open on a 5.10 kernel: %v, want ErrKernelTooOld", err)
	}
}

// TestClocksourceRefused: a tick-resolution clocksource breaks the unique
// bounds and the check of a stranger (decision #51), so the tracer refuses
// it before loading, with a message naming it; an unreadable file is not
// refused.
func TestClocksourceRefused(t *testing.T) {
	for source, refused := range map[string]bool{
		"tsc\n": false, "hpet\n": false, "arch_sys_counter\n": false, "kvm-clock\n": false,
		"jiffies\n": true, "refined-jiffies\n": true, "": false,
	} {
		files := map[string]string{}
		if source != "" {
			files[clocksourcePath] = source
		}
		err := clocksourceCheck(fakeHintEnv(files, 0))
		if (err != nil) != refused || (err != nil && !errors.Is(err, ErrCoarseClock)) {
			t.Errorf("clocksource %q: %v, want refused %v", source, err, refused)
			continue
		}
		want := "iormesh needs a high-resolution clocksource (decision #51); this host's is " +
			strings.TrimSpace(source)
		if err != nil && err.Error() != want {
			t.Errorf("clocksource %q: message %q, want %q", source, err, want)
		}
	}
}
