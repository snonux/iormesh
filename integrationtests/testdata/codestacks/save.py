# The Python program of TestCodeStacks; see save.c.
import os
import sys
import time


class Store:
    def save_order(self, path):
        with open(path, "w") as out:  # the open
            out.write("order")


def handle(store, path):
    store.save_order(path)  # the call


print(os.getpid(), flush=True)
while not os.path.exists(os.environ["IORMESH_WORKLOAD_STARTUP_FILE"]):
    time.sleep(0.01)
for _ in range(20):
    handle(Store(), sys.argv[-1])
    time.sleep(0.01)
