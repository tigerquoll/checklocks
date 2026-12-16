# Known limits

Part of the [checklocks documentation](../README.md#documentation).

## When checklocks gives up

A function whose lock states multiply past a bound is abandoned, not analyzed
approximately. checklocks says so once, on the function's line, with one of:

```
checklocks gave up on this function: more than 40000 block walks
checklocks gave up on this function: more than 64 lock states reach one block in a loop
```

The first counts every walk of a block in the function, the bodies of the
function literals it calls included. The second counts the distinct lock states
that reach one block inside a loop (or a `goto` cycle): sets of held locks, with
their modes and assumed tags, aliases, the defers that matter and the values
stored in some locals. The marker for a lock a loop dropped is not part of the
count.

A `TryLock` or `TryRLock` whose result is tested, or a bound `Unlock` returned as
a function's releaser, whose receiver is read through a variable counts toward
that bound as `Lock` does.

When it gives up, checklocks drops every finding in that function and in the
closures inside it, so a bug there is not reported. `lockorder` and
`lockblocking` skip it too, and each prints its own row on the function's line:

```
lockorder skipped this function: checklocks gave up on it (more than 64 lock states reach one block in a loop)
lockblocking skipped this function: checklocks gave up on it (more than 64 lock states reach one block in a loop)
```

A literal whose row comes from the function around it reads "checklocks gave
up on the function around it" instead.

A function literal that gave up gets its own row; the literals inside a function
that gave up are skipped without one, except that the outermost literal an
ignore does not cover, inside an ignored function that gave up, gets its own
row. Callers of the function are still checked against its annotations; nothing
the walk of its body found reaches them.

To clear it, split the function so each loop holds fewer lock combinations,
annotate its locks so more are declared on entry than discovered by the walk, or
mark the function `+checklocksignore`, which says its body is not checked. A
`+checklocksforce` on the function line silences the message too, and the
findings are still dropped. Both clear checklocks' row only: `lockorder` and
`lockblocking` print theirs unless the function, or the function around a
literal it calls or defers in place or around its range-over-func loop body,
carries `+lockorderignore` or `+lockblockingignore` respectively; see
[Ignoring and forcing](reports.md#ignoring-and-forcing).

At a `panic` call the function's own deferred calls are checked against the
locks held there. Deferred calls are not checked after a call that never
returns, at a panic the runtime raises (a nil dereference, an index out of
range), for an enclosing function at a panic inside a function literal it
calls, or at the enclosing function's return for a deferred call written in the
body of a range-over-func loop. The locks held when a function leaves through a
recovered panic are not checked. At a panic, a deferred function literal is
checked as if `recover` returned nil, and a deferred call through a method value
that is not paired is checked without its receiver, so each can give a false
report there. A deferred call that
runs at both a return and a panic is reported once for each set of locks held.
Checking a deferred call at a panic can turn a lock-state answer at that defer
to unknown, also at a return. A deferred named call run at a panic records no
lock-order or blocking edge.

## Conditional locking

A function is walked once per value of up to two bool flags that guard a lock
operation: a parameter, its copy captured by a function literal, a literal's own
parameter, or a local defined once. A reassigned flag, a flag held in a field,
three or more flags, and a function that gives up are walked once, with both
values merged, so a lock taken and released under one of them is still held at
the join as far as the analysis can tell. A local bool declared outside any
loop, set only to `true` or `false` by its own function, and tested once at the
start of each function literal it calls or defers outside a loop, is followed
into those literals when one of their branches takes or releases a lock; where
following such flags makes the function, or a literal it makes, give up, or a
parameter-flag walk falls back, that walk is redone without them, and literals
of the function walked later do not follow them either. A called function that
panics or exits the goroutine between a release and the store to such a flag is
not modelled, so a deferred unlock that releases the lock again on that path is
not reported, as for any deferred call. The walks of one literal at one site
with different captured bindings are united, so a literal that releases one of
two locks by a flag is reported as returning in incompatible states.

A lock the caller holds and another goroutine releases is still held as far as
the analysis can tell, so a call to a method that excludes it is reported.

A method that takes the lock under a bool parameter is judged by the argument at
each call ([Derived exclusions](derived-exclusions.md)). An argument that is not
a constant counts as taking the lock, so a read holder is reported even when the
value always skips while the lock is held, such as `t.get(!locked)` after
`if locked { t.mu.RLock() }`. A read holder calling a method that forwards its
flag to the method that read-locks is not reported. A method that leaves the
lock alone under both values of its flag is judged as taking it, so a caller
holding the lock is reported.

An `if` that tests a parameter, or a value merged at a loop or a join, against
nil is decided when a held lock was reached through it: by a lock call or a
successful TryLock through a field of it, or by passing `&p.f` to an acquirer.
Only the non-nil branch is walked. A pointer loaded from a field or returned by
a call decides nothing. So does a lock held by a precondition or a force, or
acquired by passing the bare pointer.
In a function literal run in place, a test on a pointer the literal captures or
takes as a parameter decides nothing: see
[Function literals walked in place](#function-literals-walked-in-place).

## Unexported global locks

An unexported global lock is enforceable only within the package that declares
it. Export data does not carry unexported package-level variables, so the lock
cannot be resolved elsewhere and the annotation is silently skipped at use sites
in other packages. This holds for a guard on a field or a variable and for a
`+checklocks` annotation on a function, which is not enforced for callers in
other packages. Export the lock if cross-package enforcement is required.

## Package initializers

A package-level variable's initializer is not checked for locks: a guarded
global read or set, or a function with a lock precondition called, in the
initializer's own expressions is not reported. Function literals made there are
checked like any other, even one invoked at once, so
`var x = func() int { return guarded }()` is reported where `var x = guarded` is
not; the initializer's calls and function values are checked for fresh
parameters.

## Declared locks that return a value

A declared lock's operations are trusted not to keep their receiver, nor to hand
it on through what they return: the result is not followed, so
`p := t.mu.Lock(); shared = p` does not end t's freshness, and an unlock through
the result is not tied to the lock: `unlock := t.mu.Lock(); unlock()` and
`defer t.mu.Lock()()` leave it held at return, and `defer t.mu.Lock().Unlock()`
is also reported as a mismatched unlock.

## TryLock and error-returning acquires

*   A failed error-returning acquire of a lock the function already holds drops the
    earlier hold, so a later `Unlock` is reported as already unlocked. The earlier hold's
    leak at that failure return is not reported (the call still reports "already
    locked"), and the function's "incompatible return states" row goes too.
*   A wrapper that tests a `TryLock` or error-returning acquire result and returns it is
    reported at its own return. Its callers see a plain call, unless it is annotated
    `+checklocksacquire` and is one of two forms: a one-block forwarder
    `return x.mu.TryLock()` (or `TryRLock`) of the lock it names, or a function whose locks
    are all reached through its results and whose every return gives `true`, or a nil error,
    pointer or interface, as its last result, or nil at each of those results. A caller that
    tests the result where it calls the wrapper then drops the lock on the failure branch.
    Any other wrapper, or one with a `defer` or a `go` statement, is not followed, even when
    its failure path holds no lock.
    A lock taken through a function value, an interface call or a package variable is not
    seen. When a wrapper is not followed, a caller that touches guarded data on its failure
    path is not reported. A wrapper whose results pair a value with a `bool` can get the
    fact, but a caller's test of that `bool` is not followed, so the fact has no effect.
*   Such a result is followed only when it is tested directly, as in `if w.TryLock()`,
    `if !w.TryLock()` or `if err := w.Prepare(); err != nil`. A result kept and tested
    after other code, compared with `== false`, returned in a `(T, bool)` pair, passed to
    another call, or reached through an interface, a wrapper of a wrapper or recursion is
    not followed, so the lock is taken on both branches there, as for a `TryLock` result
    kept in a variable. A result tested directly and then recorded in a reassigned flag is
    dropped on the failure branch, so an access guarded by that flag is reported, as for
    `TryLock` (see Conditional locking).
*   A type recognised only by a name ending in `Mutex` is a lease and not a lock when every
    one of its `Lock`, `Unlock`, `RLock`, `RUnlock`, `NestedLock` and `NestedUnlock` methods
    returns an `error`, with at least one acquire and one release among them. Its guards are
    not checked, and a `+checklocks:` annotation naming a field of that type is reported as
    not a Mutex unless the type is declared with `+checklockslocktype`. A type with any of
    those methods that returns no `error` stays a lock.
*   `lockorder` counts a `TryLock`, and a wrapper followed as above, as taking its lock on
    both branches, so an acquire on the failure branch of a `TryLock` re-take can give a
    false order or nesting report.

## Method values

*   A path through a field names one lock for the whole function, so reassigning that
    field between the lock and its release, in this function or in a callee, is not seen.
*   Pairing a release method value with its acquire assumes no data race and that a lock
    operation writes no field.
*   A method value whose receiver reads memory, made away from its lock, keeps the
    wrapper's report, which is a false report.
*   A paired release keeps the wrapper's report when anything between its creation and its
    call can touch a lock: a literal with any lock operation (a lock operation made through
    a func variable inside the literal is not counted), called, deferred or passed
    directly as an argument, or a callee with a lock fact or an ignore. That report is
    false when the lock is in fact balanced. A direct call through an interface or a func
    value between creation and call is taken to touch nothing, as plain code takes it.
*   The check for a lock touched between creation and call reads the function's own body.
    A call there counts by its callee's own lock facts or ignore mark. What the callee
    runs beneath itself is not seen: an ignored function, a function value, an interface
    method, or a hook registered earlier. So a callee that releases the lock there, or
    that swaps the locked object and relocks it, is not reported. Plain code that fixes
    its receiver early (`defer t.mu.Unlock()`, `p := w.p`) is equally blind to both.
*   A release value that keeps the wrapper's report is not judged at its call, so a second
    release through it, after a callee annotated as releasing the lock, is not reported.
*   An error-returning lock whose error is tested other than by `== nil` or `!= nil`
    (through a helper, `errors.Is`, or after a block split) is taken as held on both
    edges, in plain code as through a method value.
*   A func variable at a loop head, a deferred func variable with a literal operand or in a
    loop, and a func variable with an operand that is not a method value or a literal keep
    today's report.
*   A function family in which a walk gave up with func variables tracked: that walk is
    solved again without func cells and, if it still gives up, without func Phis too; every
    later walk of the family is solved without what was turned off.
*   `go u()` through a method value is judged as the wrapper call.
*   A func variable stored once with a literal and called through another literal is
    resolved only when the cell has one store, off every loop, that dominates the owner's
    loads, and no literal writes a variable the stored literal captures, and the literal
    captures no other func variable. A method value in a cell, a literal with a bool flag
    parameter, and an unannotated literal in a cell that is deferred or started by `go`
    keep the earlier reports. A literal that calls a cell stored on only some paths can
    report incompatible return states, and a write through a pointer to a captured
    variable is not seen.
*   A `go` or a call through a function value the analysis cannot resolve to its
    literal (a func variable read by another literal and not resolved as above, or
    deferred; an address-taken func variable; a phi of literals; a converted literal then
    called; `go F(lit)(t)`) does not check the literal's annotation, so a caller or
    goroutine that does not hold the lock is not reported. The literal itself is analyzed
    with the state its annotation describes. A capture-free annotated literal that is also
    called or deferred in place is checked only at that call, with the caller's state.
*   The derived-exclusion scan does not see a lock taken through a method value.
*   A holder of a +checklocksfuncs type or a sync.OnceFunc result keeps today's report
    when it is copied, passed to a call, captured, run by go, or added to in a loop. The
    func its drop method returns is unknown.
*   A holder's run method is assumed to run its funcs after its own lock effects; a body that
    runs them first is not checked.

## Functions that return their release

*   A releaser that is a func literal is reported, even when it unlocks the right lock;
    only a bound `Unlock` or `RUnlock` is accepted.
*   A releaser covers one lock. A function acquiring more than one is reported.
*   A function with one result has no tuple to extract from, and a call through a method
    value or an interface is not a releaser; neither is followed.
*   A helper that contains a `defer` is reported at its returns, because its results are
    not read as values.
*   `go unlock()` leaves the lock held in the caller.
*   A nil test on the releaser is not a split: `if unlock == nil` does not drop the lock.
*   A deferred func variable that joins releasers is not followed.
*   A releaser that is passed on, stored, returned or captured is unknown there, and the lock stays held.
    If the caller also calls it, that call releases the lock and the escape is not reported.
*   Locks taken in a loop: see [Locks taken in a loop](#locks-taken-in-a-loop).
*   A marker with no colon is not read.

## Range-over-func bodies

*   A deferred unlock in the body is counted only when every deferred call pending at that return that
    can touch a lock is a direct unlock of a lock on the body's own value, outside any loop in the body,
    with no lock dropped at a loop's back edge on the way, in the body or before the loop; a deferred
    releaser, unlock func or literal keeps the row.
*   Any value made in the body counts as the body's own, even when it reaches an outer lock (a Phi,
    interface conversion, composite value, call result, or an index or map key computed in the body). The
    plain loop is equally silent.
*   The deferred unlock's receiver is resolved at the body's return, so a store to its variable, field or
    element after the defer is not seen. The plain loop is equally silent.
*   A deferred unlock is not counted when the loop assigns to an outer variable (`for x = range`).
*   After the loop, a lock whose deferred unlock was counted in the body is not seen as held in the
    enclosing function, though Go holds it until that function returns.
*   After a function literal stores a local's address through a captured variable (`x = &y`), a range body
    in it reads `x` as `y`'s value, as the literal does, so a lock taken through `y` itself is not seen as
    the lock on `x`. A literal walked in place at the same spot reads `x` as `y`'s address instead, so a
    lock taken through `x` is not seen there.

## Function literals walked in place

A function literal that is called or deferred where this analysis can follow it, or a range-over-func loop
body, is checked with the locks held where it runs (for a deferred literal, at each return), and a loop in
it is judged as the same loop in a declared function. What differs is how the literal hands its lock state
back:

*   A lock the literal takes and still holds when it returns is reported at its return (`return with
    unexpected locks held`). When the literal is called, the caller continues without that lock, so its
    accesses under it and its release are reported too. An unannotated declared function does the same, but
    a declared function can hand the lock over with `+checklocksacquire`
    ([Function annotations](checklocks.md#function-annotations)) and its callers are then silent; the same
    annotation on a literal does not carry its lock to the caller
    ([Function literals and closures](checklocks.md#function-literals-and-closures)).
*   When the literal's returns hold different locks (`incompatible return states`, at the literal), the
    caller continues with the locks it held before the call. An access or release after the call is judged
    against those locks alone, so one that is wrong only because the literal released a lock is not
    reported, though the same code written in line is.
*   A nil test on a pointer the literal captures, or on one passed to it as an argument, decides nothing:
    both branches are walked, so a branch that cannot run when a lock is held through the pointer is
    reported. In the body of a range-over-func loop a nil test on a pointer the body captures decides nothing
    either; a test on the loop's own value is decided. See [Conditional locking](#conditional-locking).
*   `lockgap` checks a literal as a function of its own, and a lock its function holds by annotation is not
    its caller's lock there. Releasing that lock in a literal that is called, or in a range-over-func loop
    body, is not reported as ending the caller's critical section; nor is a release outside the literal
    that the literal takes back.
*   A variable the literal assigns keeps, in the function around the literal, the value it held before the
    call. After `x := a; func() { x = b }()` that function still reads `x` as `a`: a lock taken, tried
    or released through `x`, a releaser bound through it, a guarded field reached through it and an
    argument passed for a lock precondition are all judged as `a`'s. So `a.v` under `x.mu` is not
    reported and `b.v` under it is; `x.mu.Lock(); b.mu.Lock()` is not reported as a double lock; a lock
    taken through `x` before the call and released through it after is not reported, though the release
    is of `b`'s lock; and the reports name `a`'s lock. It makes no difference whether a lock is held at
    the call. The same holds for a literal nested in the literal, a range-over-func loop body, a
    package-level variable the literal assigns, and a write through a pointer to the variable, by the
    literal or by a declared function passed its address. A declared function passed the variable's address
    is not seen either, whether it is called in the literal or in the function itself. The same assignment
    written in line is judged by the new value. A later literal reads `x` as the function around it
    does, whether or not `x` held a value; a struct variable given an initial value is the exception, and
    keeps a name of its own in the literal. A write this analysis does not see (by a literal, a
    goroutine, a declared function through `x`'s address, reflect or unsafe), and a literal deferred on
    an earlier pass of a loop, are judged against the old object. A lock taken through `x` afterwards
    can be reported as already locked, and a release in the literal can hide a lock the function around
    it leaks.
*   After a literal loads through a captured variable and then re-points it (`t := *p; p = &t`), `p` is
    named from the value stored into it, not from what it held before, whether the literal is walked in
    place or on its own and in literals nested in it. A value loaded before the change can be read as the
    new one, so a missing lock on it, a lock leaked through it or a release of a lock not held can go
    unreported, and the same lock reached two ways can get two names, so an access can be reported while
    the lock is held.
*   A literal walked on its own or run as a goroutine that re-points a captured pointer (`p = p.next`,
    `p = q`) still names `p` as it did before the change, so the old and the new value share one name.
    A lock taken through `p` before the change is taken to cover an access through `p` after it, and
    the missing lock is not reported; in a loop that keeps that lock, the lock taken through `p` on the
    next pass is reported as already locked. The same holds when a literal walked in place re-points
    `p` twice, and when a literal, walked in place or on its own, keeps the old value in a variable and
    locks through it after the change (`q := p; p = p.next; q.mu.Lock()`). The other way round, a lock
    taken on the new value before the change (`p.next.mu.Lock(); p = p.next` or `q.mu.Lock(); p = q`,
    walked in place or on its own) is not seen as held through `p`, so the access through `p` is
    reported and, when the lock is released through `p`, so are the release and the return; in a loop
    the lock taken through `p.next` on the next pass is reported as already locked. A literal nested in
    one that has re-pointed `p` names `p` from the value stored into it: after `p = p.next` a lock
    through `p.next` covers its access, and a lock through `p` does not cover it after either change.

## Locks taken in a loop

A lock taken through a value the loop defines (a call result, a range or map value, an element indexed by
the loop variable, a value of an outer loop) that is still held when that loop goes round again is not
reported, whether no path releases it or a `continue` or a branch skips the release. Code that locks every
element, keeps one locked or hands it on has the same shape. Leaving that loop by `break` or `return` on
the pass that took the lock is reported. Leaving it on a later pass, with the lock still held from an
earlier one, is not, and the lock does not count as held there. A lock rooted outside the loop is reported
as already locked on the next pass.
See [Locks lost in a loop](checklocks.md#locks-lost-in-a-loop).

## Values that differ by path

A variable that takes different values on different paths (`cur = next` in a loop, `last = x` under an
`if`) is a name of its own, and a nil or sentinel test on it does not say which value it holds. A lock
taken through one of those values and released through the variable is reported at the release as
`already unlocked or locked differently`, and stays held under its first name (`return with unexpected
locks held`, `incompatible return states`). Hand-over-hand walks, loops that keep the last element locked
and loops that find an element and break report this way, as do their `if` forms with no loop, and an
index computed from the loop variable (`xs[i-1]` for the element locked as `xs[i]`). Holding the lock round
the loop is itself silent ([Locks taken in a loop](#locks-taken-in-a-loop)). `+checklocksignore` on the
function clears it.

## Limits described with their analyzers

*   Objects under construction: [Limits](construction.md#limits).
*   The hierarchy check: [Scope](lockorder.md#scope). Shapes not reported: a loop that climbs and
    holds each ancestor, which is one value; a call to a generic instance, a bound method value, a
    method expression, an interface method or a closure; a lock a promoted method takes through its
    receiver, which is the embedded field read again at the call; and a lock taken through a
    reloaded field, which stays held after the same lock is released through a different load. A
    release made through another function (annotated, unannotated, ignored or a closure) is not seen
    by the cross-function check, so a later call that locks the parent can be reported; two read
    locks of one instance released once count as released by the guard against annotated releases.
    The cross-function check is also silent for a callee that releases one parameter's lock and then
    locks another parameter's parent, for one that releases a lock through its field and takes it
    back through a lock wrapper before locking the parent, and for one that releases a different
    lock field of the instance the caller holds. A Phi counts as derived when any incoming value
    derives, and the parent edge is matched by field index only. A class declared
    `+lockhierarchical` keeps its plain same-class rule unless `-lockorder.hierarchy` is on, and a
    type of such a class with no parent edge is reported when it is. The warning about a missing
    edge is silent for a class made only of derived types or aliases, and for a type without an edge
    when another type of its class in the package has one; it is given for a tree root whose child
    type with the edge lives in an importing package.
*   The order check through function values passed as arguments:
    [Limits](lockorder.md#limits).
*   `lockblocking` through an interface or a function-valued field:
    [lockblocking Scope](lockblocking.md#scope).
*   Range-over-func bodies: the known false negative in
    [Range-over-func bodies](checklocks.md#range-over-func-bodies).
*   Comma-ok assertions:
    [The comma-ok form, and what it costs](checklocks.md#the-comma-ok-form-and-what-it-costs).
