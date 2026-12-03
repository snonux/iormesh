package internal_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The processes of forkkinds_root_test.go and forkrows_root_test.go
// (decision #48), activation_root_test.go's classSpin and classOutside and
// adoption_root_test.go's classAdopt (decision #51):
// the test binary re-run with classRoleEnv set to one of the roles below
// (TestMain).

// classRoleEnv names the role of such a process.
const classRoleEnv = "IORMESH_CLASS_ROLE"

const (
	// classWork runs the commands on its stdin (classCommand).
	classWork = "work"
	// classThreads starts stormThreads threads that wait, and then ends
	// with all of them.
	classThreads = "threads"
	// classInit is pid 1 of a private PID namespace. It starts
	// classTracer and then runs its commands, as classWork does.
	classInit = "init"
	// classTracer is the tracer in that namespace (runClassTracer),
	// unless nsTracerEnv names another role.
	classTracer = "tracer"
	// classAdopt is the tracer of adoption_root_test.go's checks
	// (runClassAdopt).
	classAdopt = "adopt"
)

// nsTracerEnv names the role of the tracer classInit starts.
const nsTracerEnv = "IORMESH_NS_TRACER"

// stormThreads is how many threads a classThreads process has, besides
// those of the Go runtime.
const stormThreads = 32

// init keeps the main goroutine on the main thread, the leader, so that
// all other goroutines run on other threads.
func init() {
	if os.Getenv(classRoleEnv) != "" {
		runtime.LockOSThread()
	}
}

// classMain runs role and turns its verdict into an exit status.
func classMain(role string) int {
	var err error
	switch role {
	case classWork:
		err = runClassWork(os.Stdin, os.Stdout)
	case classThreads:
		err = runClassThreads()
	case classInit:
		err = runClassInit()
	case classTracer:
		err = runClassTracer()
	case classSpin:
		err = runClassSpin()
	case classOutside:
		err = runClassOutside(os.Stdin, os.Stdout)
	case classAdopt:
		err = runClassAdopt()
	default:
		err = errors.New("unknown role")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "class process %s: %v\n", role, err)
		return 1
	}
	return 0
}

// inPrivatePidNS fails in the host's PID namespace, whose inode is fixed
// (PROC_PID_INIT_INO).
func inPrivatePidNS() error {
	var st unix.Stat_t
	if err := unix.Stat("/proc/self/ns/pid", &st); err != nil {
		return err
	}
	if st.Ino == 0xEFFFFFFC {
		return errors.New("this is the host's PID namespace")
	}
	return nil
}

// runClassInit is the role classInit. It gives the tracer the ends of two
// pipes as fds 3 and 4: the commands for pid 1 and its answers.
func runClassInit() error {
	if err := inPrivatePidNS(); err != nil || os.Getpid() != 1 {
		return fmt.Errorf("pid %d, want 1 in a private PID namespace (%v)", os.Getpid(), err)
	}
	cmdR, cmdW, err1 := os.Pipe()
	answerR, answerW, err2 := os.Pipe()
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	role := os.Getenv(nsTracerEnv)
	if role == "" {
		role = classTracer
	}
	cmd := classCmd(role)
	cmd.Stdout, cmd.ExtraFiles = os.Stdout, []*os.File{cmdW, answerR}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, _ = cmdW.Close(), answerR.Close()
	return errors.Join(runClassWork(cmdR, answerW), cmd.Wait())
}

// classCmd is the test binary in role.
func classCmd(role string) *exec.Cmd {
	cmd := exec.Command("/proc/self/exe", "-test.run=^$")
	cmd.Env = append(os.Environ(), classRoleEnv+"="+role)
	cmd.Stderr = os.Stderr
	return cmd
}

// runClassThreads is the role classThreads. The exit ends all its threads
// at once, wherever they wait.
func runClassThreads() error {
	var waiting sync.WaitGroup
	for range stormThreads {
		waiting.Add(1)
		go func() {
			runtime.LockOSThread()
			waiting.Done()
			for {
				_, _ = unix.Ppoll(nil, nil, nil)
			}
		}()
	}
	waiting.Wait()
	return nil
}

// runClassWork says "ready" and then runs each command of in on the main
// thread and answers it with one line.
func runClassWork(in io.Reader, out io.Writer) error {
	_, err := fmt.Fprintln(out, "ready")
	for lines := bufio.NewScanner(in); err == nil && lines.Scan(); {
		answer, cmdErr := classCommand(lines.Text())
		if cmdErr != nil {
			answer = "error: " + cmdErr.Error()
		}
		_, err = fmt.Fprintln(out, answer)
	}
	return err
}

