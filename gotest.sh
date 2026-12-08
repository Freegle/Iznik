#!/bin/bash
cd /tmp/claude-1000/s/345876704278/scratchpad/tb/pr2053/iznik-server-go || exit 1
go test "$@" 2>&1 | head -${LINES_MAX:-80}
