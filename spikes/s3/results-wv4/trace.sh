#!/bin/bash
# trace.sh <build> <count>: runs TestDrainMarkAfterEnd <count> times with
# keepalive.bt beside it; the probe's output goes to logs/<build>-bt.txt,
# the test's to logs/<build>-traced.log.
set -u
base=/opt/iormesh-wv4
build=$1 count=$2
echo $$ > "$base/run.pid"
bpftrace "$base/keepalive.bt" > "$base/logs/$build-bt.txt" 2>&1 &
bt=$!
until grep -q "Attach" "$base/logs/$build-bt.txt"; do kill -0 "$bt" || exit 1; sleep 0.2; done
sleep 2
before=$(cut -d' ' -f1-3 /proc/loadavg)
(cd "$base/$build/internal" && ./internal.test -test.v -test.count="$count" \
    -test.run '^TestDrainMarkAfterEnd$') > "$base/logs/$build-traced.log" 2>&1
rc=$?
kill -INT "$bt"
wait "$bt"
echo "$build traced exit=$rc load_before=$before load_after=$(cut -d' ' -f1-3 /proc/loadavg) $(date +%T)" >> "$base/logs/series.log"
rm -f "$base/run.pid"
