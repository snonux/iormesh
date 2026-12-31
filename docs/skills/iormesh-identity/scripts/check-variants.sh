#!/bin/sh
# Each argument after the rules is a separate deployment, in classpath order.
set -eu
if [ "$#" -lt 2 ]; then
    echo 'usage: check-variants.sh PROJECT.identity CLASSPATH [CLASSPATH ...]' >&2
    exit 2
fi
rules=$1
shift
status=0
number=0
for jars do
    number=$((number + 1))
    printf '\nDeployment %s\n' "$number"
    if ! "${IORMESH_BIN:-iormesh}" identity-check -rules "$rules" -classpath "$jars"; then
        status=1
    fi
done
exit "$status"
