#!/bin/sh
if [ -n "$WRK_RATE" ]; then
    exec wrk -R "$WRK_RATE" "$@"
else
    exec wrk "$@"
fi
