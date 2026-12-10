#!/usr/bin/env bash
# Task xv4's series: the syscall-burst of spikes/s3/measure.sh (mode
# traced, as task qv4 ran it) under two builds of the tracer, "before"
# (the exit handler of a dropped call reads the clock) and "after" (it
# looks the enter's verdict up first), in four configurations.
#
# Usage: series.sh ROOT ROUNDS TRACER_CPU LOAD_CPUS
# ROOT holds repo/spikes/s3/measure.sh, repo/bin/workload.jar,
# repo/bin/iormesh-before, repo/bin/iormesh-after and repo/bin/cputime
# (a static build of spikes/s3/cputime.c). Everything the series writes
# stays under ROOT: the samples in ROOT/out/BUILD-CONFIG/rN/, the work
# directories in ROOT/tmp, this script's log in ROOT/out/log.txt.
#
# Each round runs the four configurations, each with both builds one
# after the other; which build goes first alternates from round to round,
# so drift lands on both.
set -euo pipefail

root=${1:?usage: series.sh ROOT ROUNDS TRACER_CPU LOAD_CPUS}
rounds=${2:?}
tracer_cpu=${3:?}
load_cpus=${4:?}
out=$root/out
export TMPDIR=$root/tmp
mkdir -p "$out" "$TMPDIR"

flags_of() {
    case $1 in
    netonly-unfolded) echo "-aggregate=false -no-trace-families file" ;;
    netonly-folded) echo "-no-trace-families file" ;;
    default-unfolded) echo "-aggregate=false" ;;
    default-folded) echo "" ;;
    esac
}

one() {
    local round=$1 cfg=$2 build=$3 rc=0 load
    load=$(cut -d' ' -f1-3 /proc/loadavg)
    S3_TRACER=$root/repo/bin/iormesh-$build S3_REV=xv4-$build \
        S3_OPS=500000 S3_THREADS="1 4" S3_RUNS=1 S3_MODES=traced \
        S3_TIME=$root/repo/bin/cputime S3_TRACER_CPU=$tracer_cpu \
        S3_LOAD_CPUS=$load_cpus S3_TRACER_FLAGS=$(flags_of "$cfg") \
        bash "$root/repo/spikes/s3/measure.sh" "$out/$build-$cfg/r$round" || rc=$?
    echo "round=$round cfg=$cfg build=$build exit=$rc load_before=$load $(date -u +%H:%M:%S)" >>"$out/log.txt"
}

echo "start $(date -u +%Y-%m-%dT%H:%M:%SZ) rounds=$rounds tracer_cpu=$tracer_cpu load_cpus=$load_cpus" >>"$out/log.txt"
for ((round = 1; round <= rounds; round++)); do
    order="before after"
    ((round % 2)) || order="after before"
    for cfg in netonly-unfolded netonly-folded default-unfolded default-folded; do
        for build in $order; do
            one "$round" "$cfg" "$build"
        done
    done
done
echo "done $(date -u +%H:%M:%S)" >>"$out/log.txt"
