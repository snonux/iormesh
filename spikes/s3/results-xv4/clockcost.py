# Cost of one clock read and of one getppid on this host: 200,000 calls
# each, the empty loop's time taken off (as tasks pv4 and qv4 took it).
import os
import time

N = 200000


def loop(fn):
    t = time.perf_counter_ns()
    for _ in range(N):
        fn()
    return time.perf_counter_ns() - t


def nothing():
    pass


base = loop(nothing)
clock = loop(lambda: time.clock_gettime_ns(time.CLOCK_MONOTONIC))
ppid = loop(os.getppid)
lam = loop(lambda: None)
print("calls", N)
print("empty call loop ns/call", base // N)
print("empty lambda loop ns/call", lam // N)
print("clock_gettime(CLOCK_MONOTONIC) ns/call, lambda loop taken off", (clock - lam) // N)
print("getppid ns/call, empty call loop taken off", (ppid - base) // N)
