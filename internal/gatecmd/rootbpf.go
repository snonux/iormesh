package gatecmd

import (
	"fmt"
	"strings"
)

// RootBPFTests are the tests of internal/sock_root_test.go,
// internal/sockseq_root_test.go, internal/loader_root_test.go,
// internal/follow_root_test.go, internal/javamark_root_test.go,
// internal/dispatch_root_test.go, internal/streamseq_root_test.go,
// internal/pidns_root_test.go, internal/sockreuse_root_test.go,
// internal/exit_root_test.go, internal/pidnsconnect_root_test.go,
// internal/badfd_root_test.go, internal/sockclose_root_test.go,
// internal/sockfinal_root_test.go, internal/btf_root_test.go,
// internal/rename_root_test.go, internal/msgcalls_root_test.go,
// internal/peek_root_test.go, internal/preopen_root_test.go,
// internal/drainmark_root_test.go, internal/drainswitch_root_test.go,
// internal/startstamp_root_test.go, internal/seedcost_root_test.go,
// internal/claims_root_test.go, internal/lostfork_root_test.go,
// internal/activation_root_test.go, internal/adoption_root_test.go,
// internal/forkclass_root_test.go, internal/forkkinds_root_test.go,
// internal/forkrows_root_test.go, internal/skipprogram_root_test.go,
// internal/sockkept_root_test.go and internal/fdfilter_root_test.go: they
// load the real BPF object, attach the TCP programs or the loader's default
// probe set, and read the ring buffer (M1 steps 4 and 5; process-tree
// following and the exec watch, M2 steps 1–2; every event family, M2 step
// 7; native stacks, M2 step 9; the Java mark's uprobes on a running JVM, M3
// task td4, kept on a read the fold held, task ti4; no skipped runs on a
// shared CPU, task 8e4; the tcp_sock
// sequence fields, M4 task ve4; the data calls' tcp_seq, M4 task xe4, the
// read that consumes the peer's FIN included and one skipping an urgent
// byte excluded, task wi4; a tracer in its own PID namespace, M7 task 4f4;
// a stale socket owner after a lost TCP_CLOSE run, and a pod-mode
// connect's state records, task if4; a thread's and a process's exit told
// apart, the el9 signal->live fallback included, task nf4; a call on fd -1
// before and after a fork and exec, task mf4; the key a CLOSE record
// rebuilds after an RST abort, and a dual-stack bound connect kept on one
// connection, task qf4; the raw_syscalls record relocated against el9 BTF
// on any kernel, the data handlers too since task wi4, and a traced loop
// seen as several syscall kinds, task of4; the final counter
// snapshot of a socket still open at the session's end, task sf4; a
// prctl(PR_SET_NAME) rename reflected in the process's comm, task 0g4;
// sendmsg, recvmsg, sendmmsg and recvmmsg with their bytes and tcp_seq,
// the mmsg calls' byte sums on UDP too, and this kernel's verifier cost
// of the mmsg loop, task oh4; recvfrom, recvmsg and recvmmsg with MSG_PEEK
// marked and counted once, task ok4; the msghdr calls' peers with and
// without msg_name, an mmsg batch from two senders and an AF_UNIX
// datagram path, task hl4; a connection opened before the session
// seeded with its role and key, task cm4; a drain's mark after the
// records it waits for, those of a target that exits with open files and
// sockets included, and the TCP records' namespace read out of reach on a
// BTF without its fields, task cq4; the exact process start on the exec,
// exit, fork and TCP state records, in a PID namespace too, its owner's pair
// of pid and start, and its reads out of reach without their fields, task
// iq4; the class of processes and the followed ones' budget, task jq4; the
// kernel floor's compare-and-exchange probe, and the activation record
// before a taken-on process's records, its refusal of a stranger and its
// order under a race of two threads, task kq4; the creator a followed
// process's activation record names, the followed room a promoted process
// frees, a promotion's exact bound and the walk of the links when the
// followed room is full, task oq4; the drain switch that stops every
// followed process before a mark, a move in flight that it spares, and a
// followed word that never activates after it, task nq4; what one seeding
// pass costs with a target's sockets, task mq4; the claims between sessions,
// other tracers' maps found with their holders, after kill -9, across PID
// and mount namespaces and against an unprivileged user, task qq4; a
// target's child whose fork record a full ring lost, found by the
// activation pass before a mark, task pq4; the exit of a read a target
// was blocked in when the tracer attached, a call begun before tracing,
// task 2s4; the descriptor filter of a run without the file family, by
// both walks, with pipes kept for the ipc family, off by default and
// through a folded loop, task gv4). They
// skip for anybody but root, so `mage test` passes them by, and `mage
// bpfRootTest` is the one place that runs them. The names are listed
// rather than matched by a pattern so that a renamed test fails a gate
// (internal/buildgate) instead of silently no longer running. Adapted from
// ior's RootLinkTests (internal/gatecmd/gatecmd.go @ b21afc50328c).
func RootBPFTests() []string {
	return []string{
		"TestSockLoopbackConnectTuple",
		"TestSockNonTargetPidNoEvents",
		"TestSockFailedConnectUnregisters",
		"TestSockResetBeforeAcceptNotRegistered",
		"TestSockSeqFields",
		"TestSockSeqStress",
		"TestSockRefusedConnectNoSeq",
		"TestSockSeqAbortClose",
		"TestSockDualStackBoundConnect",
		"TestSockReuseAfterLostClose",
		"TestSockStaleOwnerOfLiveSocket",
		"TestSockFinalSnapshot",
		"TestSeedPreopenedConnection",
		"TestSeedPreopenedMPTCPListener",
		"TestSeedFailedRegistrationCounted",
		"TestSeedPassCost",
		"TestSeedKeepsLinksBounded",
		"TestLoaderDeliversRecords",
		"TestLoaderTargetsOnlyTheMap",
		"TestLoaderCloseEndsRecords",
		"TestLoaderRefusesEmptyAttach",
		"TestCmpxchgProbe",
		"TestLoaderAttachesEveryFamily",
		"TestKernelSignalHasNoSender",
		"TestNativeStacksOnlyWhenAsked",
		"TestJavaMarkNamesTheNative",
		"TestJavaMarkOnHeldRead",
		"TestFollowForkExec",
		"TestUntracedForkNotFollowed",
		"TestExecWatchAdoptAndIgnore",
		"TestExecWatchExitedBeforeAdopt",
		"TestSharedCPUNotSkipped",
		"TestSkippedProgramNamed",
		"TestSockStateKeptBesideGuardHolder",
		"TestStreamSeqValues",
		"TestStreamSeqConcurrentSenders",
		"TestStreamSeqFolded",
		"TestStreamSeqFinRead",
		"TestStreamSeqUrgentSkipNoSeq",
		"TestPidNSTracerConfined",
		"TestProcessExitGroupDead",
		"TestPidNSConnectEstablished",
		"TestNegativeFdAcrossExec",
		"TestEl9RecordLayout",
		"TestDispatchSeesSeveralKinds",
		"TestRenameReflected",
		"TestLongPathsAreWhole",
		"TestMsgCallsTCP",
		"TestMsgCallsUDP",
		"TestMsgCallsPeers",
		"TestMmsgVerifierHeadroom",
		"TestPeekCountedOnce",
		"TestFdFilterSocketsOnly",
		"TestFdFilterKeepsPipesWithIPC",
		"TestFdFilterOffByDefault",
		"TestFdFilterKeepsFolds",
		"TestBlockedReadBegunBeforeTracing",
		"TestDrainMarkAfterRecords",
		"TestDrainMarkAfterEnd",
		"TestDrainSwitchStopsFollowed",
		"TestDrainSwitchKeepsMove",
		"TestDrainSwitchNoActivation",
		"TestNetnsFallback",
		"TestStartStamps",
		"TestStartStampsPidNS",
		"TestStartStampExecWatch",
		"TestStartFallback",
		"TestSockOwnerStartPair",
		"TestForkClassInherited",
		"TestFollowBudget",
		"TestFullTargetMapKeepsFollowed",
		"TestFollowOffHasNoRoom",
		"TestForkClassKinds",
		"TestFollowBudgetGrandchildren",
		"TestPendingOnFollowed",
		"TestExitStorm",
		"TestForkClassPidNS",
		"TestPidNSLimit",
		"TestActivationFirst",
		"TestActivationRefused",
		"TestActivationOrderRace",
		"TestActivationFullRing",
		"TestActivationSeedsBlocked",
		"TestActivationOutsideCreator",
		"TestActivationBySignal",
		"TestAdoptStranger",
		"TestAdoptZombie",
		"TestAdoptSkippedExit",
		"TestAdoptSharedBound",
		"TestAdoptRaise",
		"TestAdoptStartGone",
		"TestAdoptExactVerdict",
		"TestWatchKeepsTakenOn",
		"TestAdoptStaleExec",
		"TestAdoptExitRace",
		"TestAdoptDismiss",
		"TestDismissedExecsHold",
		"TestAdoptSweep",
		"TestAdoptSweepTimeNS",
		"TestTimeNSOwnOffset",
		"TestAdoptLink",
		"TestPromotedFreesSlot",
		"TestAdoptPromote",
		"TestFollowWalk",
		"TestClaimsSeen",
		"TestClaimsKill9",
		"TestClaimsPidNS",
		"TestClaimsDomain",
		"TestClaimsUnprivileged",
		"TestLostForkFound",
	}
}

