package generate

import (
	"fmt"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/tracepoints"
)

// TestSampleHookInCommittedHandlers pins where the committed artifact calls
// sample.c's hooks (decision #86): the holding one in the enter and the
// settling one in the exit of each sampled call, the flush in the enters that
// give a descriptor number away, and nowhere else. Each comes behind the
// scope gate and ahead of the clock read and every other hook but the
// descriptor filter's and the address one, and is exactly what the generator
// renders.
func TestSampleHookInCommittedHandlers(t *testing.T) {
	artifact, err := readGeneratedTracepointsC()
	if err != nil {
		t.Fatalf("read generated tracepoints C: %v", err)
	}
	for call, want := range map[string]int{"iormesh_sample_holds(": len(sampledCalls),
		"iormesh_sample_settles(": len(sampledCalls), "iormesh_sample_flush_fd(": len(sampleFlushArg)} {
		if got := strings.Count(artifact, call); got != want {
			t.Errorf("artifact calls %s %d times, want %d", call, got, want)
		}
	}
	for syscall := range sampledCalls {
		checkSampleHook(t, artifact, handlerSpec{name: "sys_enter_" + syscall, isEnter: true})
		checkSampleHook(t, artifact, handlerSpec{name: "sys_exit_" + syscall,
			enterName: "SYS_ENTER_" + strings.ToUpper(syscall)})
	}
	for syscall := range sampleFlushArg {
		checkSampleHook(t, artifact, handlerSpec{name: "sys_enter_" + syscall, isEnter: true})
	}
}

func checkSampleHook(t *testing.T, artifact string, h handlerSpec) {
	t.Helper()
	var hook strings.Builder
	renderSampleHook(&hook, h)
	body := handlerBody(t, artifact, h.name)
	at := strings.Index(body, hook.String())
	if hook.Len() == 0 || at < strings.Index(body, "if (filter(&pid, &tid))") {
		t.Errorf("%s: hook %q at %d, want it behind the scope gate:\n%s", h.name, hook.String(), at, body)
		return
	}
	for _, earlier := range []string{"iormesh_fd_filter_drops(", "iormesh_addr_on_"} {
		if strings.Index(body, earlier) > at {
			t.Errorf("%s: %s comes after the sampling:\n%s", h.name, earlier, body)
		}
	}
	for _, later := range []string{"bpf_ktime_get_boot_ns()", "ior_exit_enter_state(", "ior_on_syscall_enter",
		"iormesh_rw_on_", "iormesh_seq_on_", "iormesh_stack_on_enter(", "bpf_ringbuf_reserve("} {
		if i := strings.Index(body, later); i >= 0 && i < at {
			t.Errorf("%s: %s comes before the sampling:\n%s", h.name, later, body)
		}
	}
}

// TestSampledCallsAreAttached: every sampled call is one a default run
// traces; a name that is no syscall's would silently never be sampled.
func TestSampledCallsAreAttached(t *testing.T) {
	attached := map[string]bool{}
	for _, name := range tracepoints.DefaultSyscalls() {
		attached[name] = true
	}
	for syscall := range sampledCalls {
		if !attached[syscall] {
			t.Errorf("%s is sampled and not in the default set", syscall)
		}
	}
}

// TestSampleHookFlags: a receive passes its flags, so that a peek is never
// summed; the rest pass none.
func TestSampleHookFlags(t *testing.T) {
	for name, want := range map[string]string{
		"recvfrom": "(__u32)ctx->args[3]", "recvmsg": "(__u32)ctx->args[2]", "sendto": "0", "read": "0",
	} {
		var b strings.Builder
		renderSampleHook(&b, handlerSpec{name: "sys_enter_" + name, isEnter: true})
		call := fmt.Sprintf("iormesh_sample_holds(tid, SYS_ENTER_%s, (__s32)ctx->args[0], %s)",
			strings.ToUpper(name), want)
		if !strings.Contains(b.String(), call) {
			t.Errorf("%s renders %q, want %s", name, b.String(), call)
		}
	}
	for _, name := range []string{"sys_exit_close", "sys_enter_openat", "sys_enter_sendmmsg", "sys_enter_dup"} {
		var b strings.Builder
		renderSampleHook(&b, handlerSpec{name: name, isEnter: strings.HasPrefix(name, "sys_enter_")})
		if b.Len() != 0 {
			t.Errorf("%s renders %q, want nothing", name, b.String())
		}
	}
}
