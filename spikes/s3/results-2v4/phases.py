#!/usr/bin/env python3
"""Task 2v4: the phases of one probed run, from the PROBE lines the
temporary timeline probe printed to the tracer's stderr (t in ms since the
first batch, records handled, events held in the correlator's queue, bytes
waiting in the ring). Prints, per file: the fill (queue growing), the
drain and the rest, each with its duration and records per second, and
when the ring first held more than 16.7 MB."""
import re
import sys

RX = re.compile(r"PROBE t=([\d.]+) recs=(\d+) queue=(\d+) backlog=(\d+)")


def rate(a, b):
    dt = b[0] - a[0]
    return f"{dt:6.1f} ms {(b[1] - a[1]) / dt / 1e3:5.2f} M records/s" if dt > 0 else "-"


for path in sys.argv[1:]:
    rows = [tuple(float(x) for x in m.groups()) for m in map(RX.search, open(path)) if m]
    busy = [r for r in rows if r[1] > 1000]
    held = [r for r in busy if r[2] > 1000]
    full = next((r[0] for r in rows if r[3] > 16_700_000), None)
    peak = max(r[3] for r in rows)
    print(path.rsplit("/", 1)[-1])
    if held:
        after = [r for r in busy if r[0] > held[-1][0]]
        print(f"  fill   {rate(held[0], held[-1])}, queue up to {int(max(r[2] for r in held))}")
        if after:
            print(f"  drain  {after[0][0] - held[-1][0]:6.1f} ms")
            print(f"  after  {rate(after[0], after[-1])}")
    else:
        print(f"  whole  {rate(busy[0], busy[-1])}")
    print(f"  ring backlog peak {peak / 1e6:.2f} MB, full at t={full} ms")
