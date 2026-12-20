# EVT1 control effects and foreign behavior facts

Status: first milestone IMPLEMENTED: `NoThrow`, `Blocks`/`NoBlocking`,
`Terminates`, and `Releases`, exercised by the TinyXML2 dogfood companion. The
remaining facts are specified here and deferred with the blocker named.

Existing compiler-owned facts describe type structure (`IsStruct`,
`CAbiLayout`, `FieldCount`), allocation (`Allocates`, `NoAllocation`), and
lifetime (`InvalidatesBorrows`, `Outlives`). Nothing describes control
behavior, foreign behavior beyond allocation, or concurrency. This document
adds those, using two existing patterns:

- **Derived call-graph facts** follow `NoAllocation`: proven from the
  authoritative call graph, never declared, refuted with a proof graph that
  names the offending callee or construct, and `Unknown` for recursion that the
  analysis cannot close or for an external operation without a summary.
- **Declared effects** follow `Allocates` and `InvalidatesBorrows`: written as
  `requires compiler.Effect(Operation, ...);` on a Concept operation, or inside a
  `foreign concept` for an `extern "C"` operation, with origin
  `DeclaredEffect` or `DeclaredForeign`. A declared fact is trusted, never
  upgraded to `CompilerProven`.

Negative facts are never declarable. `NoThrow` is the exception that proves the
rule: for foreign code there is no call graph to inspect, so the contract
author states it and the origin stays `DeclaredForeign`.

## Tier 1: control effects

### `Blocks` (declared) and `NoBlocking` (derived)

```concept
void WaitForFrame(ref Device device) { ... }
requires compiler.Blocks(WaitForFrame);

foreign concept ReadContract on ConceptRead
{
    requires compiler.Blocks(ConceptRead);
}

Assert.Concept<NoBlocking>(StepScheduled, "scheduler steps never block");
```

An operation blocks if it is declared `Blocks`. `NoBlocking(F)` is proven when
no operation reachable from `F` is declared `Blocks`, every foreign callee has a
contract (a foreign operation without one is `Unknown`, not assumed
non-blocking), and recursion is closed. Machine intrinsics, C11 atomics, and
compiler-defined storage inspection do not block. A spin lock is not declared
`Blocks`; spinning is a liveness question, not a blocking one.

Use: interrupt handlers, realtime loops, and anything that runs inside a
DragonGod scheduler step.

### `Terminates` (derived)

`Terminates(F)` is proven when every loop reachable from `F` is a counted range
(`for (i in a..b)`, `for (x in span)`) or carries `bounded(N)`, the call graph
is acyclic, and every foreign callee is declared `NoBlocking`-compatible (a
blocking callee may wait forever). A `while` without `bounded(N)` disproves it
and names the loop. Recursion disproves it (unlike `NoAllocation`, where
recursion is merely `Unknown`): a cycle is a termination obligation the
analysis cannot discharge.

`Terminates` is deliberately syntactic. It does not prove that a `while` with a
decreasing variable ends; the repair is to state the bound.

### `NoPanic` (derived) — deferred

Concept arithmetic is checked: `+ - * / %` lower through overflow-trapping
helpers, indexing through bounds guards, and ranges through direction checks.
A representative 568-line program emits 68 panic sites, of which only
assertions and `!` are explicit. A sound `NoPanic` therefore requires value-range
analysis over integer operations and index expressions, beyond the existing
counted-span bounds elimination. Without it the fact is disproven for almost
all real code and carries no signal.

Blocker: interval/range analysis over checked integer operations.

### `StackBound(N)` (derived) — deferred

Requires an acyclic call graph (shared with `Terminates`) and per-function
frame sizes. Frame sizes are chosen by the C11 compiler, not by Concept; the
EVT2 native backend owns frame planning (`AMD64.Frame`) and is the right
source once it lowers whole programs.

Blocker: frame-size facts from the native backend.

### `ReadsOnly` (derived) — deferred

`ReadsOnly(F)` holds when `F` and its callees perform no writes through `ref`
parameters, globals, or hardware (`HardwareWrite` already exists). It needs a
place-write summary per operation transported in module artifacts.

Blocker: per-operation write summaries.

## Tier 2: foreign behavior facts

### `NoThrow(Operation)`

```concept
foreign concept CreateDocumentContract on ConceptXmlCreate
{
    requires compiler.NoThrow(ConceptXmlCreate);
}

Assert.Concept<NoThrow>(LoadDocument, "no C++ exception can cross into Concept");
```

