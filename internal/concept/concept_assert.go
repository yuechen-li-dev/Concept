package concept

import (
	"fmt"
	"sort"
	"strings"
)

type conceptAssertionSubject struct {
	description ProofSubjectDescription
	typeValue   Type
	binding     *evt1ValueBinding
	function    *FunctionDecl
	declaration *DeclarationSubject
	span        Span
}

// A named concept receives one of the semantic categories declared by its
// parameter. A declaration is never encoded as a synthetic Type.
type conceptSemanticArgument struct {
	typeValue   *Type
	declaration *DeclarationSubject
}

func conceptTypeArgument(t Type) conceptSemanticArgument {
	return conceptSemanticArgument{typeValue: &t}
}
func conceptDeclarationArgument(d DeclarationSubject) conceptSemanticArgument {
	return conceptSemanticArgument{declaration: &d}
}

func bindConceptSemanticArguments(decl ConceptDecl, arguments []conceptSemanticArgument) (map[string]Type, map[string]DeclarationSubject, bool) {
	parameters := evt1ConceptParameters(decl)
	if len(parameters) != len(arguments) {
		return nil, nil, false
	}
	types := map[string]Type{}
	declarations := map[string]DeclarationSubject{}
	for i, parameter := range parameters {
		switch parameter.Kind {
		case "type":
			if arguments[i].typeValue == nil {
				return nil, nil, false
			}
			types[parameter.Name] = *arguments[i].typeValue
		case "declaration":
			if arguments[i].declaration == nil {
				return nil, nil, false
			}
			declarations[parameter.Name] = *arguments[i].declaration
		default:
			return nil, nil, false
		}
	}
	return types, declarations, true
}

func conceptSemanticApplicationLabel(name string, arguments []conceptSemanticArgument) string {
	parts := make([]string, len(arguments))
	for i, argument := range arguments {
		if argument.declaration != nil {
			parts[i] = argument.declaration.Owner + "::" + argument.declaration.Name + "#" + argument.declaration.ID
		} else {
			parts[i] = argument.typeValue.String()
		}
	}
	return name + "<" + strings.Join(parts, ", ") + ">"
}

func evt1ValidateConceptAssertion(env *semanticEnv, scope *evt1Scope, call *CallExpr) (Type, error) {
	void, _ := evt1BuiltinType("void", call.Span)
	if len(call.Args) < 2 {
		return Type{}, evt1Diagnostic("CONCEPT_ASSERT_REASON_REQUIRED", "Assert.Concept requires semantic subject argument(s) followed by a mandatory reason string", call.Span)
	}
	reason, ok := call.Args[len(call.Args)-1].(*StringLiteral)
	if !ok {
		return Type{}, evt1Diagnostic("CONCEPT_ASSERT_REASON_REQUIRED", "Assert.Concept requires a string literal reason as its final argument", call.Args[len(call.Args)-1].exprSpan())
	}
	if strings.TrimSpace(reason.Value) == "" {
		return Type{}, evt1Diagnostic("CONCEPT_ASSERT_REASON_NONEMPTY", "Assert.Concept reason must not be empty or whitespace", reason.Span)
	}
	subjects := make([]conceptAssertionSubject, 0, len(call.Args)-1)
	for _, argument := range call.Args[:len(call.Args)-1] {
		name, ok := argument.(*NameExpr)
		if !ok {
			return Type{}, evt1Diagnostic("CONCEPT_ASSERT_SUBJECT_NOT_QUERYABLE", "Assert.Concept subjects must name an existing value, type, or operation; runtime expressions are not evaluated", argument.exprSpan())
		}
		subject, err := evt1ResolveConceptAssertionSubject(env, scope, name)
		if err != nil {
			return Type{}, err
		}
		subjects = append(subjects, subject)
	}
	graph, err := evt1BuildConceptAssertionGraph(env, call.ConceptGoal, call.ConceptParameters, subjects, reason.Value, call.Span)
	if err != nil {
		return Type{}, err
	}
	call.Intrinsic = "concept_assert"
	proof := MIRSemanticProof{ID: "assert-proof-" + digest([]byte(graph.Goal + "|" + fmt.Sprintf("%d:%d", call.Span.Line, call.Span.Column)))[:16], Concept: "Assert.Concept", Analysis: call.ConceptGoal, FactKind: evt1FactKind(call.ConceptGoal), Satisfied: graph.Outcome == FactProven, Outcome: string(graph.Outcome), Parameters: append([]int{}, call.ConceptParameters...), Origin: FactOriginCompilerAnalysis, SourceSpan: call.Span}
	for _, subject := range subjects {
		proof.Subjects = append(proof.Subjects, MIRSemanticSubject{Kind: subject.description.Kind, Name: subject.description.Name, Type: subject.description.Type})
	}
	if evt1IsSharedAccessAnalysis(call.ConceptGoal) {
		args := make([]Type, len(subjects))
		for i, subject := range subjects {
			args[i] = subject.typeValue
		}
		result := evt1CheckSharedAccessFact(env, evt1FactKind(call.ConceptGoal), args)
		proof.Origin = result.Origin
		proof.Evidence = &result.Evidence
	}
	for _, node := range graph.Nodes {
		if node.Verdict != nil {
			proof.Verdicts = append(proof.Verdicts, *node.Verdict)
		}
	}
	env.semanticProofs = append(env.semanticProofs, proof)
	env.proofGraphs = append(env.proofGraphs, graph)
	if graph.Outcome != FactProven {
		code := "CONCEPT_ASSERT_DISPROVEN"
		if graph.Outcome == FactUnknown {
			code = "CONCEPT_ASSERT_UNKNOWN"
		}
		message := fmt.Sprintf("%s %s: %s", strings.ToUpper(string(graph.Outcome)), graph.Goal, reason.Value)
		for _, node := range graph.Nodes {
			if node.Verdict != nil && node.Outcome != FactProven {
				message += "; " + evt1VerdictDiagnosticDetail(*node.Verdict)
			}
		}
		return Type{}, Diagnostic{Code: code, Message: message, Span: call.Span, Proof: &graph}
	}
	return void, nil
}

func evt1ResolveConceptAssertionSubject(env *semanticEnv, scope *evt1Scope, name *NameExpr) (conceptAssertionSubject, error) {
	if binding, ok := scope.lookup(name.Name); ok {
		copy := binding
		span := binding.declarationSpan
		if span.Line == 0 {
			span = name.Span
		}
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "value", Name: name.Name, Type: binding.t.String()}, typeValue: binding.t, binding: &copy, declaration: evt1FindDeclarationSubject(env, name.Name, LocalDeclaration, span), span: span}, nil
	}
	if candidates := env.functions[name.Name]; len(candidates) == 1 {
		fn := candidates[0]
		kind := FunctionDeclaration
		if fn.MethodOf != "" {
			kind = MethodDeclaration
		}
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "operation", Name: name.Name, Type: evt1FunctionSignature(fn)}, function: &fn, declaration: evt1FindDeclarationSubject(env, name.Name, kind, fn.Span), span: name.Span}, nil
	} else if len(candidates) > 1 {
		return conceptAssertionSubject{}, evt1Diagnostic("CONCEPT_ASSERT_SUBJECT_AMBIGUOUS", fmt.Sprintf("semantic operation subject %s is overloaded", name.Name), name.Span)
	}
	if decl, ok := env.structs[name.Name]; ok {
		t := Type{Name: decl.Name, Kind: TypeStruct, Span: name.Span}
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: name.Name, Type: name.Name}, typeValue: t, declaration: evt1FindDeclarationSubject(env, name.Name, TypeDeclaration, decl.Span), span: name.Span}, nil
	}
	if alias, ok := env.typeAliases[name.Name]; ok {
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: name.Name, Type: alias.String()}, typeValue: alias, span: name.Span}, nil
	}
	if decl, ok := env.enums[name.Name]; ok {
		t := Type{Name: decl.Name, Kind: TypeEnum, Span: name.Span}
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: name.Name, Type: name.Name}, typeValue: t, declaration: evt1FindDeclarationSubject(env, name.Name, TypeDeclaration, decl.Span), span: name.Span}, nil
	}
	if decl, ok := env.handles[name.Name]; ok {
		t := Type{Name: decl.Name, Kind: TypeHandle, Span: name.Span}
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: name.Name, Type: name.Name}, typeValue: t, declaration: evt1FindDeclarationSubject(env, name.Name, TypeDeclaration, decl.Span), span: name.Span}, nil
	}
	if builtin, ok := env.profile.builtinType(name.Name, name.Span); ok {
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: name.Name, Type: builtin.String()}, typeValue: builtin, span: name.Span}, nil
	}
	var found *DeclarationSubject
	for i := range env.declarationSubjects {
		candidate := &env.declarationSubjects[i]
		if candidate.Name != name.Name {
			continue
		}
		if found != nil {
			return conceptAssertionSubject{}, evt1Diagnostic("CONCEPT_ASSERT_SUBJECT_AMBIGUOUS", fmt.Sprintf("semantic declaration subject %s is ambiguous", name.Name), name.Span)
		}
		found = candidate
	}
	if found != nil {
		return conceptAssertionSubject{description: ProofSubjectDescription{Kind: string(found.Kind), Name: found.Name}, declaration: found, span: found.Site}, nil
	}
	return conceptAssertionSubject{}, evt1Diagnostic("CONCEPT_ASSERT_SUBJECT_UNKNOWN", fmt.Sprintf("unknown semantic subject %s", name.Name), name.Span)
}

