#!/usr/bin/env bash
# Task xw4: what one bpf_ktime_get_boot_ns costs inside a BPF program on
# the exit of a system call, which is where the tracer's exit handlers
# read the clock. A getppid loop (clockbench) runs under a bpftrace probe
# on tracepoint:raw_syscalls:sys_exit that reads the boot clock 0, 1, 2
# and 4 times for the loop's own calls and stores each reading in a map
# (or the read would be dropped as dead code); the CPU a call costs the
# loop rises by one in-kernel read and one store per step. The "store"
# rows are the same probes storing a constant: their step is the store
# alone, to take off. bpftrace's nsecs(boot) is
# bpf_ktime_get_boot_ns: the script first counts that helper's calls in
# the loaded 2-read program (bpftool's xlated dump).
#
# Usage: kernelclock.sh ROOT CALLS ROUNDS   (as root; needs bpftrace)
# ROOT holds the static clockbench. Prints the clocksource, then per round
# one clockbench line per kind (read, store) and number of them.
set -euo pipefail

root=${1:?usage: kernelclock.sh ROOT CALLS ROUNDS}
calls=${2:?}
rounds=${3:?}

probe_of() {
    local body="" i value="nsecs(boot)"
    [ "${2:-read}" = read ] || value=1
    for ((i = 0; i < $1; i++)); do
        body+="@t$i = $value; "
    done
    # The filter and the count stay in the probe with 0 reads, so the
    # steps differ by the reads (and their stores) alone.
    echo "tracepoint:raw_syscalls:sys_exit /comm == \"clockbench\"/ { @n = count(); $body}"
}

echo "clocksource $(cat /sys/devices/system/clocksource/clocksource0/current_clocksource)"
bpftrace -q -e "$(probe_of 2)" 2>/dev/null &
bt=$!
sleep 3
id=$(bpftool prog show | awk -F: '/ tracepoint /{id=$1} END{print id}')
echo "bpf_ktime_get_boot_ns calls in the loaded 2-read program: $(bpftool prog dump xlated id "$id" | grep -c 'call bpf_ktime_get_boot_ns' || true)"
kill -INT "$bt"
wait "$bt" 2>/dev/null || true
echo "no probe: $(taskset -c 0 "$root/clockbench" getppid "$calls")"
for ((r = 1; r <= rounds; r++)); do
    for spec in read:0 read:1 read:2 read:4 store:1 store:2 store:4; do
        kind=${spec%%:*}
        n=${spec##*:}
        line=$(taskset -c 1 bpftrace -q -e "$(probe_of "$n" "$kind")" \
            -c "/usr/bin/taskset -c 0 $root/clockbench getppid $calls" 2>/dev/null | grep '^syscall_getppid')
        echo "round=$r kind=$kind n=$n $line"
    done
done
