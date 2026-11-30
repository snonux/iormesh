package integrationtests

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// rigLinkReportEnv makes TestRigLinkNames its own child: the file the
// child writes its rigLinkReport to.
const rigLinkReportEnv = "IORMESH_TEST_RIG_LINK_REPORT"

// rigLinkShell gives the child a machine whose network has the names the
// rig's links end up with: it runs inside `unshare --net`, so eth0 and
// veth0 are made in a network namespace of the child's own and go with
// it, never in the machine's. They are a veth pair, which the rig needs
// anyway, so this loads no module the rig would not.
const rigLinkShell = `ip link add eth0 type veth peer name veth0 && exec "$@"`

// rigLinkReport is what one child saw: the names its network namespace
// had, and the names the kernel gave each of the rig's links, in order,
// per namespace (client, server, container).
type rigLinkReport struct {
	Caller []string
	Links  [3][][]string
}

// created are the names the links were created under.
func (r rigLinkReport) created() []string {
	var names []string
	for _, links := range r.Links {
		for _, link := range links {
			names = append(names, link[0])
		}
	}
	return names
}

// TestRigLinkNames: the rig's links are created under names the caller's
// network namespace does not have, and different ones in every process,
// and then get their own names inside their namespaces (task ir4). el9's
// kernel refused `ip link add eth0 netns A ...` with "File exists" when
// the caller's namespace had an eth0, though the link is made in A; the
// old rig must fail this test on every kernel, so it checks
// the names the kernel itself announced, read from the namespaces while
// the links are made, and not only that the rig comes up.
func TestRigLinkNames(t *testing.T) {
	if report := os.Getenv(rigLinkReportEnv); report != "" {
		runRigLinkChild(t, report)
		return
	}
	requireRootForProbe(t)
	requireRigTools(t)
	enableParallelIfRequested(t)
	first, second := rigLinkChild(t), rigLinkChild(t)
	for _, r := range []rigLinkReport{first, second} {
		assertRigLinkNames(t, r)
	}
	for _, name := range first.created() {
		if slices.Contains(second.created(), name) {
			t.Errorf("two test processes both created a link named %s", name)
		}
	}
}

// assertRigLinkNames checks one child's report.
func assertRigLinkNames(t *testing.T, r rigLinkReport) {
	t.Helper()
	for _, name := range []string{"eth0", "veth0"} {
		if !slices.Contains(r.Caller, name) {
			t.Fatalf("the child's namespace has no %s, only %v: it proves nothing", name, r.Caller)
		}
	}
	for _, name := range r.created() {
		if slices.Contains(r.Caller, name) {
			t.Errorf("a link was created as %s, a name the caller's namespace has: %v", name, r.Caller)
		}
	}
	want := [3][]string{{"eth0"}, {"eth0", "veth0"}, {"eth0"}}
	for i, links := range r.Links {
		var final []string
		for _, link := range links {
			final = append(final, link[len(link)-1])
		}
		slices.Sort(final)
		if !slices.Equal(final, want[i]) {
			t.Errorf("rig namespace %d ended with links %v, want %v (names over time: %v)",
				i, final, want[i], links)
		}
	}
}

// rigLinkChild runs this test as a child in a network namespace of its
// own and returns its report. The child must leave no rig namespace.
func rigLinkChild(t *testing.T) rigLinkReport {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.Command("unshare", "--net", "--", "sh", "-c", rigLinkShell, "sh",
		self, "-test.run=^TestRigLinkNames$", "-test.v", "-test.timeout=1m")
	cmd.Env = append(os.Environ(), rigLinkReportEnv+"="+report)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child in a private network namespace: %v\n%s", err, out)
	}
	// unshare and sh exec, so the child's PID is the one its rig is named after.
	left, err := filepath.Glob(filepath.Join(netnsDir, fmt.Sprintf("iorm%d-*", cmd.Process.Pid)))
	if err != nil || len(left) != 0 {
		t.Errorf("the child left namespaces %v (%v)", left, err)
	}
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("%v; the child's output:\n%s", err, out)
	}
	var r rigLinkReport
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("child's report: %v", err)
	}
	return r
}

