#!/bin/sh
# Runs every test inside the test container. Both suites run even if the first one fails.
status=0

echo "== Go"
# Without -p, a machine with many CPUs tests all packages at once and runs out of PostgreSQL connections.
go vet ./... && go test -race -count=1 -p 2 ./... || status=1

echo "== Web"
(cd web && node node_modules/vue-tsc/bin/vue-tsc.js --noEmit && node node_modules/vitest/vitest.mjs run) || status=1

exit $status
