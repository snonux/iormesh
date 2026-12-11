#!/usr/bin/env bash
# Task xw4: one clocksource's measurements in the temporary guest, driven
# from the laptop that hosts it. Sets the guest's clocksource, takes the
# guest's facts and the two clock benchmarks, runs task xv4's series
# (../results-xv4/series.sh, unchanged, staged in the guest), and brings
# the samples, the log and the summary back into DEST.
#
# Usage: hostrun.sh GUEST CLOCK ROUNDS BENCH_CALLS DEST
# GUEST is a command that runs its arguments as root in the guest (an ssh
# wrapper); CLOCK one of the guest's available clocksources; BENCH_CALLS
# the calls per loop of kernelclock.sh (fewer where a read is dear).
# The caller holds the laptop's gate lock around this script, so no test
# gate runs beside the series; the laptop's load average before and after
# is written to DEST/laptop-load.txt.
set -euo pipefail

guest=${1:?usage: hostrun.sh GUEST CLOCK ROUNDS BENCH_CALLS DEST}
clock=${2:?}
rounds=${3:?}
bench_calls=${4:?}
dest=${5:?}
root=/opt/iormesh-xw4
mkdir -p "$dest"

echo "before $(date -u +%Y-%m-%dT%H:%M:%SZ) loadavg $(cat /proc/loadavg)" >>"$dest/laptop-load.txt"
"$guest" "echo $clock >/sys/devices/system/clocksource/clocksource0/current_clocksource"
"$guest" "rm -rf $root/out $root/tmp $root/res; bash $root/facts.sh $root" >"$dest/guest-facts.txt"
"$guest" "for i in 1 2 3; do taskset -c 0 $root/clockbench 200000; done" >"$dest/clockbench.txt"
"$guest" "bash $root/kernelclock.sh $root $bench_calls 3 | grep -v '^\$'" >"$dest/kernelclock.txt"
echo "benchmarks done $(date -u +%Y-%m-%dT%H:%M:%SZ) loadavg $(cat /proc/loadavg)" >>"$dest/laptop-load.txt"
"$guest" "bash $root/series.sh $root $rounds 3 0-2" >"$dest/series-output.txt" 2>&1
echo "after $(date -u +%Y-%m-%dT%H:%M:%SZ) loadavg $(cat /proc/loadavg)" >>"$dest/laptop-load.txt"
"$guest" "bash $root/collect.sh $root $root/res && python3 $root/summarize.py $root/res >$root/res/summary.txt && tar -C $root/res -cf - ." | tar -C "$dest" -xf -
"$guest" "cat /sys/devices/system/clocksource/clocksource0/current_clocksource /proc/loadavg" >"$dest/guest-after.txt"
