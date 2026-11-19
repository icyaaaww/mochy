# The frontend production runs (eino-flow-ui 41b42c99, a read-only
# checkout; -ui-src picks another) against the new server in headless
# Chromium. `make run` builds both, runs every flow twice and
# writes .cache/report.json. `make pg` runs them on one instance on a
# fresh PostgreSQL database behind the proxy, `make multi` on two instances
# sharing that database behind the round-robin proxy, plus the kill and drain
# flows; reports go to .cache/pg and .cache/multi. pg runs the flows that are
# not multi-only, on one instance: it is for telling a PostgreSQL problem
# from a two-instance one when multi fails, and is not in the release table.
# `make old` runs the same flows against the old server (main 9fe5a2d) on
# its own PostgreSQL database, report in
# .cache/old; `make table` sets each flow's result per mode side by side,
# new-server regressions first, and exits 1 on a new-server regression or a new-server failure old
# never ran, 2 when the reports differ in new-server or frontend commit, come from
# a dirty checkout, or ran only some flows. PG_DSN and PG_CONTAINER pick the test PostgreSQL
# (e.g. PG_DSN=postgres://test:test@127.0.0.1:55461/mochy?sslmode=disable
# PG_CONTAINER=mochy-test-pg2).
GO := GOWORK=off go
PG_DSN ?= postgres://test:test@127.0.0.1:55460/mochy?sslmode=disable
PG_CONTAINER ?= mochy-test-pg
PG := -admin-dsn '$(PG_DSN)' -pg-container '$(PG_CONTAINER)'

.PHONY: run pg multi old table dry serve unit static

run:
	$(GO) run . -runs 2

pg:
	$(GO) run . -runs 2 -mode pg $(PG) -cache .cache/pg -ui-cache .cache/ui

multi:
	$(GO) run . -runs 2 -mode multi $(PG) -cache .cache/multi -ui-cache .cache/ui

old:
	$(GO) run . -runs 2 -mode old $(PG) -cache .cache/old -ui-cache .cache/ui

table:
	$(GO) run . -table .cache/old/report.json,.cache/report.json,.cache/multi/report.json

# The server without the frontend: load must fail, owned by host/httpapi.
dry:
	$(GO) run . -runs 1 -no-frontend -only load -cache .cache/dry

serve:
	$(GO) run . -serve

# gofmt and vet; .cache holds exported trees of other modules, not ours.
static:
	@out=$$(gofmt -l . | grep -v '^.cache/'); \
	if [ -n "$$out" ]; then echo "gofmt: unformatted files:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...

unit:
	$(GO) test -count=1 ./...
