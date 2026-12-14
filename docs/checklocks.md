# checklocks

Part of the [checklocks documentation](../README.md#documentation).

This analyzer supports annotations for atomic access and lock enforcement, in
order to allow for mixed semantics. Lock enforcement is described first, then
atomic access, then the combination.

## Guarded fields and globals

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
`sync.Locker` fields, and on fields of a type declared `+checklockslocktype`.
Semantics with respect to reading and writing are automatically detected and
enforced. If an access is read-only, then the lock need only be held as a read
lock, in the case of an `sync.RWMutex`.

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
it; see [Unexported global locks](limits.md#unexported-global-locks).

Checks are elided on a newly allocated object until it is published, as they are for
[atomic access](#atomic-access).

## Atomic access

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

### Mixed atomic access and lock enforcement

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

## Guarding a whole structure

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

### Why opting out is safer than opting in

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

## Function annotations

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
enforced for them; see [Unexported global locks](limits.md#unexported-global-locks).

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

### Accessor functions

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

### Functions that return the func that releases their lock

A function that returns holding a lock may name the func result that releases it:

```go
// +checklocksacquire:c.mu
// +checklocksunlockfunc:unlock
func (p *pool) get(id int) (c *client, unlock func()) {
    if c = p.find(id); c == nil {
        return nil, nil
    }
    c.mu.Lock()
    return c, c.mu.Unlock
}

func use(p *pool) {
    c, unlock := p.get(1)
    if c == nil {
        return
    }
    c.x = 1
    unlock()
}
```

`+checklocksunlockfunc:<name>` names a result of the function. It is reported at the function, and
the function then has no releaser, when:

*   the function acquires no lock: `annotation +checklocksunlockfunc needs a +checklocksacquire annotation`;
*   it acquires more than one: `needs exactly one acquired lock`;
*   `<name>` is not a named result: `names no result <name>`;
*   the result is not a `func()`: `result <name> is not a func()`;
*   the marker appears twice: `appears more than once`.

The acquire set is what the function holds on exit and did not hold on entry, so a
`+checklocks` precondition is not part of it. The marker may come before or after the
acquire annotation. A function with one result has no effect at callers.

At each return that holds the acquire set the releaser result must be a method value of
`Unlock` on the lock the annotation names, or of `RUnlock` for `+checklocksacquireread`. Any
other value is reported as `return value <name> is not a releaser of <locks>`, including a func
literal that unlocks. The helper keeps its facts, and its callers trust them.

A return whose result the acquire annotation roots the lock at, and which returns nil for
that result, expects none of the acquire set. Any lock still held there is reported as
unexpected, and the return is left out of the incompatible return states comparison.

In a caller, calling the result releases the lock the call acquired, and so does
`defer unlock()`. A result held in a func variable that joins other funcs
is followed per edge: an edge that is not a releaser, such as `func() {}`, binds nothing.
On the branch where the result the lock is rooted at tests nil, the lock is dropped.
The test may come in a later block than the call.

A releaser used in any other way is unknown, and the caller keeps the lock and is
reported at its return: passed to a call, stored, returned, captured by a literal, or
started with `go`. For a lock rooted at a parameter or receiver, the argument must be
read from a variable no literal writes and nothing between the acquire and the release
writes; otherwise the releaser is unknown too.

This differs from `+checklocksignore`, which checks nothing: the helper's returns are
checked, and a dropped or doubled releaser in a caller is reported, within the limits
for loops and escapes.

## Lock types and aliases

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

Declaring a type with `+checklockslocktype` says its locks behave as sync's do,
including that one goroutine must not read-lock it twice. A lock recognised
only by its name is not used by the
[read-lock exclusion](derived-exclusions.md).

### Type alias annotations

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

## Function literals and closures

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

Note that a literal only called or deferred in a scope this analysis can follow is unaffected:
its caller's real lock state is known, and is more precise than an annotation.
An ignore on a literal applies in both cases. An annotated literal reached only
through a function value the analysis cannot follow, or started by `go` through
one, is taken at its annotation and its caller is not checked. A literal that
captures a variable, is called or deferred in place, and is also used other
than by a call or defer is walked twice: with its annotation where it is built,
and with the caller's state at the call. A capture-free one is checked only at
the call (see [limits.md](limits.md)).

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
is described under [Ignoring and forcing](reports.md#ignoring-and-forcing), is the last
resort.

## Range-over-func bodies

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
`return`. That change is not carried past the loop. A direct deferred unlock in
the body, of a lock rooted at the body's own parameter or value (or indexed by
one), counts as released at the body's return when every deferred call
pending at that return that can touch a lock is such an unlock, none is inside
a loop in the body, and no lock was dropped at a loop's back edge on the way,
in the body or before it. A release that would fail is reported at the defer
when its lock is held at that return or the return would otherwise pass;
otherwise the return's own row stands. Otherwise the defers are not counted.
Known false negative: a lock released before a `break` still counts as held
after the loop.

A closure passed to any other function is analyzed holding nothing, as above.

## Funcs collected by a holder

Code often collects cleanup funcs in a holder and runs them later, last first.
A type declares its roles with a marker in its doc comment:

```go
// +checklocksfuncs:make=Make,add=Add,run=Clean,drop=Release
type Cleanup struct{ cleaners []func() }
```

The keys are `make`, `add`, `run` and `drop`, in any order and each once. `add`
and `run` are required.

*   `make` is a package function `func(func()) T`.
*   `add` is a method of `*T` taking one `func()`, with no result.
*   `run` is a method of `*T` taking nothing, with no result.
*   `drop` is a method of `*T` taking nothing, with no result or one func result.

Each function is declared in the marker's package, plays one role, and is not
promoted from an embedded type. A marker that breaks any of these is reported at
the type and has no effect. A marker on a type alias is reported.

A call of `run` applies the lock effect of each func added so far, last added
first, and leaves the holder empty. `drop` empties it too. A `run` call
applies its own annotations first, then runs the funcs. A deferred `run` is
applied where the function returns. A func the analysis cannot follow has no
effect, and the others still apply.

A holder is followed only when it is a local variable whose only uses are
stores, calls of `add`, `run` and `drop`, and a deferred `run`. Each copy of a
holder value is an independent holder. A holder whose funcs cannot touch a lock
is not followed.

The result of `sync.OnceFunc` is a holder of one func without a marker: its first
call runs the func, and later calls do nothing.

## Locks on asserted values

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

### Binding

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

### The comma-ok form, and what it costs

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

## Suggestions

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

## Reading a report

### Where a report lands

A function's implicit return is reported at its closing brace, so an annotation
on that line applies to it, and to anything else reported on that line, such as
the call in `}()`. The `continue` paths of a range-over-func loop body are
reported at the body's closing brace.

### Diagnostics with no source position

`-checklocks.wrappers` (default true) reports diagnostics that have no source
position. A method value (`f := t.M`) called directly, with `f()` or `defer f()`,
acts as the direct call `t.M()` when its receiver reads no memory, or when it is a
release made next to the acquire of the same lock with no store to what the receiver
reads, or, for a method value that is not a release called with `f()`, when nothing
between the method value and its call can write memory. A release made between an
error-returning lock and the test of its error keeps the wrapper's report. A func
variable that holds a method value or a literal acts as that value where it is called,
when the method value would act as the direct call there; deferred, it does so when
every path assigns it a method value and the defer is not in a loop. Otherwise
the call is checked through the bound-method wrapper, and the diagnostics are about
the call inside it: a lock-op method value other than one a declared function only
returns, a method value of an annotated non-lock method (escaping or called locally),
except one of a `+checklocksfresh` method, which is reported at its calls or, used any
other way, at the selector; a lock-op method value whose method has a precondition; and
the recover block of a `+checklocksreturnsfresh` function with a `defer`.
An ignore on the enclosing function suppresses the wrapper ones, and
`-checklocks.wrappers=false` drops them when the output must be clean.
gVisor excludes them by configuration.

### Locks lost in a loop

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