func evt1FindDeclarationSubject(env *semanticEnv, name string, kind DeclarationKind, site Span) *DeclarationSubject {
	for i := range env.declarationSubjects {
		subject := &env.declarationSubjects[i]
		if subject.Name == name && subject.Kind == kind && subject.Site == site {
			return subject
		}
	}
	return nil
}

func evt1BuildConceptAssertionGraph(env *semanticEnv, goal string, parameters []int, subjects []conceptAssertionSubject, reason string, span Span) (ProofGraph, error) {
	goalLabel := evt1ProofGoalLabel(goal, parameters, subjects)
	graph := ProofGraph{Schema: ProofSchema, Source: env.sourcePath, Goal: goalLabel, Outcome: FactUnknown, Reason: reason, SourceSpan: span}
	for _, subject := range subjects {
		graph.Subjects = append(graph.Subjects, subject.description)
	}
	root := graph.addNode(ProofGoal, goalLabel, "compile-time semantic assertion", "", FactOriginCompilerAnalysis, span)
	if analysis, ok := evt1SemanticAnalysisRegistry[goal]; ok {
		if len(parameters) != analysis.ParameterArity {
			return ProofGraph{}, evt1Diagnostic("CONCEPT_ASSERT_PARAMETER_INVALID", fmt.Sprintf("%s requires %d analysis parameter(s)", goal, analysis.ParameterArity), span)
		}
		if analysis.ValidateParameters != nil {
			if err := analysis.ValidateParameters(parameters, span); err != nil {
				return ProofGraph{}, err
			}
		}
		wantSubjects := analysis.TypeArity
		if analysis.SubjectArity != 0 {
			wantSubjects = analysis.SubjectArity
		}
		if len(subjects) != wantSubjects {
			return ProofGraph{}, evt1Diagnostic("CONCEPT_ASSERT_ARITY_MISMATCH", fmt.Sprintf("%s requires %d semantic subject(s), got %d", goal, wantSubjects, len(subjects)), span)
		}
		graph.Outcome = evt1ProjectDirectAnalysis(env, &graph, root, goal, parameters, subjects)
	} else if decl, ok := env.concepts[goal]; ok {
		if len(parameters) != 0 || len(subjects) != len(evt1ConceptParameters(decl)) {
			return ProofGraph{}, evt1Diagnostic("CONCEPT_ASSERT_ARITY_MISMATCH", fmt.Sprintf("concept %s requires %d semantic subject(s) and no analysis parameters", goal, len(evt1ConceptParameters(decl))), span)
		}
		arguments := make([]conceptSemanticArgument, len(subjects))
		for i, subject := range subjects {
			parameter := evt1ConceptParameters(decl)[i]
			if parameter.Kind == "declaration" {
				if subject.declaration == nil {
					return ProofGraph{}, evt1Diagnostic("CONCEPT_ARGUMENT_CATEGORY_MISMATCH", fmt.Sprintf("%s expects a declaration subject for %s, got %s", goal, parameter.Name, subject.description.Kind), span)
				}
				arguments[i] = conceptDeclarationArgument(*subject.declaration)
			} else {
				if subject.description.Kind == "operation" || subject.typeValue.Name == "" {
					return ProofGraph{}, evt1Diagnostic("CONCEPT_ARGUMENT_CATEGORY_MISMATCH", fmt.Sprintf("%s expects a type for %s, got declaration", goal, parameter.Name), span)
				}
				arguments[i] = conceptTypeArgument(subject.typeValue)
			}
		}
		graph.Outcome = evt1ProjectNamedConceptApplication(env, &graph, root, goal, arguments, subjects[0].binding, nil, span)
	} else {
		return ProofGraph{}, evt1Diagnostic("CONCEPT_ASSERT_GOAL_UNKNOWN", fmt.Sprintf("unknown concept or compiler analysis %s", goal), span)
	}
	graph.Nodes[0].Outcome = graph.Outcome
	evt1DeriveProofRepairs(env, &graph, goal, subjects)
	graph.normalize()
	return graph, nil
}

func evt1ProofGoalLabel(goal string, parameters []int, subjects []conceptAssertionSubject) string {
	name := goal
	if len(parameters) > 0 {
		parts := make([]string, len(parameters))
		for i, parameter := range parameters {
			parts[i] = fmt.Sprint(parameter)
		}
		name += "<" + strings.Join(parts, ", ") + ">"
	}
	names := make([]string, len(subjects))
	for i, subject := range subjects {
		names[i] = subject.description.Name
	}
	return name + "(" + strings.Join(names, ", ") + ")"
}

