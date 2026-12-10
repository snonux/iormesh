#!/usr/bin/env bash
# Joins the rounds of task xv4's series: writes, for every BUILD-CONFIG
# directory series.sh filled under ROOT/out, the rounds' samples.txt in
# round order into DEST/BUILD-CONFIG/samples.txt (headers included), and
# copies the series' log. Usage: collect.sh ROOT DEST
set -euo pipefail

root=${1:?usage: collect.sh ROOT DEST}
dest=${2:?}
for dir in "$root"/out/*-*/; do
    name=$(basename "$dir")
    mkdir -p "$dest/$name"
    # Rounds in numeric order (r1 ... r10): a version sort.
    find "$dir" -name samples.txt | sort -V | xargs cat >"$dest/$name/samples.txt"
done
cp "$root/out/log.txt" "$dest/log.txt"
