// Task xw4: what one clock read and one cheap syscall cost a process on
// this host, in C (clockcost.py of task xv4 asks python the same).
//
// Usage: clockbench [CALLS]         every loop, one line each
//        clockbench getppid CALLS   only the getppid loop, for a run under
//                                   a BPF probe (kernelclock.sh)
//
// Each loop makes CALLS calls and prints the wall time and the process's
// own CPU time (CLOCK_PROCESS_CPUTIME_ID) per call, in ns. The loops:
//   clock_gettime(CLOCK_MONOTONIC) and (CLOCK_BOOTTIME) through libc,
//     which is the vDSO where the clocksource allows it (tsc, kvm-clock)
//     and the system call where it does not (hpet, acpi_pm);
//   the same two through syscall(2), so always in the kernel;
//   getppid through syscall(2): a system call that reads no clock.
// Build: cc -O2 -static -o clockbench clockbench.c
#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

static long long ns_of(clockid_t id) {
    struct timespec ts;

    syscall(SYS_clock_gettime, id, &ts);
    return ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

typedef void (*call_fn)(void);

static struct timespec sink;
static void libc_mono(void) { clock_gettime(CLOCK_MONOTONIC, &sink); }
static void libc_boot(void) { clock_gettime(CLOCK_BOOTTIME, &sink); }
static void sys_mono(void) { syscall(SYS_clock_gettime, CLOCK_MONOTONIC, &sink); }
static void sys_boot(void) { syscall(SYS_clock_gettime, CLOCK_BOOTTIME, &sink); }
static void sys_getppid(void) { syscall(SYS_getppid); }

// loop times calls calls of fn and prints one line.
static void loop(const char *name, call_fn fn, long calls) {
    long long wall = ns_of(CLOCK_MONOTONIC), cpu = ns_of(CLOCK_PROCESS_CPUTIME_ID);

    for (long i = 0; i < calls; i++)
        fn();
    wall = ns_of(CLOCK_MONOTONIC) - wall;
    cpu = ns_of(CLOCK_PROCESS_CPUTIME_ID) - cpu;
    printf("%s calls=%ld wall_ns_per_call=%lld cpu_ns_per_call=%lld\n", name, calls, wall / calls, cpu / calls);
}

int main(int argc, char **argv) {
    if (argc == 3 && !strcmp(argv[1], "getppid")) {
        loop("syscall_getppid", sys_getppid, atol(argv[2]));
        return 0;
    }
    long calls = argc > 1 ? atol(argv[1]) : 1000000;

    loop("libc_clock_gettime_monotonic", libc_mono, calls);
    loop("libc_clock_gettime_boottime", libc_boot, calls);
    loop("syscall_clock_gettime_monotonic", sys_mono, calls);
    loop("syscall_clock_gettime_boottime", sys_boot, calls);
    loop("syscall_getppid", sys_getppid, calls);
    return 0;
}
