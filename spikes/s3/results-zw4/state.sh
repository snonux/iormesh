#!/usr/bin/env bash
# What task zw4's runs could have left on a host, as raw command
# output: taken before the first run and after the removal, to compare.
# Usage: state.sh
show() {
    echo "\$ $*"
    "$@" 2>&1
    echo
}

echo "# captured $(date -u +%Y-%m-%dT%H:%M:%SZ)"
show uname -r
show ls /opt
show sh -c "ls -d /run/iormesh /tmp/hsperfdata_root"
show sh -c "ls -A /tmp | wc -l"
show ls -A /tmp
show sh -c "find /sys/fs/bpf -mindepth 1 | wc -l"
show sh -c "bpftool prog show | grep -c '^[0-9]'"
show sh -c "bpftool prog show | grep '^[0-9]' | cut -d' ' -f1-3"
show sh -c "pgrep -c 'iormesh|internal.test|java'"
show findmnt -n -o TARGET -t sysfs,bpf
show sh -c "lsns -t net -n -o NS,COMMAND | cut -c1-60"
show sh -c "lsns -t pid -n -o NS,COMMAND | cut -c1-60"
show cat /sys/class/net/lo/queues/rx-0/rps_cpus
show sysctl net.ipv4.tcp_fin_timeout
show getenforce
show cat /sys/devices/system/clocksource/clocksource0/current_clocksource
show cat /sys/devices/system/clocksource/clocksource0/available_clocksource
show sysctl net.ipv4.tcp_wmem net.ipv4.tcp_rmem net.core.wmem_max net.core.rmem_max
show nproc
show cat /proc/loadavg
