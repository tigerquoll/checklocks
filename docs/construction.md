# Objects under construction

Part of the [checklocks documentation](../README.md#documentation).

An object nothing else can reach cannot be raced with, so its guards say nothing
while it is being built. Stating that with an ignore on every line is the largest
single family of suppressions in an annotated code base, and each one silences a
line rather than the reason for it.

Two annotations state the reason, and both are checked:

```go
// +checklocksreturnsfresh
func newQueue(name string) *Queue {
    q := &Queue{}
    q.lock.setClass(1)  // setClass keeps nothing of the lock, so q stays unpublished
    q.name = name       // no lock: nothing else can reach q
    return q
}

// +checklocksfresh:child
func (q *Queue) addChild(child *Queue) {
    q.lock.Lock()
    defer q.lock.Unlock()
    q.children[child.name] = child
    child.parent = q    // no lock on the child: the caller promised it is unpublished
}

func build(parent *Queue, name string) {
    child := newQueue(name)  // fresh, because the constructor says so and was checked
    parent.addChild(child)   // checked here: the argument must be provably unpublished
}
```

`+checklocksreturnsfresh` says the returned object cannot be reached by another
goroutine yet. It is verified in the function that carries it: what is returned
must itself be freshly allocated, or from another such constructor, and must not
have been published on the way to the `return`.
A literal `nil` result passes. On a function with several results the annotation
covers every result that is a reference and not an `error`, and a caller sees them
as one object: publishing any of them, or any part of one, ends the freshness of
all. Error results are
not checked, but an error made from the object publishes it. Only the predeclared
`error` type is exempt; a concrete error type is checked like any other result.
On a function with several results, the object may leave only as a pointer
result: a result converted to a number or to `unsafe.Pointer` is reported. A
function with several results may not return one of its parameters, even a
`+checklocksfresh` one.

The annotation is optional for a function with one pointer result. An unannotated
function that only fills in a new object, or one from another such function, and
returns it, is treated as returning a fresh object, in this package and for callers
in other packages. The annotation remains a declaration, and it is checked. A
result that is, or comes through a call that takes, a
`+checklocksfresh` parameter is not derived, since a caller cannot tell it from the
argument.

`+checklocksfresh:p` says a parameter must arrive unpublished, and is verified at
every call site. Both the guarded fields of such an object and the lock
preconditions of what it is passed to are then elided while it stays unpublished.
A lock precondition is elided only for a lock held directly in the fresh
object's own fields, not for one reached through a pointer or interface field,
even when the constructor allocated what that field points to.

## What ends it

Freshness is positional: it ends where the object is published, and only for the
code that can run after that point.

| | |
| --- | --- |
| stored in a global, an unguarded field, a map key, a channel, an interface | published |
| captured by a closure or a `go` statement | published |
| passed to a parameter the callee publishes, as a pointer or as an `unsafe.Pointer`, integer or float made from it | published |
| passed to a function nothing is known about | published |
| stored into a **lock-guarded** field, when the container is a parameter (not `+checklocksfresh`), a global or a captured variable, reached through fields or elements of an array it contains, and the field's guard resolves in this package | **not** published by that store, for the rest of the function (see Limits) |
| stored into a lock-guarded field of any other container: one this function built, or reached through a local variable, a loaded pointer field, a slice element, a call result, a channel receive, a type assertion, a map lookup, a literal, a merge of values or a parameter a closure captures | published, even when the container is never shared |
| passed to a function that returns it (`func id(t *T) *T { return t }`) | published |
| compared with `==` or `!=` (against an interface value, the conversion publishes it) | not published |
| `go f(x)` where `f` declares `x` `+checklocksfresh` | reported if `x` is published before or after the `go` statement |
| a method value of a method that declares a parameter `+checklocksfresh` | checked at each call of it, with that call's arguments; used any other way (passed, stored, returned, captured, converted, compared, merged), it is reported at the selector |
| a function that declares a parameter `+checklocksfresh`, used as a value | checked at each direct call, `go` and `defer` of it; used any other way (passed, stored, returned, held in a package variable, converted, compared, merged), it is reported where it is used |
| `&obj.field` taken and passed on | publishes the object, except to the calls named below |
| a deferred call | runs at the return, so every other publication the function records precedes it |

Every case the table does not name publishes. An unknown callee — an interface
method, a function outside the analyzed packages — publishes everything it is
given, so the failure mode of not knowing is a report rather than a silence.

Two of those need a word. **A field address handed on publishes the whole
object**, since it can be turned back into the container. The exception is a
direct or deferred call (not a `go` statement) that takes the field address as its
first argument and is a lock operation on that lock (a `sync` lock, or a type
declared `+checklockslocktype`), a `sync/atomic` method named Load, Store, Swap,
CompareAndSwap, Add, And or Or, `WaitGroup.Add`, `Done` or `Wait`, `Once.Do`, a
`sync.Map` method that reads, writes, deletes or ranges, or an exported
`sync/atomic` function. The listed `sync` and `sync/atomic` calls keep nothing
of their receiver; a declared lock type is trusted by its declaration.
What a declared lock's operation returns is not followed
([Limits](limits.md#declared-locks-that-return-a-value)).
**Publishing into a guarded container** is safe exactly as long as the lock is held. The analysis does not
end it at the release, so an unguarded write after the `Unlock` in the same
function is not reported (see Limits). A callee that inserts its argument into a
map and returns has published it as far as its caller is concerned, and the
caller's next unguarded write is reported.

A method that returns its receiver publishes it. A caller keeps freshness by
annotating the method `+checklocksreturnsfresh` and `+checklocksfresh` and
continuing with the result only (`t = t.with()`): a second name kept for the
receiver is not tied to the result, and publishing it does not end the result's
freshness.

## Limits

*   For a store into a guarded field, the analysis keeps an object unpublished only
    when it can show the container is shared memory the lock protects; any other
    container counts as published.
*   A call site the analysis cannot see cannot be checked: an interface dispatch,
    or a caller in a package outside the run. That is the boundary every
    annotation in this tool has.
*   A method value that binds a fresh receiver (`f := (&T{}).M`) is reported, since the
    binding captures the receiver; and one used other than as the function of a call,
    `go` or `defer` is reported even if every later caller passes a fresh object. The
    same holds for a plain function value: `f := take; f(&T{})` is checked at the call,
    but `f` captured by a literal that calls it is reported where `f` is assigned.
*   A fresh object stored into another fresh object's field is treated as
    published. Following it would need the container's own publication to end the
    contained object's freshness, which is a reachability question this does not
    answer.
*   A variable captured by a closure is address-taken, and freshness is lost for
    the whole function rather than from the capture onwards.
*   A store into a lock-guarded field of a parameter (not fresh), a global or a
    captured variable, reached through fields or array elements, keeps the object
    fresh after the lock is released, for the rest of the function.
*   A locally built object stored from inside a range-over-func body or a deferred
    closure is still treated as protected, a known gap to be fixed separately.
*   A store into a slice element, map entry or pointee held in a guarded field
    (`c.items[i] = t`, `c.m[k] = t`, `*c.pp = t`) counts as a store into that field
    and protects the object, although that memory can be reached without the lock.
    The loop variable of a range-over-func loop counts as a parameter here.
*   An element loaded from a global array of pointers (`shards[i].p = t`) is not a
    global container, and a guard that is an unexported lock of another package
    does not resolve under `go vet`: both stores publish.
*   A `+checklocksreturnsfresh` method that returns its `+checklocksfresh` receiver
    (the `with()` builder) gives a direct caller a second root: after
    `u := t.with()`, publishing `t` does not end `u`'s freshness.
*   A function with several results is not derived, and neither is a recursive
    constructor.
*   A caller trusts an annotation that fails its check, and an unannotated function
    that returns the result of such a call is derived as returning a fresh object.
*   A constructor that calls anything on its object, converts it, or hands out any
    part of it is not derived, so its callers keep their reports. Nor is one whose
    result is merged from two paths or converted to a named pointer type.
*   A field address handed to anything other than a direct or deferred lock
    operation on that lock, or a listed `sync`/`sync/atomic` method or
    `sync/atomic` function, publishes the object when the callee's summary says so
    or the callee is unknown. A declared lock type (`+checklockslocktype`) is
    trusted not to keep its receiver when locked. Reported while the object is
    fresh: `sync.NewCond(&t.mu)`, Cond methods, `WaitGroup.Go`,
    `RWMutex.RLocker`, a `sync.Pool`, a lock method value (`f := t.mu.Unlock`), a
    method expression (`(*sync.Mutex).Lock(&t.mu)`), an element of an array field
    or a converted field address (`atomic.AddInt64(&t.arr[0], 1)`,
    `t.arr[0].Lock()`), and a helper that locks an RWMutex, adds to a WaitGroup
    or passes the address it was given to a `sync/atomic` function.
