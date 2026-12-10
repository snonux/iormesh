#!/usr/bin/env bash
# What task xv4's runs could have left on a host, as raw command output:
# taken before the first run and after the removal, to compare.
# Usage: state.sh
show() {
    echo "\$ $*"
    "$@" 2>&1
    echo
}

echo "# captured $(date -u +%Y-%m-%dT%H:%M:%SZ)"
show ls /opt
show sh -c "ls -d /run/iormesh /tmp/hsperfdata_root"
show sh -c "ls -A /tmp | wc -l"
show sh -c "find /sys/fs/bpf -mindepth 1 | wc -l"
show sh -c "bpftool prog show | grep -c '^[0-9]'"
show sh -c "bpftool prog show | grep '^[0-9]' | cut -d' ' -f1-3"
show sh -c "pgrep -c 'iormesh|java|cputime|measure'"
show findmnt -n -o TARGET -t sysfs,bpf
show getenforce
show sysctl kernel.bpf_stats_enabled
show cat /sys/devices/system/clocksource/clocksource0/current_clocksource
show cat /proc/loadavg
