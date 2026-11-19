# mochy

Module `github.com/mochyai/mochy`: the Mochy backend.

The design is in [docs/architecture/](docs/architecture/). Start with
`00-overview.md`; the package layout and import rules are in `05-layout.md`,
and the implementation plan is `08-implementation-plan.md` (`plan.json`).

`archtest` enforces the import whitelist of `05-layout.md` over every package,
test files included:

```sh
GOWORK=off go test -count=1 ./internal/archtest
```
