# Development

Part of the [checklocks documentation](../README.md#documentation).

```sh
go build ./...
go test ./...
```

`go test` builds the vettool and runs the analyzers over the corpus under
`test/`. Each case in `analyzer_test.go` names an analyzer, its packages and its
mode flags. `TestAnalyzer` runs a case with the other analyzers off.
`TestAnalyzerAllEnabled` runs it with every analyzer on, `lockgap` included, so
a line one analyzer reports in another's corpus must carry that analyzer's
marker too. `TestAnalyzerStandalone` repeats selected cases through the binary
run directly, where each analyzer keeps its own fact store.

The corpora are self-checking. A line that must be reported carries
`+<analyzer>fail[=substring[|substring...]]`, and several markers may share one
comment. A marked line that produces nothing reports `missing expected failure`.
Any output at all fails the test.

## Testing

Tests can be built using the `+checklocksfail` annotation. When applied after a
statement, these will generate a report if the line does *not* fail an
assertion. The optional value matches a substring of the failure message and
multiple expected failures can be separated with `|`. For example:

```go
func foo(ts *testStruct) {
  ts.guardedField = 1 // +checklocksfail=violation
}
```

These annotations are primarily useful for analyzer development and testing.

## Provenance

Derived from [google/gvisor](https://github.com/google/gvisor) `tools/checklocks`
at commit
[`1919d96`](https://github.com/google/gvisor/commit/1919d9633a18b204f8ab29dbae3c3b90bc93f07d),
Apache License 2.0. Files containing gVisor-derived code keep the gVisor copyright line, with a modification line where changed; see `NOTICE`.

The base import is a single commit, and each fix is a separate commit on top, so
`git log` shows exactly what diverges from upstream. The fixes are:

| Fix | Upstream |
| --- | --- |
| Panic on cross-package use of unexported global guards | [google/gvisor#14078](https://github.com/google/gvisor/pull/14078), filed |
| Pointer-typed global guards resolved through the pointer | [tigerquoll/gvisor#3](https://github.com/tigerquoll/gvisor/pull/3), pending |
| Guard annotations on package-level variable declarations | [tigerquoll/gvisor#4](https://github.com/tigerquoll/gvisor/pull/4), pending |

Beyond what standing alone requires (the package moved to the repository root,
import paths rewritten, bazel `BUILD` files dropped), `checklocks` has been
extended here. None of the following is derived from gVisor: accessor functions
resolving to the variable they return; lock types (`+checklockslocktype`);
structure guards (`+checklocks` on a type, `+checklocksguardedby`,
`+checklocksunguarded`); objects under construction (`+checklocksreturnsfresh`,
`+checklocksfresh`); guards on type-asserted values; annotated function
literals; derived exclusions; range-over-func bodies; several annotations on one
comment; and the "gave up" and "lost track" diagnostics. `git log 94332c5..`
lists each change.

Added here rather than derived from gVisor: the `lockstringer`, `lockorder`,
`lockblocking` and `lockgap` analyzers, the `go test` corpus driver, and the
multi-analyzer binary. The self-check machinery was generalised so that each
analyzer has its own `+<analyzer>fail` marker.
