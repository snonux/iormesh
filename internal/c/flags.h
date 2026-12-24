// Adapted from ior internal/c/flags.h @ b21afc50328c.
// Changes: PID_FILTER removed; the target set is target_map (maps.h);
// IORMESH_EXEC_WATCH added (M2 pattern sessions); IORMESH_RW_AGGREGATE added
// (M2 step 11); IORMESH_NATIVE_STACKS added (M2 step 9); IORMESH_JAVA_MARK
// added (javamark.c, task td4); the TID_FILTER* and IOR_FILE_IDENT comments
// say iormesh's loader writes none of them (task gj4); IORMESH_TEST_WIDEN
// added (task kq4), and widens the fork hook too (task nq4);
// IORMESH_FD_FILTER added (fdfilter.c, task gv4); IORMESH_SAMPLING added
// (sample.c, decision #86).

//+build ignore

const volatile u32 IOR_PID_FILTER = -1;
const volatile u32 TID_FILTER = -1;
// The traced processes are not a constant here but target_map (maps.h),
// which userspace fills.
//
// TID_FILTER and TID_FILTER_TGID are ior's -tid filter: the traced thread and
// the thread group owning it (resolved by ior's userspace at setup, -1 when
// no tid filter or unresolvable). TID_FILTER_TGID scopes the group-dead
// sched_process_exit bypass of the tid filter to that one process; see
// ior_process_exit_in_scope in exec.c. iormesh has no -tid and its loader
// (internal/bpf/loader.go) writes neither, so both stay -1 and admit every
// thread.
const volatile u32 TID_FILTER_TGID = -1;
// IOR_FILE_IDENT switches the file-identity capture on (1) or off (0); see
// fileident.c. It is off in the object. ior's userspace switches it on before
// the load, which is also how ior knows that the file_ident words of fd_event
// and ret_event are written at all: an object built before the capture has
// no such symbol (and leaves those bytes as stale padding). iormesh's loader
// never writes it, so the capture stays off; tcpseq.c's use of the same walk
// does not depend on it (fileident.c).
const volatile u32 IOR_FILE_IDENT = 0;
// IORMESH_EXEC_WATCH (1) makes the sched_process_exec handler report every
// exec of an untraced process with its argv and mark it PENDING in
// target_map, so a pattern session can match it (exec.c, maps.h). PID and
// listening-port sessions leave it 0 and pay nothing per foreign exec.
const volatile u32 IORMESH_EXEC_WATCH = 0;
// IORMESH_FOLLOWED (1) says the session follows processes, so follow_map
// (maps.h) may have entries. A load-time constant like the others: without
// it the verifier prunes every use of that map. The fork and exit hooks
// still read and report classes then (decision #48 lists what differs).
const volatile u32 IORMESH_FOLLOWED = 0;
// IORMESH_RW_AGGREGATE (1) folds hot read/write loops in the kernel
// (rwagg.c, decision #25); 0 sends every call as its own enter and exit
// records, for debugging (iormesh run -aggregate=false). Userspace always
// sets it before the load; as a load-time constant the verifier prunes the
// disabled side, so an off switch costs nothing per call.
const volatile u32 IORMESH_RW_AGGREGATE = 1;
// IORMESH_NATIVE_STACKS (1) makes every emitted syscall enter send its user
// stack id first (stack.c; iormesh run -native-stacks, M2 step 9). Off by
// default (decision #25: a stack walk per call is not free), and like the
// switches above a load-time constant, so the verifier prunes the walk from
// every handler and an off switch costs nothing per call.
const volatile u32 IORMESH_NATIVE_STACKS = 0;
// IORMESH_JAVA_MARK (1) makes every emitted syscall enter of a thread inside
// a hooked JDK native send that native's mark first (javamark.c; iormesh run
// -spool, M3, task td4). Off without -spool: a load-time constant like the
// switches above, so the verifier prunes the per-enter map lookup from every
// handler and a session without the Java join pays nothing per call.
const volatile u32 IORMESH_JAVA_MARK = 0;
// IORMESH_TEST_WIDEN is for two root tests only: 1 widens the activation's
// window between the record's reserve and the exchange
// (TestActivationOrderRace, task kq4), and the fork hook's between a
// followed creator's gate, its look at the drain switch, and its reserve
// (TestDrainSwitchStopsFollowed, task nq4), with activate.c's
// iormesh_widen, so a wrong order can show. 0 otherwise, and the verifier
// prunes the loop.
const volatile u32 IORMESH_TEST_WIDEN = 0;
// IORMESH_FD_FILTER switches the descriptor filter of a run without the file
// family on (fdfilter.c, decision #72; iormesh run -no-trace-families file).
// Bits: 1 drops the shared descriptor calls (read, write, close, readv,
// writev, dup, dup2, dup3, fcntl) on anything but a socket; 2 keeps FIFOs
// as well, for a run with the ipc family; 4, for the root test only, takes
// the probe-read walk on a kernel that has the typed one. 0 in every run
// that traces files: a load-time constant like the switches above, so the
// verifier prunes the walk from those nine handlers and the run pays
// nothing for the filter.
const volatile u32 IORMESH_FD_FILTER = 0;
// IORMESH_SAMPLING (1) lets a session hold plain data calls back and sum
// them (sample.c, decision #86; every iormesh run unless -sample off). How
// many it holds is no constant but sample_ctl_map (maps.h), which userspace
// rewrites while the session runs. 0 is a load-time constant like the
// switches above, so the verifier prunes the hooks and an off switch costs
// nothing per call.
const volatile u32 IORMESH_SAMPLING = 0;
