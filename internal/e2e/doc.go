// Package e2e drives the built server and desktop binaries over HTTP and
// SSE against testkit/fakeoai. The tests carry the e2e build tag:
//
//	GOWORK=off go test -race -count=1 -tags e2e ./e2e/...
//
// With TEST_DATABASE_DSN set, the PostgreSQL parts (S4, S15) run as well;
// without it they skip, or fail when MOCHY_REQUIRE_PG=1.
package e2e
