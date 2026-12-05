package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
)

// TestRunArgv: the context and namespace are explicit on every call, in
// --flag=value form, and the remote argv follows "--" element by element
// — shell metacharacters arrive verbatim, as separate arguments, since
// neither kubectl nor the runtime runs a shell.
func TestRunArgv(t *testing.T) {
	f := newFake(t)
	k := newTestKubectl(t, testTarget())
	argv := []string{"iormesh", "status", "-project", "shop", "$(id)", "a;b", "it's", "two words"}
	out, err := k.Run(context.Background(), argv...)
	if err != nil || string(out) != "ran\n" {
		t.Fatalf("Run = %q, %v", out, err)
	}
	want := slices.Concat([]string{"--context=kind-iormesh", "--namespace=shop",
		"exec", "checkout-7d9f", "--container=iormesh", "--"}, argv)
	if calls := f.calls(t); len(calls) != 1 || !slices.Equal(calls[0], want) {
		t.Errorf("argv\n got %q\nwant %q", calls, want)
	}
}

// TestRunExitStatus: a remote command that ran and failed — stderr ends
// with kubectl exec's "command terminated" line, its code kubectl's
// status — comes back as *exec.ExitError, with kubectl's stderr in the
// message, as the Transport contract asks; also behind a chatty stderr.
func TestRunExitStatus(t *testing.T) {
	for _, chatty := range []string{"", "1"} {
		newFake(t)
		t.Setenv("FAKE_KUBECTL_EXIT", "1")
		t.Setenv("FAKE_KUBECTL_REMOTE", "1")
		t.Setenv("FAKE_KUBECTL_CHATTY", chatty)
		k := newTestKubectl(t, testTarget())
		_, err := k.Run(context.Background(), "test", "-d", "/opt/iormesh/data/traces/shop/ready")
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || errors.Is(err, ErrUnreachable) {
			t.Fatalf("chatty=%q: err = %v, want exit status 1", chatty, err)
		}
		if !strings.Contains(err.Error(), "fake kubectl stderr") {
			t.Errorf("err %q lacks kubectl's stderr", err)
		}
	}
	if _, err := newTestKubectl(t, testTarget()).Run(context.Background()); !errors.Is(err, ErrTransport) {
		t.Errorf("empty argv: %v", err)
	}
}

// TestRunKubectlFailure: kubectl failing on its own (exit 1 without the
// "command terminated" line: forbidden, pod gone, unknown context), or
// with a line whose code is not kubectl's status, is ErrUnreachable and
// never an *exec.ExitError — collect's `test` must not read it as "no".
func TestRunKubectlFailure(t *testing.T) {
	for _, remote := range []string{"", "2"} {
		newFake(t)
		t.Setenv("FAKE_KUBECTL_EXIT", "1")
		t.Setenv("FAKE_KUBECTL_REMOTE", remote)
		_, err := newTestKubectl(t, testTarget()).Run(context.Background(), "test", "-d", "/x")
		var exit *exec.ExitError
		if errors.As(err, &exit) || !errors.Is(err, ErrUnreachable) || !errors.Is(err, federate.ErrTransport) {
			t.Errorf("remote=%q: err = %v, want ErrUnreachable without an ExitError", remote, err)
		}
	}
}

// TestNewRefusesInjection: a pod or container name carrying shell or
// option syntax is refused before any kubectl runs.
func TestNewRefusesInjection(t *testing.T) {
	f := newFake(t)
	for _, n := range []string{"x;touch /tmp/pwned", "$(id)", "--all-namespaces", "-it", "a b"} {
		tg := testTarget()
		tg.Pod = n
		if _, err := New(tg); !errors.Is(err, ErrName) {
			t.Errorf("pod %q: err = %v", n, err)
		}
		tg = testTarget()
		tg.Container = n
		if _, err := New(tg); !errors.Is(err, ErrName) {
			t.Errorf("container %q: err = %v", n, err)
		}
	}
	if calls := f.calls(t); len(calls) != 0 {
		t.Errorf("kubectl ran: %q", calls)
	}
}

// TestPushRefused: the image carries the tracer; nothing is copied in.
func TestPushRefused(t *testing.T) {
	f := newFake(t)
	k := newTestKubectl(t, testTarget())
	if err := k.Push(context.Background(), "stage", "/bin/true"); !errors.Is(err, ErrTransport) {
		t.Errorf("Push: %v", err)
	}
	if calls := f.calls(t); len(calls) != 0 {
		t.Errorf("kubectl ran: %q", calls)
	}
}

