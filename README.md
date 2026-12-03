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

Every flag is listed in the [Flags](#flags) reference.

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

See [Testing](#testing) for the syntax of an expected failure.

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

## checklocks

This analyzer supports annotations for atomic access and lock enforcement, in
order to allow for mixed semantics. Lock enforcement is described first, then
atomic access, then the combination.

### Guarded fields and globals

Individual struct members may be protected by annotations that indicate locking
requirements for accessing members. These annotations are of the form
`+checklocks`, for example:

```go
type foo struct {
    mu sync.Mutex

    // +checklocks:mu
    bar int

    foo int  // No annotation on foo means it's not guarded by mu.

    secondMu sync.RWMutex

    // Multiple annotations indicate that both must be held but the
    // checker does not assert any lock ordering.
    // +checklocks:secondMu
    // +checklocks:mu
    foobar int
}
```

These semantics are enforceable on `sync.Mutex`, `sync.RWMutex` and
`sync.Locker` fields. Semantics with respect to reading and writing are
automatically detected and enforced. If an access is read-only, then the lock
need only be held as a read lock, in the case of an `sync.RWMutex`.

Package-level variables may be guarded in the same way. The annotation may be
attached to the variable declaration or, within a parenthesized declaration, to
the individual variable.

The locks must be resolvable within the scope of the declaration. This means the
lock must refer to one of:

*   A struct-local lock (e.g. mu).
*   A lock resolvable from the local struct (e.g. fieldX.mu).
*   A global lock (e.g. globalMu).
*   A lock resolvable from a global struct (e.g. globalX.mu).

An unexported global lock is enforceable only within the package that declares
it; see [Unexported global locks](#unexported-global-locks).

Checks are elided on a newly allocated object until it is published, as they are for
[atomic access](#atomic-access).

### Atomic access

Individual struct members may be noted as requiring atomic access. These
annotations are of the form `+checkatomic`, for example:

```go
type foo struct {
  // +checkatomic
  bar int32
}
```

This will ensure that all accesses to bar are atomic, with the exception of
operations on a newly allocated object before it is published (when detectable).

`-checklocks.atomic` (default true) reports atomic operations on fields that
are not annotated `+checkatomic`. Fields annotated `+checkatomic` are checked
whatever this flag says.

A field with no annotation at all whose address an atomic call takes is
reported once for each package analyzed (a package and its test variant are
one), at the first of those calls that survives suppression, in a file that is
not a `_test.go` file where there is one. The row names the field and both
remedies:

```
unexpected call to atomic function on field T.f, which has no annotation: mark it '+checkatomic' if every access is atomic, otherwise '+checklocksignore'
```

`T` is the named type whose declaration holds the field; the row says
`on field f` for a struct with no name. `+checklocksignore`,
`+checklocksforce` and `+checklocksfail` on a call line work as for any other
report: an ignored call gives the row up to the next call, and a field whose
every call is ignored gives none. The remedies are quoted so that the row can
be pasted into `+checklocksfail=`. A field with a `+checklocks` guard keeps one
row for each call, and so does a field read by value into an atomic call,
saying only "unexpected call to atomic function"; a call that also takes the
address of a field with no annotation still gives one row, which names that
field where its row falls on that call.

#### Mixed atomic access and lock enforcement

Some members may allow read-only atomic access, but be protected against writes
by a mutex. Generally, this imposes the following requirements:

For a read, one of the following must be true:

1.  The lock must be held.
1.  The access is atomic.

For a write, both of the following must be true:

1.  The lock must be held.
1.  The write must be atomic.

In order to annotate a relevant field, simply apply *both* annotations from
above. For example:

```go
type foo struct {
  mu sync.Mutex
  // +checklocks:mu
  // +checkatomic
  bar int32
}
```

This enforces that the preconditions above are upheld.

This also applies to atomic wrapper types (for example, atomic.Int32). In the
mixed case, lock-free access is limited to read-only atomic operations such as
Load. Any atomic write operation (for example, Store, Swap, or Add) requires the
lock to be held.

### Guarding a whole structure

A structure whose fields are guarded by one lock can say so once, on the
structure, instead of once per field:

```go
// +checklocks:mu
type queue struct {
    mu sync.Mutex

    name  string
    state int

    // +checklocksunguarded
    parent *queue // set at construction, read without the lock
}
```

Every field is guarded by the named lock, except three: the lock itself and any
other lock in the structure, since a lock is not data and putting one under
another would declare an order between them; a field carrying its own
`+checklocks`, which is more specific and wins; and a field carrying
`+checklocksunguarded`.

This is expansion, not analysis. Each field ends up with the guard a per-field
annotation would have given it, so everything downstream — the access checks,
and the analyses that derive preconditions and exclusions from field guards —
cannot tell the difference. (This is gVisor issue #12648.)

`+checklocksguardedby:mu` is the same expansion stated as the structure's rule
rather than as shorthand. It differs in one way: a per-field `+checklocks:mu`
inside such a structure is a restatement of the rule and is reported as
redundant, so that the annotations the structure guard replaces do not survive
it unnoticed.

An exemption on a structure that declares no guard is reported: there is nothing
to opt out of, so either the guard was removed and the field is now unprotected,
or the annotation was never true.

#### Why opting out is safer than opting in

The two directions fail differently, and only one of them fails loudly.

|  | forgotten annotation | what happens |
| --- | --- | --- |
| per-field guards (opt in) | a guarded field with no `+checklocks` | **silence** — the field is checked nowhere, and the omission looks exactly like a field that is deliberately lock-free |
| structure guard (opt out) | a lock-free field with no `+checklocksunguarded` | **a report at every unlocked access** — a false positive, which looks like one and is fixed by writing the exemption |

Measured on a real scheduler: adding a new field to a structure and writing to
it without the lock is reported when the structure carries the guard, and is
silent when its fields carry them one by one. The second is the state that
annotation drift produces, and it produces it quietly.

The scoping is the structure, and only the structure. A guard on a field means
"this field", as it always has, so it cannot also mean "and the ones after it":
a banner over a run of fields would have to guess where the run ends, and the
boundary would move when someone added a field or a comment. An exemption says
which fields are outside the rule, in the one place a reader looks for it.

### Function annotations

The `+checklocks` annotation may apply to functions. For example:

```go
// +checklocks:f.mu
func (f *foo) doThingLocked() { }
```

The field provided in the `+checklocks` annotation must be resolvable as one of:

*   A parameter, receiver or return value (e.g. mu).
*   A lock resolvable from a parameter, receiver or return value (e.g. f.mu).
*   A global lock (e.g. globalMu).
*   A lock resolvable from a global struct (e.g. globalX.mu).
*   A lock on a value recovered from a parameter by a type assertion (e.g.
    event.Args[0].(*Application).mu); see
    [Locks on asserted values](#locks-on-asserted-values).

This annotation will ensure that the given lock is held for all calls, and all
analysis of this function will assume that this is the case. Callers in other
packages cannot resolve an unexported global lock, so the annotation is not
enforced for them; see [Unexported global locks](#unexported-global-locks).

Additional variants of the `+checklocks` annotation are supported for functions:

*   `+checklocksread`: This enforces that at least a read lock is held. Note
    that this assumption will apply locally, so accesses and function calls will
    assume that only a read lock is available.
*   `+checklocksexclude`: This enforces that the given lock is *not* held on
    entry. This assertion is checked at call sites, but does not modify the
    caller's lock state.
*   `+checklocksexcludewrite`: This enforces that the given lock is *not* held
    exclusively on entry. This assertion is checked at call sites, but does not
    modify the caller's lock state.
*   `+checklocksacquire`: This enforces that the given lock is *not* held on
    entry, but it will be held on exit. This assertion will be checked locally
    and applied to the caller's lock state.
*   `+checklocksrelease`: This enforces that the given lock is held on entry,
    and will be released on exit. This assertion is checked locally and applied
    to the caller's lock state.
*   `+checklocksacquireread`: A read variant of `+checklocksacquire`.
*   `+checklocksreleaseread`: A read variant of `+checklocksrelease`.

For examples of these cases see the tests.

#### Accessor functions

A function that does nothing but return a package-level variable is treated as
naming that variable, so a lock reached through the accessor's result is the
same lock as one named directly:

```go
var instance = &foo{}

func getInstance() *foo { return instance }

// +checklocksexclude:instance.mu
func doThing() { ... }

func caller() {
    f := getInstance()
    f.mu.Lock()
    doThing()   // reported: instance.mu is held
    f.mu.Unlock()
}
```

The function must have exactly one return, of exactly one value, and that value
must be the variable or a load of it. A function that may return either of two
variables is not treated this way. Statements before the return are not
examined, so the accessor of a lazily initialised singleton, which runs an
initialiser and then returns the variable, is included.

### Lock types and aliases

A type that wraps a lock may be declared to be one, with
`+checklockslocktype` on the type. Its `Lock`, `Unlock`, `RLock`, `RUnlock`,
`NestedLock`, `NestedUnlock` and `DowngradeLock` methods then become
primitives: they are intercepted at each call site exactly as the standard
ones are, and their own bodies are not analyzed, because the body of a
primitive is the implementation of a lock rather than a critical section.

```go
// +checklockslocktype
type Guard struct {
    mu sync.Mutex
}

func (g *Guard) Lock()   { g.mu.Lock() }
func (g *Guard) Unlock() { g.mu.Unlock() }
```

Whether the type behaves as a `Mutex` or an `RWMutex` is taken from the type
itself: it has an `RLock` method or it does not.

#### Type alias annotations

Types may declare aliases between locks that are structurally equivalent across
all instances of the type. These annotations must appear on the type
declaration, and the names are resolved relative to the type itself.

```go
// +checklocksalias:inner.mu=mu
type example struct {
  mu    sync.Mutex
  inner struct{ mu *sync.Mutex }
}
```

The alias above means `example.inner.mu` is treated as the same lock as
`example.mu` anywhere a value of type `example` is used.

At least one side must be reached through a pointer or an interface. Two value
locks in one structure are always different locks, so an alias between them is
rejected.

### Function literals and closures

A function literal may be annotated, with the same annotations a declared
function takes. A literal handed to something this analysis cannot follow, such
as a callback table read by a state machine library, is otherwise analyzed
holding nothing, and every guarded access in it is reported; the annotation
says what the caller holds when it runs.

```go
register(callbacks{
    // +checklocks:t.mu
    "enter": func(t *target) {
        t.value = 1
    },
})
```

A literal has no declaration to carry a doc comment, so the comment is matched
to the surrounding syntax. It binds when it sits immediately above:

*   the literal itself, and exactly one literal begins on that line;
*   an assignment or declaration whose single value is that literal;
*   a key and value in a composite literal whose value is that literal.

A comment above a line on which several literals begin binds to none of them,
rather than to all of them: it does not say which it means. The guard is
resolved against the literal's own parameters, or a package-level variable,
exactly as it is for a declared function. A value the literal obtains inside its
own body cannot be named, with one exception: a value recovered from a parameter
by a type assertion is named by writing the assertion; see
[Locks on asserted values](#locks-on-asserted-values). A variable the literal
captures from the enclosing function cannot be named either (`annotation ts.mu
does not have a match any parameter, return value or global`).

Note that a literal invoked in a scope this analysis can follow is unaffected:
its caller's real lock state is known, and is more precise than an annotation.
An ignore on a literal applies in both cases.

If anonymous functions and closures are bound and invoked within a single scope,
the analysis will happen with the available lock state. For example, the
following will not report any violations:

```go
func foo(ts *testStruct) {
  x := func() {
    ts.guardedField = 1
  }
  ts.mu.Lock()
  x() // We know the context x is being invoked.
  ts.mu.Unlock()
}
```

This pattern often applies to defer usage, which allows deferred functions to be
fully analyzed with the lock state at time of execution.

A closure that runs its body once behind a flag it sets (`if !unlocked { mu.Unlock();
unlocked = true }`) is followed by that flag when it is only called or deferred,
the flag is a local stored `false` once before the closure is made, and every path
that does not return at once sets it to `true`. At each call or deferred run the
closure runs its body when the flag is known `false` and changes nothing when it
is known `true`. A closure of any other shape is handled as described above.

However, if a closure is passed to another function, the anonymous function
backing that closure will be analyzed assuming no available lock state. For
example, the following will report violations:

```go
func runFunc(f func()) {
  f()
}

func foo(ts *testStruct) {
  x := func() {
    ts.guardedField = 1
  }
  ts.mu.Lock()
  runFunc(x) // We can't know what will happen with x.
  ts.mu.Unlock()
}
```

Annotate the literal (above) when the lock is reachable from its parameters or a
global, or put `+checklocksignore` above it. A literal whose lock is reached
only through a captured variable cannot be annotated. There, splitting it into a
named function with a parameter is the better fix, and `+checklocksforce`, which
is described under [Ignoring and forcing](#ignoring-and-forcing), is the last
resort.

### Range-over-func bodies

A range-over-func loop body (`for v := range seq`, where `seq` is an iterator
function) is checked in place, starting from the locks held at the loop, because
Go calls it only during the loop. After the loop, the function continues with
the locks it held before the loop.

Each iteration must end holding exactly those locks:

*   An iteration that ends without one of them reports
    `range loop body ends an iteration without <lock> held` at the body's
    closing brace: once per lost lock, however many `continue` paths lose it.
*   An iteration that ends holding an extra lock reports
    `return with unexpected locks held` there.

A `break` or `return` in the body that leaves a lock taken or released in the
body also reports `return with unexpected locks held`, at the `break` or
`return`. That change is not carried past the loop, and defers inside the body
are not followed after it. Known false negative: a lock released before a
`break` still counts as held after the loop.

A closure passed to any other function is analyzed holding nothing, as above.

### Locks on asserted values

A callback invoked by a library receives its subject as an interface, inside a
parameter, and recovers it by asserting a type:

```go
register(fsm.Callbacks{
    // +checklocks:event.Args[0].(*Application).mu
    "enter_state": func(_ context.Context, event *fsm.Event) {
        app := event.Args[0].(*Application)
        app.state = "entered"
    },
})
```

The lock is held by whoever asked the library to run the callback, which
nothing here can see, and the subject is not nameable by any other means: it
exists only as a local of the body, while an annotation is resolved where it is
written. Without this the only options are to report every access in the body
or to silence it, and silencing is what a code base actually does.

The guard is written exactly as the Go expression that recovers the value. It
introduces no second syntax, and it contains no spaces, so it cannot collide
with the separator that lets one comment carry several annotations. The type
may be written with or without a package qualifier.

#### Binding

The guard is matched against the assertions the body performs. An assertion
binds when it asserts the named type and its operand is reached from the named
parameter by the named path; the lock is then recorded against the asserted
value for the body.

*   **Several assertions bind together.** A body that recovers its subject on
    more than one path is covered throughout: the first is what the lock is
    recorded against and the others are aliased to it, so the lock is still
    counted once and the return balance check is unaffected.
*   **An assertion to another type does not bind.** It is a different subject.
*   **A different path does not bind**, including a different constant index.
*   **A guard that matches no assertion records nothing**, silently. The
    accesses it was meant to cover are then reported in their own right, which
    says the same thing where the reader needs it.

#### The comma-ok form, and what it costs

`app, ok := event.Args[0].(*Application)` binds as well, and this is the one
imprecision worth stating: the lock is recorded for the asserted value
throughout the body, including the branch the assertion failed on, where the
value is nil. An access there is not reported.

The alternative — recording the lock only where the assertion succeeded —
needs the guard to be seeded per block rather than at entry, and the block
walk memoises by block, so a join reached from both branches would take
whichever state arrived first. The imprecision is confined to a path on which
any use of the value panics, and the alternative is a false positive on every
correct comma-ok callback, which is the worse of the two.

### Objects under construction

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
`+checklocksfresh` one. An `(T, error)` constructor was reported at every return
before this, and no multi-result constructor in this repository relies on that
older meaning.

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

#### What ends it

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

#### Limits

*   For a store into a guarded field, the analysis keeps an object unpublished only
    when it can show the container is shared memory the lock protects; any other
    container counts as published.
*   A call site the analysis cannot see cannot be checked: an interface dispatch,
    or a caller in a package outside the run. That is the boundary every
    annotation in this tool has.
*   A method value that binds a fresh receiver (`f := (&T{}).M`) is reported, since the
    binding captures the receiver; and one used other than as the function of a call,
    `go` or `defer` is reported even if every later caller passes a fresh object.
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

### Derived exclusions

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
mode, unless it releases and retakes the lock (below). One that takes only the
**read** lock excludes a caller holding it for writing, which is what
`+checklocksexcludewrite` says.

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

A closure counts only when the method runs it, directly or deferred. One
started with `go`, returned or stored is run by someone else, at a time this
cannot see, and a caller holding the lock is not deadlocked by it.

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

#### What is not derived

*   A lock the method is declared to hold on entry, with `+checklocks`, is not
    one it acquires, and is left alone.
*   A lock on another object. Taking `other.mu` says nothing about the
    receiver's.
*   A method carrying `+checklocksignore`.
*   An exclusion already written by hand, which may be broader than the derived
    one.
*   For a method whose lock use is only in goroutines it starts: a caller holding
    the lock that later waits for the goroutine, or read-locks behind it, is not
    reported.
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

### Suggestions

Based on locks held during field access, the analyzer may suggest annotations.
`-checklocks.inferred` (default true) turns the suggestions on. They are based
on observation ratios and so are sensitive to unrelated nearby changes; a
project gating CI on the analyzer will generally want
`-checklocks.inferred=false` plus deliberate annotation.

Suggestions can be ignored with the `+checklocksignore` annotation on fields.

```go
type foo struct {
  mu sync.Mutex
  bar int32 // +checklocksignore: mu is inferred as requisite.
}
```

A suggestion is made when the field is accessed with that lock held at least 90%
of the time. It reads `may require checklocks annotation for mu, used with lock
held 95% of the time`. Each access site counts once per distinct set of held
locks, and each lock counts once per access, so the share never exceeds 100%.

It should be expected that this annotation is also rare. If the field is not
protected by the mutex, it suggests that the critical section could be made
smaller by restructuring the code or the structure instead of applying the
ignore annotation.

### Reading a report

#### Where a report lands

A function's implicit return is reported at its closing brace, so an annotation
on that line applies to it, and to anything else reported on that line, such as
the call in `}()`. The `continue` paths of a range-over-func loop body are
reported at the body's closing brace.

#### Diagnostics with no source position

`-checklocks.wrappers` (default true) reports diagnostics that have no source
position. These are about the call inside a bound-method wrapper (a method value
such as `f := t.M`): a lock-op method value other than one a declared function
only returns, a method value of an annotated non-lock method (escaping or called
locally), except one of a `+checklocksfresh` method, which is reported at its calls
or, used any other way, at the selector; a lock-op method value whose method has a
precondition; and the
recover block of a `+checklocksreturnsfresh` function with a `defer`.
An ignore on the enclosing function suppresses the wrapper ones, and
`-checklocks.wrappers=false` drops them when the output must be clean.
gVisor excludes them by configuration.

#### Locks lost in a loop

A report ends with the locks held at that point, `(locks: ...)`. When a lock
taken through a value a loop defines is still held at the loop's back edge, the
next pass defines the value again, so checklocks can no longer say whether that
lock is held. A report that fires only in such a state says so inside the same
parentheses:

```
... (locks: no locks held; lost track in an earlier pass of the loop containing line 142: &({*ssa.Call:clauseOne:t0}.mu))
... (locks: &({param:g}.mu) exclusively; lost track of other locks in an earlier pass of the loop containing line 142)
```

The first names the lock; the second means several were lost and none is named.
A path through a value made in a loop prints that value as an SSA name, such as
`{*ssa.Call:clauseOne:t0}`.
The line is the loop's `for`, or its first body line for a range over a map, a
range over an integer, `for {}` and a `goto` cycle. A loop in another file reads
`other.go:N`, and several loops read `the loops containing lines N, M`. A `goto`
cycle counts as a loop, and so does the code after the loop: the state travels
with the path out of it. A lock taken again on a later pass is held, so it is
not named. A report that also fires in a state with nothing lost prints once,
without the clause. No report appears or disappears because of the clause. A
`+checklocksfail=` expectation should not include the closing `)` of the locks
group, since a clause can be inserted before it.

To clear it, annotate the lock so it is declared rather than discovered, release
it before the back edge, or restructure the loop so the lock is not taken
through a value it defines.

## lockorder

`lockorder` checks the order in which lock classes are acquired. A class is a
name given to the locks of a type. The order is a partial order between class
names, declared once by the package that owns the taxonomy.

```go
// +lockorder:Queue < Application
package scheduler

// +lockclass:Queue
type Queue struct{ mu sync.Mutex }

// +lockclass:Application
type Application struct{ mu sync.Mutex }

func (a *Application) bad(q *Queue) {
    a.mu.Lock()
    defer a.mu.Unlock()
    q.mu.Lock() // acquiring Queue (via (*Mutex).Lock) while holding Application: the declared order has Queue before Application
    q.mu.Unlock()
}
```

`+lockclass:Name` goes on a type declaration. Every lock reached through a field
of that type has class `Name`: `x.mu.Lock()`, and the promoted `x.Lock()` of an
embedded lock. So does a call to the type's own lock method, for a type that
wraps its lock.

`+lockorder:A < B` goes in a package doc comment, the comment immediately above
a `package` clause, in any file. It says that `A` is acquired before `B`. Edges
compose transitively. Two classes that no chain of edges relates are not checked
against each other. The declarations travel to importing packages, and each
package checks against its own declarations plus those it imports.

Two locks of one class must not nest (`acquiring X (via f) while holding X: two
locks of one class must not nest`) unless the class is declared in a package doc
comment in one of two ways:

*   `+lockhierarchical:Name`: instances legitimately nest, as in a tree; see
    [Hierarchical ordering](#hierarchical-ordering).
*   `+lockorderwithheld:Name`: the code base is known to break the rule and it
    is not enforced yet. This is not an exemption on merit. Write a comment next
    to it saying what is withheld and why.

An acquisition is found at any depth of your own calls. A callee's summary
records the classes it may acquire, and the report names the callee:
`(via injectedTakesApp)`.

A malformed declaration is reported at the comment:
`invalid lockorder annotation: want "A < B", got ...`,
`class "A" cannot precede itself`, and
`invalid lockclass annotation: want a single class name ...`.

### Lock wrappers and forwarders

A forwarder on a type with a lock class must carry `+checklocksacquire:x.mu` or
`+checklocksrelease:x.mu` (`+checklocksacquireread` and
`+checklocksreleaseread` for the read side) to count as a lock operation for
lockorder and lockblocking. A bare `+checklocksignore` hides the lock from them,
and both analyzers warn once per package: at the forwarder's declaration, or at
its first call in source order when it is declared in another package. The
warning reads `(*W).Lock is a lock method of class W with no
+checklocksacquire annotation: lockorder and lockblocking do not see the lock it
takes`. `+lockorderignore` and `+lockblockingignore` silence that warning on the
line they are written on. Declaring the type with `+checklockslocktype` is the
alternative for a lock type with no guarded fields. A `+checklocksignore` on a
forwarder is read at every call site, so it also suppresses the "already held"
and "not held" diagnostics for every user of the lock; declaring the type gets
those back.

### Cycles in the declared order

If the `+lockorder:` declarations a package sees, its own and those of its
imports, form a cycle, `lockorder` reports it in that package, naming the
packages that declared it, leaves the declarations on the cycle out of the
order, and checks everything else. An importer whose own declarations close a
larger cycle leaves out every declaration on that cycle, including the ones it
imports. The report has no source position, so an ignore cannot silence it; fix
the declarations. The message reads
`lock order declarations contain a cycle through class "A" (declared in p, q)`.

### Hierarchical ordering

A class marked `+lockhierarchical` is exempt from the rule that two locks of one
class must not nest, because instances of it nest legitimately: a tree walks
itself. What that exemption cannot express is the *direction*. Both sides are
the same class, so parent-then-child and child-then-parent look identical to a
class-level check, and only one of them is safe.

`-lockorder.hierarchy` recovers the direction from the structure. The link from
an instance to its parent is a field, so an acquisition whose receiver was
reached through that field of an instance already holding its lock is a
child-then-parent nesting:

```go
// +lockhierarchical:Queue
package scheduler

// +lockclass:Queue
type Queue struct {
    sync.RWMutex

    // +lockhierarchyedge
    parent *Queue

    children []*Queue
}

func (q *Queue) bad() {
    q.Lock()
    defer q.Unlock()
    q.parent.RLock()   // reported: a hierarchical class must be locked parent first
    defer q.parent.RUnlock()
}
```

Taking a child while the parent is held is the sanctioned direction and is
silent, as is the parent-first idiom, where the parent is consulted with no lock
held and only then is this instance locked.

`-lockorder.hierarchy` (default **false**) turns the check on.

#### Scope

The check is **intraprocedural only**, and off by default. Both follow from what
it rests on:

*   It compares *instances*, and instance identity does not survive a summary. A
    summary records which classes a function may acquire, not which instance
    they were reached from, so a parent acquired one call deeper cannot be tied
    back to the child held here. The cross-function case belongs to a runtime
    checker, which sees instances.
*   Only the value shapes a field read produces are followed: the load of a
    pointer field, a field of a struct value, and conversions. A parent that
    arrives by another route — a function result, or a value this walk cannot
    tie back — is not recognised and is not reported. Reaching a *sibling* by
    going up and back down is likewise not reported, since the acquisition is
    not the parent itself.
*   Mere same-class nesting is never reported here. That is the class-level
    rule, and for a hierarchical class it is deliberately exempt.

Because the approximation accepts those escapes, it is opt-in rather than
something an existing user starts seeing without asking. Silence from it is
weak evidence; a report from it is strong evidence.

The parent edge must be annotated with `+lockhierarchyedge` on the field.
`-lockorder.hierarchyinfer` (default false) will instead take a single field of
the type's own type as the parent link when nothing is annotated, which is
convenient on a code base that has not annotated yet, but a self-typed field is
not necessarily a parent link. It is used together with `-lockorder.hierarchy`.

### Annotations

*   `+lockclass:Name` on a type.
*   `+lockorder:A < B`, `+lockhierarchical:Name` and `+lockorderwithheld:Name`
    in a package doc comment.
*   `+lockhierarchyedge` on a field (with `-lockorder.hierarchy`).
*   `+lockorderignore`; see [Ignoring and forcing](#ignoring-and-forcing).
*   `+lockorderfail` for the corpus.

## lockblocking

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

### What counts as a wait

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

### Scope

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

### Annotations

*   `+blocking`: on a function, declares that it waits. Use it for a wait this
    analysis cannot see: on the concrete function that makes an indirect call,
    or inside a dependency.
*   `+lockblockingignore`: on a function, drops every diagnostic in its body,
    and its waits count for no caller at any depth, except a wait declared with
    `+blocking`; on a line, drops the diagnostics on that line. Call sites of a
    function that also has `+blocking` are still reported, and silencing one
    needs a line-level `+lockblockingignore` there. Which literals the function
    ignore covers is described under
    [Ignoring and forcing](#ignoring-and-forcing).
*   `+lockblockingfail`: states that a line must be reported, for the test
    corpus; see [Annotation syntax](#annotation-syntax).

## Grouped reports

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

### Suppression is unchanged

Grouping decides how diagnostics are printed, never whether they are produced,
and every site is still considered individually:

*   an ignore applies to the site it is written on, and to nothing else;
*   a group is reported if any of its sites is unsuppressed, and lists only the
    sites that are;
*   a group all of whose sites are suppressed is silent.

A `+lockorderfail` expectation is likewise met per site, whether that site ends
up carrying the message or attached to it.

## lockgap

A critical section is a promise that what was true at the top of it is still
true at the bottom. Dropping the lock in the middle and taking it again ends
that promise without ending the section: every invariant established before the
release has to be established again after it, and the code in between usually
reads as though it were still holding what it had.

`lockgap` reports that window. It is **off by default** — `-lockgap.enable=true`
turns it on — because a gap is sometimes deliberate, and those are worth
reviewing rather than failing a build over on the day the analysis arrives. An
analyzer in the binary is on unless it is turned off by name, so an analysis
that ships opt-in carries its own switch, as the
[hierarchical ordering](#hierarchical-ordering) check does.

Two shapes, both about the same window:

```go
// The caller's lock, dropped by the callee. Nothing at the call site says so,
// and the deferred re-acquisition is what makes it look balanced.
// +checklocks:ctx.lock
func (ctx *Context) register(nodes []*Node) error {
    ctx.lock.Unlock()          // reported
    defer ctx.lock.Lock()
    return wait(nodes)
}

// A read lock released and a write lock taken: what was decided under the first
// may not hold under the second.
func (c *cache) get(key string) int {
    c.mu.RLock()
    v, ok := c.items[key]
    c.mu.RUnlock()             // reported
    if !ok {
        c.mu.Lock()
        c.items[key] = compute(key)
        c.mu.Unlock()
    }
    return v
}
```

A function that declares the handover with `+checklocksrelease` is not
reported: the split is stated, the caller is told, and the call site is checked
against the declaration.

### What is not a gap

The shape this looks for — two lock calls in one function — is also every
correct critical section, so the silences are where the analysis is.

*   `Lock()` … `Unlock()` with nothing taken again. That is a critical section.
*   A lock taken and released **each time round a loop**. That is a whole
    critical section per iteration, not a window in one. The release does not
    *dominate* the next acquisition, because the loop is entered from outside it
    as well, and dominance rather than reachability is what the analysis asks.
*   Two different locks, or the same field of two different objects.
*   A release on one branch and an acquisition on another, where neither
    follows the other.
*   A goroutine that takes the lock again: it has a lock state of its own.

The cost of asking for dominance is a real gap on one path among several being
missed. That is the conservative direction for an analysis pointed at a code
base for the first time, and it is what keeps every loop in that code base out
of the output.

### Annotations

*   `+lockgapignore`: on a function, drops every diagnostic in its body; on a
    line, drops the diagnostics on that line.
*   `+lockgapfail`: states that a line must be reported, for the test corpus.

A `+checklocksignore` does **not** silence this analysis, which is deliberate: a
gap is usually annotated away for the guard checker precisely because the guard
checker cannot understand it.

## lockstringer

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

### Scope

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

### Annotations

*   `+lockstringerignore`: on a function, drops every diagnostic in its body;
    on a line, drops the diagnostics reported on that line.
*   `+lockstringerfail`: states that a line must be reported, for the test
    corpus; see [Annotation syntax](#annotation-syntax).

## Ignoring and forcing

From time to time, it may be necessary to ignore results produced by the
analyzer. These can be disabled on a per-field, per-function or per-line basis.

For fields, `+checklocksignore` drops the lock suggestion and the atomic-use
check for that field; it does not affect `+checklocks` guards. See
[Suggestions](#suggestions).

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
[Annotation syntax](#annotation-syntax), and no other analyzer's marker
silences it. In particular `+checklocksignore` silences neither `lockstringer`
nor `lockgap`; see their sections for why.

For `lockorder`, `+lockorderignore` on a function drops its ordering reports and
keeps its acquisitions from reaching its callers; on a single line it drops that
line's ordering reports. It does not hide the function's waits from
`lockblocking`. A literal the function calls or defers in place, or its
range-over-func loop body, follows its ignore; any other literal (started with
`go`, passed to another function, or stored) is analyzed as a function of its
own and is not covered. The same rule for literals holds for
`+lockblockingignore`.

## Known limits

### When checklocks gives up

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
[Ignoring and forcing](#ignoring-and-forcing).

### Unexported global locks

An unexported global lock is enforceable only within the package that declares
it. Export data does not carry unexported package-level variables, so the lock
cannot be resolved elsewhere and the annotation is silently skipped at use sites
in other packages. This holds for a guard on a field or a variable and for a
`+checklocks` annotation on a function, which is not enforced for callers in
other packages. Export the lock if cross-package enforcement is required.

### Limits described with their analyzers

*   Objects under construction: [Limits](#limits).
*   The hierarchy check: [Scope](#scope).
*   `lockblocking` through an interface or a function-valued field:
    [lockblocking Scope](#scope-1).
*   Range-over-func bodies: the known false negative in
    [Range-over-func bodies](#range-over-func-bodies).
*   Comma-ok assertions:
    [The comma-ok form, and what it costs](#the-comma-ok-form-and-what-it-costs).

## Reference

### Flags

Each analyzer's own flags are namespaced under its name:

| Flag | Default | What it does | Section |
| --- | --- | --- | --- |
| `-checklocks.inferred` | true | suggest annotations for fields observed to be accessed under a lock most of the time | [Suggestions](#suggestions) |
| `-checklocks.atomic` | true | report atomic operations on fields not annotated `+checkatomic` | [Atomic access](#atomic-access) |
| `-checklocks.wrappers` | true | report diagnostics that have no source position | [Diagnostics with no source position](#diagnostics-with-no-source-position) |
| `-checklocks.synthexcludes` | true | derive the caller exclusion of a method that takes its own receiver's lock | [Derived exclusions](#derived-exclusions) |
| `-lockstringer.methods` | empty | comma separated additional method names to treat as lazily evaluated | [lockstringer](#lockstringer) |
| `-lockorder.hierarchy` | **false** | also check the direction of nesting within a hierarchical class | [Hierarchical ordering](#hierarchical-ordering) |
| `-lockorder.hierarchyinfer` | false | with `-lockorder.hierarchy`, treat a field of the type's own type as the parent edge when none is annotated | [Hierarchical ordering](#hierarchical-ordering) |
| `-lockorder.group` | false | report the call sites of one ordering defect as one diagnostic, with the other sites as related positions | [Grouped reports](#grouped-reports) |
| `-lockblocking.group` | false | the same for `lockblocking` | [Grouped reports](#grouped-reports) |
| `-lockgap.enable` | **false** | turn `lockgap` on; it is registered but reports nothing without this flag | [lockgap](#lockgap) |

> **Flag names changed when the second analyzer was added.** The binary runs
> several analyzers now, so `go vet` requires each flag to name its analyzer:
> `-inferred=false` is now `-checklocks.inferred=false`, and likewise for
> `-atomic` and `-wrappers`. The old spellings are rejected outright rather than
> ignored, so a stale command line fails loudly rather than silently analyzing
> with different settings.

### Annotation index

| Annotation | Goes on | What it does | Section |
| --- | --- | --- | --- |
| `+checklocks:` | field, package-level variable, function, type | the lock that guards a field or must be held by a function; on a type, guards every field | [Guarded fields and globals](#guarded-fields-and-globals), [Function annotations](#function-annotations), [Guarding a whole structure](#guarding-a-whole-structure) |
| `+checklocksread:` | function | at least a read lock must be held; rejected on fields | [Function annotations](#function-annotations) |
| `+checklocksacquire:`, `+checklocksacquireread:` | function | the lock is not held on entry and is held on exit | [Function annotations](#function-annotations) |
| `+checklocksrelease:`, `+checklocksreleaseread:` | function | the lock is held on entry and released on exit | [Function annotations](#function-annotations) |
| `+checklocksexclude:`, `+checklocksexcludewrite:` | function | the lock must not be held (exclusively) on entry | [Function annotations](#function-annotations) |
| `+checklocksignore` | field, function, line | drop the findings; see the section for what it covers | [Ignoring and forcing](#ignoring-and-forcing) |
| `+checklocksforce` | line, function line | force the assertion to become true | [Ignoring and forcing](#ignoring-and-forcing) |
| `+checklocksfail` | line | the line must be reported (test corpus) | [Annotation syntax](#annotation-syntax) |
| `+checklocksalias:` | type | two locks of a type are the same lock | [Type alias annotations](#type-alias-annotations) |
| `+checklockslocktype` | type | the type is a lock | [Lock types and aliases](#lock-types-and-aliases) |
| `+checkatomic` | field | accesses must be atomic | [Atomic access](#atomic-access) |
| `+checklocksguardedby:` | type | the structure's guard, stated as a rule | [Guarding a whole structure](#guarding-a-whole-structure) |
| `+checklocksunguarded` | field | exempt from the structure's guard | [Guarding a whole structure](#guarding-a-whole-structure) |
| `+checklocksreturnsfresh` | function | the result is unpublished | [Objects under construction](#objects-under-construction) |
| `+checklocksfresh:` | function | a parameter must arrive unpublished | [Objects under construction](#objects-under-construction) |
| `+lockclass:` | type | the lock class of the type's locks | [lockorder](#lockorder) |
| `+lockorder:` | package doc comment | `A < B`: `A` is acquired before `B` | [lockorder](#lockorder) |
| `+lockhierarchical:` | package doc comment | instances of the class nest | [Hierarchical ordering](#hierarchical-ordering) |
| `+lockorderwithheld:` | package doc comment | the same-class rule is known to be broken and not enforced yet | [lockorder](#lockorder) |
| `+lockhierarchyedge` | field | the parent link of a hierarchical class | [Hierarchical ordering](#hierarchical-ordering) |
| `+lockorderignore`, `+lockorderfail` | function or line | ignore, expected failure | [Ignoring and forcing](#ignoring-and-forcing) |
| `+blocking` | function | the function waits | [lockblocking](#lockblocking) |
| `+lockblockingignore`, `+lockblockingfail` | function or line | ignore, expected failure | [lockblocking](#lockblocking) |
| `+lockstringerignore`, `+lockstringerfail` | function or line | ignore, expected failure | [lockstringer](#lockstringer) |
| `+lockgapignore`, `+lockgapfail` | function or line | ignore, expected failure | [lockgap](#lockgap) |

### Messages

The messages this document quotes, by analyzer:

| Analyzer | Message | Section |
| --- | --- | --- |
| `checklocks` | `checklocks gave up on this function: more than 40000 block walks` | [When checklocks gives up](#when-checklocks-gives-up) |
| `checklocks` | `checklocks gave up on this function: more than 64 lock states reach one block in a loop` | [When checklocks gives up](#when-checklocks-gives-up) |
| `checklocks` | `... (locks: ...; lost track in an earlier pass of the loop containing line N: <lock>)` | [Locks lost in a loop](#locks-lost-in-a-loop) |
| `checklocks` | `... (locks: ...; lost track of other locks in an earlier pass of the loop containing line N)` | [Locks lost in a loop](#locks-lost-in-a-loop) |
| any | `missing expected failure` | [Development](#development) |
| `checklocks` | `unexpected call to atomic function on field T.f, which has no annotation: mark it '+checkatomic' if every access is atomic, otherwise '+checklocksignore'` | [Atomic access](#atomic-access) |
| `checklocks` | `range loop body ends an iteration without <lock> held` | [Range-over-func bodies](#range-over-func-bodies) |
| `checklocks` | `return with unexpected locks held` | [Range-over-func bodies](#range-over-func-bodies) |
| `checklocks` | `annotation ts.mu does not have a match any parameter, return value or global` | [Function literals and closures](#function-literals-and-closures) |
| `checklocks` | `may require checklocks annotation for mu, used with lock held 95% of the time` | [Suggestions](#suggestions) |
| `lockorder` | `lockorder skipped this function: checklocks gave up on it (...)`; for a literal, `checklocks gave up on the function around it` | [When checklocks gives up](#when-checklocks-gives-up) |
| `lockorder` | `acquiring X (via f) while holding Y: the declared order has X before Y` | [lockorder](#lockorder) |
| `lockorder` | `acquiring X (via f) while holding X: two locks of one class must not nest` | [lockorder](#lockorder) |
| `lockorder`, `lockblocking` | `(*W).Lock is a lock method of class W with no +checklocksacquire annotation: lockorder and lockblocking do not see the lock it takes` | [Lock wrappers and forwarders](#lock-wrappers-and-forwarders) |
| `lockorder` | `lock order declarations contain a cycle through class "A" (declared in p, q)` | [Cycles in the declared order](#cycles-in-the-declared-order) |
| `lockorder` | `invalid lockorder annotation: want "A < B", got ...` | [lockorder](#lockorder) |
| `lockorder` | `class "A" cannot precede itself` | [lockorder](#lockorder) |
| `lockorder` | `invalid lockclass annotation: want a single class name ...` | [lockorder](#lockorder) |
| `lockorder` | `acquiring Application (via injectedTakesApp) while holding Queue: ...`, with `and reached from here` on the related positions | [Grouped reports](#grouped-reports) |
| `lockorder` | `a hierarchical class must be locked parent first` | [Hierarchical ordering](#hierarchical-ordering) |
| `lockblocking` | `lockblocking skipped this function: checklocks gave up on it (...)`; for a literal, `checklocks gave up on the function around it` | [When checklocks gives up](#when-checklocks-gives-up) |
| `lockgap` | `the mu lock is released here and taken again at L:C: what was read under the read lock may have changed ... stale` | [lockgap](#lockgap) |
| `lockgap` | `the X lock is released here and taken again at L:C: whatever the first critical section established has to be established again ...` | [lockgap](#lockgap) |
| `lockgap` | `(*T).f releases a lock its caller holds and takes it again at L:C: the caller's critical section is split ...` | [lockgap](#lockgap) |
| `lockgap` | `F releases a lock its caller holds and does not take it back: the caller's critical section ends here ...` | [lockgap](#lockgap) |

## Development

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

### Testing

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

## License

Apache License 2.0; see `LICENSE` and `NOTICE`.
