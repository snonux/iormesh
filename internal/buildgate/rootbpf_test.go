package buildgate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/gatecmd"
)

// rootBPFTestFiles hold the tests `mage bpfRootTest` runs as root: the
// socket tests (M1 step 4) and their tcp_sock fields test (task ve4), the
// loader tests (step 5) and the process-tree and exec-watch tests (M2
// steps 1–2), the Java mark test (task td4) and the data calls' tcp_seq
// tests (task xe4), the tracer in a PID namespace (task 4f4), the stale
// socket owner and pod-mode connect tests (task if4), the process
// exit's group_dead (task nf4), a call on fd -1 across an exec (task
// mf4), the key an RST abort's CLOSE rebuilds (task qf4), the el9
// record layout relocated on any kernel (task of4), the final socket
// snapshot (task sf4), a prctl rename reflected in the comm (task
// 0g4), the msghdr data calls (task oh4), the MSG_PEEK receives
// counted once (task ok4), the seeding of a connection opened before
// the session (task cm4), a drain's mark after the records it waits for
// (task cq4), the exact process starts (task iq4), the classes of
// processes with the followed ones' budget (task jq4), the activation
// (task kq4), the promotion (task oq4), the drain switch (task nq4), what
// one seeding pass costs (task mq4), the claims between sessions (task
// qq4), the lost fork found before a mark (task pq4), the read blocked
// across the tracer's start (task 2s4), the descriptor filter of a run
// without the file family (task gv4) and the tracer's own time
// namespace offset (task su4, which loads no BPF object but needs root to
// unshare), all in the one test binary of ./internal.
var rootBPFTestFiles = []string{"internal/sock_root_test.go", "internal/sockseq_root_test.go",
	"internal/loader_root_test.go", "internal/follow_root_test.go",
	"internal/javamark_root_test.go", "internal/dispatch_root_test.go",
	"internal/streamseq_root_test.go", "internal/pidns_root_test.go",
	"internal/sockreuse_root_test.go", "internal/exit_root_test.go",
	"internal/pidnsconnect_root_test.go", "internal/badfd_root_test.go",
	"internal/sockclose_root_test.go", "internal/sockfinal_root_test.go",
	"internal/btf_root_test.go", "internal/rename_root_test.go",
	"internal/longpath_root_test.go",
	"internal/msgcalls_root_test.go", "internal/peek_root_test.go",
	"internal/preopen_root_test.go", "internal/drainmark_root_test.go",
	"internal/startstamp_root_test.go", "internal/forkclass_root_test.go",
	"internal/forkkinds_root_test.go", "internal/forkrows_root_test.go",
	"internal/activation_root_test.go", "internal/adoption_root_test.go",
	"internal/drainswitch_root_test.go", "internal/seedcost_root_test.go", "internal/claims_root_test.go",
	"internal/lostfork_root_test.go", "internal/inflight_root_test.go",
	"internal/skipprogram_root_test.go", "internal/timens_root_test.go",
	"internal/sockkept_root_test.go", "internal/fdfilter_root_test.go"}

// testFunctionsIn returns the names of the top-level Test functions of the Go
// file at the repository path rel. Adapted from ior
// internal/buildgate/rootlink_test.go @ b21afc50328c. Changes: TestMain is
// left out — it runs the tests, it is none (integrationtests' stands in
// for the eval's model, task rb4).
func testFunctionsIn(t *testing.T, rel string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(repoRoot(t), rel), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	var names []string
	for _, declaration := range file.Decls {
		decl, ok := declaration.(*ast.FuncDecl)
		if ok && decl.Recv == nil && strings.HasPrefix(decl.Name.Name, "Test") && decl.Name.Name != "TestMain" {
			names = append(names, decl.Name.Name)
		}
	}
	return names
}

// TestRootBPFTestsAreTheTestsOfTheFile: a root test added to or renamed in
// the files without updating gatecmd.RootBPFTests would never run, because
// every other `go test` skips it for not being root.
func TestRootBPFTestsAreTheTestsOfTheFile(t *testing.T) {
	listed := gatecmd.RootBPFTests()
	var declared []string
	for _, f := range rootBPFTestFiles {
		declared = append(declared, testFunctionsIn(t, f)...)
	}
	slices.Sort(listed)
	slices.Sort(declared)
	if len(declared) == 0 || !slices.Equal(listed, declared) {
		t.Errorf("gatecmd.RootBPFTests() = %v, but %v declare %v: the two must name the same tests",
			listed, rootBPFTestFiles, declared)
	}
}

