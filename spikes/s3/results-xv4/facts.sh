#!/usr/bin/env bash
# The facts of a host task xv4 measured on, as raw command output.
# Usage: facts.sh ROOT   (ROOT is the staging directory, see series.sh)
# Nothing here names the host: the journal is read without host names
# and df prints no device.
root=${1:?usage: facts.sh ROOT}

show() {
    echo "\$ $*"
    "$@" 2>&1
    echo
}

echo "# captured $(date -u +%Y-%m-%dT%H:%M:%SZ)"
show uname -r
show nproc
show sh -c "grep -m1 'model name' /proc/cpuinfo"
show systemd-detect-virt
show free -g
show uptime -s
show cat /proc/loadavg
show getenforce
show sh -c "java -version"
show df --output=fstype,size,avail "$root"
show cat /sys/devices/system/clocksource/clocksource0/current_clocksource
show cat /sys/devices/system/clocksource/clocksource0/available_clocksource
show sh -c "journalctl -k -b --no-pager --no-hostname -o short-monotonic | grep -i 'clocksource\|tsc' | grep -i 'unstable\|switched\|watchdog'"
for _ in 1 2 3; do
    show taskset -c 0 python3 "$root/clockcost.py"
done
show sh -c "cd '$root/repo/bin' && sha256sum iormesh-before iormesh-after workload.jar cputime"
show "$root/repo/bin/iormesh-before" version
show "$root/repo/bin/iormesh-after" version
