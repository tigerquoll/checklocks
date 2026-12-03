# lockstringer

Part of the [checklocks documentation](../README.md#documentation).

`String`, `Error`, `MarshalJSON` and `MarshalLogObject` are called by `fmt`,
`encoding/json` and `zap` at a point the type's author does not choose. The
caller's lock state is therefore unknowable, which makes both of the obvious
implementations wrong:

*   reading a lock-guarded field without the lock races with any writer, and
*   taking the receiver's own lock deadlocks when the value is formatted by
    code that already holds it, which is exactly what logging under a lock
    does.

`lockstringer` reports both. The remedy for both is the same, and is what the
diagnostic suggests: restrict the method to fields fixed at construction, or
have the caller take a snapshot under the lock and log that.

The methods are matched by name and signature (`String() string`,
`Error() string`, `MarshalJSON() ([]byte, error)`, `MarshalLogObject(x) error`).
`-lockstringer.methods` (default empty) takes comma separated additional method
names to treat as lazily evaluated, for a project specific interface; names
given there are matched by name only.

```go
type node struct {
    mu sync.Mutex
    // +checklocks:mu
    allocations int
    id          string
}

func (n *node) String() string {
    return fmt.Sprintf("%s: %d", n.id, n.allocations) // reported: guarded read races
}

func (n *node) Error() string {
    n.mu.Lock()                                       // reported: self-deadlock
    defer n.mu.Unlock()
    return fmt.Sprintf("%s: %d", n.id, n.allocations)
}
```

The second rule also fires when the lock is taken by a method the lazy method
calls, such as a self-locking accessor, or by a function annotated as acquiring
a lock.

## Scope

The analysis is deliberately narrow, because a diagnostic here asks for a
redesign of the method rather than a local fix:

*   Only types that carry their own lock **and** have at least one
    `+checklocks` guarded field are considered. A type that has not annotated
    what its lock protects has not said enough for this to be meaningful.
*   Only guarded fields of the receiver's own type are reported. A guarded
    field reached through another object is an ordinary violation that
    `checklocks` already reports.
*   The two rules do not both fire on one method. A method that takes its own
    lock is reported for that, and its reads are not additionally reported as
    racy.
*   Callee inspection is one level deep and within the package. A lock taken
    two calls away is not found: `lockstringer` does not consult the call
    summaries `lockorder` builds.

A `+checklocksignore` does not suppress these diagnostics, and should not:
silencing `checklocks` on a `String` method is the usual way this hazard comes
to be, since neither locking nor not locking is correct.

## Annotations

*   `+lockstringerignore`: on a function, drops every diagnostic in its body;
    on a line, drops the diagnostics reported on that line.
*   `+lockstringerfail`: states that a line must be reported, for the test
    corpus; see [Annotation syntax](../README.md#annotation-syntax).
