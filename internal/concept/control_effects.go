package concept

import "fmt"

// Derived control effects: NoThrow, NoBlocking, and Terminates. Each is proven
// from the authoritative call graph the same way NoAllocation is, and none can
// be declared for a Concept operation. See
// docs/design/EVT1-CONTROL-AND-FOREIGN-EFFECTS.md.

const (
	evt1EffectNoThrow    = "NoThrow"
	evt1EffectNoBlocking = "NoBlocking"
	evt1EffectTerminates = "Terminates"
)

func evt1IsControlEffect(goal string) bool {
	return goal == evt1EffectNoThrow || goal == evt1EffectNoBlocking || goal == evt1EffectTerminates
}

func init() {
	for _, goal := range []string{evt1EffectNoThrow, evt1EffectNoBlocking, evt1EffectTerminates} {
		name := goal
		evt1SemanticAnalysisRegistry[name] = evt1SemanticAnalysis{SubjectArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return semanticFactResult{Outcome: FactUnknown, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: name + " requires an operation subject"}}
		}}
	}
}

// evt1DeclaredBlocks reports a Blocks effect declared on a Concept operation
// (`requires compiler.Blocks(Op);`) or on a foreign operation's contract.
func evt1DeclaredBlocks(env *semanticEnv, fn FunctionDecl) (bool, SemanticFactOrigin, Span) {
	if fn.ExternABI != "" {
		if contract, ok := env.foreignByOperation[fn.Name]; ok && contract.Blocks {
			return true, FactOriginDeclaredForeign, contract.Span
		}
	}
	keys := []string{evt1OperationEffectKey(fn.Name, evt1FunctionParamSignature(fn)) + "|Blocks", fn.Name + "|Blocks"}
	for _, key := range keys {
		if effect, ok := env.operationEffects[key]; ok {
			return true, FactOriginDeclaredEffect, effect.Span
		}
	}
	return false, "", Span{}
}

// evt1ControlLeaf decides an operation that the walk does not descend into.
// handled=false means the operation has a body to analyze.
func evt1ControlLeaf(env *semanticEnv, goal string, fn FunctionDecl) (outcome SemanticFactCertainty, detail string, origin SemanticFactOrigin, handled bool) {
	if goal != evt1EffectNoThrow {
		if blocks, declaredOrigin, _ := evt1DeclaredBlocks(env, fn); blocks {
			if goal == evt1EffectNoBlocking {
				return FactDisproven, "declared Blocks", declaredOrigin, true
			}
			return FactDisproven, "declared Blocks: a blocking operation may wait indefinitely", declaredOrigin, true
		}
	}
	if spec, machine, err := evt1MachineIntrinsic(fn); machine && err == nil {
		return FactProven, "compiler-known machine intrinsic " + spec.id, FactOriginCompilerAnalysis, true
	}
	if evt1KnownC11EffectFreePrimitive(fn) {
		return FactProven, "compiler-known C11 primitive", FactOriginCompilerAnalysis, true
	}
	if fn.ExternABI != "" {
		contract, ok := env.foreignByOperation[fn.Name]
		if !ok {
			return FactUnknown, "foreign operation has no semantic contract", FactOriginCompilerAnalysis, true
		}
		switch goal {
		case evt1EffectNoThrow:
			if contract.NoThrow {
				return FactProven, "declared NoThrow in " + contract.Name, FactOriginDeclaredForeign, true
			}
			return FactUnknown, contract.Name + " does not declare NoThrow", FactOriginDeclaredForeign, true
		default:
			// Blocks was handled above. A contract is responsible for
			// declaring Blocks when the operation can block.
			return FactProven, contract.Name + " declares no Blocks effect", FactOriginDeclaredForeign, true
		}
	}
	if fn.Body == nil {
		return FactUnknown, "operation has no body and no compiler-known " + goal + " summary", FactOriginCompilerAnalysis, true
	}
	return "", "", "", false
}

