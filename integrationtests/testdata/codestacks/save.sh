#!/bin/bash
# The Bash program of TestCodeStacks; see save.c.
save_order() {
  echo order > "$1" # the open
}

handle() {
  save_order "$1" # the call
}

echo $$
while [ ! -e "$IORMESH_WORKLOAD_STARTUP_FILE" ]; do
  read -r -t 0.01 < <(:)
done
for _ in {1..20}; do
  handle "${@: -1}"
done
