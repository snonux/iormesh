# Decided — claims between sessions

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It builds what
[#45](local-peers.md) asks for under "Between sessions on one host"
and its amendment "Claims".

- **#55 A session follows nothing that another live session traces**
  — task qq4, 2026-12-03. Decided before the code, after the spike
  below. *Amended by [#79](../storage-transport.md) (2026-12-17):*
  the lock file is `run/follow.lock` in the tracer's home
  (`/opt/iormesh/run/follow.lock`), in a directory only root can
  enter, on disk; so it needs no `tmpfiles.d` line, and a full
  `/run` cannot keep it from being made. Read `/run/iormesh` below
  as that directory.

  **The owner's words** (2026-11-29): "auto detect loops, e.g. when
  a local process is already traced." #45 reads them for two
  sessions on one host: an automatic follow never takes a process
  another session traces, explicit targets always work, and the
  claim is atomic, gone after `kill -9`, and closed to unprivileged
  users. This entry says how. The owner's answers of 2026-12-03 to
  the two questions of the draft are in "The lock" and "The lock
  file".

  **What a claim is.** Nothing new is written anywhere. A session
  traces what its kernel maps hold: `target_map` (targets, their
  children, pending verdicts) and `follow_map` (followed processes
  and their children, #48). Those maps are the claims. They live
  as long as the session's BPF object and the other sessions'
  read-only copies of them, so `kill -9` ends them with the process
  and each other session's next tick (below); no file, pin or
  registry can go stale.

  **The rule.**
  - *Who asks.* Only a take-on as followed (`TakeOn` with the
    followed class, #45 and #51) asks. Explicit targets, pattern
    matches, a port's new owner and a promotion (#52) never look at
    claims and never wait for the lock: overlapping explicit
    sessions keep today's behaviour (#45), and a hand-over is
    [#58](handover.md)'s, which reads these claims too.
  - *The lock.* A session that follows opens
    `/run/iormesh/follow.lock` before it loads its BPF object and
    keeps it open, close-on-exec, until it exits. Each round's
    take-ons of followed peers (#54's round) run under
    `flock(LOCK_EX|LOCK_NB)` on it: look at the claims, take the
    allowed peers on (their words are in `follow_map` before the
    unlock), unlock. A busy lock is no failure: the peers wait as a
    busy entry does today (`retryPeers`). Under the lock the session
    writes nothing to stderr; the round's lines come after the
    unlock, so a terminal that blocks writes cannot stop a holder.
    The kernel drops the lock when the last descriptor closes, at
    `kill -9` too. *The owner's answer:* a session that follows
    ignores `SIGTSTP`, `SIGTTIN` and `SIGTTOU` for its whole life,
    so no terminal, and no `sudo` that relays one of them, can stop
    it while it may hold the lock. A `SIGSTOP`, which only root can
    send to it, still stops it: then no session on the host takes a
    new peer on until it runs again; explicit targets are not
    affected. A documented limit.
  - *Whose maps count.* A *signature map* is a BPF hash map named
    `target_map` or `follow_map` with a 4-byte key and a BTF id
    other than 0. Each round enumerates the host's map ids
    (`BPF_MAP_GET_NEXT_ID`) and opens each new one read-only
    (`BPF_MAP_GET_FD_BY_ID` with `BPF_F_RDONLY`) to read its info.
    A signature map counts only if a *verified tracer* holds it: a
    process whose real, effective, saved and filesystem uids are 0,
    whose executable is the same file as the session's own or is
    named `iormesh`, and one of whose descriptors, by its
    `/proc/<pid>/fdinfo` `map_id`, is that map, open for writing.
    *Corrected after review round 1:* a read-only descriptor makes no
    holder, whoever has it. Every session's scanner keeps read-only
    copies of the other sessions' maps; counted, they made one session
    look like another's holder, so its namespace depth, its lock file
    and its end were judged by the wrong process. `BPF_F_RDONLY` gives
    `O_RDONLY` and `BPF_MAP_CREATE` `O_RDWR` (v5.14
    `bpf_get_file_flag`), which the fdinfo `flags` line shows. A
    signature map held
    only by other processes of root is ignored. One whose holder the
    session cannot see (a tracer in a PID namespace above it, or one
    still exiting) is *unaccounted*: that round follows nothing.
  - *The holder search* reads `/proc` and runs on the trace loop,
    under the lock, but only when a new signature map appears, that
    is when another session starts: never for a connection. It
    first verifies the processes whose `/proc` directory is root's
    and then reads the descriptors of the verified ones, or, for a
    map still without a holder, of every root process. A verified
    tracer is kept by its pid and its start in `/proc` with its read
    descriptors. *Corrected after review round 2:* a round alone
    dropped a dead tracer, and an idle session, which takes no peer
    on, runs none; its copies then kept the dead session's maps and
    ids alive, and every other session found them unaccounted and
    followed nothing. Now a following session prunes on every tick
    of its loop and of its final drain (200 ms, `claimsTick`; task
    wq4 added the drains), without the lock, as it closes only its
    own copies: a tracer whose start in `/proc` is
    gone or another is dropped and its copies closed. So a dead
    session's maps last until each other session's next tick, and in
    that window they are unaccounted: other sessions follow nothing.
  - *Is the peer claimed.* For a peer *c* the session asks each
    verified tracer *T* but itself, in *T*'s own PID namespace
    (below): is there an entry for *c*, or for *c*'s parent, in
    *T*'s `target_map` or `follow_map`? If *T* runs the same
    executable file as the session, an entry whose word's state is
    NONE (#51) does not count; any other entry does, whatever its
    time. If *T* runs another build, any entry counts. A pid's
    stale entry, which a lost exit record leaves, so keeps its next
    process from being followed until *T*'s sweep withdraws it
    (#51): fewer follows, never two.
  - *The parent: one round's wait.* The kernel adds a child to its
    creator's session in the fork hook, after the child is in the
    pid table and visible in `/proc`, before it first runs (v5.14
    `copy_process`: `attach_pid`, then `trace_task_newtask`). In
    that window a lookup can find the child as a holder of its
    parent's socket. So a peer without an entry whose parent has
    one in *T* waits one round; if it still has none then, it was
    forked before *T* claimed the parent, and it may be followed.
    *Accepted with its gaps* (the orchestrator, 2026-12-03): a child
    made with `CLONE_PARENT` has its creator's parent as its parent,
    and a creator preempted inside `copy_process` for longer than a
    round is not waited for; either can be followed by two sessions.
    The wait counts the session's claim rounds, not time: a peer is
    asked again only when a round takes peers on, and gives up after
    `maxPeerRetries` (25) tries. In a session whose rounds keep
    failing or finding the lock busy, a waiting child may so be
    forgotten until a later connection reveals it: fewer follows.
  - *A peer that has exited* before its claim is asked is forgotten
    alone, as short-lived clients are normal; it fails no round.
  - *PID namespaces.* *T*'s keys are pids in *T*'s namespace
    (`/proc/<T>/ns/pid`; pidns.c numbers a task at that level).
    *T* is visible, so its namespace is the session's or below it,
    at depth *L* = the length of *T*'s `NStgid` minus one. A peer
    whose `NStgid` is no longer than *L* is above *T*'s namespace
    and cannot be *T*'s; otherwise the session walks from the peer's
    namespace up with `NS_GET_PARENT` to depth *L*, and only if that
    is *T*'s namespace is `NStgid[L]` looked up. The peer is the
    process whose identity `TakeOn` checks again (#51); its parent
    is read from the same `/proc/<pid>/status`. A session in a PID
    namespace below a running session sees that one's maps but not
    its holder, so they are unaccounted and it follows nothing.
  - *Mount namespaces.* The lock file is per mount namespace of
    `/run`. When a verified tracer has a `follow_map` of more than
    one entry, it follows, so it must hold the session's lock file:
    the same device and inode, seen through `/proc/<T>/fd`. If it
    does not (another mount namespace, a replaced file, or an older
    build that follows without claims), the session follows nothing
    while that tracer runs.
  - *A scan that fails* (the lock file is missing and cannot be
    made, or fails its checks; an enumeration, open, `fdinfo`,
    `NStgid` or `NS_GET_PARENT` read fails; a map is unaccounted; a
    following tracer is outside the lock's domain) takes no peer on
    in that round. The peers are not refused for good; a later
    round or connection tries again. Targets, their children and
    the processes already followed are not touched. stderr says
    once why following stopped, and once when it works again.
  - *The lock file.* `/run/iormesh` is made as today (0755, root's,
    confine.go); the file is opened without following a symlink,
    created `O_EXCL` 0600 if missing, and must be a regular file of
    uid 0 with no group or other bits and one link, in a directory
    of root's that no other user can write, below directories of
    root's that no other user can write unless sticky. Otherwise
    the scan fails. *The owner's answer:* `iormesh install` adds a
    `tmpfiles.d` line that makes the file at boot, before any user
    can fill `/run` (the 1733 spool is on it), and `iormesh
    uninstall` removes the line. Without an install, the first
    following session after a boot makes it. No capability, sudoers
    grant or file access is added; a confined session (#45) does not
    follow, so it never opens the file. Root tests use a file of
    their own (`IORMESH_TEST_FOLLOW_LOCK`), and the integration
    test's control turns the claims off (`IORMESH_TEST_NO_CLAIMS`);
    a run through the sudoers rule refuses both, as it refuses
    `IORMESH_TEST_CLOCK_SKEW`, and any other run that has one says
    so on stderr in an `iormesh: TEST ONLY:` line, as for the clock
    skew (task wq4).

  **Measured** (spike, root, on this laptop, Linux 7.3, 2026-12-03;
  `internal/claims_root_test.go`, log `bin/qq4-05-spike.log`): 73
  maps on the host with two tracers, each of which holds 803
  descriptors. A first round, which searches the holders, took 2.1
  to 7.7 ms; a round with nothing new 40 to 55 µs; one answer 37
  to 77 µs. All four signature maps were found with their holders,
  and a target and a followed process of each answered claimed, a
  process they do not trace free. A BTF-less `target_map` that a
  tracer held as an inherited descriptor, holding a free process's
  pid, claimed nothing. In 20 runs of `kill -9` on a tracer that held
  the lock, the lock was free as soon as the process was reaped
  (320 to 380 ms after the kill, the tracer's own teardown), and all
  35 of its map ids had left the host by the scanner's next look
  after the round that dropped it; its target was free. A tracer in
  a private PID namespace claimed its target, its followed process
  and a target in a namespace below its own, each found by its
  number at the tracer's level; processes of a sibling namespace with
  the same numbers were free. A tracer that followed with its own
  tmpfs at the lock's directory, in its own mount namespace, failed
  the round; two that shared the file did not. As the user nobody,
  opening and locking the file, making a file beside it, and a
  symlink, were each refused; `kernel.unprivileged_bpf_disabled`
  is 2 here. The races of two sessions, the fork window and a
  failed scan are tested with the code (task qq4's integration
  tests).

  **Races, and what decides each.**

  | race | result |
  | --- | --- |
  | two following sessions find one new peer at once | the lock orders them; the second sees the first's word in its `follow_map` and refuses |
  | a followed or target process forks while another session decides | the child is either in its creator's session already, or its parent is, and it waits one round |
  | a session starts during another's round | its start targets go in without the lock and may overlap a follow, as explicit targets may (#45); it cannot follow before it holds the lock |
  | a session takes an explicit target that another follows | both trace it (#45); not prevented here |
  | `kill -9` of a session holding the lock | the kernel drops the lock when the process is reaped; its maps go with its programs |
  | `kill -9` of a session during another's round | its maps still answer through the read descriptors: its claims hold for that round (fewer follows); the next tick drops them |
  | a dead session's map ids linger after its exit | while another session's copies or the kernel's deferred free keep them, they are unaccounted: each session follows nothing until every copy holder has pruned on its next tick (200 ms) |
  | the peer exits and its pid is reused during the look | `TakeOn`'s pidfd and identity check refuse the newcomer (#51) |
  | a map id is reused | ids are allocated cyclically up to 2^31; a cached id is dropped once the enumeration lacks it, and a new one is identified afresh |
  | a tracer's pid is reused within one clock tick of its exit | the scanner takes the newcomer for it for a round; it holds no signature map, so the round fails or answers with the old maps: fewer follows |
  | a stale entry (lost exit record) | counts as a claim until withdrawn: fewer follows |
  | a following session stopped by root while it holds the lock | no session takes a new peer on until it runs again (the documented limit above) |

  **Unprivileged users.**
  - *Forge a claim:* a map named `target_map` without BTF, made where
    unprivileged BPF is allowed, is no signature map. A map with BTF
    needs a BTF object, which `BPF_BTF_LOAD` gives only to
    `CAP_BPF` and `BPF_BTF_GET_FD_BY_ID` only to `CAP_SYS_ADMIN`
    (v5.14 `kernel/bpf/syscall.c`). A user's map passed into a root
    process (an inherited descriptor of `sudo iormesh run`, systemd's
    fd store) is still without BTF.
  - *Block:* the lock file and its directory admit only root; a
    user cannot open, lock, replace or fill them, and makes no
    signature map that could be unaccounted. A host without an
    install, whose `/run` a user has filled before the first
    following session after a boot made the file, follows nothing
    until it can be made; explicit targets are not affected.
  - *Make it slow:* a user's processes cost one `stat` each in a
    holder search, which runs only for a new signature map, which
    only root can make. Many maps on the host cost one enumeration
    step each per round, and the forgetting of the gone ones is one
    pass with a set (linear, not quadratic, after review round 1).

  **Constructions compared.**
  - *A: map ids, read-only, holders by `fdinfo`* (chosen). Needs only
    root's `CAP_SYS_ADMIN`, no ptrace attach; sees every map on the
    host, so a session can tell when it cannot account for one.
  - *B: the holders' descriptors through `pidfd_getfd`* (5.6). No
    enumeration, but it needs ptrace attach rights (Yama scope 3 or
    an LSM refuses it), and a session sees only tracers it can see,
    so a tracer above its namespace goes unnoticed. Rejected.
  - *C: a shared claims map pinned in bpffs.* An atomic
    `BPF_NOEXIST` insert, but a pin outlives `kill -9`, reclaiming
    a dead owner's entry needs a compare-and-delete the syscall
    lacks, the kernel's fork hook would have to write it too, and
    bpffs may be missing or another mount in a container. Rejected.
  - *D: decide in the kernel.* One `userop` run that looks into the
    other sessions' maps (map-in-map) and inserts. No lock to hold,
    but two runs on two CPUs need look-insert-look, may both back
    off, a word may activate before it is withdrawn, and every
    build's maps must fit one inner-map template; new BPF and el9
    work. Rejected.
  - *E: a registry file of claims under the lock.* Duplicates the
    kernel's truth, misses forked children and goes stale after
    `kill -9` (#45 rejected pid files). Rejected.
  - *F: a BPF `task_file` iterator naming map holders.* Kernel-side
    holders without `/proc`, but it needs the `bpf_map_fops` symbol,
    a new program and el9 checks; `fdinfo` does it with existing
    APIs. Not built.
  - *The lock:* rejected alternatives are #45's (abstract unix
    sockets: any user binds first; pid files: stale) and a lock on
    a file users can read (the binary, `/run/iormesh` itself: any
    user can `flock` an open descriptor).

  **APIs, read in upstream v5.14** (fetched from git.kernel.org into
  the worktree's `bin/`, never committed): `kernel/bpf/syscall.c`:
  `BPF_MAP_GET_NEXT_ID` and `BPF_MAP_GET_FD_BY_ID` need
  `capable(CAP_SYS_ADMIN)`, the latter takes `BPF_F_RDONLY` in
  `open_flags`; `bpf_map_show_fdinfo` prints `map_id`;
  `bpf_map_get_info_by_fd` fills `btf_id`; `bpf_btf_load` needs
  `bpf_capable()`, `BPF_BTF_GET_FD_BY_ID` `CAP_SYS_ADMIN`; ids come
  from `idr_alloc_cyclic`, and `__bpf_map_put` frees a map's id
  when its last reference goes, before the deferred free.
  `fs/proc/fd.c`: fdinfo needs `PTRACE_MODE_READ_FSCREDS`.
  `fs/nsfs.c` and `kernel/pid_namespace.c`: `NS_GET_PARENT` answers
  a PID namespace's parent, `EPERM` above the caller's own.
  `fs/proc/array.c`: `Uid`, `PPid`, `NStgid`. `fs/locks.c`: `flock`
  with `LOCK_NB` does not sleep, and `locks_remove_file` drops a
  file's flock at its last close; `map_create` opens its descriptor
  with `bpf_get_file_flag(attr->map_flags)`, `O_RDWR` without
  `BPF_F_RDONLY`, and `fs/proc/fd.c` prints the `flags` line in
  octal. `kernel/fork.c` (`attach_pid` at line 2323, then
  `trace_task_newtask` at 2337, `wake_up_new_task` at 2533) and
  `kernel/bpf/helpers.c` (`ns_match` on the innermost namespace)
  were fetched into `bin/v514` too after review round 1 and say what
  is written above; before, they had been read from a copy in a
  scratch directory. libbpfgo's `GetMapFDByID` opens
  read-write, so the calls are raw; x/sys has no `NS_GET_PARENT`
  (`_IO(0xb7, 0x2)`). **el9 is checked in vq4**, not here: the
  `TestClaims*` root tests and the `TestFollowLocalClaims*`
  integration tests pass there.

  **Known limits.** A session below another's PID namespace, or
  beside a following session in another mount namespace, follows
  nothing while that one runs; one in a pod without
  `CAP_SYS_ADMIN` of the host follows nothing at all (pods do not
  follow by default, #45). A root tool that holds a signature map
  and is no tracer is ignored; an invisible one stops following. A
  holder that is not root but has `CAP_BPF` (it can load BTF) is not
  searched, so a signature map of its makes every following session
  on the host follow nothing while it lives. A tracer's child holds
  the inherited `O_RDWR` map descriptors between its fork and its
  exec, and is then a holder too; today a following session starts
  no child, and a child of the same executable would pass as a
  tracer of its own. The parent rule's gaps
  and its count of rounds above. Explicit overlaps stay as #45 says.