// preparedPod is a pod the prepare patch has run on, named and with a
// UID as the API server issues them (checkPod validates the identity a
// tracer there would take).
const preparedPod = `{"metadata":{"name":"checkout-7d9f","uid":"3b1c9a52-7e0d-4c1f-9a8e-2f6d5b4c3a21"},"spec":{
 "volumes":[{"name":"tracefs","hostPath":{"path":"/sys/kernel/tracing","type":"Directory"}},
            {"name":"iormesh-traces","emptyDir":{"sizeLimit":"2Gi"}}],
 "containers":[{"name":"app"}]}}`

// TestDebugArgv: on a prepared pod, Check reads the spec, then one
// `kubectl debug` with the target container, the pinned image, the
// profile and the --custom file — and the tracer argv after "--", ended
// by the pod's disk bounds: no percent limit, 3/4 of its 2Gi emptyDir
// (task df4).
func TestDebugArgv(t *testing.T) {
	f := newFake(t)
	f.pod(t, preparedPod)
	k := newTestKubectl(t, testTarget())
	argv := []string{"iormesh", "run", "-pattern", "java*", "-project", "shop"}
	if err := k.Debug(context.Background(), argv...); err != nil {
		t.Fatal(err)
	}
	calls := f.calls(t)
	if len(calls) != 2 {
		t.Fatalf("calls = %q", calls)
	}
	wantGet := []string{"--context=kind-iormesh", "--namespace=shop", "get", "pod", "checkout-7d9f", "--output=json"}
	if !slices.Equal(calls[0], wantGet) {
		t.Errorf("get argv\n got %q\nwant %q", calls[0], wantGet)
	}
	dbg := calls[1]
	i := slices.IndexFunc(dbg, func(a string) bool { return strings.HasPrefix(a, "--custom=") })
	if i < 0 {
		t.Fatalf("no --custom in %q", dbg)
	}
	want := slices.Concat([]string{"--context=kind-iormesh", "--namespace=shop", "debug", "checkout-7d9f",
		"--container=iormesh", "--target=app", "--image=" + testImage, "--attach=false",
		"--profile=general", dbg[i], "--"}, argv, []string{"-disk-limit", "0", "-disk-max-bytes", "1536MiB"})
	if !slices.Equal(dbg, want) {
		t.Errorf("debug argv\n got %q\nwant %q", dbg, want)
	}
	assertCustom(t, f.custom(t), true, DefaultSELinuxType, DefaultSELinuxLevel)
	// kubectl 1.30 knows --custom only behind this gate (task yb4).
	if g := f.gate(t); g != "true" {
		t.Errorf("debug ran with KUBECTL_DEBUG_CUSTOM_PROFILE=%q, want true", g)
	}
}

// TestDebugPrivileged: the fallback profile is sysadmin, and its custom
// file carries the mounts but no allowPrivilegeEscalation: false (the
// API refuses it beside privileged).
func TestDebugPrivileged(t *testing.T) {
	f := newFake(t)
	f.pod(t, preparedPod)
	tg := testTarget()
	tg.Profile = ProfilePrivileged
	if err := newTestKubectl(t, tg).Debug(context.Background(), "iormesh", "run"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls(t)[1], "--profile=sysadmin") {
		t.Errorf("argv %q lacks --profile=sysadmin", f.calls(t)[1])
	}
	assertCustom(t, f.custom(t), false, "", "")
}

// TestDebugSELinuxType: the minimal profile's custom file carries the
// target's SELinux type and level (task 5h4), the pod's pinned pair as
// the level when given one, no level when the level is empty, and no
// seLinuxOptions at all when the type is empty (task 8h4).
func TestDebugSELinuxType(t *testing.T) {
	for _, se := range [][2]string{
		{"iormesh_container_t", DefaultSELinuxLevel},
		{DefaultSELinuxType, "s0:c19,c249"},
		{DefaultSELinuxType, ""},
		{"", "s0:c19,c249"},
	} {
		f := newFake(t)
		f.pod(t, preparedPod)
		tg := testTarget()
		tg.SELinuxType, tg.SELinuxLevel = se[0], se[1]
		if err := newTestKubectl(t, tg).Debug(context.Background(), "iormesh", "run"); err != nil {
			t.Fatal(err)
		}
		assertCustom(t, f.custom(t), true, se[0], se[1])
	}
}

