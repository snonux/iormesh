#!/usr/bin/env python3
"""Task 2v4: the table of docs/spikes/s3-overhead/following.md, "Where
the hold-back's time went", from this directory's samples.

  python3 -I spikes/s3/results-2v4/table.py

Per file, case (T-off: no connection, the control; T-off-conn: a
connection to an untraced peer) and thread count: the range over the
rounds of the tracer's CPU per emitted event, the records lost and
memory.peak, and the per-event ratio of each connection run to the
control of its round (the control of after.jsonl for
before-interleaved.jsonl, whose runs were interleaved with it)."""
import json
import os

HERE = os.path.dirname(os.path.abspath(__file__))


def load(name):
    with open(os.path.join(HERE, name)) as f:
        return [d for d in map(json.loads, f) if "header" not in d]


def span(vals, fmt):
    return fmt.format(min(vals)) + "-" + fmt.format(max(vals))


def main():
    sets = {n: load(n + ".jsonl") for n in ("before", "before-interleaved", "after")}
    controls = {"before": "before", "before-interleaved": "after", "after": "after"}
    for name, rows in sets.items():
        for threads in (1, 4):
            ctl = {d["round"]: d["ns_per_event"] for d in sets[controls[name]]
                   if d["case"] == "T-off" and d["threads"] == threads}
            for case in ("T-off", "T-off-conn"):
                runs = [d for d in rows if d["case"] == case and d["threads"] == threads]
                if not runs:
                    continue
                line = (f"{name:19} {case:10} t{threads} n={len(runs)}"
                        f" us/event {span([d['ns_per_event'] / 1e3 for d in runs], '{:.2f}')}"
                        f" lost {span([d['lost'] for d in runs], '{}')}"
                        f" peak GB {span([d['mem_peak'] / 1e9 for d in runs], '{:.2f}')}")
                if case == "T-off-conn":
                    ratios = [d["ns_per_event"] / ctl[d["round"]] for d in runs]
                    line += " x control " + " ".join(f"{r:.2f}" for r in ratios)
                    line += " lost by round " + " ".join(str(d["lost"]) for d in runs)
                print(line)


if __name__ == "__main__":
    main()