// classCommand runs one command and returns its answer:
//   - "hold PID" forks a child that waits, with that pid, and gives its pid;
//   - "kill PID" kills that child and waits for it;
//   - "zap PID" kills it and leaves it a zombie until "reap PID";
//   - "exechold PID" forks a child with that pid that execs a sleep;
//   - "tree" forks a child that forks one itself, waits until both have
//     exited, and gives the child's pid;
//   - "thread-tree" does that from a thread that is not the leader;
//   - "vfork" runs /bin/true, which Go starts with vfork, and gives its pid;
//   - "storm N" runs N classThreads processes at once;
//   - "otherkill" makes a traced tgkill (signal 0, to itself) from a
//     thread that is not the pinned one, for TestActivationBySignal's red
//     run (task os4);
//   - "pin" starts a goroutine locked to one OS thread (classPinned),
//     which then runs "rename", and gives that thread's tid;
//   - "rename" renames the pinned thread by a write to
//     /proc/thread-self/comm from it: one known thread, not the leader, so
//     a test can tell its records from the Go runtime's other threads'
//     (task os4);
//   - "exec" execs this program again, which then says "ready".
func classCommand(cmd string) (string, error) {
	name, arg, _ := strings.Cut(cmd, " ")
	var n int
	if arg != "" {
		if _, err := fmt.Sscan(arg, &n); err != nil {
			return "", err
		}
	}
	switch name {
	case "hold":
		pid, err := classFork(int32(n), false)
		return fmt.Sprint(pid), err
	case "kill":
		return "ok", errors.Join(unix.Kill(n, unix.SIGKILL), classWait(n))
	case "zap":
		return "ok", unix.Kill(n, unix.SIGKILL)
	case "reap":
		return "ok", classWait(n)
	case "exechold":
		pid, err := classExecAt(int32(n))
		return fmt.Sprint(pid), err
	case "tree":
		return classTree()
	case "thread-tree":
		return classThreadTree()
	case "vfork":
		c := exec.Command("/bin/true")
		err := c.Run()
		return fmt.Sprint(c.ProcessState.Pid()), err
	case "storm":
		return "ok", classStorm(n)
	case "otherkill":
		// Never the pinned thread: its goroutine has it to itself.
		return "ok", unix.Tgkill(os.Getpid(), unix.Gettid(), 0)
	case "pin":
		return fmt.Sprint(classPin()), nil
	case "rename":
		return "ok", classOnPinned(func() error { return os.WriteFile("/proc/thread-self/comm", []byte("renamed"), 0) })
	case "exec":
		return "", syscall.Exec("/proc/self/exe", []string{os.Args[0], "-test.run=^$"}, os.Environ())
	}
	return "", fmt.Errorf("unknown command %q", cmd)
}

func classWait(pid int) error {
	_, err := unix.Wait4(pid, nil, 0, nil)
	return err
}

// classPinned runs the functions sent to it on one OS thread, which
// classPin starts once; nil until then.
var classPinned chan func()

// classPin starts the pinned thread, once, and returns its tid. It blocks
// in a channel receive, so it makes no traced call of its own.
func classPin() int {
	tid := make(chan int)
	if classPinned == nil {
		classPinned = make(chan func())
		go func() {
			runtime.LockOSThread()
			tid <- unix.Gettid()
			for f := range classPinned {
				f()
			}
		}()
		return <-tid
	}
	classPinned <- func() { tid <- unix.Gettid() }
	return <-tid
}

// classOnPinned runs f on the pinned thread, starting it if need be.
func classOnPinned(f func() error) error {
	classPin()
	done := make(chan error)
	classPinned <- func() { done <- f() }
	return <-done
}

func classTree() (string, error) {
	pid, err := classFork(0, true)
	if err != nil {
		return "", err
	}
	return fmt.Sprint(pid), classWait(pid)
}

// classThreadTree is classTree on another thread than the leader, which
// the main goroutine keeps (init).
func classThreadTree() (string, error) {
	type result struct {
		answer string
		err    error
	}
	done := make(chan result)
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() == os.Getpid() {
			done <- result{err: errors.New("this is the leader")}
			return
		}
		answer, err := classTree()
		done <- result{answer, err}
	}()
	r := <-done
	return r.answer, r.err
}

