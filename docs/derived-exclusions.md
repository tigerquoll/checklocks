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
until the caller releases, and nothing deadlocks. That holds only for a goroutine
that cannot release the lock before taking it: on every path through the method it
starts, the first thing the derivation sees done to the lock is a plain `Lock`,
`RLock` or `NestedLock`, a call of a method of the same receiver that does the same,
or nothing. A `go` of anything else handed the receiver, such as a method that
unlocks and relocks the lock, keeps the derived exclusion. The check is default-deny. It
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

A method that touches its lock only under a bool parameter, such as
`if lock { t.mu.RLock(); defer t.mu.RUnlock() }`, is judged at each call by the
argument. When it is the constant under which the method does nothing with the
receiver except reach its other fields, compare it, capture it in a closure that
leaves the lock alone, or call its own methods that leave the lock alone, the
call is not reported, in either mode. Otherwise it is judged as any method that
takes the lock, and a caller holding it for reading is reported when the method
read-locks on every path once the parameter takes the lock, as above, or calls a
method that does with the constant that takes it. A parameter passed on to such
a method does not prove the read. An argument that is not a constant counts as
taking it. A parameter counts when an `if` in the method's own body tests it,
alone, negated or in `&&` or `||`, or when the method passes it on to such a
method of the same receiver. A call passing the skipping constant does not make
the caller take the lock.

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
*   A goroutine keeps the report even if it would block first when, before its
    first lock, it defers a release, calls `TryLock`, calls into a cycle, calls
    a function or method named like an acquire (`Lock`, `RLock`, `NestedLock`,
    `TryLock`, `TryRLock`) that is neither a lock operation on a lock nor a
    method of the receiver with a body, hands the lock's address to a call or
    uses it other than to lock it (such as `sync.NewCond(&t.mu)` or
    `if t.pmu != nil`), or uses an interface-typed lock field or the receiver as
    an interface lock (`sync.Locker(t)`), overwrites the receiver (`*t = T{}`),
    or calls, defers or starts a function read straight from a field of the
    receiver (`defer t.cancel()`, `_ = t.now()`, or `cb := t.cb; cb()` inside
    the goroutine), whether itself, in a method of the receiver it calls or
    defers, or in a function literal it creates, even one it runs only after the
    lock; and when an own method it calls defers a call that could recover, that
    method is never taken to lock first; so does a `go` of a function, a
    function value or a capture-free literal handed the receiver, a releasing
    literal or method value created before the first lock, a lock of the same
    field of another value of the receiver's type first, and a hand-off of the
    receiver before the first lock, including a call handing it to a function
    that is not a method of the receiver. Before the first lock, a goroutine
    that hands on only part of the receiver, a value loaded from it, or stores
    or sends it is not seen to release, and nor is what a goroutine that
    read-locks first does to a caller holding the lock for reading; nor is a
    callback reached through a nested field, a merged value or an interface
    method of a field, a store through a merged value that may be the receiver,
    a callback promoted from an embedded struct or reached through a pointer
    field, a callback held in an element of a slice, map or array field, a
    callback read from the receiver before the `go` statement and captured by
    the goroutine or passed to it, a callback run by a method of its own
    function type or handed to another function, a function held in a field that
    the method itself starts with `go`, a method value of the receiver used as
    an interface lock, or a receiver handed inside a variadic argument, slice or
    struct.
*   Release-first changes the answer only for acquires and releases today's
    derivation sees. A lock taken or released inside a function or interface
    method handed the receiver, part of it, a parameter or nothing from it is
    not seen, wherever it stands. Three exceptions keep the report: handing the
    lock's own address to a call anywhere in a method that unlocks and relocks
    the lock, or before the first lock in a goroutine the method starts; and, in
    such a goroutine before its first lock, handing on the receiver itself or
    calling, deferring or starting a function read straight from a field of the
    receiver.