A C++ exception that unwinds through an `extern "C"` frame is undefined
behavior. Concept code never throws (panic terminates; it does not unwind), so
`NoThrow(F)` for a Concept operation reduces to: every reachable foreign callee
is declared `NoThrow`. A foreign callee without the declaration is `Unknown`.

Future: `concept check` can cross-check the declaration against `noexcept` in
the bridge header named by the native project manifest.

### `Releases(Operation, parameter)`

```concept
extern "C" void ConceptXmlDestroy(byte* document);

foreign concept DestroyDocumentContract on ConceptXmlDestroy
{
    requires compiler.Releases(ConceptXmlDestroy, document);
}
```

The named parameter must be a pointer or foreign handle. Passing a local
binding as that argument ends the binding: any later read, pass, or second
release of the same local is rejected with `FOREIGN_HANDLE_RELEASED`, naming
the release site. Reassignment re-initializes the binding. Releasing on one
branch and not the other leaves the binding unusable after the join, matching
the existing `MaybeMoved` rule.

This is a use-after-release and double-release check, not leak detection.
Pairing `Allocates` with `Releases` to synthesize an `owned` wrapper with an
automatic `Drop` is the next step and is deferred: it needs a generated
owner type per handle and Drop lowering for foreign handles.

### `Retains(Operation, parameter)` — deferred

States that the foreign side keeps the pointer after the call returns. Passing
storage with `Local` provenance to a retaining parameter would be rejected,
closing the "caller must keep the owner live" gap in the C export contract.

Blocker: Concept-to-foreign pointer passing is currently limited to opaque
handles and exported `ref` parameters; there is no provenance-carrying pointer
argument to check yet.

### `ThreadAffine(Operation)` / `Reentrant(Operation)` — deferred

Blocker: Concept has no thread identity model to check affinity against. The
facts can be recorded before enforcement, but recording an unenforced claim is
documentation, not a fact.

## Soundness fixes required by this work

Implementing these facts on the existing call-graph walker exposed defects in
facts that already shipped. They are fixed in the same milestone because the
new facts depend on the same machinery.

- **Call-graph coverage.** `evt1DirectCallTargets` (used by `NoAllocation`
  proofs and module effect summaries) skipped `for` loops, `match` statements,
  `try`/`except`, `assert`, machine reactions, `match`/`with` expressions, field
  receivers, and callable literals. A function calling a declared allocator
  inside a `for` loop or `match` arm was reported `NoAllocation`. One shared
  visitor, `evt1WalkBody`, now covers every statement and expression kind.
- **Loop-carried state.** `foreach` validated its body in a discarded scope, so
  moving an `owned` value inside a `for` loop left it initialized afterward,
  and neither `for` nor `while` checked the state the body hands to its next
  iteration. `move` of the same owner on every iteration compiled. Loop bodies
  are now validated again from the joined state when the first pass moved or
  released an outer binding, and `foreach` joins its body state back.
- **Recursion in summaries.** Module effect summaries returned `Unknown` for any
  recursive operation. They are now a monotone fixpoint over
  `NoAllocation < Unknown < Allocates`, so a cycle summarizes to its effect.
  Proof projection treats a back edge as neutral for absence facts
  (`NoAllocation`, `NoThrow`, `NoBlocking`) and as a refutation for
  `Terminates`.
- **`strlen`.** The exact C11 declaration `extern "C" usize strlen(string)` is a
  compiler-known primitive alongside the C11 math functions, so code that
  compares strings keeps its `NoAllocation` proofs now that its loops are
  visited.
- **Behavior-only contracts.** Results of a contracted foreign call were always
  treated as foreign storage regions. Region facts now apply only when the
  contract describes its result (`Allocates`, `ExternalStorage`,
  `HostAccessible`, `NonNull`); `NoThrow`, `Blocks`, and `Releases` leave the
  result an ordinary value.

### Next blocker: member calls

Member calls are still not call-graph targets. Methods of generic class
instances are validated in template context, where nested member calls
normalize to name-only free calls with no candidate in the function table.
Following them turns existing library proofs (`DragonGod` scheduler
`NoAllocation` facts) `Unknown` rather than precise. Resolving each member call
to its concrete instance method is the next step for every call-graph fact.

## Transport

The first milestone derives facts within a compilation (including imported
source modules) and records declared foreign facts on the contract. Imported
binary artifacts carry no summary for the new derived facts yet, so a call into
an artifact-only operation is `Unknown` for `NoThrow`, `NoBlocking`, and
`Terminates`. Adding them to `concept-module` effect summaries follows the
`NoAllocation` summary path.