func classStorm(n int) error {
	errs := make(chan error)
	for range n {
		go func() { errs <- classCmd(classThreads).Run() }()
	}
	var all error
	for range n {
		all = errors.Join(all, <-errs)
	}
	return all
}

// classCloneArgs is struct clone_args (linux/sched.h) up to set_tid_size.
type classCloneArgs struct {
	flags, pidfd, childTID, parentTID, exitSignal, stack, stackSize, tls, setTID, setTIDSize uint64
}

// classFork forks a child with clone3, with the given pid unless it is 0.
// It asks for a pid in a private PID namespace only. With tree, the child
// forks one itself, waits until it has exited, and exits. Otherwise it
// waits to be killed, also by the end of this thread.
//
// Only this thread survives in the child, so it must not use the Go
// runtime. It makes nothing but RawSyscalls, as spawnAt in
// workload/edgepeer, which has the reasons for the lock and the flag.
func classFork(pid int32, tree bool) (int, error) {
	if pid != 0 {
		if err := inPrivatePidNS(); err != nil {
			return 0, err
		}
	}
	return classClone(pid, tree)
}

// classExecAt forks a child with pid, in a private PID namespace only,
// that execs /bin/sleep: an exec the pattern's watch reports. Its child
// makes raw syscalls only, as classClone's; what it needs is built first.
func classExecAt(pid int32) (int, error) {
	if err := inPrivatePidNS(); err != nil {
		return 0, err
	}
	path, err1 := unix.BytePtrFromString("/bin/sleep")
	arg, err2 := unix.BytePtrFromString("1000")
	if err := errors.Join(err1, err2); err != nil {
		return 0, err
	}
	argv, envp, tids := []*byte{path, arg, nil}, []*byte{nil}, [1]int32{pid}
	args := classCloneArgs{flags: unix.CLONE_CLEAR_SIGHAND, exitSignal: uint64(unix.SIGCHLD),
		setTID: uint64(uintptr(unsafe.Pointer(&tids[0]))), setTIDSize: 1}
	syscall.ForkLock.Lock()
	r1, _, errno := syscall.RawSyscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&args)), unsafe.Sizeof(args), 0)
	if errno == 0 && r1 == 0 {
		_, _, _ = syscall.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_PDEATHSIG, uintptr(unix.SIGKILL), 0)
		_, _, _ = syscall.RawSyscall(unix.SYS_EXECVE, uintptr(unsafe.Pointer(path)),
			uintptr(unsafe.Pointer(&argv[0])), uintptr(unsafe.Pointer(&envp[0])))
		_, _, _ = syscall.RawSyscall(unix.SYS_EXIT_GROUP, 127, 0, 0)
	}
	syscall.ForkLock.Unlock()
	runtime.KeepAlive(&tids)
	runtime.KeepAlive(argv)
	runtime.KeepAlive(envp)
	if errno != 0 {
		return 0, errno
	}
	return int(r1), nil
}

// classClone is classFork without the check of the namespace: for a caller
// that checked the namespace its children go to (forkInto).
func classClone(pid int32, tree bool) (int, error) {
	tids := [1]int32{pid}
	syscall.ForkLock.Lock()
	args := classCloneArgs{flags: unix.CLONE_CLEAR_SIGHAND, exitSignal: uint64(unix.SIGCHLD)}
	if pid != 0 {
		args.setTID, args.setTIDSize = uint64(uintptr(unsafe.Pointer(&tids[0]))), 1
	}
	r1, _, errno := syscall.RawSyscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&args)), unsafe.Sizeof(args), 0)
	if errno == 0 && r1 == 0 {
		if tree {
			r2, _, errno2 := syscall.RawSyscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&args)), unsafe.Sizeof(args), 0)
			if errno2 == 0 && r2 != 0 {
				_, _, _ = syscall.RawSyscall6(unix.SYS_WAIT4, r2, 0, 0, 0, 0, 0)
			}
			_, _, _ = syscall.RawSyscall(unix.SYS_EXIT_GROUP, 0, 0, 0)
		}
		_, _, _ = syscall.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_PDEATHSIG, uintptr(unix.SIGKILL), 0)
		for {
			_, _, _ = syscall.RawSyscall6(unix.SYS_PPOLL, 0, 0, 0, 0, 0, 0)
		}
	}
	syscall.ForkLock.Unlock()
	runtime.KeepAlive(&tids)
	if errno != 0 {
		return 0, errno
	}
	return int(r1), nil
}
