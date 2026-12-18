# Operation allocation effects

`compiler.Blocks(Operation)` declares that an operation may block. It is the
only declarable control effect; `NoBlocking`, `NoThrow`, and `Terminates` are
derived from the call graph like `NoAllocation` and cannot be declared. See
[control and foreign effects](../design/EVT1-CONTROL-AND-FOREIGN-EFFECTS.md).

R7f2 adds `compiler.InvalidatesBorrows(Operation, resourceParameter)` to the existing operation-effect declarations. The parameter must be a reference; the fact travels in module artifacts and excludes conflicting lexical borrows at call sites. See [destructive resource effects](../design/EVT1-DESTRUCTIVE-RESOURCE-EFFECTS.md).

Status: EVT1 R6d local authority implemented

The initial effect vocabulary contains one conservative semantic fact:

```concept
extern "C"
byte* ConceptHostAllocate(usize size);

requires compiler.Allocates(ConceptHostAllocate);
```

`Allocates` means "may allocate". It is an authoritative safe
over-approximation, so an implementation may allocate on only some paths or no
path in a particular build. It is not a tooling attribute and has no runtime
representation.

`NoAllocation` remains derived. Source cannot declare it: a negative
declaration is rejected as `OPERATION_EFFECT_NEGATIVE_LIE`. The R6b proof
projection follows uniquely resolved local calls:

```text
known allocation effect -> Disproven
closed local allocation-free graph -> Proven
opaque operation without a summary -> Unknown
```

Proof nodes identify `DeclaredEffect` and `ExternalContractEffect`; call nodes
preserve the operation chain. Module artifacts carry operation summaries for
imported calls. Interface-operation effect compatibility remains a separate
reusable-module boundary.

R7k separately derives `HardwareRead` and `HardwareWrite` from explicit MMIO
operations and transitive calls. Their closed summaries travel in module
artifacts; an opaque call leaves the absence of hardware access Unknown.
Neither fact implies atomic synchronization or a CPU memory fence. See
[Hardware memory](HARDWARE-MEMORY.md).

The R7l progression derives the same hardware facts for AMD64 timestamp and
port I/O operations. `Pause` is a retained machine hint and does not assert
memory-barrier or hardware-read semantics. Typed machine declarations and
their wrappers derive `NoAllocation`; no source-negative effect declaration is
introduced.

R7l2 classifies `Cli`, `Sti`, and `Hlt` as `Privileged` machine operations.
This is a separate semantic fact from memory unsafety and from
`HardwareRead`/`HardwareWrite`. Architecture-specific fences carry a precise
`MachineOrdering` MIR property; the compiler retains them as ordered helper
calls. `Cpuid` and structured asm helpers remain `NoAllocation`.