// TestRootCLITestsAreTheTestsOfTheFiles: the same for ./internal/cli. Its
// root tests are those in its *_root_test.go files.
func TestRootCLITestsAreTheTestsOfTheFiles(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "internal", "cli", "*_root_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, f := range files {
		declared = append(declared, testFunctionsIn(t, filepath.Join("internal", "cli", filepath.Base(f)))...)
	}
	listed := gatecmd.RootCLITests()
	slices.Sort(listed)
	slices.Sort(declared)
	if len(declared) == 0 || !slices.Equal(listed, declared) {
		t.Errorf("gatecmd.RootCLITests() = %v, but %v declare %v: the two must name the same tests",
			listed, files, declared)
	}
}

// TestRootTestBinaries: `mage bpfRootTest` runs both lists, each in its
// package and from its own file in bin/, and just the listed tests.
func TestRootTestBinaries(t *testing.T) {
	want := map[string][]string{"internal": gatecmd.RootBPFTests(), "internal/cli": gatecmd.RootCLITests()}
	outputs := map[string]bool{}
	for _, b := range gatecmd.RootTestBinaries() {
		if len(b.Tests) == 0 || !slices.Equal(b.Tests, want[b.Dir]) {
			t.Errorf("the binary of %s runs %v, want %v", b.Dir, b.Tests, want[b.Dir])
		}
		delete(want, b.Dir)
		if !strings.HasPrefix(b.Output, "bin/") || outputs[b.Output] {
			t.Errorf("the binary of %s is %s, want a file of its own in bin/", b.Dir, b.Output)
		}
		outputs[b.Output] = true
		assertArgvAllowed(t, b.Output, b.Args(), []string{"-test.run", "^(" + strings.Join(b.Tests, "|") + ")$",
			"-test.timeout=25m", "-test.count=1", "-test.v"})
	}
	if len(want) != 0 {
		t.Errorf("no binary for the root tests %v", want)
	}
}

// TestRootTestBinaryVerdict: each test must have passed, and neither it
// nor a subtest may have been skipped.
func TestRootTestBinaryVerdict(t *testing.T) {
	b := gatecmd.RootTestBinary{Output: "bin/x.test", Tests: []string{"TestA", "TestB"}}
	const passed = "--- PASS: TestA (1s)\n--- PASS: TestB (1s)\n"
	for output, ok := range map[string]bool{
		passed + "PASS\n":                     true,
		"--- PASS: TestA (1s)\nPASS\n":        false, // TestB was renamed
		"--- SKIP: TestB (0s)\n" + passed:     false,
		passed + "    --- SKIP: TestB/x (0s)": false,
		"testing: warning: no tests to run\n": false,
	} {
		if err := b.Verdict(output); (err == nil) != ok {
			t.Errorf("Verdict(%q) = %v, want it to pass: %v", output, err, ok)
		}
	}
}

// TestRootBPFTestsNotPassed: only a top-level "--- PASS" counts; a skip, a
// subtest's indented pass or a missing verdict leaves the test missing.
func TestRootBPFTestsNotPassed(t *testing.T) {
	names := gatecmd.RootBPFTests()
	if len(names) < 2 {
		t.Fatalf("gatecmd.RootBPFTests() = %v, want at least two to tell one missing from all", names)
	}
	var rest []string
	for _, name := range names[1:] {
		rest = append(rest, "--- PASS: "+name+" (0.50s)")
	}
	cases := map[string]struct {
		output string
		want   []string
	}{
		"all pass":        {"--- PASS: " + names[0] + " (1s)\n" + strings.Join(rest, "\n"), nil},
		"first skipped":   {"--- SKIP: " + names[0] + " (0s)\n" + strings.Join(rest, "\n"), names[:1]},
		"subtest only":    {"    --- PASS: " + names[0] + " (1s)\n" + strings.Join(rest, "\n"), names[:1]},
		"no tests to run": {"testing: warning: no tests to run\nPASS", names},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := gatecmd.RootBPFTestsNotPassed(tc.output); !slices.Equal(got, tc.want) {
				t.Errorf("RootBPFTestsNotPassed() = %v, want %v", got, tc.want)
			}
		})
	}
}
