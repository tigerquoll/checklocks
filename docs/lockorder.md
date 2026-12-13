# lockorder

Part of the [checklocks documentation](../README.md#documentation).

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

*   `+lockhierarchical:Name`: instances legitimately nest, as in a tree; the
    exemption applies only with `-lockorder.hierarchy` on. See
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

## Lock wrappers and forwarders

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

## Cycles in the declared order

If the `+lockorder:` declarations a package sees, its own and those of its
imports, form a cycle, `lockorder` reports it in that package, naming the
packages that declared it, leaves the declarations on the cycle out of the
order, and checks everything else. An importer whose own declarations close a
larger cycle leaves out every declaration on that cycle, including the ones it
imports. The report has no source position, so an ignore cannot silence it; fix
the declarations. The message reads
`lock order declarations contain a cycle through class "A" (declared in p, q)`.

## Hierarchical ordering

A class marked `+lockhierarchical` is exempt from the rule that two locks of one
class must not nest, because instances of it nest legitimately: a tree walks
itself. The exemption applies only with `-lockorder.hierarchy` on; with it off,
nesting two locks of the class is reported, with the note that the declaration
exempts it only under that flag. What that exemption cannot express is the
*direction*. Both sides are the same class, so parent-then-child and
child-then-parent look identical to a class-level check, and only one of them
is safe.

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

`-lockorder.hierarchy` (default **false**) turns the check on, and with it the
exemption above.

### Scope

The check follows calls, in the same package and in another, and loops up the
parent edge, and it is off by default. A function carries a fact naming the
hierarchical acquisitions it makes on an instance tied to one of its parameters:
the parameter itself, or the parameter reached through the parent edge. A call
site holding an instance whose parent the callee locks is reported.

*   It compares *instances*, and an instance can only be tied to a parameter of
    the function or to an argument at the call. A lock taken on an instance
    reached any other way — a function result, a map or slice element, a value
    this walk cannot tie back — is not recognised and is not reported. Reaching
    a *sibling* by going up and back down is likewise not reported, since the
    acquisition is not the parent itself.
*   Only the value shapes a field read produces are followed: the load of a
    pointer field, a field of a struct value, conversions, and a loop up the
    chain, where a Phi counts as derived when any incoming value derives.
*   A call is followed only when its callee is a declared function or method.
    Generic instances, bound method values, method expressions, interface calls
    and closures are silent. A promoted method is followed as the declared
    method; its receiver is the embedded field read again at the call, so a lock
    it takes through its receiver does not match a held instance, while one it
    takes through another argument is checked as for any call.
*   A release made through another function, whether annotated, unannotated,
    ignored or a closure, is not seen by the check across calls, so a later call
    that locks the parent can be reported.
*   Mere same-class nesting is never reported here. That is the class-level
    rule, and for a hierarchical class it is deliberately exempt while this
    check runs.

Because the approximation accepts those escapes, it is opt-in rather than
something an existing user starts seeing without asking. Silence from it is
weak evidence; a report from it is strong evidence.

The parent edge must be annotated with `+lockhierarchyedge` on the field.
`-lockorder.hierarchyinfer` (default false) will instead take a single field of
the type's own type as the parent link when nothing is annotated, which is
convenient on a code base that has not annotated yet, but a self-typed field is
not necessarily a parent link. It is used together with `-lockorder.hierarchy`.

With `-lockorder.hierarchy` on, the struct types of a hierarchical class are
reported at their declarations when none of them in the package has a single
parent edge field (`Queue is declared +lockhierarchical but type Queue has no
single parent edge field: -lockorder.hierarchy cannot check the direction of its
nesting; mark its parent field +lockhierarchyedge`), because the direction of
its nesting cannot be checked.
The warning looks only at struct-literal type declarations in the package, so a
derived type or an alias is never warned, and it judges a class within one
package: a type without an edge is not warned when another type of its class in
the package has one.

## Annotations

*   `+lockclass:Name` on a type.
*   `+lockorder:A < B`, `+lockhierarchical:Name` and `+lockorderwithheld:Name`
    in a package doc comment.
*   `+lockhierarchyedge` on a field (with `-lockorder.hierarchy`).
*   `+lockorderignore`; see [Ignoring and forcing](reports.md#ignoring-and-forcing).
*   `+lockorderfail` for the corpus.