// RootCLITests are the root tests of ./internal/cli (its *_root_test.go):
// a real session with the real tracer and room for one followed process,
// which only a test of that package can ask for (openTracer, task jq4);
// one of them checks that a followed peer's line comes after its seeding
// (task hr4), two mount the home's spool in a mount namespace of their own
// and one uninstalls a home with volumes in it (decision #79). They are listed
// for the same reason as RootBPFTests.
func RootCLITests() []string {
	return []string{
		"TestFollowLimitRealCounter",
		"TestPortOwnerBudget",
		"TestFollowSeededBeforeLine",
		"TestSpoolMountRoot",
		"TestSpoolMountRaceRoot",
		"TestUninstallMountsRoot",
	}
}

// RootTestBinary is a test binary `mage bpfRootTest` builds and runs as
// root: the one of the package in Dir, where it also runs, as with `go
// test`. It is built to Output and runs Tests, and nothing else.
type RootTestBinary struct {
	Dir, Output string
	Tests       []string
}

// RootTestBinaries are all of them, so that none can be left out of the
// gate unnoticed (internal/buildgate). Their outputs are in bin/ (decision
// #30).
func RootTestBinaries() []RootTestBinary {
	return []RootTestBinary{
		{Dir: "internal", Output: "bin/iormesh-internal.test", Tests: RootBPFTests()},
		{Dir: "internal/cli", Output: "bin/iormesh-cli.test", Tests: RootCLITests()},
	}
}

