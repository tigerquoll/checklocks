# checklocks

## What it is

Checklocks is an analyzer for lock and atomic constraints. The analyzer relies
on explicit annotations to identify fields that should be checked for access.

This module also carries analyzers built on top of it, sharing its annotations
and its view of which fields are guarded. They ship in the same binary and are
individually switchable; see [Analyzers](#analyzers).

This is a standalone extraction of gVisor's `tools/checklocks`, which is not
published as an importable Go module of its own. It is packaged here so that it
can be installed and pinned like any other tool, with fixes applied that are
still working their way upstream.

> **This is a temporary home.** The repository exists so the analyzer can be
> consumed by Go module tooling, which requires a public repository. It may move
> to a permanent home later, so avoid depending on this exact path in anything
> that would be expensive to change. Fixes made here are intended for upstream.

## Installation

Requires Go 1.26 or later.

```sh
go install github.com/tigerquoll/checklocks/cmd/checklocks@latest
```

## Quick start

The binary is a `go vet` tool carrying every analyzer in this module. If
installed to the default path:

```sh
go vet -vettool=$(go env GOPATH)/bin/checklocks ./...
```

The binary also runs standalone, without `go vet`:

```sh
checklocks ./...
```

### Analyzers

| Analyzer | What it checks | Default |
| --- | --- | --- |
| `checklocks` | lock and atomic constraints, from annotations on fields and functions | on |
| `lockstringer` | lock hazards in lazily evaluated methods such as `String` | on |
| `lockorder` | acquisition order between declared lock classes | on (silent until classes are declared; same-class nesting is reported even with no order declared) |
| `lockblocking` | waiting while a lock class is held | on (silent until classes are declared) |
| `lockgap` | a lock released and taken again within one function | **off**: `-lockgap.enable=true` |

Each may be turned off by name, which is how a project adopts one at a time:

```sh
go vet -vettool=$(go env GOPATH)/bin/checklocks -lockstringer=false ./...
```

A disabled analyzer still runs when another one requires it, so disabling
`checklocks` silences its diagnostics without depriving `lockstringer` of the
guard annotations it reads.

### Flags in CI

A project gating CI on the analyzer will generally want the suggestions and the
diagnostics with no source position off:

```sh
go vet -vettool=$(go env GOPATH)/bin/checklocks \
	-checklocks.inferred=false -checklocks.wrappers=false ./...
```

Every flag is listed in the [Flags](docs/reference.md#flags) reference.

## Annotation syntax

These rules are shared by every analyzer. Each analyzer has its own markers to
ignore a finding and to state that a line must be reported:

| Analyzer | Ignore | Expected failure (test corpus) | Force |
| --- | --- | --- | --- |
| `checklocks` | `+checklocksignore` | `+checklocksfail` | `+checklocksforce` |
| `lockorder` | `+lockorderignore` | `+lockorderfail` | |
| `lockblocking` | `+lockblockingignore` | `+lockblockingfail` | |
| `lockstringer` | `+lockstringerignore` | `+lockstringerfail` | |
| `lockgap` | `+lockgapignore` | `+lockgapfail` | |

See [Testing](docs/development.md#testing) for the syntax of an expected failure.

### More than one annotation on a comment

A comment may carry several annotations, separated by a space:

```go
other.value = <-other.ch // +checklocksignore +lockblockingignore
```

This matters where the analyses meet. One line can be a finding in two of their
terms, and before a comment could carry two annotations the second one had to
go on the FUNCTION, which silences the whole body rather than the line. On one
real code base that widened two suppressions to two entire functions, and a
wait added to either of them later would have been silenced with them.

The separator is a space before the plus, because an annotation always begins
with one while a payload may contain spaces of its own: `+lockorder:A < B` and
a failure message are each one annotation. A payload containing `" +"` would be
split, which no annotation defined here can produce.

The comment must still BEGIN with an annotation. A comment that mentions one in
passing is prose, and prose about annotations is common in a code base that
uses them.

## Documentation

*   [checklocks](docs/checklocks.md): annotations for atomic access and lock enforcement, to allow for mixed semantics.
*   [Objects under construction](docs/construction.md): an object nothing else can reach cannot be raced with.
*   [Derived exclusions](docs/derived-exclusions.md): a method that takes its own receiver's lock.
*   [lockorder](docs/lockorder.md): the order in which lock classes are acquired.
*   [lockblocking](docs/lockblocking.md): a lock held across a wait is not a deadlock.
*   [lockgap](docs/lockgap.md): a critical section is a promise that what was true at the top of it is still true at the bottom.
*   [lockstringer](docs/lockstringer.md): `String`, `Error`, `MarshalJSON` and `MarshalLogObject` are called at a point the type's author does not choose.
*   [Grouped reports](docs/reports.md): one callee that acquires a class out of order is one defect.
*   [Known limits](docs/limits.md): a function whose lock states multiply past a bound is abandoned.
*   [Reference](docs/reference.md): each analyzer's own flags are namespaced under its name.
*   [Development](docs/development.md): `go test` builds the vettool and runs the analyzers over the corpus under `test/`.

## License

Apache License 2.0; see `LICENSE` and `NOTICE`.
