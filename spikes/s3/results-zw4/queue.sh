#!/bin/bash
# queue.sh: waits for the series that runs (run.sh's run.pid), then runs
# the series given on its stdin, one a line (run.sh's arguments), in order.
cd /opt/iormesh-zw4 || exit 1
while read -r line; do
    while [ -e run.pid ]; do sleep 5; done
    eval "./run.sh $line"
done
echo "queue done $(date +%T)" >> logs/series.log
