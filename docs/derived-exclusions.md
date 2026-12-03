# Derived exclusions

Part of the [checklocks documentation](../README.md#documentation).

A method that takes its own receiver's lock cannot be called by anyone already
holding it: the second acquisition deadlocks. That is what
`+checklocksexclude` states, and it is derivable from the body, so it is
derived rather than restated.

```go
// No annotation. The exclusion is derived from what it does.
func (t *target) selfLocking() {
    t.mu.Lock()
    defer t.mu.Unlock()
    t.value++
}

func caller(t *target) {
    t.mu.Lock()
    t.selfLocking()   // reported: must not hold t.mu
    t.mu.Unlock()
}
```

A method that takes the **write** lock excludes a caller holding it in any
mode, unless it releases and retakes the lock (below). A method that read-locks
its receiver's lock on every path, before doing anything the analysis cannot
see, excludes a caller holding it in any mode too, reported as `must not hold
t.mu`: one goroutine must not read-lock an RWMutex twice. Any other method that
read-locks the lock excludes only a caller holding it for writing, which is what
`+checklocksexcludewrite` says. A hand-written `+checklocksexcludewrite` is
widened to any mode when the method takes the lock for writing, or read-locks it
as above.

The derivation travels: a method that reaches the lock through another method
of the same receiver takes it too, resolved to a fixpoint over the package.

This is sounder than the annotation it replaces. A self-acquiring method has no
legitimate caller holding the lock, unless it releases and retakes the lock
(below), so a method that was never annotated was not exempt from the rule, it
was unchecked. Deriving it closes those gaps instead of preserving them.

Nothing here counts call sites. The derivation is from the lock the body takes,
never from how often the method happens to be called under one; inferring a
requirement from usage frequency lets code that violates an invariant look like
evidence against it.

The receiver is not always the parameter itself. A method containing a closure
that captures the receiver has it spilled to a local by the ssa builder, so an
acquisition written plainly in the method reaches the lock through that local;
and a closure may take the lock itself, receiving the receiver as a free
variable. Both are the same lock on the same object, and both are derived. A
local is followed only when exactly one value is ever stored into it, so a
variable holding different objects at different times resolves to nothing
rather than to the wrong one.

A closure counts when the method runs it, directly or deferred. A function
literal started with `go` counts when the method then waits: after starting it,
the method's own code, or a function of its own package that it calls with the
receiver as an argument, receives from or sends on a channel, blocks in a
`select`, or calls a function or method named `Wait`. A caller holding the lock
then deadlocks. Otherwise the goroutine just blocks until the caller releases,
and there is no exclusion. A closure that is returned, stored or passed to another
function is not followed.

A method whose use of a lock is only in goroutines it starts with `go`, and
which never waits afterwards, gets no derived exclusion: the goroutine blocks
until the caller releases, and nothing deadlocks. The check is default-deny. It
follows the receiver, its lock addresses and closures over them through the
method and the functions it hands them to; whatever it does not recognise
keeps the derived exclusion.

A method that unlocks its receiver's lock and locks it again, with nothing else
the derivation sees touching the lock, and holds it for writing again at every return, is meant to
be called with the lock held for writing. It excludes only a caller holding the
lock for reading, reported as `must not hold t.mu for reading`. A caller
holding it for writing is silent, and so is one holding it for reading when the
method unlocks and then read-locks, as before. A method that only calls such a
method while holding the lock is treated the same way.

A literal is kept on any listed wait after it starts, even one for something
else, such as a loop that starts goroutines and blocks on an unrelated channel,
and a wait counts even when the literal signals (`wg.Done()`, `close`) before it
locks. A goroutine the literal itself starts, or a method it starts with `go`,
counts as the literal's own. A wait in a block that every path to the start
passes through, such as the head of an enclosing loop or earlier in the
start's own block, does not count. A wait in the body of a function of another
package, of an interface method, or of a method called through a bound method
value is not seen; a call named Wait in any of these forms is.

## What is not derived

*   A lock the method is declared to hold on entry, with `+checklocks`, is not
    one it acquires, and is left alone.
*   A lock on another object. Taking `other.mu` says nothing about the
    receiver's.
*   A method carrying `+checklocksignore`.
*   An exclusion already written by hand is kept, apart from the widening
    above.
*   A read lock taken after something the analysis cannot see: a call to
    another function, an interface method or another object's method, a `go`
    statement, a channel send or receive, a blocking `select`, or a store to the
    lock or the receiver. The rule also needs a pointer receiver, the lock held
    by value in a field of it, of a `sync` or `+checklockslocktype` type, no
    closure capturing the receiver, and no deferred call that could recover a
    panic. Without all of these, a caller holding the lock for reading is not
    reported.
*   For a method whose lock use is only in goroutines it starts, or in a `go`
    literal it does not wait for: a caller holding the lock that later waits
    for the goroutine, or read-locks behind it, is not reported.
*   A lock taken in a `go` literal when the method waits some other way: by
    taking another lock, sleeping with `time.Sleep`, I/O, a polling loop, or in a
    function it calls that is not handed the receiver; when the wait is in a
    caller of the method that starts the goroutine; or when the goroutine is
    started inside a deferred closure and the wait is outside that closure.
*   A lock taken in a closure passed to another function, even one that runs it
    before returning (`once.Do`, `wg.Go` then `Wait`), in a literal handed the
    receiver as an argument, or in a literal that captures nothing.
*   A lock taken in the body of a range-over-func loop, which runs as a closure
    handed to the iterator.
*   Code handed nothing derived from the receiver is assumed not to lock it. Only
    the receiver pointer, its lock address and closures over them count; another
    value of the receiver's own type keeps the report, but that check sees the
    type only through pointer, slice, array, map and channel types, not struct
    fields or function results.
*   Blocking before the spawn is not checked, other than a receive, send,
    blocking select or `Wait` call in code handed the receiver. Before the
    spawn, the method is judged as it would be without the `go` statement: a
    lock or wait inside a helper or interface method handed part of the
    receiver, a parameter or nothing from it is not seen, except a call that is
    itself named like an acquire, which keeps the report (below).
*   Recursion among the functions the receiver reaches, a call through a function
    value, and a call named like an acquire (`Lock`, `RLock`, `NestedLock`,
    `TryLock`, `TryRLock`) other than a plain `sync` mutex field of the receiver
    taken before the spawn keep the report.
*   Release-first changes the answer only for acquires and releases today's
    derivation sees. A lock taken or released inside a function or interface
    method handed the receiver, part of it, a parameter or nothing from it is
    not seen, wherever it stands.

`-checklocks.synthexcludes` (default true) turns the derivation on;
`-checklocks.synthexcludes=false` turns it off.