// runRigLinkChild is the child: it builds a rig while it watches the
// rig's namespaces, and writes its report. The rig must leave the
// child's own namespace as it was.
func runRigLinkChild(t *testing.T, report string) {
	caller := linkNames(t)
	rig := newRigNamespaces(t)
	var watches [3]int
	for i, ns := range []string{rig.client, rig.server, rig.container} {
		watches[i] = watchLinks(t, ns)
	}
	rig.connect(t)
	r := rigLinkReport{Caller: caller}
	for i, fd := range watches {
		r.Links[i] = announcedLinks(t, fd)
	}
	if after := linkNames(t); !slices.Equal(after, caller) {
		t.Errorf("the rig changed its caller's links from %v to %v", caller, after)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// linkNames are the sorted names of the links of this process's network
// namespace.
func linkNames(t *testing.T) []string {
	t.Helper()
	links, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range links {
		names = append(names, l.Name)
	}
	slices.Sort(names)
	return names
}

// watchLinks subscribes a netlink socket to the link changes of rig
// namespace ns. The kernel queues every change on it before the `ip` that
// made the change exits, so announcedLinks needs no wait to see them all.
func watchLinks(t *testing.T, ns string) int {
	t.Helper()
	fd, err := linkSocketIn(filepath.Join(netnsDir, ns))
	if err != nil {
		t.Fatalf("watch the links of %s: %v", ns, err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return fd
}

// linkSocketIn opens the socket watchLinks returns. A socket stays in
// the network namespace it was opened in, so only this thread enters
// netns, and only until the socket is open. If it cannot go back, the
// goroutine keeps the thread locked and takes it along when it ends, so
// nothing else runs in netns.
func linkSocketIn(netns string) (int, error) {
	runtime.LockOSThread()
	home, err := os.Open("/proc/thread-self/ns/net")
	if err != nil {
		return -1, err
	}
	defer func() { _ = home.Close() }()
	target, err := os.Open(netns)
	if err != nil {
		return -1, err
	}
	defer func() { _ = target.Close() }()
	if err := unix.Setns(int(target.Fd()), unix.CLONE_NEWNET); err != nil {
		return -1, err
	}
	fd, err := unix.Socket(unix.AF_NETLINK,
		unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
	if err == nil {
		err = unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: unix.RTMGRP_LINK})
	}
	if back := unix.Setns(int(home.Fd()), unix.CLONE_NEWNET); back != nil {
		return -1, errors.Join(err, back)
	}
	runtime.UnlockOSThread()
	return fd, err
}

// announcedLinks reads what the kernel announced on a watchLinks socket:
// each link but lo, in the order they appeared, as the names it had. A
// full socket buffer (ENOBUFS) fails the test, since names may be missing.
func announcedLinks(t *testing.T, fd int) [][]string {
	t.Helper()
	var links [][]string
	at := map[uint32]int{} // index in links by interface index
	buf := make([]byte, 1<<16)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if errors.Is(err, unix.EAGAIN) {
			return links
		}
		if err != nil {
			t.Fatalf("read link changes: %v", err)
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			t.Fatalf("parse link changes: %v", err)
		}
		for _, m := range msgs {
			index, name := announcedName(t, m)
			if name == "" || name == "lo" {
				continue
			}
			i, seen := at[index]
			if !seen {
				i, at[index] = len(links), len(links)
				links = append(links, nil)
			}
			if !slices.Contains(links[i], name) {
				links[i] = append(links[i], name)
			}
		}
	}
}

// announcedName is the interface index and name in one RTM_NEWLINK
// message, "" for any other message.
func announcedName(t *testing.T, m syscall.NetlinkMessage) (uint32, string) {
	t.Helper()
	if m.Header.Type != unix.RTM_NEWLINK {
		return 0, ""
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(&m)
	if err != nil {
		t.Fatalf("parse a link change: %v", err)
	}
	for _, a := range attrs {
		if a.Attr.Type == unix.IFLA_IFNAME {
			// struct ifinfomsg: family, pad, type (4 bytes), then index.
			return binary.NativeEndian.Uint32(m.Data[4:8]), unix.ByteSliceToString(a.Value)
		}
	}
	t.Fatal("a link change names no link")
	return 0, ""
}
