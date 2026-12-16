# Grouped reports

Part of the [checklocks documentation](../README.md#documentation).

One callee that acquires a class out of order is one defect, however many call
sites reach it. Reported per site, a single mistake in a widely used helper
fills a page.

`-lockorder.group` and `-lockblocking.group` (both default false) collapse the
sites of one defect into a single diagnostic, keyed by what is acquired, through
which callee, and what was held. The first site carries the message; the rest
are attached to it as related positions, which `go vet` prints beneath it:

```
queue.go:2554:83: acquiring Application (via injectedTakesApp) while holding Queue: ...
queue.go:2555:83: 	and reached from here
queue.go:2556:83: 	and reached from here
```

**Be clear about what this does and does not save.** The output is not
shorter — each site is still a line, because each site still has a position
worth printing. What changes is the number of *diagnostics*: five findings
become one finding with five sites, which is what the reader needs in order to
know there is one thing to fix. A tool that counts diagnostics sees the
difference; a tool that counts lines does not.

Both flags are off by default. Grouping changes the shape of the output, and a
project may be reading it with something other than its eyes.

## Suppression is unchanged

Grouping decides how diagnostics are printed, never whether they are produced,
and every site is still considered individually:

*   an ignore applies to the site it is written on, and to nothing else;
*   a group is reported if any of its sites is unsuppressed, and lists only the
    sites that are;
*   a group all of whose sites are suppressed is silent.

A `+lockorderfail` expectation is likewise met per site, whether that site ends
up carrying the message or attached to it.

## Ignoring and forcing

From time to time, it may be necessary to ignore results produced by the
analyzer. These can be disabled on a per-field, per-function or per-line basis.

For fields, `+checklocksignore` drops the lock suggestion and the atomic-use
check for that field; it does not affect `+checklocks` guards. See
[Suggestions](checklocks.md#suggestions).

For functions, the `+checklocksignore` annotation can be applied. This prevents
any local analysis from taking place. Note that the other annotations can still
be applied to the function, which will enforce assertions in caller analysis.
For example:

```go
// +checklocks:ts.mu
// +checklocksignore
func foo(ts *testStruct) {
  ts.guardedField = 1
}
```

For individual lines, the `+checklocksforce` annotation can be applied after the
statement. This does not simply ignore the line, rather it *forces* the
necessary assertion to become true. For example, if a lock must be held, this
annotation will mark that lock as held for all subsequent lines. For example:

```go
func foo(ts *testStruct) {
  ts.guardedField = 1 // +checklocksforce: don't care about locking.
}
```

In general, both annotations should be highly discouraged. It should be possible
to avoid their use by factoring functions in such a way that annotations can be
applied consistently and without the need for ignoring and forcing.

Each analyzer has its own ignore marker, listed in
[Annotation syntax](../README.md#annotation-syntax), and no other analyzer's marker
silences it. In particular `+checklocksignore` silences neither `lockstringer`
nor `lockgap`; see their sections for why.

For `lockorder`, `+lockorderignore` on a function drops its ordering reports and
keeps its acquisitions from reaching its callers; on a single line it drops that
line's ordering reports, which for a function value passed as an argument is the line of the
call that passes it. It does not hide the function's waits from
`lockblocking`. A literal the function calls or defers in place, or its
range-over-func loop body, follows its ignore; any other literal (started with
`go`, passed to another function, or stored) is analyzed as a function of its
own and is not covered. The same rule for literals holds for
`+lockblockingignore`.