// assertCustom checks the --custom spec: the two mounts always, #13's
// capability set, no-escalation and the SELinux type seType (no
// seLinuxOptions when "") at level seLevel (no level key when "") only
// for the minimal profile.
func assertCustom(t *testing.T, js string, minimal bool, seType, seLevel string) {
	t.Helper()
	var spec struct {
		SecurityContext struct {
			RunAsUser                *int  `json:"runAsUser"`
			AllowPrivilegeEscalation *bool `json:"allowPrivilegeEscalation"`
			Capabilities             *struct {
				Drop []string `json:"drop"`
				Add  []string `json:"add"`
			} `json:"capabilities"`
			SELinuxOptions *struct {
				Type  string  `json:"type"`
				Level *string `json:"level"`
			} `json:"seLinuxOptions"`
		} `json:"securityContext"`
		VolumeMounts []struct {
			Name, MountPath string
			ReadOnly        bool
		} `json:"volumeMounts"`
	}
	if err := json.Unmarshal([]byte(js), &spec); err != nil {
		t.Fatalf("custom %q: %v", js, err)
	}
	sc := spec.SecurityContext
	if sc.RunAsUser == nil || *sc.RunAsUser != 0 {
		t.Errorf("runAsUser in %s", js)
	}
	if len(spec.VolumeMounts) != 2 || spec.VolumeMounts[0].MountPath != TracefsPath ||
		!spec.VolumeMounts[0].ReadOnly || spec.VolumeMounts[1].MountPath != TracesMount {
		t.Errorf("volume mounts in %s", js)
	}
	if !minimal {
		if sc.AllowPrivilegeEscalation != nil || sc.Capabilities != nil || sc.SELinuxOptions != nil {
			t.Errorf("privileged custom carries the minimal set: %s", js)
		}
		return
	}
	if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.Capabilities == nil ||
		!slices.Equal(sc.Capabilities.Drop, []string{"ALL"}) || !slices.Equal(sc.Capabilities.Add, minimalCaps) {
		t.Errorf("minimal security context in %s", js)
	}
	switch {
	case seType == "" && sc.SELinuxOptions != nil:
		t.Errorf("seLinuxOptions set for an empty type: %s", js)
	case seType == "":
	case sc.SELinuxOptions == nil || sc.SELinuxOptions.Type != seType:
		t.Errorf("seLinuxOptions in %s, want type %s", js, seType)
	case seLevel == "" && sc.SELinuxOptions.Level != nil:
		t.Errorf("seLinuxOptions in %s carries a level, want none", js)
	case seLevel != "" && (sc.SELinuxOptions.Level == nil || *sc.SELinuxOptions.Level != seLevel):
		t.Errorf("seLinuxOptions in %s, want level %s", js, seLevel)
	}
}

