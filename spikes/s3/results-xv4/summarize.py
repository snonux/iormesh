#!/usr/bin/env python3
# Medians and ranges of task xv4's series, from the samples.txt files of
# one host's directory (BUILD-CONFIG/samples.txt, the rounds' files
# concatenated). Usage: summarize.py DIR
#
# Per build, configuration and thread count: the traced burst's CPU, the
# CPU a traced call added over the untraced run of the same round and
# thread count (burst_cpu_ms difference over the calls, two an op), the
# wall ratio, the tracer's CPU from ready to exit, its events and losses.
import statistics
import sys
from pathlib import Path

CONFIGS = ["netonly-unfolded", "netonly-folded", "default-unfolded", "default-folded"]
BUILDS = ["before", "after"]


def samples(path):
    """Yields (untraced, traced) dicts, paired in file order per thread count."""
    pending = {}
    for line in path.read_text().splitlines():
        if not line.startswith("mode="):
            continue
        f = dict(kv.split("=", 1) for kv in line.split() if "=" in kv)
        if f["mode"] == "untraced":
            pending[f["threads"]] = f
        elif f["mode"] == "traced":
            yield pending.pop(f["threads"]), f


def med(xs, fmt):
    return f"{fmt % statistics.median(xs)} ({fmt % min(xs)}-{fmt % max(xs)})"


def main():
    root = Path(sys.argv[1])
    added = {}
    for cfg in CONFIGS:
        for build in BUILDS:
            path = root / f"{build}-{cfg}" / "samples.txt"
            rows = {}
            for u, t in samples(path):
                rows.setdefault(t["threads"], []).append((u, t))
            for threads in sorted(rows, key=int):
                pairs = rows[threads]
                calls = 2 * int(pairs[0][1]["ops"])
                ucpu = [int(u["burst_cpu_ms"]) for u, _ in pairs]
                tcpu = [int(t["burst_cpu_ms"]) for _, t in pairs]
                per = [(int(t["burst_cpu_ms"]) - int(u["burst_cpu_ms"])) * 1e6 / calls for u, t in pairs]
                wall = [int(t["elapsed_ns"]) / int(u["elapsed_ns"]) for u, t in pairs]
                trc = [int(t["tracer_run_cpu_ms"]) for _, t in pairs]
                ev = [int(t["events"]) for _, t in pairs]
                lost = sum(int(t["lost"] or 0) for _, t in pairs)
                added[(cfg, threads, build)] = statistics.median(per)
                print(
                    f"{cfg} threads={threads} build={build} n={len(pairs)}"
                    f" untraced_cpu_ms={med(ucpu, '%d')} traced_cpu_ms={med(tcpu, '%d')}"
                    f" added_ns_per_call={med(per, '%.0f')} wall_ratio={med(wall, '%.2f')}"
                    f" tracer_run_cpu_ms={med(trc, '%d')} events={med(ev, '%d')} lost={lost}"
                )
    print()
    for (cfg, threads, build), after in sorted(added.items()):
        if build != "after":
            continue
        before = added[(cfg, threads, "before")]
        print(
            f"{cfg} threads={threads} added_ns_per_call before={before:.0f} after={after:.0f}"
            f" difference={before - after:.0f}"
        )


main()
