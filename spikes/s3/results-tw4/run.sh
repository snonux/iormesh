#!/bin/bash
# run.sh <build> <series> <runs> <test args...>: runs the staged test binary
# of <build> <runs> times, one after the other, as processes of their own.
# Each run's output goes to logs/<build>-<series>-<n>.log, a summary line
# with exit status and load averages to logs/series.log.
set -u
base=/opt/iormesh-tw4
build=$1 series=$2 runs=$3
shift 3
mkdir -p "$base/logs"
echo $$ > "$base/run.pid"
for n in $(seq 1 "$runs"); do
    before=$(cut -d' ' -f1-3 /proc/loadavg)
    log="$base/logs/$build-$series-$n.log"
    (cd "$base/$build/internal" && ./internal.test "$@") > "$log" 2>&1
    rc=$?
    echo "$build $series-$n exit=$rc load_before=$before load_after=$(cut -d' ' -f1-3 /proc/loadavg) $(date +%T)" >> "$base/logs/series.log"
done
echo "done $build $series $(date +%T)" >> "$base/logs/series.log"
rm -f "$base/run.pid"