// TestDebugRefusesUnprepared: a pod without #13's volumes (or with them
// of the wrong kind), a user-namespaced pod, an unknown app container
// and a pod already carrying a tracer (debug container or sidecar: one
// tracer per pod) are refused — only the
// `get` ran, never a `debug`.
func TestDebugRefusesUnprepared(t *testing.T) {
	cases := map[string]struct {
		pod  string
		want error
	}{
		"no volumes": {`{"spec":{"containers":[{"name":"app"}]}}`, ErrUnprepared},
		"no traces": {`{"spec":{"volumes":[{"name":"tracefs","hostPath":{"path":"/sys/kernel/tracing"}}],
			"containers":[{"name":"app"}]}}`, ErrUnprepared},
		"wrong tracefs path": {strings.Replace(preparedPod, `"/sys/kernel/tracing"`, `"/"`, 1), ErrUnprepared},
		"unbounded emptyDir": {strings.Replace(preparedPod, `{"sizeLimit":"2Gi"}`, `{}`, 1), ErrUnprepared},
		"traces on hostPath": {strings.Replace(preparedPod, `"emptyDir":{"sizeLimit":"2Gi"}`,
			`"hostPath":{"path":"/var"}`, 1), ErrUnprepared},
		"user namespace":   {strings.Replace(preparedPod, `"spec":{`, `"spec":{"hostUsers":false,`, 1), ErrUnprepared},
		"no app container": {strings.Replace(preparedPod, `"name":"app"`, `"name":"web"`, 1), ErrUnprepared},
		"already debugged": {strings.Replace(preparedPod, `"containers"`,
			`"ephemeralContainers":[{"name":"iormesh"}],"containers"`, 1), ErrTransport},
		"has a sidecar": {strings.Replace(preparedPod, `"containers":[{"name":"app"}]`,
			`"containers":[{"name":"app"},{"name":"iormesh"}]`, 1), ErrTransport},
		// Identities a tracer in the pod would refuse (task 7f4).
		"static pod uid": {strings.Replace(preparedPod, `"3b1c9a52-7e0d-4c1f-9a8e-2f6d5b4c3a21"`,
			`"0f1e2d3c4b5a69788796a5b4c3d2e1f0"`, 1), ErrName},
		"no metadata": {"{" + preparedPod[strings.Index(preparedPod, `"spec"`):], ErrName},
		"fqdn too long": {strings.Replace(preparedPod, `"name":"checkout-7d9f"`,
			`"name":"`+strings.Repeat("a", 200)+`"`, 1), ErrName},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.pod(t, c.pod)
			err := newTestKubectl(t, testTarget()).Debug(context.Background(), "iormesh", "run")
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if name != "no app container" && c.want == ErrUnprepared && !strings.Contains(err.Error(), PreparePatch) {
				t.Errorf("err %q does not name %s", err, PreparePatch)
			}
			if calls := f.calls(t); len(calls) != 1 || calls[0][2] != "get" {
				t.Errorf("calls = %q, want the get alone", calls)
			}
		})
	}
}

// TestSidecarMode: Debug is refused, Check wants the tracer container and
// a shared process namespace.
func TestSidecarMode(t *testing.T) {
	f := newFake(t)
	tg := testTarget()
	tg.Mode = ModeSidecar
	k := newTestKubectl(t, tg)
	if err := k.Debug(context.Background(), "iormesh"); !errors.Is(err, ErrTransport) {
		t.Errorf("Debug in sidecar mode: %v", err)
	}
	f.pod(t, preparedPod)
	if err := k.Check(context.Background()); !errors.Is(err, ErrUnprepared) {
		t.Errorf("sidecar without tracer container: %v", err)
	}
	f.pod(t, strings.Replace(preparedPod, `"containers":[{"name":"app"}]`,
		`"shareProcessNamespace":true,"containers":[{"name":"app"},{"name":"iormesh"}]`, 1))
	if err := k.Check(context.Background()); err != nil {
		t.Errorf("prepared sidecar pod: %v", err)
	}
}

// TestCheckTraceLimit: in debug mode Check refuses a sizeLimit TraceCap
// cannot use — the debug tracer's byte cap comes from it — and accepts
// any byte-size form; a sidecar's cap is its patch's, so sidecar mode
// takes any sizeLimit (task 5g4).
func TestCheckTraceLimit(t *testing.T) {
	f := newFake(t)
	sidecar := testTarget()
	sidecar.Mode = ModeSidecar
	for limit, debugOK := range map[string]bool{"2G": true, "2147483648": true, "128Mi": true,
		"127Mi": false, "2m": false} {
		pod := strings.Replace(preparedPod, `"sizeLimit":"2Gi"`, `"sizeLimit":"`+limit+`"`, 1)
		f.pod(t, pod)
		err := newTestKubectl(t, testTarget()).Check(context.Background())
		if debugOK && err != nil {
			t.Errorf("debug, %s: %v", limit, err)
		}
		if !debugOK && (!errors.Is(err, ErrUnprepared) || !strings.Contains(err.Error(), limit)) {
			t.Errorf("debug, %s: err = %v, want ErrUnprepared naming it", limit, err)
		}
		f.pod(t, strings.Replace(pod, `"containers":[{"name":"app"}]`,
			`"shareProcessNamespace":true,"containers":[{"name":"app"},{"name":"iormesh"}]`, 1))
		if err := newTestKubectl(t, sidecar).Check(context.Background()); err != nil {
			t.Errorf("sidecar, %s: %v", limit, err)
		}
	}
}