// evt1UnboundedLoops returns every while loop without bounded(N) in a body.
func evt1UnboundedLoops(block Block) []*WhileStmt {
	var loops []*WhileStmt
	evt1WalkBody(block, func(statement Statement) {
		if loop, ok := statement.(*WhileStmt); ok && loop.Bound == nil {
			loops = append(loops, loop)
		}
	}, nil)
	return loops
}

func evt1ProjectControlEffect(env *semanticEnv, graph *ProofGraph, root string, goal string, fn FunctionDecl, visiting map[string]bool) SemanticFactCertainty {
	if outcome, detail, origin, handled := evt1ControlLeaf(env, goal, fn); handled {
		kind, edge := ProofKnownFact, ProofDerivedFrom
		switch outcome {
		case FactDisproven:
			kind, edge = ProofContradiction, ProofConflictsWith
		case FactUnknown:
			kind, edge = ProofMissingFact, ProofBlockedBy
		}
		id := graph.addNode(kind, fn.Name+" "+goal, detail, outcome, origin, fn.Span)
		graph.addEdge(root, id, edge)
		return outcome
	}
	visitKey := evt1OperationEffectKey(fn.Name, evt1FunctionParamSignature(fn))
	if visiting[visitKey] {
		if goal == evt1EffectTerminates {
			id := graph.addNode(ProofContradiction, fn.Name+" recursion", "recursive call: termination of a call cycle is not established", FactDisproven, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(root, id, ProofConflictsWith)
			return FactDisproven
		}
		// NoThrow and NoBlocking are absence-of-effect facts: a back edge adds
		// nothing the walk from the cycle entry does not already visit.
		id := graph.addNode(ProofKnownFact, fn.Name+" recursive call", "back edge to an operation already being analyzed; its body is counted once", FactProven, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return FactProven
	}
	visiting[visitKey] = true
	defer delete(visiting, visitKey)
	fnNode := graph.addNode(ProofSubgoal, fn.Name, "local operation body", "", FactOriginCompilerAnalysis, fn.Span)
	graph.addEdge(root, fnNode, ProofRequires)
	outcome := FactProven
	join := func(child SemanticFactCertainty) {
		if child == FactDisproven {
			outcome = FactDisproven
		} else if child == FactUnknown && outcome == FactProven {
			outcome = FactUnknown
		}
	}
	if goal == evt1EffectTerminates {
		for _, loop := range evt1UnboundedLoops(*fn.Body) {
			id := graph.addNode(ProofContradiction, fmt.Sprintf("while at %d:%d", loop.Span.Line, loop.Span.Column), "loop has no bounded(N) clause", FactDisproven, FactOriginCompilerAnalysis, loop.Span)
			graph.addEdge(fnNode, id, ProofConflictsWith)
			outcome = FactDisproven
		}
	}
	for _, call := range evt1DirectCallTargets(*fn.Body) {
		if evt1AtomicIntrinsicName(call.Name) {
			id := graph.addNode(ProofKnownFact, call.Name+" "+goal, "compiler-known C11 atomic intrinsic", FactProven, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofDerivedFrom)
			continue
		}
		candidates := evt1CallCandidates(env, call)
		if len(candidates) == 0 && env.templates[call.Name].Name == "" && evt1InlineStorageInspectionName(call.Name) {
			id := graph.addNode(ProofKnownFact, call.Name+" "+goal, "compiler-defined storage inspection", FactProven, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofDerivedFrom)
			continue
		}
		if len(candidates) == 0 {
			id := graph.addNode(ProofMissingFact, call.Name, "call target is not uniquely available", FactUnknown, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofBlockedBy)
			join(FactUnknown)
			continue
		}
		for _, candidate := range candidates {
			join(evt1ProjectControlEffect(env, graph, fnNode, goal, candidate, visiting))
		}
	}
	for _, instance := range evt1DirectTemplateInstances(env, *fn.Body) {
		instantiated := instance.Function
		instantiated.Name = instance.GeneratedSymbol
		join(evt1ProjectControlEffect(env, graph, fnNode, goal, instantiated, visiting))
	}
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == fnNode {
			graph.Nodes[i].Outcome = outcome
		}
	}
	return outcome
}
