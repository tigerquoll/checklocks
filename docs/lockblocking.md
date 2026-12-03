# lockblocking

Part of the [checklocks documentation](../README.md#documentation).

A lock held across a wait is not a deadlock and breaks no ordering rule, so
neither `lockorder` nor a runtime cycle detector has anything to say about it.
What it does is bound the time every other user of that lock waits by the time
the wait takes, which for a round trip to another process is unbounded: if the
far side never answers, the lock is never released and the system stops.

`lockblocking` reports reaching a wait while a declared lock class is held. It
uses the classes `lockorder` declares, and it does not use the order: the
question is whether a lock is held, not which one.

```go
// +lockclass:App
type app struct{ mu sync.Mutex }

func (a *app) release(c chan result) {
    a.mu.Lock()
    defer a.mu.Unlock()
    a.notify(c)
    <-c                          // reported: a channel receive while holding App
}
```

## What counts as a wait

A list, not an inference:

*   a channel send or receive, and a `select` **without** a default case,
*   `time.Sleep`, `sync.WaitGroup.Wait`, `sync.Cond.Wait`,
*   `net/http` round trips: the `http.Client` methods, the package level
    helpers and `RoundTrip`,
*   `os/user` lookups, which go through the name service switch and from there
    to whatever directory it is configured against,
*   the kubernetes client calls that talk to the API server: methods named
    `Get`, `List`, `Watch`, `Create`, `Update`, `UpdateStatus`, `Delete`,
    `DeleteCollection`, `Patch`, `Apply`, `ApplyStatus`, `Do`, `DoRaw` or
    `Stream`, in `k8s.io/client-go/kubernetes`, `rest`, `dynamic`, `discovery`
    or `metadata` (matched by package prefix and method name). Accessors such as
    `CoreV1()` are not waits.

A `select` WITH a default never waits, and the distinction is taken from the
SSA form rather than guessed at from the syntax. That is what makes the
non-blocking dispatch idiom usable under a lock, and reporting it would condemn
the very shape that makes dispatching safe:

```go
select {
case events <- e:            // not reported
default:
    go retry(e)
}
```

The kubernetes listers are deliberately not on the list. A lister reads the
informer's local store and does no I/O, so reporting one would condemn every
cache lookup under a lock in a code base built on informers.

Taking a lock is not on the list either. Every acquisition waits in principle,
so including them would report all nesting and say nothing; that nesting is
`lockorder`'s subject, with a declared order to judge it by.

## Scope

*   The bit travels through the summaries `lockorder` builds, so a wait three
    of your own calls away is found.
*   How far it travels depends on whether the wait can be NAMED. A call on the
    list above, or a function declared `+blocking`, is a statement about that
    callee: it holds wherever the callee is called from, so it travels without
    limit, and a caller two packages away from the declaration is still
    reported. A wait inferred from a bare channel operation travels only as far
    as this analysis can see the whole picture: within the package, and within
    the module when the analyzer was given packages to work on.
*   That distinction is what keeps a dependency's internals out. The standard
    library is full of channel receives no caller can see or avoid — formatting
    a string reaches one a few layers down — and carrying those out of the
    package they occur in makes every function that logs a line blocking. On one
    real code base the difference is 23 diagnostics against 453.
*   Both modes agree on what they report about a NAMED wait, which matters
    because a `go vet` driven with a file list rather than with packages has no
    module to compare against: the unit is `command-line-arguments` and belongs
    to nothing. Only the inferred waits are narrowed there, to the package.
*   A wait reached only through an interface, or through a function-valued
    field, has no callee to consult. It is not reported, even when the
    implementation or the interface method carries `+blocking`. Declare
    `+blocking` on a concrete function that makes the indirect call, and call
    that.

## Annotations

*   `+blocking`: on a function, declares that it waits. Use it for a wait this
    analysis cannot see: on the concrete function that makes an indirect call,
    or inside a dependency.
*   `+lockblockingignore`: on a function, drops every diagnostic in its body,
    and its waits count for no caller at any depth, except a wait declared with
    `+blocking`; on a line, drops the diagnostics on that line. Call sites of a
    function that also has `+blocking` are still reported, and silencing one
    needs a line-level `+lockblockingignore` there. Which literals the function
    ignore covers is described under
    [Ignoring and forcing](reports.md#ignoring-and-forcing).
*   `+lockblockingfail`: states that a line must be reported, for the test
    corpus; see [Annotation syntax](../README.md#annotation-syntax).