// Args are b's arguments. -test.v is not for the reader alone: Verdict
// reads the verdicts it prints. The internal binary's tests took about
// five minutes after task kq4's namespace tests and about ten after the
// claims and drain tests of cq4 (593 s summed in task sq4's run, where the
// old ten-minute limit cut the gate off), so the limit is twenty-five: it
// stops a hung test, not a slow run.
func (b RootTestBinary) Args() []string {
	return []string{
		"-test.run", "^(" + strings.Join(b.Tests, "|") + ")$",
		"-test.timeout=25m",
		"-test.count=1",
		"-test.v",
	}
}

// Verdict is the error for output, b's -test.v output after it exited 0,
// unless each of its tests passed and no test or subtest was skipped.
func (b RootTestBinary) Verdict(output string) error {
	if missing := notPassed(output, b.Tests); len(missing) != 0 {
		return fmt.Errorf("%s exited 0 but did not report these tests as passed: %s",
			b.Output, strings.Join(missing, ", "))
	}
	if skipped := SkippedTests(output); len(skipped) != 0 {
		return fmt.Errorf("%s exited 0 but skipped: %s", b.Output, strings.Join(skipped, ", "))
	}
	return nil
}

// RootBPFTestsNotPassed returns the tests of RootBPFTests that output, the
// -test.v output of the test binary, does not report as passed.
//
// The exit status cannot say so: a binary whose -test.run matches nothing,
// or whose tests all skipped (what they do for anybody but root), exits 0.
// A verdict counts only at the start of a line, where the testing package
// prints that of a top-level test; a subtest's is indented.
func RootBPFTestsNotPassed(output string) []string {
	return notPassed(output, RootBPFTests())
}

// notPassed returns the tests of names that output, the -test.v output of
// a test binary, does not report as passed. Shared by the root BPF tests,
// the integration tests (integration.go) and the kind acceptance runs
// (kind.go): each gate believes only a "--- PASS" line, never the exit
// status.
func notPassed(output string, names []string) []string {
	passed := map[string]bool{}
	for line := range strings.SplitSeq(output, "\n") {
		if rest, ok := strings.CutPrefix(line, "--- PASS: "); ok {
			name, _, _ := strings.Cut(rest, " ")
			passed[name] = true
		}
	}
	var missing []string
	for _, name := range names {
		if !passed[name] {
			missing = append(missing, name)
		}
	}
	return missing
}
