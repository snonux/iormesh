package agentspool

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/identity"
	"git.buetow.org/iormesh/internal/schema"
)

func TestJavaIdentity(t *testing.T) {
	t.Run("separate", func(t *testing.T) { exerciseCalls(t, "", false) })
	if fat := os.Getenv("IORMESH_IDENTITY_FAT"); fat != "" {
		t.Run("missing", func(t *testing.T) { exerciseCalls(t, "", true) })
		t.Run("check", func(t *testing.T) { checkArchives(t, fat) })
		t.Run("fat", func(t *testing.T) { exerciseCalls(t, fat, false) })
	}
}

func exerciseCalls(t *testing.T, fat string, broken bool) {
	jar := os.Getenv("IORMESH_AGENT_JAR")
	cp := os.Getenv("IORMESH_AGENT_TEST_CP")
	if jar == "" || cp == "" {
		t.Skip("mage identityTest")
	}
	java := os.Getenv("IORMESH_IDENTITY_JAVA")
	if java == "" {
		java = "java"
	}
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	b, err := os.ReadFile("../../docs/skills/iormesh-identity/assets/demo.identity")
	if err != nil {
		t.Fatal(err)
	}
	if broken {
		b = bytes.ReplaceAll(b, []byte("demo.Library$Signed <init>"), []byte("demo.Absent <init>"))
	}
	if err = os.WriteFile(rules, b, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), java, "-Xverify:all", "-javaagent:"+jar+"=spool="+dir+",identity="+rules, "-cp", cp, "demo.Calls")
	if fat != "" {
		cmd.Args = append(cmd.Args[:len(cmd.Args)-1], "demo.Launch", fat)
	}
	var logs bytes.Buffer
	cmd.Stderr = &logs
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("%v: %s", err, logs.String())
		}
		checkRedacted(t, logs.Bytes())
		if !broken && (!strings.Contains(logs.String(), "failed=1") || !strings.Contains(logs.String(), "withheld=6")) {
			t.Errorf("wrong extraction counters: %s", logs.String())
		}
	}()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ok\n" {
		t.Fatalf("fixture %q %v", line, err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.ring"))
	if err != nil || len(files) != 1 {
		t.Fatalf("ring: %v %v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	checkRedacted(t, raw)
	r, err := Open(files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.Header().IdentityDigest != sha256.Sum256(b) {
		t.Fatal("wrong rules digest")
	}
	var trace []byte
	got := map[string]int{}
	linkedRetries := 0
	_, err = r.Drain(func(record Record) {
		a, ok := record.(Auth)
		if !ok {
			return
		}
		e := a.Evidence
		trace = schema.AppendEvent(trace, &schema.Event{Event: schema.KindAuth, Auth: &e, FD: schema.NoFD})
		if e.Direction == "in" && (a.Span.Local == "" || a.Span.Remote == "") {
			t.Errorf("missing endpoints %+v", a)
		}
		if e.User == "retry" && a.Span.Local != "" && a.Span.Remote != "" {
			linkedRetries++
		}
		if e.User == "out-user" && (a.Span.Local == "" || a.Span.Remote == "") {
			t.Error("nested request has no endpoints")
		}
		if broken && e.Path == "/none?password=***" && e.Missing != "caller" {
			t.Errorf("wrong missing rules %+v", e)
		}
		path, _, _ := strings.Cut(e.Path, "?")
		got[strings.Join([]string{e.Direction, path, e.Type, e.Outcome, e.User, e.Subject}, "/")]++
	})
	checkRedacted(t, trace)
	if err != nil || r.Losses().Total() != 0 {
		t.Fatalf("drain %v %+v", err, r.Losses())
	}
	if broken {
		if got["in//none//unknown//"] != 1 {
			t.Fatal(got)
		}
		return
	}
	if file := os.Getenv("IORMESH_IDENTITY_SAMPLE"); file != "" && fat == "" {
		if err := os.WriteFile(file, trace, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if linkedRetries != 1 {
		t.Errorf("retries with a socket %d", linkedRetries)
	}
	want := map[string]int{
		"out//signed-header/sent/retry/":             2,
		"out//signed-header/sent/wrapped/":           1,
		"in//ok/signed-header/verified/billing/":     1,
		"in//open/signed-header/claimed/billing/":    1,
		"in//deny/signed-header/rejected/billing/":   1,
		"in//bearer/bearer/verified//id-17":          1,
		"in//bearer-deny/bearer/rejected//id-17":     1,
		"in//basic/basic/failed/billing/":            1,
		"in//none//none//":                           1,
		"in//nested/signed-header/verified/billing/": 1,
		"out//signed-header/sent/out-user/":          1,
		"in//broken/signed-header/claimed//":         1,
		"in//signed-header/verified/other/":          1,
		"in//ok/signed-header/verified//":            3,
		"in//load/signed-header/verified/service-0/": 375,
		"in//load/signed-header/verified/service-1/": 375,
		"in//load/signed-header/verified/service-2/": 250,
	}
	if fat != "" {
		delete(want, "in//signed-header/verified/other/")
		for _, path := range []string{"bearer/bearer/verified", "bearer-deny/bearer/rejected"} {
			delete(want, "in//"+path+"//id-17")
			want["in//"+path+"/token-user/id-17"] = 1
		}
	}
	for key, n := range want {
		if got[key] != n {
			t.Fatalf("want %s = %d, got %v", key, n, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("extra: %v", got)
	}
}

func checkArchives(t *testing.T, fat string) {
	cp := os.Getenv("IORMESH_AGENT_TEST_CP")
	data, err := os.ReadFile(filepath.SplitList(cp)[0])
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	f, err := zw.Create("BOOT-INF/lib/app.jar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(t.TempDir(), "nested.jar")
	if err := os.WriteFile(nested, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../docs/skills/iormesh-identity/assets/demo.identity")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cp, fat, nested} {
		for _, bad := range []bool{false, true} {
			rules := src
			if bad {
				rules = bytes.ReplaceAll(src, []byte(" verify ("), []byte(" verify (Ljava/lang/String;"))
			}
			parsed, err := identity.Parse(rules)
			if err != nil {
				t.Fatal(err)
			}
			b.Reset()
			err = identity.Check(&b, parsed, path)
			report := b.String()
			descriptor := "(Ldemo/Library$Signed;)Ldemo/Library$Result;"
			mismatch := strings.Contains(report, "bearer: broken") && strings.Contains(report, descriptor)
			optional := strings.Contains(report, "alternate: not used here")
			if (err != nil) != bad || bad && !mismatch || !bad && optional != (path == fat) {
				t.Fatalf("%s: %v %s", path, err, report)
			}
		}
	}
}

func checkRedacted(t *testing.T, b []byte) {
	t.Helper()
	for _, secret := range []string{"private-data", "synthetic-password", "synthetic-signature", "synthetic.header.payload"} {
		if bytes.Contains(b, []byte(secret)) {
			t.Fatal("sensitive value in output")
		}
	}
}