*   The skipping constant is recognised only for a parameter the method tests or
    passes on itself. A copy, a stored negation, a reassignment or a read in a
    closure keeps the exclusion for every call, as does a lock touched in a
    closure or by `go` under the skipping value. A value merged from constants
    is not a constant. Under the skipping value, a lock taken inside a function
    or method handed part of the receiver (a method called on one of
    its fields included), another value of the receiver's type (the receiver
    itself passed as another argument included) or nothing from it is not seen;
    a method call on another value of the receiver's type is.

`-checklocks.synthexcludes` (default true) turns the derivation on;
`-checklocks.synthexcludes=false` turns it off.

## Exceptions under the trust base

**Derived exclusions (owner-signed 2026-12-09).** The rules that remove or
narrow a derived exclusion (spawn-only: a method whose lock use is only in
goroutines it starts, the bullet "For a method whose lock use is only in
goroutines it starts"; release-first: a method that unlocks and relocks, the
bullet "Release-first changes the answer"; flag rule: a method that touches its
lock only under a bool parameter, the bullet "The skipping constant is
recognised") predate the trust base (for a rule that removes a report, a function
annotated with the locks it holds is taken at its word, and any other call,
function value or goroutine may take any lock) and stay frozen. For them the
trust base reads
"take or release", with one exception in five arms (an arm is one case in which
a rule lets code it cannot read pass): code the rule does not read (a call,
defer or `go`) is taken not to touch the receiver's lock. Prices are the rows a
strict build with no body proofs brings back at a023025: 187 of the 190 removed
(re-checked false on 2026-12-09: 80 of 187 rows read, every callee checked, 0
true). (1) alias axiom (code handed nothing derived from the receiver is assumed
not to lock it; the bullet "Code handed nothing derived from the receiver"), (2)
before-spawn (blocking before the `go` statement is not checked; the bullet
"Blocking before the spawn is not checked"), (3) "not seen to release" in a
started goroutine (before its first lock, a goroutine that hands on only part of
the receiver, a value loaded from it, or stores or sends it; the bullet "A
goroutine keeps the report"): spawn-only, 11 rows together (nats 8, grpc 2,
gVisor 1); arm 3 alone holds all 11. (4) Limit (a) "taken or released",
including a function handed the whole receiver (a lock taken or released in code
handed the receiver, part of it, a parameter or nothing from it is not seen; the
bullet "Release-first changes the answer"): release-first, 152 rows (nats 151,
gVisor 1). (5) L-hidden (under the skipping value, a lock taken in a function
handed part of the receiver, another value of the receiver's type or nothing
from it is not seen; the bullet "The skipping constant is recognised"): flag
rule, 24 of 27 nats rows. Not signed: L-hidden's part "handed another value of
the receiver's type". It buys 0 rows, so it is a Limit, closed when the flag
rule is next touched. A probe is a finding only if base still reports it with
the seen lock operations deleted, or a check the rule names should have fired.
When a task touches a rule, the rule, with its arm, becomes a closed form: it
lists the instructions a function may contain, and anything else is base. It
does not list what it distrusts. A tree row that an arm silences reopens it:
remove the arm, do not narrow it. The scans that only add exclusions keep the
reporting default.

**A lock's own methods (owner-signed 2026-12-09).** A lock type's own methods do
what their names say: its `TryLock` holds the lock exactly when it returns true.
This states what the main walk already assumes of a `TryLock` it sees called;
the forwarder form of a try-wrapper relies on it. Price: no row.

**A nil result on failure (owner-signed 2026-12-09).** When every failed return
of an acquirer gives the nil constant as the root of its guard, a caller drops
that guard on the failure branch. A lock the acquirer holds under another name
there is for its own return to report; a force or ignore mark on that return
hides it. A lock taken in code the walk cannot see, such as through a function
value, an interface call or a package variable, is not reported there either.
Price: one gVisor row (pkg/tcpip/transport/tcp/accept.go:654) and the wording of
accept.go:437.
