#!/bin/bash
# summarize.sh <log>...: for each log of TestStreamSeqConcurrentSenders
# runs, the passed and failed runs, the failures by message, the least,
# median and most writes with tcp_seq among the runs that counted them,
# and the same of the time until both senders slept in a write (ms), in
# the builds that log it.
for f in "$@"; do
    case $f in *.gz) cat="zcat" ;; *) cat="cat" ;; esac
    pass=$($cat "$f" | grep -c '^ *--- PASS: TestStreamSeqConcurrentSenders')
    fail=$($cat "$f" | grep -c '^ *--- FAIL: TestStreamSeqConcurrentSenders')
    counts=$($cat "$f" | sed -n 's/.*: \([0-9]*\) of 200 writes carried tcp_seq; the rest.*/\1/p' | sort -n)
    n=$(echo "$counts" | grep -c .)
    echo "$f: passed $pass, failed $fail; counted $n runs"
    if [ "$n" -gt 0 ]; then
        echo "  with tcp_seq: least $(echo "$counts" | head -1)," \
            "median $(echo "$counts" | sed -n "$(((n + 1) / 2))p")," \
            "most $(echo "$counts" | tail -1)"
    fi
    waits=$($cat "$f" | sed -n 's/.*both senders slept in a write \([0-9.]*\)ms after.*/\1/p' | sort -n)
    w=$(echo "$waits" | grep -c .)
    if [ "$w" -gt 0 ]; then
        echo "  both senders asleep after (ms), $w runs: least $(echo "$waits" | head -1)," \
            "median $(echo "$waits" | sed -n "$(((w + 1) / 2))p")," \
            "most $(echo "$waits" | tail -1)"
    fi
    $cat "$f" | grep -cE 'both senders slept in a write [0-9.]*(s|µs) after' |
        sed 's/^/  waits not in ms: /'
    $cat "$f" | grep -E 'want some but not all|write events, want|did not all block' |
        sed -E 's/^ *streamseq_root_test.go:[0-9]+: //; s/tid [0-9]+/tid N/' | sort | uniq -c
done