func evt1ProjectDirectAnalysis(env *semanticEnv, graph *ProofGraph, root string, goal string, parameters []int, subjects []conceptAssertionSubject) SemanticFactCertainty {
	for _, subject := range subjects {
		id := graph.addNode(ProofSubject, fmt.Sprintf("%s : %s", subject.description.Name, subject.description.Type), "semantic identity resolved without runtime evaluation", FactProven, FactOriginCompilerAnalysis, subject.span)
		graph.addEdge(root, id, ProofDependsOn)
	}
	if goal == string(FactDisjoint) || goal == string(FactSameRegion) {
		return evt1ProjectRegionRelation(graph, root, goal, subjects)
	}
	if goal == string(FactOutlives) {
		return evt1ProjectOutlives(graph, root, subjects)
	}
	if goal == string(FactNoAllocation) && subjects[0].function != nil {
		return evt1ProjectNoAllocation(env, graph, root, *subjects[0].function, map[string]bool{})
	}
	if evt1IsControlEffect(goal) && subjects[0].function != nil {
		return evt1ProjectControlEffect(env, graph, root, goal, *subjects[0].function, map[string]bool{})
	}
	if goal == string(FactPrivileged) && subjects[0].function != nil {
		privileged, known := evt1FunctionPrivileged(env, *subjects[0].function, map[string]bool{})
		outcome := FactUnknown
		if known {
			outcome = FactDisproven
		}
		if privileged {
			outcome = FactProven
		}
		id := graph.addNode(ProofKnownFact, subjects[0].function.Name+" Privileged", "compiler-known machine operation classification", outcome, FactOriginCompilerAnalysis, subjects[0].span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return outcome
	}
	if (goal == string(FactHardwareRead) || goal == string(FactHardwareWrite)) && subjects[0].function != nil {
		read, write, known := evt1FunctionHardwareEffects(env, *subjects[0].function, map[string]bool{})
		outcome := FactUnknown
		if known {
			outcome = FactDisproven
		}
		if (goal == string(FactHardwareRead) && read) || (goal == string(FactHardwareWrite) && write) {
			outcome = FactProven
		}
		origin := FactOriginCompilerAnalysis
		if _, imported := env.importedHardwareEffects[evt1OperationEffectKey(subjects[0].function.Name, evt1FunctionParamSignature(*subjects[0].function))]; imported {
			origin = FactOriginModuleSummaryEffect
		}
		id := graph.addNode(ProofKnownFact, subjects[0].function.Name+" "+goal, "observable hardware operation summary", outcome, origin, subjects[0].span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return outcome
	}
	if (goal == string(FactLifetimeSafe) || goal == string(FactNonEscaping)) && subjects[0].binding != nil && subjects[0].typeValue.Kind == TypeCallable {
		return evt1ProjectCallableLifetime(env, graph, root, goal, subjects[0])
	}
	result := semanticFactResult{}
	if evt1IsSharedAccessAnalysis(goal) || evt1IsDirectTypeAnalysis(goal) {
		args := make([]Type, len(subjects))
		for i, subject := range subjects {
			args[i] = subject.typeValue
		}
		result = evt1SemanticAnalysisRegistry[goal].CheckTypes(env, args, parameters)
	} else {
		result = evt1TypeFact(env, evt1FactKind(goal), subjects[0].typeValue, parameters)
	}
	if subjects[0].binding != nil && !evt1IsSharedAccessAnalysis(goal) && !evt1IsDirectTypeAnalysis(goal) {
		result = evt1RefineValueFact(goal, parameters, *subjects[0].binding, result)
	}
	detail := result.Evidence.Detail
	if len(result.Evidence.Transport) != 0 {
		var steps []string
		for _, step := range result.Evidence.Transport {
			label := string(step.Transform)
			if step.Through != "" {
				label += " through " + step.Through
			}
			steps = append(steps, label)
		}
		detail = strings.TrimSpace(detail + "; Transported through: " + strings.Join(steps, " -> "))
	}
	if detail == "" && (goal == string(FactNoCopy) || goal == string(FactNoOwnershipTransfer)) && (evt1IsSpanType(subjects[0].typeValue) || evt1IsTensorType(subjects[0].typeValue)) {
		detail = "view construction preserves backing storage and ownership"
	}
	if goal == string(FactAligned) {
		prefix := fmt.Sprintf("known effective alignment = %d; required alignment = %d", result.Evidence.Alignment, parameters[0])
		if detail != "" {
			prefix += "; " + detail
		}
		detail = prefix
	}
	if goal == string(FactRank) {
		detail = fmt.Sprintf("known rank = %d; required rank = %d", result.Evidence.Rank, parameters[0])
	}
	kind := ProofKnownFact
	edge := ProofDerivedFrom
	if result.Outcome == FactUnknown {
		kind, edge = ProofMissingFact, ProofBlockedBy
		detail = "no compiler-known fact closes this requirement"
		for _, step := range result.Evidence.Transport {
			if step.Transform == FactTransformOpaqueBoundary {
				detail = "Fact lost at " + step.Through + ": " + step.Detail
			}
		}
	} else if result.Outcome == FactDisproven {
		kind, edge = ProofContradiction, ProofConflictsWith
	}
	factSpan := result.SourceSpan
	if factSpan.Line == 0 {
		factSpan = subjects[0].span
	}
	id := graph.addNode(kind, goal+" semantic fact", detail, result.Outcome, result.Origin, factSpan)
	graph.addEdge(root, id, edge)
	return result.Outcome
}

func evt1IsDirectTypeAnalysis(name string) bool {
	switch name {
	case "Floating", "BinaryFloat", "ScalarBits", "FloatExponentBits", "FloatMantissaBits", "ExactConversion", "SameDimension", "Dimensionless", "UnitScale":
		return true
	}
	return false
}

func evt1RefineValueFact(goal string, parameters []int, binding evt1ValueBinding, fallback semanticFactResult) semanticFactResult {
	if facts := binding.valueFacts; facts != nil {
		fallback.Origin = FactOriginTransportedValue
		if facts.Origin != "" {
			fallback.Origin = facts.Origin
		}
		fallback.Evidence = SemanticFactEvidence{RegionIDs: []string{facts.RegionOrigin}, Offset: facts.RelativeOffset.Value, Extent: facts.ByteExtent.Value, Alignment: facts.Alignment.Value, Rank: facts.Rank.Value, Shape: append([]StorageDimension{}, facts.Shape...), AddressSpace: facts.AddressSpace, ParentRegion: facts.ParentRegion, Provenance: string(facts.Provenance.Kind), Transport: append([]SemanticFactTransportStep{}, facts.Transport...), Authority: facts.Authority}
		switch SemanticFactKind(goal) {
		case FactAligned:
			fallback.Outcome = FactUnknown
			if len(parameters) == 1 && facts.Alignment.Known {
				fallback.Outcome = FactDisproven
				if facts.Alignment.Value%parameters[0] == 0 {
					fallback.Outcome = FactProven
				}
			}
		case FactRegionOrigin, FactRegionIdentity:
			fallback.Outcome = map[bool]SemanticFactCertainty{true: FactProven, false: FactUnknown}[facts.RegionOrigin != ""]
		case FactParentRegion:
			fallback.Outcome = map[bool]SemanticFactCertainty{true: FactProven, false: FactUnknown}[facts.ParentRegion != ""]
		case FactByteExtent:
			fallback.Outcome = map[bool]SemanticFactCertainty{true: FactProven, false: FactUnknown}[facts.ByteExtent.Known]
		case FactByteInterval:
			fallback.Outcome = map[bool]SemanticFactCertainty{true: FactProven, false: FactUnknown}[facts.RelativeOffset.Known && facts.ByteExtent.Known]
		case FactInitialized:
			fallback.Outcome = facts.Initialized
		case FactHostAccessible:
			fallback.Outcome = facts.HostAccessible
		case FactContiguous:
			fallback.Outcome = facts.Contiguous
		case FactBounded:
			fallback.Outcome = facts.Bounded
		case FactNoAllocation:
			fallback.Outcome = facts.NoAllocation
		case FactNoCopy:
			fallback.Outcome = facts.NoCopy
		case FactNoOwnershipTransfer:
			fallback.Outcome = facts.NoOwnershipTransfer
		}
	}
	if binding.tensorFacts != nil {
		facts := binding.tensorFacts
		switch SemanticFactKind(goal) {
		case FactFixedShape, FactRuntimeShape:
			for _, dimension := range facts.Shape {
				if len(dimension.Dependencies) != 0 {
					return fallback
				}
			}
			if facts.Rank > 0 && len(facts.Shape) == facts.Rank {
				fixed := true
				for _, dimension := range facts.Shape {
					fixed = fixed && !dimension.Runtime
				}
				fallback.Origin = FactOriginTensorBacking
				fallback.Evidence.Shape = append([]StorageDimension{}, facts.Shape...)
				fallback.Outcome = FactDisproven
				if (SemanticFactKind(goal) == FactFixedShape) == fixed {
					fallback.Outcome = FactProven
				}
			}
		case FactAligned:
			fallback.Evidence.Alignment, fallback.Origin = facts.Alignment, FactOriginTensorBacking
			fallback.Outcome = FactDisproven
			if len(parameters) == 1 && facts.Alignment > 0 && facts.Alignment%parameters[0] == 0 {
				fallback.Outcome = FactProven
			}
		case FactRank:
			fallback.Evidence.Rank, fallback.Origin = facts.Rank, FactOriginTensorBacking
			fallback.Outcome = FactDisproven
			if len(parameters) == 1 && facts.Rank == parameters[0] {
				fallback.Outcome = FactProven
			}
		case FactNoAllocation:
			if facts.NoAllocation {
				fallback.Outcome = FactProven
			}
		case FactNoCopy:
			if facts.NoCopy {
				fallback.Outcome = FactProven
			}
		case FactNoOwnershipTransfer:
			if facts.NoOwnershipTransfer {
				fallback.Outcome = FactProven
			}
		}
	}
	if binding.spanFacts != nil && SemanticFactKind(goal) == FactAligned {
		fallback.Evidence.Alignment, fallback.Origin = binding.spanFacts.Alignment, FactOriginSpan
		fallback.Outcome = FactDisproven
		if len(parameters) == 1 && binding.spanFacts.Alignment > 0 && binding.spanFacts.Alignment%parameters[0] == 0 {
			fallback.Outcome = FactProven
		}
	}
	return fallback
}

func evt1ProjectCallableLifetime(env *semanticEnv, graph *ProofGraph, root, goal string, subject conceptAssertionSubject) SemanticFactCertainty {
	outcome := FactProven
	callable, _ := subject.binding.source.(*CallableExpr)
	if callable == nil {
		outcome = SemanticFactCertainty(subject.typeValue.CallableProvenance)
		if outcome != FactProven && outcome != FactDisproven && outcome != FactUnknown {
			if subject.typeValue.CallableProvenance == string(evt1ProvenanceLocal) {
				outcome = FactDisproven
			} else if subject.typeValue.CallableProvenance == string(evt1ProvenanceUnknown) {
				outcome = FactUnknown
			} else {
				outcome = FactProven
			}
		}
		id := graph.addNode(ProofKnownFact, "callable environment provenance", subject.typeValue.CallableProvenance, outcome, FactOriginControlFlow, subject.span)
		graph.addEdge(root, id, ProofRequires)
		return outcome
	}
	for _, capture := range callable.Captures {
		captureOutcome := FactProven
		if strings.HasPrefix(capture.Provenance, string(evt1ProvenanceLocal)) && evt1CaptureCarriesProvenance(env, capture) {
			captureOutcome = FactDisproven
			outcome = FactDisproven
		} else if strings.HasPrefix(capture.Provenance, string(evt1ProvenanceUnknown)) {
			captureOutcome = FactUnknown
			if outcome != FactDisproven {
				outcome = FactUnknown
			}
		}
		kind := ProofKnownFact
		edge := ProofRequires
		if captureOutcome == FactDisproven {
			kind, edge = ProofContradiction, ProofConflictsWith
		}
		if captureOutcome == FactUnknown {
			kind, edge = ProofMissingFact, ProofBlockedBy
		}
		detail := fmt.Sprintf("capture kind=%s, provenance=%s", capture.Kind, capture.Provenance)
		if evt1IsSpanType(capture.Type) || evt1IsTensorType(capture.Type) {
			detail += "; view preserves its backing-storage lifetime dependency"
		}
		id := graph.addNode(kind, "capture `"+capture.Name+"`", detail, captureOutcome, FactOriginControlFlow, capture.Span)
		graph.addEdge(root, id, edge)
	}
	if len(callable.Captures) == 0 {
		id := graph.addNode(ProofKnownFact, "empty callable environment", "static provenance", FactProven, FactOriginControlFlow, callable.Span)
		graph.addEdge(root, id, ProofDerivedFrom)
	}
	return outcome
}

func evt1ProjectRegionRelation(graph *ProofGraph, root, goal string, subjects []conceptAssertionSubject) SemanticFactCertainty {
	region := func(subject conceptAssertionSubject) (*evt1SpanFacts, string) {
		if subject.binding == nil {
			return nil, ""
		}
		// The transported value record is authoritative when present. Legacy
		// subsystem records remain a compatibility bridge for subjects that have
		// not entered the unified transport path.
		if subject.binding.valueFacts != nil && !evt1IsSpanType(subject.binding.t) && !evt1IsTensorType(subject.binding.t) {
			facts := evt1SemanticFactsAsSpan(subject.binding.valueFacts)
			if facts == nil {
				return nil, subject.binding.valueFacts.RegionOrigin
			}
			return facts, facts.RegionID
		}
		if subject.binding.spanFacts != nil {
			return subject.binding.spanFacts, subject.binding.spanFacts.RegionID
		}
		if subject.binding.regionFacts != nil {
			return subject.binding.regionFacts, subject.binding.regionFacts.RegionID
		}
		if subject.binding.tensorFacts != nil {
			f := subject.binding.tensorFacts
			return &evt1SpanFacts{RegionID: f.RegionID, BaseOffsetExpression: f.BaseOffset, Alignment: f.Alignment}, f.RegionID
		}
		if subject.binding.valueFacts != nil {
			facts := evt1SemanticFactsAsSpan(subject.binding.valueFacts)
			if facts == nil {
				return nil, subject.binding.valueFacts.RegionOrigin
			}
			return facts, facts.RegionID
		}
		return nil, ""
	}
	aFacts, a := region(subjects[0])
	bFacts, b := region(subjects[1])
	known := graph.addNode(ProofKnownFact, "region identities", fmt.Sprintf("%s=%s; %s=%s", subjects[0].description.Name, emptyAsUnknown(a), subjects[1].description.Name, emptyAsUnknown(b)), FactProven, FactOriginCompilerAnalysis, graph.SourceSpan)
	graph.addEdge(root, known, ProofDependsOn)
	outcome, detail := FactUnknown, "no distinct declared region identity or statically known non-overlapping intervals"
	for _, subject := range subjects {
		if subject.binding == nil || subject.binding.valueFacts == nil {
			continue
		}
		for _, step := range subject.binding.valueFacts.Transport {
			if step.Transform == FactTransformOpaqueBoundary {
				detail = "Fact lost at call to " + step.Through + ": operation has no region-origin/result summary"
			}
		}
	}
	if goal == string(FactSameRegion) {
		if a != "" && a == b {
			outcome, detail = FactProven, "both subjects preserve one stable region identity"
		} else if a != "" && b != "" {
			outcome, detail = FactDisproven, "subjects have distinct stable region identities"
		}
	} else if a != "" && b != "" && a != b && (strings.HasPrefix(a, "inline:") || strings.HasPrefix(a, "storage:") || strings.Contains(a, ".")) && (strings.HasPrefix(b, "inline:") || strings.HasPrefix(b, "storage:") || strings.Contains(b, ".")) {
		outcome, detail = FactProven, "distinct compiler-known storage regions"
	} else if a == b && a != "" && aFacts != nil && bFacts != nil {
		if aFacts.LengthStatic && bFacts.LengthStatic && aFacts.BaseOffsetExpression != "runtime" && bFacts.BaseOffsetExpression != "runtime" {
			aStart, bStart := aFacts.BackingByteOffset, bFacts.BackingByteOffset
			aEnd, bEnd := aStart+aFacts.StaticLength, bStart+bFacts.StaticLength
			if aEnd <= bStart || bEnd <= aStart {
				outcome, detail = FactProven, fmt.Sprintf("same origin with non-overlapping half-open intervals [%d,%d) and [%d,%d)", aStart, aEnd, bStart, bEnd)
			} else if !evt1IsSpanType(subjects[0].typeValue) && !evt1IsTensorType(subjects[0].typeValue) && !evt1IsSpanType(subjects[1].typeValue) && !evt1IsTensorType(subjects[1].typeValue) {
				outcome, detail = FactDisproven, fmt.Sprintf("same origin with overlapping half-open intervals [%d,%d) and [%d,%d)", aStart, aEnd, bStart, bEnd)
			} else {
				detail = "same backing region is known, but no statically non-overlapping intervals are available"
			}
		} else {
			// Runtime or missing interval evidence cannot prove overlap or separation.
			detail = "same backing region is known, but no statically known intervals are available"
		}
	}
	kind, edge := ProofMissingFact, ProofBlockedBy
	if outcome == FactProven {
		kind, edge = ProofDerivedFact, ProofDerivedFrom
	}
	if outcome == FactDisproven {
		kind, edge = ProofContradiction, ProofConflictsWith
	}
	id := graph.addNode(kind, goal+" relation", detail, outcome, FactOriginCompilerAnalysis, graph.SourceSpan)
	graph.addEdge(root, id, edge)
	return outcome
}

func evt1ProjectOutlives(graph *ProofGraph, root string, subjects []conceptAssertionSubject) SemanticFactCertainty {
	if subjects[0].binding == nil || subjects[1].binding == nil {
		id := graph.addNode(ProofMissingFact, "lifetime provenance", "Outlives requires two value subjects with compiler-known provenance", FactUnknown, FactOriginCompilerAnalysis, graph.SourceSpan)
		graph.addEdge(root, id, ProofBlockedBy)
		return FactUnknown
	}
	a, b := subjects[0].binding.provenance, subjects[1].binding.provenance
	outcome := FactProven
	if a.Kind == evt1ProvenanceUnknown || b.Kind == evt1ProvenanceUnknown {
		outcome = FactUnknown
	} else if evt1LifetimeShorterThan(a, b) {
		outcome = FactDisproven
	}
	kind, edge := ProofDerivedFact, ProofDerivedFrom
	if outcome == FactUnknown {
		kind, edge = ProofMissingFact, ProofBlockedBy
	}
	if outcome == FactDisproven {
		kind, edge = ProofContradiction, ProofConflictsWith
	}
	id := graph.addNode(kind, "provenance ordering", fmt.Sprintf("%s(%d) -> %s(%d)", a.Kind, a.Depth, b.Kind, b.Depth), outcome, FactOriginControlFlow, graph.SourceSpan)
	graph.addEdge(root, id, edge)
	return outcome
}

func evt1ProjectNoAllocation(env *semanticEnv, graph *ProofGraph, root string, fn FunctionDecl, visiting map[string]bool) SemanticFactCertainty {
	if spec, machine, err := evt1MachineIntrinsic(fn); machine && err == nil {
		id := graph.addNode(ProofKnownFact, spec.id+" NoAllocation", "compiler-known machine intrinsic", FactProven, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return FactProven
	}
	if evt1KnownC11EffectFreePrimitive(fn) {
		id := graph.addNode(ProofKnownFact, fn.Name+" NoAllocation", "compiler-known C11 primitive", FactProven, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return FactProven
	}
	if effect, ok := evt1OperationEffectForFunction(env, fn); ok {
		if effect.Effect == "NoAllocation" {
			id := graph.addNode(ProofKnownFact, fn.Name+" NoAllocation", "authoritative imported operation summary", FactProven, FactOriginModuleSummaryEffect, effect.Span)
			graph.addEdge(root, id, ProofDerivedFrom)
			return FactProven
		}
		if effect.Effect == "Unknown" {
			id := graph.addNode(ProofMissingFact, fn.Name, "imported operation summary is unknown", FactUnknown, FactOriginModuleSummaryEffect, effect.Span)
			graph.addEdge(root, id, ProofBlockedBy)
			return FactUnknown
		}
		origin := FactOriginDeclaredEffect
		if effect.Origin == string(FactOriginModuleSummaryEffect) {
			origin = FactOriginModuleSummaryEffect
		} else if effect.Origin == string(FactOriginDeclaredForeign) {
			origin = FactOriginDeclaredForeign
		} else if fn.ExternABI != "" {
			origin = FactOriginExternalContractEffect
		}
		id := graph.addNode(ProofContradiction, fn.Name+" Allocates", "authoritative may-allocate operation contract", FactDisproven, origin, effect.Span)
		graph.addEdge(root, id, ProofConflictsWith)
		return FactDisproven
	}
	visitKey := evt1OperationEffectKey(fn.Name, evt1FunctionParamSignature(fn))
	if visiting[visitKey] {
		// Allocation is a may-effect: a call back into an operation already on
		// the current path adds no construct that the walk from that operation
		// does not already visit, so the back edge is neutral for this root.
		// Module summaries cache per operation and keep recursion Unknown.
		id := graph.addNode(ProofKnownFact, fn.Name+" recursive call", "back edge to an operation already being analyzed; its body is counted once", FactProven, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(root, id, ProofDerivedFrom)
		return FactProven
	}
	if fn.Body == nil {
		id := graph.addNode(ProofMissingFact, fn.Name, "external operation has no compiler-known allocation summary", FactUnknown, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(root, id, ProofBlockedBy)
		return FactUnknown
	}
	visiting[visitKey] = true
	defer delete(visiting, visitKey)
	calls := evt1DirectCallTargets(*fn.Body)
	outcome := FactProven
	fnNode := graph.addNode(ProofSubgoal, fn.Name, "local operation body", "", FactOriginCompilerAnalysis, fn.Span)
	graph.addEdge(root, fnNode, ProofRequires)
	for _, call := range calls {
		name := call.Name
		if evt1AtomicIntrinsicName(name) {
			id := graph.addNode(ProofKnownFact, name+" NoAllocation", "compiler-known C11 atomic intrinsic", FactProven, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofDerivedFrom)
			continue
		}
		candidates := evt1CallCandidates(env, call)
		// These compiler-defined operations only inspect inline metadata or
		// return an existing storage view; none obtains storage.
		if len(candidates) == 0 && env.templates[name].Name == "" && evt1InlineStorageInspectionName(name) {
			id := graph.addNode(ProofKnownFact, name+" NoAllocation", "compiler-defined storage inspection", FactProven, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofDerivedFrom)
			continue
		}
		if len(candidates) == 0 {
			id := graph.addNode(ProofMissingFact, name, "call target or allocation summary is not uniquely available", FactUnknown, FactOriginCompilerAnalysis, fn.Span)
			graph.addEdge(fnNode, id, ProofBlockedBy)
			outcome = FactUnknown
			continue
		}
		for _, candidate := range candidates {
			child := evt1ProjectNoAllocation(env, graph, fnNode, candidate, visiting)
			if child == FactDisproven {
				outcome = FactDisproven
			} else if child == FactUnknown && outcome == FactProven {
				outcome = FactUnknown
			}
		}
	}
	templateInstances := evt1DirectTemplateInstances(env, *fn.Body)
	for _, instance := range templateInstances {
		if effect, ok := env.operationEffects[evt1OperationEffectKey(instance.TemplateName, "template")]; ok && effect.Effect == "Allocates" {
			origin := FactOriginDeclaredEffect
			if effect.Origin == string(FactOriginModuleSummaryEffect) {
				origin = FactOriginModuleSummaryEffect
			}
			id := graph.addNode(ProofContradiction, instance.TemplateName+" Allocates", "authoritative generic operation contract", FactDisproven, origin, effect.Span)
			graph.addEdge(fnNode, id, ProofConflictsWith)
			outcome = FactDisproven
			continue
		}
		instantiated := instance.Function
		instantiated.Name = instance.GeneratedSymbol
		child := evt1ProjectNoAllocation(env, graph, fnNode, instantiated, visiting)
		if child != FactProven {
			outcome = child
		}
	}
	asmStatements := evt1DirectAsmStatements(*fn.Body)
	for _, asm := range asmStatements {
		id := graph.addNode(ProofKnownFact, "asm "+asm.Architecture+" NoAllocation", "compiler-generated local instruction helper has no allocation path", FactProven, FactOriginCompilerAnalysis, asm.Span)
		graph.addEdge(fnNode, id, ProofDerivedFrom)
	}
	if len(calls) == 0 && len(templateInstances) == 0 && len(asmStatements) == 0 {
		id := graph.addNode(ProofKnownFact, "no allocating operation", "EVT1 body contains no allocation-capable construct", FactProven, FactOriginCompilerAnalysis, fn.Span)
		graph.addEdge(fnNode, id, ProofDerivedFrom)
	}
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == fnNode {
			graph.Nodes[i].Outcome = outcome
		}
	}
	return outcome
}

func evt1InlineStorageInspectionName(name string) bool {
	return name == "Len" || name == "Value" || name == "OptionValue"
}

func evt1DirectAsmStatements(block Block) []*AsmStmt {
	var result []*AsmStmt
	evt1WalkBody(block, func(statement Statement) {
		if asm, ok := statement.(*AsmStmt); ok {
			result = append(result, asm)
		}
	}, nil)
	return result
}

// evt1WalkBody visits every statement and expression reachable in a body,
// including loop, match, try, machine-reaction and callable-literal bodies.
// Effect analyses (NoAllocation, NoThrow, NoBlocking, Terminates) and module
// effect summaries depend on it being complete: a construct it skips is a
// call the analyses silently treat as absent.
func evt1WalkBody(block Block, onStatement func(Statement), onExpr func(Expr)) {
	var visitExpr func(Expr)
	var visitBlock func(Block)
	visitCandidates := func(candidates []ScoredCandidate) {
		for _, candidate := range candidates {
			visitExpr(candidate.Guard)
			visitExpr(candidate.Score)
		}
	}
	visitExpr = func(expr Expr) {
		if expr == nil {
			return
		}
		if onExpr != nil {
			onExpr(expr)
		}
		switch e := expr.(type) {
		case *CastExpr:
			visitExpr(e.Value)
		case *InterpretExpr:
			visitExpr(e.Value)
		case *CallExpr:
			visitExpr(e.Receiver)
			for _, arg := range e.Args {
				visitExpr(arg)
			}
		case *StructConstructExpr:
			for _, arg := range e.Args {
				visitExpr(arg)
			}
		case *ConstructExpr:
			for _, arg := range e.Args {
				visitExpr(arg)
			}
		case *ArrayLiteralExpr:
			for _, element := range e.Elements {
				visitExpr(element)
			}
		case *IfExpr:
			visitExpr(e.Condition)
			visitExpr(e.Then)
			visitExpr(e.Else)
		case *MatchExpr:
			visitExpr(e.Subject)
			for _, arm := range e.Arms {
				visitExpr(arm.Value)
			}
		case *WithExpr:
			visitExpr(e.Base)
			for _, update := range e.Updates {
				visitExpr(update.Value)
			}
		case *FieldExpr:
			visitExpr(e.Receiver)
		case *TemplateCallExpr:
			for _, arg := range e.Args {
				visitExpr(arg)
			}
		case *BinaryExpr:
			visitExpr(e.Left)
			visitExpr(e.Right)
		case *UnaryExpr:
			visitExpr(e.Value)
		case *FailureExpr:
			visitExpr(e.Value)
			visitExpr(e.Else)
		case *MoveExpr:
			visitExpr(e.Value)
		case *RefExpr:
			visitExpr(e.Value)
		case *ParenExpr:
			visitExpr(e.Value)
		case *AwaitExpr:
			visitExpr(e.Value)
		case *InferExpr:
			visitCandidates(e.Candidates)
		case *DecideExpr:
			visitCandidates(e.Candidates)
		case *CallableExpr:
			for _, capture := range e.Captures {
				visitExpr(capture.Source)
			}
			visitBlock(e.Body)
		case *IndexExpr:
			visitExpr(e.Base)
			for _, index := range e.Indices {
				visitExpr(index)
			}
		}
	}
	visitBlock = func(current Block) {
		for _, statement := range current.Statements {
			if onStatement != nil {
				onStatement(statement)
			}
			switch s := statement.(type) {
			case *ExprStmt:
				visitExpr(s.Value)
			case *VarDecl:
				visitExpr(s.Value)
			case *AssignStmt:
				visitExpr(s.Target)
				visitExpr(s.Value)
			case *ReturnStmt:
				visitExpr(s.Value)
			case *AssertStmt:
				visitExpr(s.Condition)
				visitExpr(s.Reason)
			case *IfStmt:
				visitExpr(s.Condition)
				visitBlock(s.Then)
				if s.Else != nil {
					visitBlock(*s.Else)
				}
			case *WhileStmt:
				visitExpr(s.Condition)
				visitBlock(s.Body)
				if s.Else != nil {
					visitBlock(*s.Else)
				}
			case *ForeachStmt:
				visitExpr(s.Source)
				visitBlock(s.Body)
			case *MatchStmt:
				visitExpr(s.Subject)
				for _, arm := range s.Arms {
					visitBlock(arm.Block)
				}
			case *TryStmt:
				visitBlock(s.Body)
				for _, arm := range s.Except {
					visitBlock(arm.Body)
				}
			case *TransitionMatchStmt:
				visitExpr(s.Subject)
				for _, arm := range s.Arms {
					visitExpr(arm.Guard)
				}
			case *TransitionDecideStmt:
				visitCandidates(s.Candidates)
			case *TransitionInferStmt:
				visitCandidates(s.Candidates)
			case *OnStmt:
				visitExpr(s.Guard)
				visitBlock(s.Body)
			case *MachineCompleteStmt:
				visitExpr(s.Value)
			case *Block:
				visitBlock(*s)
			}
		}
	}
	visitBlock(block)
}

func evt1DirectTemplateInstances(env *semanticEnv, block Block) []*evt1TemplateInstance {
	seen := map[string]bool{}
	var instances []*evt1TemplateInstance
	var visitExpr func(Expr)
	visitExpr = func(expr Expr) {
		switch e := expr.(type) {
		case *CastExpr:
			visitExpr(e.Value)
		case *InterpretExpr:
			visitExpr(e.Value)
		case *TemplateCallExpr:
			arguments := evt1TemplateCallArgs(e)
			var identities []string
			for _, argument := range arguments {
				identities = append(identities, evt1TypeIdentity(evt1CanonicalType(env, argument)))
			}
			key := e.Callee + "|" + strings.Join(identities, "__")
			if instance := env.templateInstances[key]; instance != nil && !seen[key] {
				seen[key] = true
				instances = append(instances, instance)
			}
			for _, argument := range e.Args {
				visitExpr(argument)
			}
		case *CallExpr:
			for _, argument := range e.Args {
				visitExpr(argument)
			}
		case *StructConstructExpr:
			for _, argument := range e.Args {
				visitExpr(argument)
			}
		case *ConstructExpr:
			for _, argument := range e.Args {
				visitExpr(argument)
			}
		case *ArrayLiteralExpr:
			for _, element := range e.Elements {
				visitExpr(element)
			}
		case *IfExpr:
			visitExpr(e.Condition)
			visitExpr(e.Then)
			visitExpr(e.Else)
		case *BinaryExpr:
			visitExpr(e.Left)
			visitExpr(e.Right)
		case *UnaryExpr:
			visitExpr(e.Value)
		case *FailureExpr:
			visitExpr(e.Value)
			if e.Else != nil {
				visitExpr(e.Else)
			}
		case *MoveExpr:
			visitExpr(e.Value)
		case *RefExpr:
			visitExpr(e.Value)
		case *ParenExpr:
			visitExpr(e.Value)
		case *IndexExpr:
			visitExpr(e.Base)
			for _, index := range e.Indices {
				visitExpr(index)
			}
		}
	}
	var visitBlock func(Block)
	visitBlock = func(current Block) {
		for _, statement := range current.Statements {
			switch s := statement.(type) {
			case *ExprStmt:
				visitExpr(s.Value)
			case *VarDecl:
				visitExpr(s.Value)
			case *AssignStmt:
				visitExpr(s.Value)
			case *ReturnStmt:
				visitExpr(s.Value)
			case *IfStmt:
				visitExpr(s.Condition)
				visitBlock(s.Then)
				if s.Else != nil {
					visitBlock(*s.Else)
				}
			case *WhileStmt:
				visitExpr(s.Condition)
				visitBlock(s.Body)
				if s.Else != nil {
					visitBlock(*s.Else)
				}
			case *Block:
				visitBlock(*s)
			}
		}
	}
	visitBlock(block)
	return instances
}

type evt1DirectCallTarget struct {
	Name, Signature string
}

// evt1CallCandidates returns every same-named operation matching the call's
// resolved signature, or every same-named operation when none is resolved.
func evt1CallCandidates(env *semanticEnv, call evt1DirectCallTarget) []FunctionDecl {
	candidates := env.functions[call.Name]
	if call.Signature == "" {
		return candidates
	}
	var selected []FunctionDecl
	for _, candidate := range candidates {
		if evt1FunctionParamSignature(candidate) == call.Signature {
			selected = append(selected, candidate)
		}
	}
	return selected
}

func evt1DirectCalls(block Block) []string {
	seen := map[string]bool{}
	for _, call := range evt1DirectCallTargets(block) {
		seen[call.Name] = true
	}
	var names []string
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func evt1DirectCallTargets(block Block) []evt1DirectCallTarget {
	seen := map[string]evt1DirectCallTarget{}
	evt1WalkBody(block, nil, func(expr Expr) {
		e, ok := expr.(*CallExpr)
		if !ok || e.CallableInvoke {
			// A callable value is invoked through its environment; its body
			// is visited at the literal, and an opaque parameter has no target.
			if ok && e.CallableInvoke {
				seen["\x00callable\x00"+e.Callee] = evt1DirectCallTarget{Name: e.Callee}
			}
			return
		}
		_, machine := machineIntrinsics[e.Intrinsic]
		// KNOWN GAP: member calls are not yet call-graph targets. Methods of
		// generic class instances are validated in template context, where
		// nested member calls normalize to name-only free calls with no
		// candidate in the function table; following them turns existing
		// library NoAllocation proofs Unknown rather than precise. Resolving
		// concrete instance methods is the next blocker, recorded in
		// docs/design/EVT1-CONTROL-AND-FOREIGN-EFFECTS.md.
		if !e.Member && (e.Intrinsic == "" || machine) {
			seen[e.Callee+"\x00"+e.resolvedSignature] = evt1DirectCallTarget{Name: e.Callee, Signature: e.resolvedSignature}
		}
	})
	names := make([]evt1DirectCallTarget, 0, len(seen))
	for _, target := range seen {
		names = append(names, target)
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i].Name != names[j].Name {
			return names[i].Name < names[j].Name
		}
		return names[i].Signature < names[j].Signature
	})
	return names
}

func evt1ProjectNamedConcept(env *semanticEnv, graph *ProofGraph, parent, name string, concrete Type, binding *evt1ValueBinding, path []string, span Span) SemanticFactCertainty {
	return evt1ProjectNamedConceptApplication(env, graph, parent, name, []conceptSemanticArgument{conceptTypeArgument(concrete)}, binding, path, span)
}

func evt1ProjectNamedConceptApplication(env *semanticEnv, graph *ProofGraph, parent, name string, arguments []conceptSemanticArgument, binding *evt1ValueBinding, path []string, span Span) SemanticFactCertainty {
	application := conceptSemanticApplicationLabel(name, arguments)
	if containsString(path, application) {
		return FactDisproven
	}
	path = append(path, application)
	decl := env.concepts[name]
	bindings, declarationBindings, ok := bindConceptSemanticArguments(decl, arguments)
	if !ok || len(arguments) == 0 {
		return FactDisproven
	}
	concrete := Type{}
	if arguments[0].typeValue != nil {
		concrete = *arguments[0].typeValue
	}
	outcome := FactProven
	for _, raw := range decl.Requirements {
		label := "requirement"
		requirementOutcome := FactProven
		detail := ""
		var verdict *PredicateVerdict
		requirementOrigin := FactOriginDeclared
		switch requirement := raw.(type) {
		case *PredicateRequirement:
			label = "predicate " + requirement.Predicate
			requirementOutcome, detail, _, verdict = evt1EvaluateDeclaredPredicate(env, decl, requirement, bindings, declarationBindings)
			// Requirement truth is declared provenance, never a compiler fact.
			requirementOrigin = FactOriginDeclared
		case *PrerequisiteRequirement:
			var nested []conceptSemanticArgument
			if len(declarationBindings) != 0 {
				for _, argument := range requirement.Arguments {
					if argument.Kind == "declaration" {
						declaration, exists := declarationBindings[argument.Declaration]
						if !exists {
							return FactDisproven
						}
						nested = append(nested, conceptDeclarationArgument(declaration))
					} else {
						nested = append(nested, conceptTypeArgument(evt1SubstituteBindings(argument.Type, bindings)))
					}
				}
			} else {
				nestedArguments := evt1SubstituteArguments(evt1RequirementArguments(requirement), bindings)
				for _, argument := range nestedArguments {
					nested = append(nested, conceptTypeArgument(argument))
				}
			}
			label = conceptSemanticApplicationLabel(requirement.ConceptName, nested)
			node := graph.addNode(ProofRequirement, label, "prerequisite concept", "", FactOriginDeclared, requirement.Span)
			graph.addEdge(parent, node, ProofRequires)
			requirementOutcome = evt1ProjectNamedConceptApplication(env, graph, node, requirement.ConceptName, nested, binding, path, span)
			setProofNodeOutcome(graph, node, requirementOutcome)
			if requirementOutcome == FactDisproven {
				outcome = FactDisproven
			} else if requirementOutcome == FactUnknown && outcome == FactProven {
				outcome = FactUnknown
			}
			continue
		case *OperationRequirement:
			required := evt1SubstituteRequirementBindings(*requirement, bindings)
			label = evt1Signature(required.ReturnType, required.Name, required.Params)
			if _, err := evt1LookupRequiredOperation(env, required, span, application); err != nil {
				requirementOutcome, detail = FactDisproven, err.Error()
			}
		case *FieldRequirement:
			label = "field " + requirement.Name
			structDecl, ok := env.structs[concrete.valueType().Name]
			if !ok {
				requirementOutcome, detail = FactDisproven, "subject has no structural fields"
			} else if actual, exists := env.fieldSets[structDecl.Name][requirement.Name]; !exists {
				requirementOutcome, detail = FactDisproven, "required field is missing"
			} else {
				if evt1FieldVisibility(structDecl, requirement.Name) == "private" {
					requirementOutcome, detail = FactDisproven, "required field is private"
				}
				expected := evt1SubstituteBindings(requirement.Type.valueType(), bindings)
				if !evt1CanonicalType(env, actual.valueType()).Equal(evt1CanonicalType(env, expected)) {
					requirementOutcome, detail = FactDisproven, fmt.Sprintf("required %s; found %s", expected.String(), actual.String())
				}
				if !requirement.Readonly && structDecl.Record {
					requirementOutcome, detail = FactDisproven, "required field is mutable but record fields are readonly"
				}
			}
		case *CompilerAnalysisRequirement:
			label = requirement.Analysis
			if len(requirement.SubjectArgs) == 1 {
				if declaration, exists := declarationBindings[requirement.SubjectArgs[0].Name]; exists {
					requirementOutcome, detail = evt1ProjectDeclarationAnalysis(env, graph, parent, requirement.Analysis, declaration)
					requirementOrigin = FactOriginCompilerAnalysis
					break
				}
			}
			if requirement.Analysis == "Allocates" {
				requirementOutcome = FactProven
				detail = "interface operation is permitted to allocate"
				break
			}
			analysis := evt1SemanticAnalysisRegistry[requirement.Analysis]
			if len(requirement.SubjectArgs) > 0 {
				typeArguments := make([]Type, len(arguments))
				for i, argument := range arguments {
					if argument.typeValue != nil {
						typeArguments[i] = *argument.typeValue
					}
				}
				bound, err := evt1BindRelationalRequirementSubjectsApplication(env, decl, typeArguments, requirement.SubjectArgs, span)
				if err != nil {
					requirementOutcome, detail = FactDisproven, err.Error()
				} else {
					analysisOutcome, facts := analysis.CheckSubjects(env, bound)
					requirementOutcome, detail = SemanticFactCertainty(analysisOutcome), strings.Join(facts, "; ")
				}
			} else {
				args := make([]Type, len(requirement.TypeArgs))
				for i, arg := range requirement.TypeArgs {
					args[i] = evt1SubstituteBindings(arg, bindings)
				}
				result := analysis.CheckTypes(env, args, requirement.Parameters)
				if binding != nil && !evt1IsSharedAccessAnalysis(requirement.Analysis) {
					result = evt1RefineValueFact(requirement.Analysis, requirement.Parameters, *binding, result)
				}
				requirementOutcome, detail, requirementOrigin = result.Outcome, result.Evidence.Detail, result.Origin
			}
		}
		kind, edge := ProofRequirement, ProofRequires
		if requirementOutcome == FactDisproven {
			kind, edge = ProofContradiction, ProofConflictsWith
		}
		if requirementOutcome == FactUnknown {
			kind, edge = ProofMissingFact, ProofBlockedBy
		}
		node := graph.addNode(kind, label, detail, requirementOutcome, requirementOrigin, raw.requirementSpan())
		graph.Nodes[len(graph.Nodes)-1].Verdict = verdict
		graph.addEdge(parent, node, edge)
		if requirementOutcome == FactDisproven {
			outcome = FactDisproven
		} else if requirementOutcome == FactUnknown && outcome == FactProven {
			outcome = FactUnknown
		}
	}
	return outcome
}

func evt1ProjectDeclarationAnalysis(env *semanticEnv, graph *ProofGraph, parent, analysis string, declaration DeclarationSubject) (SemanticFactCertainty, string) {
	var matches bool
	switch analysis {
	case "Name":
		return FactProven, "identifier spelling: " + declaration.Name
	case "DeclarationKind":
		return FactProven, "bound declaration kind: " + string(declaration.Kind)
	case "Authored":
		matches = declaration.Provenance == DeclarationAuthored
	case "Generated":
		matches = declaration.Provenance == DeclarationGenerated
	case "Foreign":
		matches = declaration.Provenance == DeclarationForeign
	case string(TypeDeclaration), string(FunctionDeclaration), string(MethodDeclaration), string(FieldDeclaration), string(LocalDeclaration), string(ParameterDeclaration), string(ConceptDeclaration), string(InterfaceDeclaration), string(MachineDeclaration):
		matches = string(declaration.Kind) == analysis
	case "NoAllocation":
		if declaration.Kind != FunctionDeclaration && declaration.Kind != MethodDeclaration {
			return FactDisproven, "NoAllocation requires a function or method declaration"
		}
		for _, fn := range env.functions[declaration.Name] {
			if fn.Module == declaration.Owner && fn.Span == declaration.Site {
				return evt1ProjectNoAllocation(env, graph, parent, fn, map[string]bool{}), "existing NoAllocation proof for bound declaration"
			}
		}
		return FactUnknown, "bound operation has no available effect summary"
	case "NoMatchShapedElseIfLadder":
		return projectControlFlowAnalysis(env, graph, parent, declaration)
	case "CanonicalName", "PascalCase", "CamelCase", "SnakeCase":
		style := analysis
		if style == "CanonicalName" {
			if declaration.Provenance != DeclarationAuthored {
				return FactProven, fmt.Sprintf("%s provenance is exempt from authored naming policy", declaration.Provenance)
			}
			style = canonicalDeclarationStyle(declaration.Kind)
		}
		if style == "SnakeCase" {
			style = "snake_case"
		}
		if declarationNameHasStyle(declaration.Name, style) {
			return FactProven, fmt.Sprintf("name %s satisfies %s", declaration.Name, style)
		}
		return FactDisproven, fmt.Sprintf("name %s requires %s", declaration.Name, style)
	default:
		return FactUnknown, "unsupported declaration analysis"
	}
	if matches {
		return FactProven, fmt.Sprintf("%s is %s with %s provenance", declaration.Name, declaration.Kind, declaration.Provenance)
	}
	return FactDisproven, fmt.Sprintf("%s is %s with %s provenance", declaration.Name, declaration.Kind, declaration.Provenance)
}

func evt1IsDeclarationAnalysis(analysis string) bool {
	switch analysis {
	case "Name", "DeclarationKind", "Authored", "Generated", "Foreign", "NoAllocation", "NoMatchShapedElseIfLadder", "CanonicalName", "PascalCase", "CamelCase", "SnakeCase",
		string(TypeDeclaration), string(FunctionDeclaration), string(MethodDeclaration),
		string(FieldDeclaration), string(LocalDeclaration), string(ParameterDeclaration),
		string(ConceptDeclaration), string(InterfaceDeclaration), string(MachineDeclaration):
		return true
	}
	return false
}

func evt1DeclarationRequirementParameter(decl ConceptDecl, requirement *CompilerAnalysisRequirement) bool {
	if len(requirement.SubjectArgs) != 1 || len(requirement.TypeArgs) != 0 || len(requirement.Parameters) != 0 {
		return false
	}
	for _, parameter := range evt1ConceptParameters(decl) {
		if parameter.Kind == "declaration" && parameter.Name == requirement.SubjectArgs[0].Name {
			return true
		}
	}
	return false
}

func evt1DeriveProofRepairs(env *semanticEnv, graph *ProofGraph, goal string, subjects []conceptAssertionSubject) {
	if graph.Outcome == FactProven {
		return
	}
	switch SemanticFactKind(goal) {
	case FactLifetimeSafe, FactNonEscaping, FactOutlives:
		candidates := []string{"shorten the destination lifetime", "extend the source lifetime"}
		if len(subjects) > 0 && subjects[0].binding != nil {
			if callable, ok := subjects[0].binding.source.(*CallableExpr); ok {
				for _, capture := range callable.Captures {
					if !strings.HasPrefix(capture.Provenance, string(evt1ProvenanceLocal)) {
						continue
					}
					repairType := capture.Type
					if capture.Kind == CaptureRef || capture.Kind == CaptureRefConst {
						repairType = capture.Type.borrowBase()
					} else if evt1IsSpanType(repairType) || evt1IsTensorType(repairType) || repairType.Kind == TypeDyn || evt1IsRefStructType(env, repairType) {
						continue
					}
					if evt1TypeCopyable(env, repairType) {
						candidates = append(candidates, "capture `"+capture.Name+"` by value")
					}
					if !evt1IsImmovableValueType(env, repairType) {
						candidates = append(candidates, "move ownership of `"+capture.Name+"` into the callable")
					}
				}
			}
		}
		graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "change the borrowed lifetime dependency", Candidates: candidates})
	case FactAligned:
		graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "provide storage whose effective alignment satisfies the requested boundary", Candidates: []string{"change the view offset or backing alignment"}})
	case FactDisjoint:
		graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "provide statically provable non-overlap", Candidates: []string{"use distinct declared regions", "use fixed non-overlapping intervals", "provide an explicit caller proof"}})
	case FactRank, FactShape:
		graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "make the subject shape agree with the required shape"})
	case FactNoAllocation:
		graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "remove or replace the unproven allocation dependency"})
	default:
		if _, ok := env.concepts[goal]; ok {
			for _, node := range graph.Nodes {
				if node.Outcome != FactDisproven {
					continue
				}
				if strings.Contains(node.Label, "(") {
					graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "provide the required operation", Candidates: []string{node.Label}})
					return
				}
				if strings.HasPrefix(node.Label, "field ") {
					graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "provide the required field", Candidates: []string{strings.TrimPrefix(node.Label, "field ")}})
					return
				}
			}
			graph.RepairClasses = append(graph.RepairClasses, ProofRepair{Class: "satisfy the failed declared requirement"})
		}
	}
}

func setProofNodeOutcome(graph *ProofGraph, id string, outcome SemanticFactCertainty) {
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == id {
			graph.Nodes[i].Outcome = outcome
			return
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
func emptyAsUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
