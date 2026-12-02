//+build ignore

// Userspace's writes of the kernel's shared state (decision #51, task kq4).
//
// iormesh_user_op is never attached: userspace runs it through
// BPF_PROG_TEST_RUN (internal/bpf/userop.go), as it runs iormesh_sock_final
// (sock.c), with the operation and its arguments as the raw tracepoint's
// arguments. Why not a map update from userspace: a word the kernel writes
// with atomics cannot be written by a read-modify-write from userspace
// without losing the kernel's writes in between; here userspace's write is
// one of the same atomics. Linux 5.10 added test runs of raw tracepoint
// programs; el9's 5.14 has them.
//
// The context is always IORMESH_OP_ARGS u64s: a raw tracepoint's test run
// copies exactly what it is given, and the program reads all of them.

#define IORMESH_OP_ARGS 4

// IORMESH_OP_HINT sets pid's target hint bit (targethint.c), before its
// entry is written. It returns 1.
#define IORMESH_OP_HINT 1

SEC("raw_tp")
int iormesh_user_op(struct bpf_raw_tracepoint_args *ctx) {
    __u64 op = ctx->args[0];
    __u32 pid = (__u32)ctx->args[1];

    switch (op) {
    case IORMESH_OP_HINT:
        iormesh_hint_set(pid);
        return 1;
    }
    return 0;
}
