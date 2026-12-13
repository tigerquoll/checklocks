# Reference

Part of the [checklocks documentation](../README.md#documentation).

## Flags

Each analyzer's own flags are namespaced under its name:

| Flag | Default | What it does | Section |
| --- | --- | --- | --- |
| `-checklocks.inferred` | true | suggest annotations for fields observed to be accessed under a lock most of the time | [Suggestions](checklocks.md#suggestions) |
| `-checklocks.atomic` | true | report atomic operations on fields not annotated `+checkatomic` | [Atomic access](checklocks.md#atomic-access) |
| `-checklocks.wrappers` | true | report diagnostics that have no source position | [Diagnostics with no source position](checklocks.md#diagnostics-with-no-source-position) |
| `-checklocks.synthexcludes` | true | derive the caller exclusion of a method that takes its own receiver's lock | [Derived exclusions](derived-exclusions.md#derived-exclusions) |
| `-lockstringer.methods` | empty | comma separated additional method names to treat as lazily evaluated | [lockstringer](lockstringer.md#lockstringer) |
| `-lockorder.hierarchy` | **false** | also check the direction of nesting within a hierarchical class; a `+lockhierarchical` class is exempt from the same-class rule only with it on, and a type of one with no parent edge is warned | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `-lockorder.hierarchyinfer` | false | with `-lockorder.hierarchy`, treat a field of the type's own type as the parent edge when none is annotated | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `-lockorder.group` | false | report the call sites of one ordering defect as one diagnostic, with the other sites as related positions | [Grouped reports](reports.md#grouped-reports) |
| `-lockblocking.group` | false | the same for `lockblocking` | [Grouped reports](reports.md#grouped-reports) |
| `-lockgap.enable` | **false** | turn `lockgap` on; it is registered but reports nothing without this flag | [lockgap](lockgap.md#lockgap) |

> **Flag names changed when the second analyzer was added.** The binary runs
> several analyzers now, so `go vet` requires each flag to name its analyzer:
> `-inferred=false` is now `-checklocks.inferred=false`, and likewise for
> `-atomic` and `-wrappers`. The old spellings are rejected outright rather than
> ignored, so a stale command line fails loudly rather than silently analyzing
> with different settings.

## Annotation index

| Annotation | Goes on | What it does | Section |
| --- | --- | --- | --- |
| `+checklocks:` | field, package-level variable, function, type | the lock that guards a field or must be held by a function; on a type, guards every field | [Guarded fields and globals](checklocks.md#guarded-fields-and-globals), [Function annotations](checklocks.md#function-annotations), [Guarding a whole structure](checklocks.md#guarding-a-whole-structure) |
| `+checklocksread:` | function | at least a read lock must be held; rejected on fields | [Function annotations](checklocks.md#function-annotations) |
| `+checklocksacquire:`, `+checklocksacquireread:` | function | the lock is not held on entry and is held on exit | [Function annotations](checklocks.md#function-annotations) |
| `+checklocksrelease:`, `+checklocksreleaseread:` | function | the lock is held on entry and released on exit | [Function annotations](checklocks.md#function-annotations) |
| `+checklocksexclude:`, `+checklocksexcludewrite:` | function | the lock must not be held (exclusively) on entry | [Function annotations](checklocks.md#function-annotations) |
| `+checklocksignore` | field, function, line | drop the findings; see the section for what it covers | [Ignoring and forcing](reports.md#ignoring-and-forcing) |
| `+checklocksforce` | line, function line | force the assertion to become true | [Ignoring and forcing](reports.md#ignoring-and-forcing) |
| `+checklocksfail` | line | the line must be reported (test corpus) | [Annotation syntax](../README.md#annotation-syntax) |
| `+checklocksalias:` | type | two locks of a type are the same lock | [Type alias annotations](checklocks.md#type-alias-annotations) |
| `+checklockslocktype` | type | the type is a lock | [Lock types and aliases](checklocks.md#lock-types-and-aliases) |
| `+checkatomic` | field | accesses must be atomic | [Atomic access](checklocks.md#atomic-access) |
| `+checklocksguardedby:` | type | the structure's guard, stated as a rule | [Guarding a whole structure](checklocks.md#guarding-a-whole-structure) |
| `+checklocksunguarded` | field | exempt from the structure's guard | [Guarding a whole structure](checklocks.md#guarding-a-whole-structure) |
| `+checklocksreturnsfresh` | function | the result is unpublished | [Objects under construction](construction.md#objects-under-construction) |
| `+checklocksfresh:` | function | a parameter must arrive unpublished | [Objects under construction](construction.md#objects-under-construction) |
| `+lockclass:` | type | the lock class of the type's locks | [lockorder](lockorder.md#lockorder) |
| `+lockorder:` | package doc comment | `A < B`: `A` is acquired before `B` | [lockorder](lockorder.md#lockorder) |
| `+lockhierarchical:` | package doc comment | instances of the class nest, with `-lockorder.hierarchy` on | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `+lockorderwithheld:` | package doc comment | the same-class rule is known to be broken and not enforced yet | [lockorder](lockorder.md#lockorder) |
| `+lockhierarchyedge` | field | the parent link of a hierarchical class | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `+lockorderignore`, `+lockorderfail` | function or line | ignore, expected failure | [Ignoring and forcing](reports.md#ignoring-and-forcing) |
| `+blocking` | function | the function waits | [lockblocking](lockblocking.md#lockblocking) |
| `+lockblockingignore`, `+lockblockingfail` | function or line | ignore, expected failure | [lockblocking](lockblocking.md#lockblocking) |
| `+lockstringerignore`, `+lockstringerfail` | function or line | ignore, expected failure | [lockstringer](lockstringer.md#lockstringer) |
| `+lockgapignore`, `+lockgapfail` | function or line | ignore, expected failure | [lockgap](lockgap.md#lockgap) |

## Messages

The messages this document quotes, by analyzer:

| Analyzer | Message | Section |
| --- | --- | --- |
| `checklocks` | `checklocks gave up on this function: more than 40000 block walks` | [When checklocks gives up](limits.md#when-checklocks-gives-up) |
| `checklocks` | `checklocks gave up on this function: more than 64 lock states reach one block in a loop` | [When checklocks gives up](limits.md#when-checklocks-gives-up) |
| `checklocks` | `... (locks: ...; lost track in an earlier pass of the loop containing line N: <lock>)` | [Locks lost in a loop](checklocks.md#locks-lost-in-a-loop) |
| `checklocks` | `... (locks: ...; lost track of other locks in an earlier pass of the loop containing line N)` | [Locks lost in a loop](checklocks.md#locks-lost-in-a-loop) |
| any | `missing expected failure` | [Development](development.md#development) |
| `checklocks` | `unexpected call to atomic function on field T.f, which has no annotation: mark it '+checkatomic' if every access is atomic, otherwise '+checklocksignore'` | [Atomic access](checklocks.md#atomic-access) |
| `checklocks` | `range loop body ends an iteration without <lock> held` | [Range-over-func bodies](checklocks.md#range-over-func-bodies) |
| `checklocks` | `return with unexpected locks held` | [Range-over-func bodies](checklocks.md#range-over-func-bodies) |
| `checklocks` | `annotation ts.mu does not have a match any parameter, return value or global` | [Function literals and closures](checklocks.md#function-literals-and-closures) |
| `checklocks` | `may require checklocks annotation for mu, used with lock held 95% of the time` | [Suggestions](checklocks.md#suggestions) |
| `lockorder` | `lockorder skipped this function: checklocks gave up on it (...)`; for a literal, `checklocks gave up on the function around it` | [When checklocks gives up](limits.md#when-checklocks-gives-up) |
| `lockorder` | `acquiring X (via f) while holding Y: the declared order has X before Y` | [lockorder](lockorder.md#lockorder) |
| `lockorder` | `acquiring X (via f) while holding X: two locks of one class must not nest`, followed by `(X is declared +lockhierarchical, which exempts it only under -lockorder.hierarchy)` when X is hierarchical | [lockorder](lockorder.md#lockorder) |
| `lockorder` | `X is declared +lockhierarchical but type T has no single parent edge field: -lockorder.hierarchy cannot check the direction of its nesting; mark its parent field +lockhierarchyedge` | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `lockorder`, `lockblocking` | `(*W).Lock is a lock method of class W with no +checklocksacquire annotation: lockorder and lockblocking do not see the lock it takes` | [Lock wrappers and forwarders](lockorder.md#lock-wrappers-and-forwarders) |
| `lockorder` | `lock order declarations contain a cycle through class "A" (declared in p, q)` | [Cycles in the declared order](lockorder.md#cycles-in-the-declared-order) |
| `lockorder` | `invalid lockorder annotation: want "A < B", got ...` | [lockorder](lockorder.md#lockorder) |
| `lockorder` | `class "A" cannot precede itself` | [lockorder](lockorder.md#lockorder) |
| `lockorder` | `invalid lockclass annotation: want a single class name ...` | [lockorder](lockorder.md#lockorder) |
| `lockorder` | `acquiring Application (via injectedTakesApp) while holding Queue: ...`, with `and reached from here` on the related positions | [Grouped reports](reports.md#grouped-reports) |
| `lockorder` | `a hierarchical class must be locked parent first` | [Hierarchical ordering](lockorder.md#hierarchical-ordering) |
| `lockblocking` | `lockblocking skipped this function: checklocks gave up on it (...)`; for a literal, `checklocks gave up on the function around it` | [When checklocks gives up](limits.md#when-checklocks-gives-up) |
| `lockgap` | `the mu lock is released here and taken again at L:C: what was read under the read lock may have changed ... stale` | [lockgap](lockgap.md#lockgap) |
| `lockgap` | `the X lock is released here and taken again at L:C: whatever the first critical section established has to be established again ...` | [lockgap](lockgap.md#lockgap) |
| `lockgap` | `(*T).f releases a lock its caller holds and takes it again at L:C: the caller's critical section is split ...` | [lockgap](lockgap.md#lockgap) |
| `lockgap` | `F releases a lock its caller holds and does not take it back: the caller's critical section ends here ...` | [lockgap](lockgap.md#lockgap) |
