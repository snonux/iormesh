#!/usr/bin/env python3
# Medians of task xw4's two clock benchmarks, from one clocksource's
# directory (clockbench.txt: three runs of clockbench; kernelclock.txt:
# kernelclock.sh's rounds). Usage: benchsummary.py DIR
#
# Prints the median CPU per call of every clockbench loop, the cost of a
# clock read in the kernel as user space sees it (the clock_gettime
# system call less getppid), and for the BPF probe the median CPU per
# call by kind and count with the cost of one in-probe read: the rise
# from 0 to 4 reads over 4, less the same rise of the store-only probes.
import re
import statistics
import sys
from pathlib import Path


def fields(line):
    return dict(kv.split("=", 1) for kv in line.split() if "=" in kv)


def main():
    root = Path(sys.argv[1])
    loops = {}
    for line in (root / "clockbench.txt").read_text().splitlines():
        loops.setdefault(line.split()[0], []).append(int(fields(line)["cpu_ns_per_call"]))
    med = {name: statistics.median(v) for name, v in loops.items()}
    for name, v in loops.items():
        print(f"clockbench {name} cpu_ns_per_call median={med[name]} ({min(v)}-{max(v)}) n={len(v)}")
    for clock in ("monotonic", "boottime"):
        cost = med[f"syscall_clock_gettime_{clock}"] - med["syscall_getppid"]
        print(f"clockbench syscall_clock_gettime_{clock} less syscall_getppid = {cost}")

    probe = {}
    for line in (root / "kernelclock.txt").read_text().splitlines():
        if not re.match(r"round=\d+ kind=", line):
            continue
        f = fields(line)
        probe.setdefault((f["kind"], int(f["n"])), []).append(int(f["cpu_ns_per_call"]))
    pm = {k: statistics.median(v) for k, v in probe.items()}
    for (kind, n), v in sorted(probe.items()):
        print(f"probe kind={kind} n={n} cpu_ns_per_call median={pm[(kind, n)]} ({min(v)}-{max(v)}) rounds={len(v)}")
    read_step = (pm[("read", 4)] - pm[("read", 0)]) / 4
    store_step = (pm[("store", 4)] - pm[("read", 0)]) / 4
    print(f"probe read+store step (0 to 4 reads, over 4) = {read_step:.0f}")
    print(f"probe store step (0 to 4 stores, over 4) = {store_step:.0f}")
    print(f"probe one bpf_ktime_get_boot_ns = {read_step - store_step:.0f}")


main()
