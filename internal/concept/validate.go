package concept

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type evt1Scope struct {
	staticExpansion     *evt1ComptimeState
	context             evt1ValidationContext
	parent              *evt1Scope
	values              map[string]evt1ValueBinding
	depth               int
	returnType          Type
	returnInference     *Type
	tryHandlers         map[string]Type
	transitionTargets   map[string]bool
	inAutomataState     bool
	automataName        string
	machineName         string
	machineNames        map[string]bool
	machineResultType   Type
	machineErrorType    Type
	inAsync             bool
	callableOuter       *evt1Scope
	functionName        string
	callableContext     string
	observationFunction *FunctionDecl
}

type evt1ProvenanceKind string

const (
	evt1ProvenanceUnknown   evt1ProvenanceKind = "unknown"
	evt1ProvenanceStatic    evt1ProvenanceKind = "static"
	evt1ProvenanceParameter evt1ProvenanceKind = "parameter"
	evt1ProvenanceLocal     evt1ProvenanceKind = "local"
)

type evt1LifetimeProvenance struct {
	Kind           evt1ProvenanceKind
	Depth          int
	ParameterIndex int
	Scoped         bool
}

type evt1ResultProvenanceKind string

const (
	evt1ResultProvenanceUnknown    evt1ResultProvenanceKind = "unknown"
	evt1ResultProvenanceStatic     evt1ResultProvenanceKind = "static"
	evt1ResultProvenanceParameter  evt1ResultProvenanceKind = "parameter"
	evt1ResultProvenanceShortestOf evt1ResultProvenanceKind = "shortest_of_parameters"
)

type evt1ResultProvenanceSummary struct {
	Kind             evt1ResultProvenanceKind
	ParameterIndices []int
}

type evt1ValueBinding struct {
	t                Type
	mutable          bool
	state            evt1StorageState
	objectState      evt1StorageState
	storageStates    map[string]evt1StorageState
	comptime         bool
	templateValue    bool
	hasValue         bool
	value            Value
	instanceAutomata string
	provenance       evt1LifetimeProvenance
	spanFacts        *evt1SpanFacts
	regionFacts      *evt1SpanFacts
	tensorFacts      *TensorViewFacts
	valueFacts       *SemanticValueFacts
	source           Expr
	declarationSpan  Span
	objectBorrows    []string
	releasedAt       Span
}

type evt1StorageState string

const (
	evt1StorageUninitialized    evt1StorageState = "uninitialized"
	evt1StorageInitialized      evt1StorageState = "initialized"
	evt1StorageMoved            evt1StorageState = "moved"
	evt1StorageMaybeMoved       evt1StorageState = "maybe_moved"
	evt1StorageMaybeInitialized evt1StorageState = "maybe_initialized"
	evt1StorageObjectEnded      evt1StorageState = "object_ended"
	// A foreign handle passed to a declared Releases parameter. Copyable
	// handle values otherwise stay readable, so release is tracked separately
	// from ownership moves and names its release site.
	evt1StorageReleased      evt1StorageState = "released"
	evt1StorageMaybeReleased evt1StorageState = "maybe_released"
)

type evt1AccessPath struct {
	Root   string
	Fields []string
	Span   Span
}

type evt1LValue struct {
	t              Type
	mutable        bool
	wholeValue     bool
	readOnlyReason string
	path           evt1AccessPath
}

func newEVT1Scope(parent *evt1Scope) *evt1Scope {
	depth := 0
	if parent != nil {
		depth = parent.depth + 1
	}
	s := &evt1Scope{parent: parent, values: map[string]evt1ValueBinding{}, depth: depth}
	if parent != nil {
		s.returnType = parent.returnType
		s.returnInference = parent.returnInference
		s.staticExpansion = parent.staticExpansion
		s.context = parent.context
		s.tryHandlers = parent.tryHandlers
		s.transitionTargets = parent.transitionTargets
		s.inAutomataState = parent.inAutomataState
		s.automataName = parent.automataName
		s.machineName = parent.machineName
		s.machineNames = parent.machineNames
		s.machineResultType = parent.machineResultType
		s.machineErrorType = parent.machineErrorType
		s.inAsync = parent.inAsync
		s.callableOuter = parent.callableOuter
		s.functionName = parent.functionName
		s.callableContext = parent.callableContext
		s.observationFunction = parent.observationFunction
	}
	return s
}

func (s *evt1Scope) declare(name string, binding evt1ValueBinding) {
	s.values[name] = binding
}

func (s *evt1Scope) lookup(name string) (evt1ValueBinding, bool) {
	for scope := s; scope != nil; scope = scope.parent {
		if t, ok := scope.values[name]; ok {
			return t, true
		}
	}
	return evt1ValueBinding{}, false
}

func (s *evt1Scope) setState(name string, state evt1StorageState) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.state = state
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setObjectState(name string, state evt1StorageState) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.objectState = state
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func evt1StoragePathKey(fields []string) string {
	return strings.Join(fields, ".")
}

func (s *evt1Scope) storageState(path evt1AccessPath, fallback evt1StorageState) evt1StorageState {
	if binding, ok := s.lookup(path.Root); ok {
		if state, found := binding.storageStates[evt1StoragePathKey(path.Fields)]; found {
			return state
		}
		if len(path.Fields) == 0 && binding.objectState != "" {
			return binding.objectState
		}
	}
	return fallback
}

func (s *evt1Scope) setStorageState(path evt1AccessPath, state evt1StorageState) bool {
	for current := s; current != nil; current = current.parent {
		if binding, ok := current.values[path.Root]; ok {
			if binding.storageStates == nil {
				binding.storageStates = map[string]evt1StorageState{}
			}
			binding.storageStates[evt1StoragePathKey(path.Fields)] = state
			if len(path.Fields) == 0 {
				binding.objectState = state
			}
			current.values[path.Root] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setStorageInitializedFact(path evt1AccessPath, certainty SemanticFactCertainty) bool {
	for current := s; current != nil; current = current.parent {
		binding, ok := current.values[path.Root]
		if !ok {
			continue
		}
		if binding.valueFacts == nil {
			binding.valueFacts = &SemanticValueFacts{Fields: map[string]*SemanticValueFacts{}}
		}
		facts := binding.valueFacts
		for _, field := range path.Fields {
			if facts.Fields == nil {
				facts.Fields = map[string]*SemanticValueFacts{}
			}
			if facts.Fields[field] == nil {
				facts.Fields[field] = &SemanticValueFacts{Fields: map[string]*SemanticValueFacts{}}
			}
			facts = facts.Fields[field]
		}
		facts.Initialized = certainty
		current.values[path.Root] = binding
		return true
	}
	return false
}

func evt1BorrowPathsOverlap(left, right string) bool {
	return left == right || strings.HasPrefix(left, right+".") || strings.HasPrefix(right, left+".")
}

func (s *evt1Scope) invalidateObjectBorrows(path evt1AccessPath) {
	key := evt1StoragePathKey(append([]string{path.Root}, path.Fields...))
	for current := s; current != nil; current = current.parent {
		for name, binding := range current.values {
			for _, borrowed := range binding.objectBorrows {
				if evt1BorrowPathsOverlap(borrowed, key) {
					binding.state = evt1StorageObjectEnded
					current.values[name] = binding
					break
				}
			}
		}
	}
}

func (s *evt1Scope) hasObjectBorrow(path evt1AccessPath) bool {
	key := evt1StoragePathKey(append([]string{path.Root}, path.Fields...))
	for current := s; current != nil; current = current.parent {
		for _, binding := range current.values {
			if binding.state == evt1StorageInitialized {
				for _, borrowed := range binding.objectBorrows {
					if evt1BorrowPathsOverlap(borrowed, key) {
						return true
					}
				}
			}
		}
	}
	return false
}

func evt1ObjectBorrowForExpr(env *semanticEnv, scope *evt1Scope, expr Expr, templateInfo *evt1TemplateInfo) []string {
	if paren, ok := expr.(*ParenExpr); ok {
		return evt1ObjectBorrowForExpr(env, scope, paren.Value, templateInfo)
	}
	if moved, ok := expr.(*MoveExpr); ok {
		return evt1ObjectBorrowForExpr(env, scope, moved.Value, templateInfo)
	}
	if unwrapped, ok := expr.(*FailureExpr); ok {
		return evt1ObjectBorrowForExpr(env, scope, unwrapped.Value, templateInfo)
	}
	if bound, ok := expr.(*BindExpr); ok {
		return evt1ObjectBorrowForExpr(env, scope, bound.Source, templateInfo)
	}
	if name, ok := expr.(*NameExpr); ok {
		if binding, found := scope.lookup(name.Name); found {
			return binding.objectBorrows
		}
	}
	if referenced, ok := expr.(*RefExpr); ok {
		if place, err := validateAssignable(env, scope, referenced.Value, templateInfo); err == nil {
			return []string{evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...))}
		}
	}
	if constructed, ok := expr.(*StructConstructExpr); ok {
		var sources []string
		for _, argument := range constructed.Args {
			sources = append(sources, evt1ObjectBorrowForExpr(env, scope, argument, templateInfo)...)
		}
		return sources
	}
	if templated, ok := expr.(*TemplateCallExpr); ok {
		var sources []string
		for _, argument := range templated.Args {
			sources = append(sources, evt1ObjectBorrowForExpr(env, scope, argument, templateInfo)...)
		}
		return sources
	}
	call, ok := expr.(*CallExpr)
	if !ok {
		return nil
	}
	if !call.Member && (call.Callee == "Value" || call.Callee == "Initialize") && len(call.Args) != 0 {
		if place, err := validateAssignable(env, scope, call.Args[0], templateInfo); err == nil {
			return []string{evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...))}
		}
	}
	if call.Member && call.Receiver != nil {
		if receiver, err := validateAssignable(env, scope, call.Receiver, templateInfo); err == nil {
			for _, fn := range evt1MethodCandidates(env, receiver.t.valueType().Name, call.Callee) {
				if fields, required := evt1InitializedStorageRequirement(fn); required {
					return []string{evt1StoragePathKey(append(append([]string{receiver.path.Root}, receiver.path.Fields...), fields...))}
				}
			}
		}
	}
	// An ordinary reference-returning call may derive its result from any
	// explicit reference operand. Retain every source, including an implicit
	// method receiver, so imported calls cannot launder borrow authority.
	var sources []string
	seen := map[string]bool{}
	add := func(argument Expr) {
		for _, source := range evt1ObjectBorrowForExpr(env, scope, argument, templateInfo) {
			if !seen[source] {
				seen[source] = true
				sources = append(sources, source)
			}
		}
	}
	if call.Member && call.Receiver != nil {
		add(call.Receiver)
		if place, err := validateAssignable(env, scope, call.Receiver, templateInfo); err == nil {
			path := evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...))
			if !seen[path] {
				seen[path] = true
				sources = append(sources, path)
			}
		}
	}
	for _, argument := range call.Args {
		add(argument)
	}
	return sources
}

func evt1StorageStatesFromFacts(t Type, facts *SemanticValueFacts, prefix []string, out map[string]evt1StorageState, env *semanticEnv) {
	t = evt1CanonicalType(env, t)
	if t.Kind == TypeTypedStorage {
		state := evt1StorageUninitialized
		if facts != nil && facts.Initialized == FactProven {
			state = evt1StorageInitialized
		}
		out[evt1StoragePathKey(prefix)] = state
		return
	}
	fields, _, err := evt1FieldSet(env, nil, t)
	if err != nil {
		return
	}
	for name, fieldType := range fields {
		var fieldFacts *SemanticValueFacts
		if facts != nil {
			fieldFacts = facts.Fields[name]
		}
		evt1StorageStatesFromFacts(fieldType, fieldFacts, append(append([]string{}, prefix...), name), out, env)
	}
}

func evt1RegionStorageFields(env *semanticEnv, t Type) (string, string, bool) {
	t = evt1CanonicalType(env, t.valueType())
	decl, ok := env.structs[t.Name]
	if !ok {
		return "", "", false
	}
	start, length := "", ""
	for _, field := range decl.Fields {
		fieldType := evt1CanonicalType(env, field.Type)
		if start == "" && fieldType.Kind == TypeAddress && len(fieldType.TypeArgs) == 1 && fieldType.TypeArgs[0].Name == "SystemMemory" {
			start = field.Name
			continue
		}
		if start != "" && length == "" && evt1ByteDisplacement(fieldType) {
			length = field.Name
		}
	}
	return start, length, start != "" && length != ""
}

func (s *evt1Scope) setProvenance(name string, provenance evt1LifetimeProvenance) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.provenance = provenance
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setObjectBorrows(name string, sources []string) bool {
	for current := s; current != nil; current = current.parent {
		if binding, ok := current.values[name]; ok {
			binding.objectBorrows = append([]string(nil), sources...)
			current.values[name] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setSpanFacts(name string, facts *evt1SpanFacts) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.spanFacts = facts
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setTensorFacts(name string, facts *TensorViewFacts) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.tensorFacts = facts
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func (s *evt1Scope) setValueFacts(name string, facts *SemanticValueFacts) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if binding, ok := scope.values[name]; ok {
			binding.valueFacts = cloneSemanticValueFacts(facts)
			scope.values[name] = binding
			return true
		}
	}
	return false
}

func evt1CloneScope(scope *evt1Scope) *evt1Scope {
	if scope == nil {
		return nil
	}
	out := newEVT1Scope(evt1CloneScope(scope.parent))
	out.returnType = scope.returnType
	out.returnInference = scope.returnInference
	out.staticExpansion = scope.staticExpansion
	out.tryHandlers = scope.tryHandlers
	out.transitionTargets = scope.transitionTargets
	out.inAutomataState = scope.inAutomataState
	out.automataName = scope.automataName
	out.machineName = scope.machineName
	out.machineNames = scope.machineNames
	out.machineResultType = scope.machineResultType
	out.machineErrorType = scope.machineErrorType
	out.inAsync = scope.inAsync
	out.callableOuter = scope.callableOuter
	out.functionName = scope.functionName
	out.callableContext = scope.callableContext
	out.observationFunction = scope.observationFunction
	for name, binding := range scope.values {
		if binding.storageStates != nil {
			states := make(map[string]evt1StorageState, len(binding.storageStates))
			for path, state := range binding.storageStates {
				states[path] = state
			}
			binding.storageStates = states
		}
		binding.valueFacts = cloneSemanticValueFacts(binding.valueFacts)
		binding.objectBorrows = append([]string(nil), binding.objectBorrows...)
		out.values[name] = binding
	}
	return out
}

func evt1JoinStorageState(a, b evt1StorageState) evt1StorageState {
	if a == b {
		return a
	}
	released := func(state evt1StorageState) bool {
		return state == evt1StorageReleased || state == evt1StorageMaybeReleased
	}
	if released(a) || released(b) {
		return evt1StorageMaybeReleased
	}
	if (a == evt1StorageInitialized || a == evt1StorageUninitialized || a == evt1StorageMaybeInitialized) &&
		(b == evt1StorageInitialized || b == evt1StorageUninitialized || b == evt1StorageMaybeInitialized) {
		return evt1StorageMaybeInitialized
	}
	return evt1StorageMaybeMoved
}

func evt1MergeScopeStates(target, left, right *evt1Scope) {
	if target == nil || left == nil || right == nil {
		return
	}
	evt1MergeScopeStates(target.parent, left.parent, right.parent)
	for name, binding := range target.values {
		leftBinding, leftOK := left.values[name]
		rightBinding, rightOK := right.values[name]
		if leftOK && rightOK {
			binding.state = evt1JoinStorageState(leftBinding.state, rightBinding.state)
			if binding.state == evt1StorageReleased || binding.state == evt1StorageMaybeReleased {
				binding.releasedAt = leftBinding.releasedAt
				if binding.releasedAt == (Span{}) {
					binding.releasedAt = rightBinding.releasedAt
				}
			}
			binding.objectState = evt1JoinStorageState(leftBinding.objectState, rightBinding.objectState)
			seenBorrow := map[string]bool{}
			binding.objectBorrows = nil
			for _, borrowed := range append(append([]string{}, leftBinding.objectBorrows...), rightBinding.objectBorrows...) {
				if !seenBorrow[borrowed] {
					seenBorrow[borrowed] = true
					binding.objectBorrows = append(binding.objectBorrows, borrowed)
				}
			}
			if len(leftBinding.storageStates) != 0 || len(rightBinding.storageStates) != 0 {
				binding.storageStates = map[string]evt1StorageState{}
				paths := map[string]bool{}
				for path := range leftBinding.storageStates {
					paths[path] = true
				}
				for path := range rightBinding.storageStates {
					paths[path] = true
				}
				for path := range paths {
					leftState, leftFound := leftBinding.storageStates[path]
					rightState, rightFound := rightBinding.storageStates[path]
					if !leftFound {
						leftState = evt1StorageUninitialized
					}
					if !rightFound {
						rightState = evt1StorageUninitialized
					}
					binding.storageStates[path] = evt1JoinStorageState(leftState, rightState)
				}
			}
			target.values[name] = binding
		}
	}
}

func evt1CheckReadableBinding(name string, binding evt1ValueBinding, span Span) error {
	switch binding.state {
	case evt1StorageUninitialized:
		return evt1Diagnostic("CV4514", fmt.Sprintf("use of %s before initialization", name), span)
	case evt1StorageMoved:
		return evt1Diagnostic("CV4502", fmt.Sprintf("use of %s after ownership was moved", name), span)
	case evt1StorageMaybeMoved:
		return evt1Diagnostic("CV4503", fmt.Sprintf("use of %s is invalid because it is moved on some control-flow paths", name), span)
	case evt1StorageObjectEnded:
		return evt1Diagnostic("STORAGE_REFERENCE_AFTER_DESTROY", fmt.Sprintf("cannot use %s after the referenced object lifetime ended", name), span)
	case evt1StorageReleased:
		return evt1Diagnostic("FOREIGN_HANDLE_RELEASED", fmt.Sprintf("use of %s after it was released at %d:%d", name, binding.releasedAt.Line, binding.releasedAt.Column), span)
	case evt1StorageMaybeReleased:
		return evt1Diagnostic("FOREIGN_HANDLE_RELEASED", fmt.Sprintf("use of %s is invalid because it is released on some control-flow paths (release at %d:%d)", name, binding.releasedAt.Line, binding.releasedAt.Column), span)
	default:
		return nil
	}
}

// evt1RecordForeignRelease ends a local handle binding passed to a declared
// Releases parameter. Only a plain local name is tracked; a field or computed
// argument is released without local state, as before this fact existed.
func evt1RecordForeignRelease(env *semanticEnv, scope *evt1Scope, fn FunctionDecl, args []Expr, span Span) {
	if fn.ExternABI == "" {
		return
	}
	contract, found := env.foreignByOperation[fn.Name]
	if !found || contract.ReleasesParam == "" {
		return
	}
	for i, param := range fn.Params {
		if param.Name != contract.ReleasesParam || i >= len(args) {
			continue
		}
		arg := args[i]
		for {
			paren, ok := arg.(*ParenExpr)
			if !ok {
				break
			}
			arg = paren.Value
		}
		name, ok := arg.(*NameExpr)
		if !ok {
			return
		}
		for current := scope; current != nil; current = current.parent {
			if binding, ok := current.values[name.Name]; ok {
				binding.state = evt1StorageReleased
				binding.releasedAt = span
				current.values[name.Name] = binding
				return
			}
		}
	}
}

func (b evt1ValueBinding) isInstance() bool {
	return b.instanceAutomata != ""
}

func validateModule(module Module) error {
	_, err := analyzeModule(module)
	return err
}

// evt1AnalysisOptions selects which implementation of a rule runs while it
// moves from Go into an innate concept. goRulesOff turns a Go rule off and
// goRulesOn turns a retired one back on, by diagnostic code; innateOff skips
// innate concepts by diagnostic code. The zero value is the compiler's normal
// configuration.
type evt1AnalysisOptions struct {
	goRulesOff         map[string]bool
	goRulesOn          map[string]bool
	innateOff          map[string]bool
	innateMetrics      *evt1InnateMetrics
	policyPredicates   *semanticEnv
	observeControlFlow bool
}

// evt1RetiredGoRules are Go rules whose innate concept is authoritative. A
// retired rule runs only when an agreement test asks for it, and is deleted
// once the switch has held.
var evt1RetiredGoRules = map[string]bool{}

func (e *semanticEnv) goRule(code string) bool {
	if e.options.goRulesOn[code] {
		return true
	}
	return !evt1RetiredGoRules[code] && !e.options.goRulesOff[code]
}

func analyzeModule(module Module) (*semanticEnv, error) {
	return evt1AnalyzeModule(module, evt1AnalysisOptions{})
}

func evt1AnalyzeModule(module Module, options evt1AnalysisOptions) (*semanticEnv, error) {
	for _, decl := range module.Concepts {
		for _, raw := range decl.Requirements {
			if r, ok := raw.(*CompilerAnalysisRequirement); ok && r.Analysis == "NoMatchShapedElseIfLadder" {
				options.observeControlFlow = true
			}
		}
	}
	if err := evt1ValidateAttributePlacement(module); err != nil {
		return nil, err
	}
	profile, ok := evt1ProfileDefinition(module.Profile)
	if !ok {
		return nil, evt1Diagnostic("CV4001", "module profile must be Core or Vulkan", Span{Line: 1, Column: 1})
	}
	if len(module.Imports) != 0 && !profile.AllowDomainImports {
		return nil, evt1Diagnostic("CV4401", fmt.Sprintf("profile %s does not admit domain imports", profile.Name), Span{Line: 1, Column: 1})
	}
	env := newSemanticEnv(profile)
	env.moduleName = module.Name
	env.sourcePath = module.Path
	env.innateAuthority = module.innateAuthority
	env.options = options
	env.declarationSubjects = DeclarationSubjects(module)
	for _, summary := range module.ImportedHardwareEffects {
		env.importedHardwareEffects[evt1OperationEffectKey(summary.Operation, summary.Signature)] = summary
	}
	env.importedABIRequired = map[string]bool{}
	env.importedABIEvidence = map[string]NativeABIEvidence{}
	for _, name := range module.ImportedABIRequired {
		env.importedABIRequired[name] = true
	}
	for _, evidence := range module.ImportedABIEvidence {
		env.importedABIEvidence[evidence.TypeName] = evidence
	}
	for _, key := range module.ImportedFactAuthority {
		env.importedFactAuthority[key] = true
	}
	for _, summary := range module.ImportedFactSummaries {
		if summary.Signature == "template" {
			env.templateFactSummaries[summary.Operation] = summary.Result
			continue
		}
		env.importedFactSummaries[summary.Operation+"|"+summary.Signature] = summary
	}
	typeNames := map[string]Span{}
	for _, enumDecl := range module.Enums {
		if profile.compilerOwnedType(enumDecl.Name) {
			return nil, evt1Diagnostic("CV4267", fmt.Sprintf("%s is a compiler-owned runtime type and cannot be redeclared", enumDecl.Name), enumDecl.Span)
		}
		if _, exists := env.enums[enumDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4101", fmt.Sprintf("duplicate enum declaration %s", enumDecl.Name), enumDecl.Span)
		}
		if other, exists := typeNames[enumDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4101", fmt.Sprintf("duplicate type declaration %s", enumDecl.Name), other)
		}
		typeNames[enumDecl.Name] = enumDecl.Span
		env.enums[enumDecl.Name] = enumDecl
	}
	for _, structDecl := range module.Structs {
		if profile.compilerOwnedType(structDecl.Name) {
			return nil, evt1Diagnostic("CV4267", fmt.Sprintf("%s is a compiler-owned runtime type and cannot be redeclared", structDecl.Name), structDecl.Span)
		}
		if _, exists := env.structs[structDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4122", fmt.Sprintf("duplicate struct declaration %s", structDecl.Name), structDecl.Span)
		}
		if _, exists := typeNames[structDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4122", fmt.Sprintf("duplicate type declaration %s", structDecl.Name), structDecl.Span)
		}
		typeNames[structDecl.Name] = structDecl.Span
		env.structs[structDecl.Name] = structDecl
		if structDecl.Application != nil {
			env.genericTypeInstances[structDecl.Name] = structDecl
			env.genericTypeApplications[structDecl.Name] = structDecl.Application.Type()
			env.genericTypeKeys[evt1GenericApplicationKey(structDecl.Application)] = structDecl.Name
		}
	}
	for _, decl := range module.GenericTypes {
		if _, exists := env.genericTypes[decl.Name]; exists {
			return nil, evt1Diagnostic("GENERIC_DUPLICATE", fmt.Sprintf("duplicate generic type declaration %s", decl.Name), decl.Span)
		}
		if _, exists := typeNames[decl.Name]; exists {
			return nil, evt1Diagnostic("GENERIC_DUPLICATE", fmt.Sprintf("generic type %s conflicts with an existing type", decl.Name), decl.Span)
		}
		typeNames[decl.Name] = decl.Span
		env.genericTypes[decl.Name] = decl
	}
	for _, layoutDecl := range module.Layouts {
		if _, exists := typeNames[layoutDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4570", fmt.Sprintf("duplicate type declaration %s", layoutDecl.Name), layoutDecl.Span)
		}
		typeNames[layoutDecl.Name] = layoutDecl.Span
		env.layouts[layoutDecl.Name] = layoutDecl
	}
	for _, streamDecl := range module.Streams {
		if _, exists := typeNames[streamDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4580", fmt.Sprintf("duplicate type declaration %s", streamDecl.Name), streamDecl.Span)
		}
		typeNames[streamDecl.Name] = streamDecl.Span
		env.streams[streamDecl.Name] = streamDecl
	}
	if err := evt1RegisterHandles(env, module, typeNames); err != nil {
		return nil, err
	}
	for _, automataDecl := range module.Automata {
		if profile.compilerOwnedType(automataDecl.Name) {
			return nil, evt1Diagnostic("CV4267", fmt.Sprintf("%s is a compiler-owned runtime type and cannot be redeclared", automataDecl.Name), automataDecl.Span)
		}
		if _, exists := env.automata[automataDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4240", fmt.Sprintf("duplicate automata declaration %s", automataDecl.Name), automataDecl.Span)
		}
		if _, exists := typeNames[automataDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4240", fmt.Sprintf("duplicate declaration %s", automataDecl.Name), automataDecl.Span)
		}
		env.automata[automataDecl.Name] = automataDecl
	}
	for _, conceptDecl := range module.Concepts {
		if profile.compilerOwnedType(conceptDecl.Name) {
			return nil, evt1Diagnostic("CV4267", fmt.Sprintf("%s is a compiler-owned runtime type and cannot be redeclared", conceptDecl.Name), conceptDecl.Span)
		}
		if _, exists := env.concepts[conceptDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4146", fmt.Sprintf("duplicate concept declaration %s", conceptDecl.Name), conceptDecl.Span)
		}
		if _, exists := env.automata[conceptDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4240", fmt.Sprintf("duplicate declaration %s", conceptDecl.Name), conceptDecl.Span)
		}
		env.concepts[conceptDecl.Name] = conceptDecl
	}
	for _, decl := range module.GenericTypes {
		if decl.Constraint.ConceptName == "" {
			continue
		}
		constraintConcept, ok := env.concepts[decl.Constraint.ConceptName]
		if !ok {
			return nil, evt1Diagnostic("GENERIC_CONSTRAINT_INVALID", fmt.Sprintf("unknown concept %s in generic type constraint", decl.Constraint.ConceptName), decl.Constraint.Span)
		}
		var parameterNames []string
		for _, parameter := range decl.Parameters {
			if parameter.Kind == "type" {
				parameterNames = append(parameterNames, parameter.Name)
			}
		}
		arguments := evt1ConstraintArguments(decl.Constraint)
		if len(arguments) != len(evt1ConceptParameters(constraintConcept)) {
			return nil, evt1Diagnostic("GENERIC_CONSTRAINT_INVALID", fmt.Sprintf("constraint %s expects %d argument(s), got %d", decl.Constraint.ConceptName, len(evt1ConceptParameters(constraintConcept)), len(arguments)), decl.Constraint.Span)
		}
		for _, argument := range arguments {
			if err := validateKnownType(env, argument, decl.Constraint.Span, strings.Join(parameterNames, "|"), false); err != nil {
				return nil, err
			}
		}
	}
	for _, templateDecl := range module.Templates {
		if profile.compilerOwnedType(templateDecl.Name) {
			return nil, evt1Diagnostic("CV4267", fmt.Sprintf("%s is a compiler-owned runtime type and cannot be redeclared", templateDecl.Name), templateDecl.Span)
		}
		if templateDecl.Name == "dispatch" || templateDecl.Name == "actuate" || templateDecl.Name == "discard" || evt1IsNumericRoundOperation(templateDecl.Name) {
			return nil, evt1Diagnostic("CV4268", fmt.Sprintf("%s is a compiler-owned operation name and cannot be redeclared", templateDecl.Name), templateDecl.Span)
		}
		if _, exists := env.templates[templateDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4168", fmt.Sprintf("duplicate template declaration %s", templateDecl.Name), templateDecl.Span)
		}
		if _, exists := env.automata[templateDecl.Name]; exists {
			return nil, evt1Diagnostic("CV4240", fmt.Sprintf("duplicate declaration %s", templateDecl.Name), templateDecl.Span)
		}
		env.templates[templateDecl.Name] = templateDecl
	}
	for _, decl := range module.ComptimeDecls {
		if _, exists := env.comptimeDecls[decl.Name]; exists {
			return nil, evt1Diagnostic("CV4203", fmt.Sprintf("duplicate comptime declaration %s", decl.Name), decl.Span)
		}
		if len(env.functions[decl.Name]) > 0 || env.templates[decl.Name].Name != "" || env.comptimeFunctions[decl.Name].Name != "" || env.automata[decl.Name].Name != "" {
			return nil, evt1Diagnostic("CV4203", fmt.Sprintf("comptime declaration %s conflicts with an existing symbol", decl.Name), decl.Span)
		}
		env.comptimeDecls[decl.Name] = decl
	}
	for _, fn := range module.Functions {
		if fn.Name == "dispatch" || fn.Name == "actuate" || fn.Name == "discard" || evt1IsNumericRoundOperation(fn.Name) {
			return nil, evt1Diagnostic("CV4268", fmt.Sprintf("%s is a compiler-owned operation name and cannot be redeclared", fn.Name), fn.Span)
		}
		if env.automata[fn.Name].Name != "" {
			return nil, evt1Diagnostic("CV4240", fmt.Sprintf("duplicate declaration %s", fn.Name), fn.Span)
		}
		for _, existing := range env.functions[fn.Name] {
			if evt1FunctionParamSignature(existing) == evt1FunctionParamSignature(fn) {
				if fn.MethodOf != "" && existing.MethodOf == fn.MethodOf {
					return nil, evt1Diagnostic("CLASS_DUPLICATE_MEMBER", fmt.Sprintf("duplicate method %s.%s", fn.MethodOf, fn.Name), fn.Span)
				}
				return nil, evt1Diagnostic("CV4021", fmt.Sprintf("duplicate function declaration %s", fn.Name), fn.Span)
			}
		}
		env.functions[fn.Name] = append(env.functions[fn.Name], fn)
	}
	if err := evt1ValidateForeignContracts(env, module.ForeignContracts); err != nil {
		return nil, err
	}
	for _, effect := range module.OperationEffects {
		if effect.Effect == "NoAllocation" && effect.Origin != string(FactOriginModuleSummaryEffect) {
			return nil, evt1Diagnostic("OPERATION_EFFECT_NEGATIVE_LIE", "NoAllocation cannot be declared; it is derived from the authoritative call graph", effect.Span)
		}
		if effect.Effect != "Allocates" && effect.Effect != "NoAllocation" && effect.Effect != "Unknown" && effect.Effect != "InvalidatesBorrows" && effect.Effect != "Blocks" {
			return nil, evt1Diagnostic("OPERATION_EFFECT_INVALID", fmt.Sprintf("unknown operation effect summary %s", effect.Effect), effect.Span)
		}
		key := evt1OperationEffectKey(effect.Operation, effect.Signature)
		if effect.Effect == "InvalidatesBorrows" || effect.Effect == "Blocks" {
			key += "|" + effect.Effect
		}
		if _, exists := env.operationEffects[key]; exists {
			return nil, evt1Diagnostic("OPERATION_EFFECT_DUPLICATE", fmt.Sprintf("duplicate operation effect for %s", effect.Operation), effect.Span)
		}
		targets := 0
		if effect.Signature == "template" {
			if env.templates[effect.Operation].Name != "" {
				targets = 1
			}
		} else if effect.Signature != "" {
			for _, fn := range env.functions[effect.Operation] {
				if evt1FunctionParamSignature(fn) == effect.Signature {
					targets++
				}
			}
		} else {
			targets = len(env.functions[effect.Operation])
			if env.templates[effect.Operation].Name != "" {
				targets++
			}
		}
		if targets != 1 {
			return nil, evt1Diagnostic("OPERATION_EFFECT_TARGET_INVALID", fmt.Sprintf("operation effect requires one uniquely resolved operation, got %s", effect.Operation), effect.Span)
		}
		if effect.Effect == "InvalidatesBorrows" {
			var params []Param
			if effect.Signature == "template" || (effect.Signature == "" && env.templates[effect.Operation].Name != "") {
				params = env.templates[effect.Operation].Params
			} else {
				for _, fn := range env.functions[effect.Operation] {
					if effect.Signature == "" || evt1FunctionParamSignature(fn) == effect.Signature {
						params = fn.Params
					}
				}
			}
			found := false
			for _, param := range params {
				if param.Name == effect.Resource && param.Type.isReference() {
					found = true
				}
			}
			if !found {
				return nil, evt1Diagnostic("OPERATION_EFFECT_RESOURCE_INVALID", fmt.Sprintf("%s must name a reference parameter of %s", effect.Resource, effect.Operation), effect.Span)
			}
		}
		env.operationEffects[key] = effect
	}
	for _, fn := range module.ComptimeFns {
		if fn.Name == "dispatch" || fn.Name == "actuate" || fn.Name == "discard" || evt1IsNumericRoundOperation(fn.Name) {
			return nil, evt1Diagnostic("CV4268", fmt.Sprintf("%s is a compiler-owned operation name and cannot be redeclared", fn.Name), fn.Span)
		}
		if len(env.functions[fn.Name]) > 0 || env.templates[fn.Name].Name != "" || env.comptimeDecls[fn.Name].Name != "" || env.comptimeFunctions[fn.Name].Name != "" || env.automata[fn.Name].Name != "" {
			return nil, evt1Diagnostic("CV4214", fmt.Sprintf("comptime function %s conflicts with an existing symbol", fn.Name), fn.Span)
		}
		env.comptimeFunctions[fn.Name] = fn
	}
	if err := evt1PrepareExactCallableTypes(env, &module, typeNames); err != nil {
		return nil, err
	}
	for _, structDecl := range module.Structs {
		fields := map[string]Type{}
		for _, field := range structDecl.Fields {
			if _, exists := fields[field.Name]; exists {
				return nil, evt1Diagnostic("CV4124", fmt.Sprintf("duplicate field %s.%s", structDecl.Name, field.Name), field.Span)
			}
			if err := validateKnownType(env, field.Type, field.Span, "", false); err != nil {
				return nil, err
			}
			resolved, err := evt1ResolveType(env, nil, field.Type)
			if err != nil {
				if structDecl.Table && field.Type.Column {
					if diagnostic, ok := err.(Diagnostic); ok && (diagnostic.Code == "CV4221" || diagnostic.Code == "CV4222" || diagnostic.Code == "CV4223") {
						return nil, evt1Diagnostic("TABLE_CARDINALITY_INVALID", diagnostic.Message, diagnostic.Span)
					}
				}
				return nil, err
			}
			fields[field.Name] = resolved
		}
		for _, bit := range structDecl.BitFields {
			fields[bit.Name] = evt1BitFieldType(structDecl, bit)
		}
		env.fieldSets[structDecl.Name] = fields
		methodNames := map[string]bool{}
		for _, method := range structDecl.Methods {
			if methodNames[evt1FunctionParamSignature(method)] {
				return nil, evt1Diagnostic("CLASS_DUPLICATE_MEMBER", fmt.Sprintf("duplicate method %s.%s", structDecl.Name, method.Name), method.Span)
			}
			methodNames[evt1FunctionParamSignature(method)] = true
		}
	}
	for i, enumDecl := range module.Enums {
		seen := map[string]bool{}
		for j, variant := range enumDecl.Variants {
			if seen[variant.Name] {
				return nil, evt1Diagnostic("CV4100", fmt.Sprintf("duplicate variant %s::%s", enumDecl.Name, variant.Name), variant.Span)
			}
			seen[variant.Name] = true
			module.Enums[i].Variants[j].Tag = j
			for _, field := range variant.Payload {
				if err := validateKnownType(env, field.Type, field.Span, "", false); err != nil {
					return nil, err
				}
			}
		}
		env.enums[enumDecl.Name] = module.Enums[i]
	}
	if err := validateValueLayoutCycles(env); err != nil {
		return nil, err
	}
	if err := evt1AnalyzeLayouts(env, module.Layouts); err != nil {
		return nil, err
	}
	if err := evt1AnalyzeStreams(env, module.Streams); err != nil {
		return nil, err
	}
	for _, structDecl := range module.Structs {
		if err := evt1ValidateStructFieldEmbedding(env, structDecl); err != nil {
			return nil, err
		}
	}
	for _, enumDecl := range module.Enums {
		for _, variant := range enumDecl.Variants {
			for _, field := range variant.Payload {
				if field.Type.isReference() || evt1IsRefStructType(env, field.Type) {
					return nil, evt1Diagnostic("CV4525", fmt.Sprintf("enum payload %s::%s cannot contain lifetime-bound type %s", enumDecl.Name, variant.Name, field.Type.String()), field.Span)
				}
				if evt1IsImmovableValueType(env, field.Type) {
					return nil, evt1Diagnostic("CV4139", fmt.Sprintf("enum payload %s::%s cannot contain immovable type %s", enumDecl.Name, variant.Name, field.Type.String()), field.Span)
				}
				if !evt1TypeCopyable(env, field.Type) {
					return nil, evt1Diagnostic("CV4133", fmt.Sprintf("enum payload %s::%s cannot copy non-copyable type %s", enumDecl.Name, variant.Name, field.Type.String()), field.Span)
				}
			}
		}
	}
	if err := evt1ValidateAutomataDecls(env, module); err != nil {
		return nil, err
	}
	for _, conceptDecl := range module.Concepts {
		hasDeclarationParameter := false
		for _, parameter := range evt1ConceptParameters(conceptDecl) {
			if parameter.Kind == "declaration" {
				hasDeclarationParameter = true
			}
		}
		if conceptDecl.Interface && hasDeclarationParameter {
			return nil, evt1Diagnostic("CONCEPT_PARAMETER_CATEGORY_INVALID", "runtime interfaces require type parameters", conceptDecl.Span)
		}
		conceptParameterNames := make([]string, 0, len(evt1ConceptParameters(conceptDecl)))
		for _, parameter := range evt1ConceptParameters(conceptDecl) {
			conceptParameterNames = append(conceptParameterNames, parameter.Name)
		}
		conceptParameterSet := strings.Join(conceptParameterNames, "|")
		if err := evt1ValidateInnateConceptDecl(env, conceptDecl); err != nil {
			return nil, err
		}
		seenMembers := map[string]bool{}
		for _, req := range conceptDecl.Requirements {
			switch r := req.(type) {
			case *OperationRequirement:
				if hasDeclarationParameter {
					return nil, evt1Diagnostic("CONCEPT_REQUIREMENT_CATEGORY_INVALID", "declaration-subject concepts cannot require a runtime operation", r.Span)
				}
				key := "method:" + r.Name
				if seenMembers[key] {
					return nil, evt1Diagnostic("INTERFACE_DUPLICATE_MEMBER", fmt.Sprintf("duplicate requirement %s.%s", conceptDecl.Name, r.Name), r.Span)
				}
				seenMembers[key] = true
				operationParameterSet := conceptParameterSet
				for _, parameter := range r.GenericParams {
					operationParameterSet += "|" + parameter.Name
				}
				if err := validateKnownType(env, r.ReturnType, r.Span, operationParameterSet, false); err != nil {
					return nil, err
				}
				for _, param := range r.Params {
					if err := validateKnownType(env, param.Type, param.Span, operationParameterSet, false); err != nil {
						return nil, err
					}
				}
				if conceptDecl.Interface {
					if len(r.GenericParams) > 0 {
						return nil, evt1Diagnostic("INTERFACE_NOT_DYN_COMPATIBLE", "open generic runtime interface methods do not have a fixed witness shape", r.Span)
					}
					if len(r.Params) == 0 || !r.Params[0].Type.isReference() || r.Params[0].Type.Kind != TypeConceptParam || r.Params[0].Type.Name != conceptDecl.TypeParam {
						return nil, evt1Diagnostic("INTERFACE_NOT_DYN_COMPATIBLE", fmt.Sprintf("interface method %s must begin with ref %s self", r.Name, conceptDecl.TypeParam), r.Span)
					}
					if evt1TypeDependsOnParam(r.ReturnType, conceptDecl.TypeParam) {
						return nil, evt1Diagnostic("INTERFACE_NOT_DYN_COMPATIBLE", fmt.Sprintf("interface method %s cannot return the erased type", r.Name), r.Span)
					}
					for _, param := range r.Params[1:] {
						if evt1TypeDependsOnParam(param.Type, conceptDecl.TypeParam) {
							return nil, evt1Diagnostic("INTERFACE_NOT_DYN_COMPATIBLE", fmt.Sprintf("interface method %s cannot expose erased type %s outside its receiver", r.Name, conceptDecl.TypeParam), r.Span)
						}
					}
				}
			case *FieldRequirement:
				if hasDeclarationParameter {
					return nil, evt1Diagnostic("CONCEPT_REQUIREMENT_CATEGORY_INVALID", "declaration-subject concepts cannot require a runtime field", r.Span)
				}
				key := "field:" + r.Name
				if seenMembers[key] {
					return nil, evt1Diagnostic("INTERFACE_DUPLICATE_MEMBER", fmt.Sprintf("duplicate field requirement %s.%s", conceptDecl.Name, r.Name), r.Span)
				}
				seenMembers[key] = true
				if !conceptDecl.Interface {
					return nil, evt1Diagnostic("CV4147", "field requirements are restricted to interfaces", r.Span)
				}
				if err := validateKnownType(env, r.Type, r.Span, conceptDecl.TypeParam, false); err != nil {
					return nil, err
				}
				if evt1TypeDependsOnParam(r.Type, conceptDecl.TypeParam) {
					return nil, evt1Diagnostic("INTERFACE_NOT_DYN_COMPATIBLE", fmt.Sprintf("interface field %s cannot have erased type %s", r.Name, conceptDecl.TypeParam), r.Span)
				}
			case *PrerequisiteRequirement:
				prerequisite, ok := env.concepts[r.ConceptName]
				if !ok {
					return nil, evt1Diagnostic("CV4152", fmt.Sprintf("unknown prerequisite concept %s", r.ConceptName), r.Span)
				}
				if hasDeclarationParameter {
					if len(r.Arguments) != len(evt1ConceptParameters(prerequisite)) {
						return nil, evt1Diagnostic("CV4152", fmt.Sprintf("prerequisite %s expects %d argument(s), got %d", r.ConceptName, len(evt1ConceptParameters(prerequisite)), len(r.Arguments)), r.Span)
					}
					for i, argument := range r.Arguments {
						if argument.Kind != evt1ConceptParameters(prerequisite)[i].Kind {
							return nil, evt1Diagnostic("CONCEPT_ARGUMENT_CATEGORY_MISMATCH", fmt.Sprintf("prerequisite %s expects %s argument", r.ConceptName, evt1ConceptParameters(prerequisite)[i].Kind), argument.Span)
						}
						if argument.Kind == "declaration" {
							matched := false
							for _, parameter := range evt1ConceptParameters(conceptDecl) {
								if parameter.Kind == "declaration" && parameter.Name == argument.Declaration {
									matched = true
								}
							}
							if !matched {
								return nil, evt1Diagnostic("CONCEPT_DECLARATION_ARGUMENT_INVALID", fmt.Sprintf("%s is not a declaration parameter of %s", argument.Declaration, conceptDecl.Name), argument.Span)
							}
						} else if err := validateKnownType(env, argument.Type, argument.Span, conceptParameterSet, false); err != nil {
							return nil, err
						}
					}
					continue
				}
				arguments := evt1RequirementArguments(r)
				if len(arguments) != len(evt1ConceptParameters(prerequisite)) {
					return nil, evt1Diagnostic("CV4152", fmt.Sprintf("prerequisite %s expects %d argument(s), got %d", r.ConceptName, len(evt1ConceptParameters(prerequisite)), len(arguments)), r.Span)
				}
				for _, argument := range arguments {
					if err := validateKnownType(env, argument, r.Span, conceptParameterSet, false); err != nil {
						return nil, err
					}
				}
			case *CompilerAnalysisRequirement:
				if evt1DeclarationRequirementParameter(conceptDecl, r) {
					if !evt1IsDeclarationAnalysis(r.Analysis) {
						return nil, evt1Diagnostic("CONCEPT_DECLARATION_ANALYSIS_INVALID", fmt.Sprintf("%s is not a declaration-subject analysis", r.Analysis), r.Span)
					}
					continue
				}
				if r.Analysis == "Allocates" {
					if len(r.TypeArgs) != 0 || len(r.SubjectArgs) != 1 || len(r.Parameters) != 0 || evt1FindEffectRequirementOperation(conceptDecl, r.SubjectArgs[0].Name) == nil {
						return nil, evt1Diagnostic("INTERFACE_EFFECT_INVALID", "compiler.Allocates requires exactly one declared interface operation name", r.Span)
					}
					continue
				}
				analysis, ok := evt1SemanticAnalysisRegistry[r.Analysis]
				if !ok {
					return nil, evt1Diagnostic("CV4526", fmt.Sprintf("unknown compiler analysis %s", r.Analysis), r.Span)
				}
				if len(r.TypeArgs) != analysis.TypeArity || len(r.SubjectArgs) != analysis.SubjectArity || len(r.Parameters) != analysis.ParameterArity {
					return nil, evt1Diagnostic("CV4642", fmt.Sprintf("compiler analysis %s requires %d type argument(s), %d semantic subject(s), and %d parameter(s)", r.Analysis, analysis.TypeArity, analysis.SubjectArity, analysis.ParameterArity), r.Span)
				}
				if analysis.ValidateParameters != nil {
					if err := analysis.ValidateParameters(r.Parameters, r.Span); err != nil {
						return nil, err
					}
				}
				for _, arg := range r.TypeArgs {
					if err := validateKnownType(env, arg, r.Span, conceptParameterSet, false); err != nil {
						return nil, err
					}
				}
				if len(r.SubjectArgs) > 0 {
					if r.Analysis == "Outlives" && (r.SubjectArgs[0].Name == "result" || r.SubjectArgs[1].Name != "result") {
						return nil, evt1Diagnostic("CV4532", "Outlives requires a source parameter followed by result", r.Span)
					}
					if analysis.CheckSubjects == nil {
						return nil, evt1Diagnostic("CV4533", fmt.Sprintf("compiler analysis %s does not support semantic subjects", r.Analysis), r.Span)
					}
					if _, err := evt1FindRelationalRequirementOperation(conceptDecl, r.SubjectArgs, r.Span); err != nil {
						if r.Analysis != "Outlives" {
							return nil, evt1Diagnostic("CV4642", fmt.Sprintf("semantic subjects for %s do not identify one required operation", r.Analysis), r.Span)
						}
						return nil, err
					}
				}
			case *PredicateRequirement:
				if err := evt1ValidatePredicateRequirement(env, conceptDecl, r); err != nil {
					return nil, err
				}
			default:
				return nil, evt1Diagnostic("CV4147", "unsupported concept requirement", req.requirementSpan())
			}
		}
	}
	if err := validateConceptCycles(env); err != nil {
		return nil, err
	}
	if err := evt1RegisterSharedAccessFacts(env, module); err != nil {
		return nil, err
	}
	for _, templateDecl := range module.Templates {
		if err := validateTemplateSignature(env, templateDecl); err != nil {
			return nil, err
		}
		info, err := buildTemplateInfo(env, templateDecl)
		if err != nil {
			return nil, err
		}
		env.templateInfos[templateDecl.Name] = info
	}
	for _, fn := range module.Functions {
		if err := validateFunctionSignature(env, fn); err != nil {
			return nil, evt1WithGeneratedContext(err, fn)
		}
		if err := evt1ValidateExternCSignature(env, fn); err != nil {
			return nil, evt1WithGeneratedContext(err, fn)
		}
		if err := evt1ValidateCExport(env, fn); err != nil {
			return nil, evt1WithGeneratedContext(err, fn)
		}
		if err := evt1ValidateAsyncShape(fn); err != nil {
			return nil, evt1WithGeneratedContext(err, fn)
		}
	}
	if err := evt1ValidateTestMetadata(module); err != nil {
		return nil, err
	}
	if evt1AccessSummaryDemanded(module) {
		if err := evt1DeriveAccessSummaries(env, module); err != nil {
			return nil, err
		}
	}
	evt1DeriveResultProvenanceSummaries(env, module.Functions)
	evt1DeriveSemanticFactSummaries(env, module.Functions, module.Templates)
	for _, fn := range module.ComptimeFns {
		if err := validateFunctionSignature(env, fn); err != nil {
			return nil, err
		}
		if fn.Body == nil {
			return nil, evt1Diagnostic("CV4215", fmt.Sprintf("comptime function %s requires a body", fn.Name), fn.Span)
		}
		if fn.ReturnType.Name != "void" && !evt1IsComptimeType(env, fn.ReturnType) {
			return nil, evt1Diagnostic("CV4216", fmt.Sprintf("comptime return type %s is not supported", fn.ReturnType.String()), fn.ReturnType.Span)
		}
		for _, param := range fn.Params {
			if !evt1IsComptimeType(env, param.Type) {
				return nil, evt1Diagnostic("CV4216", fmt.Sprintf("comptime parameter type %s is not supported", param.Type.String()), param.Span)
			}
		}
	}
	for _, decl := range module.ComptimeDecls {
		if err := validateKnownType(env, decl.Type, decl.Span, "", false); err != nil {
			return nil, err
		}
		if !evt1IsComptimeType(env, decl.Type) {
			return nil, evt1Diagnostic("CV4216", fmt.Sprintf("comptime declaration type %s is not supported", decl.Type.String()), decl.Span)
		}
	}
	for _, templateDecl := range module.Templates {
		scope := evt1ModuleScope(env)
		for _, parameter := range templateDecl.Parameters {
			if parameter.Kind == "value" {
				scope.declare(parameter.Name, evt1ValueBinding{t: parameter.ValueType, mutable: false, state: evt1StorageInitialized, templateValue: true})
			}
		}
		resolvedReturn, err := evt1ResolveType(env, scope, templateDecl.ReturnType)
		if err != nil {
			return nil, err
		}
		scope.returnType = resolvedReturn
		scope.inAsync = templateDecl.Async
		scope.functionName = templateDecl.Name
		for paramIndex, param := range templateDecl.Params {
			resolvedParam, err := evt1ResolveType(env, scope, param.Type)
			if err != nil {
				return nil, err
			}
			parameterProvenance := evt1InitialParameterProvenance(env, resolvedParam, paramIndex, scope.depth)
			scope.declare(param.Name, evt1ValueBinding{
				t:          resolvedParam,
				mutable:    !param.Type.Const,
				state:      evt1StorageInitialized,
				provenance: parameterProvenance,
				spanFacts:  evt1ParameterSpanFacts(env, param.Name, resolvedParam, parameterProvenance),
				valueFacts: evt1ParameterSemanticValueFacts(env, param.Name, resolvedParam, parameterProvenance),
			})
		}
		if err := validateBlock(env, scope, resolvedReturn, *templateDecl.Body, env.templateInfos[templateDecl.Name], templateDecl.Comptime); err != nil {
			return nil, err
		}
		templateFn := FunctionDecl{Name: templateDecl.Name, Async: templateDecl.Async, ReturnType: templateDecl.ReturnType, Params: templateDecl.Params, Body: templateDecl.Body, Span: templateDecl.Span}
		if err := evt1ValidateAsyncShape(templateFn); err != nil {
			return nil, err
		}
	}
	for _, fn := range module.Functions {
		if fn.Body == nil {
			continue
		}
		scope := evt1ModuleScope(env)
		resolvedReturn, err := evt1ResolveType(env, nil, fn.ReturnType)
		if err != nil {
			return nil, err
		}
		scope.returnType = resolvedReturn
		scope.inAsync = fn.Async
		scope.functionName = fn.Name
		for paramIndex, param := range fn.Params {
			resolvedParam, err := evt1ResolveType(env, nil, param.Type)
			if err != nil {
				return nil, err
			}
			parameterProvenance := evt1InitialParameterProvenance(env, resolvedParam, paramIndex, scope.depth)
			scope.declare(param.Name, evt1ValueBinding{
				t:          resolvedParam,
				mutable:    !param.Type.Const,
				state:      evt1StorageInitialized,
				provenance: parameterProvenance,
				spanFacts:  evt1ParameterSpanFacts(env, param.Name, resolvedParam, parameterProvenance),
				valueFacts: evt1ParameterSemanticValueFacts(env, param.Name, resolvedParam, parameterProvenance),
			})
		}
		collectEscapedArmBindings(fn.Body, env)
		env.validatingMethod = fn.MethodOf
		env.validatingFunction = fn.Name
		env.validatingModule = fn.Module
		env.observationFunction = &fn
		scope.observationFunction = env.observationFunction
		if err := validateBlock(env, scope, resolvedReturn, *fn.Body, nil, false); err != nil {
			env.validatingMethod = ""
			env.validatingFunction = ""
			env.validatingModule = ""
			return nil, evt1WithGeneratedContext(err, fn)
		}
		if err := evt1ValidateAsyncPersistence(env, fn); err != nil {
			env.validatingMethod = ""
			env.validatingFunction = ""
			env.validatingModule = ""
			return nil, evt1WithGeneratedContext(err, fn)
		}
		env.validatingMethod = ""
		env.validatingFunction = ""
		env.validatingModule = ""
		env.observationFunction = nil
		completeControlFlowObservation(env, fn)
	}
	for _, fn := range module.ComptimeFns {
		scope := evt1ModuleScope(env)
		resolvedReturn, err := evt1ResolveType(env, nil, fn.ReturnType)
		if err != nil {
			return nil, err
		}
		scope.returnType = resolvedReturn
		for paramIndex, param := range fn.Params {
			resolvedParam, err := evt1ResolveType(env, nil, param.Type)
			if err != nil {
				return nil, err
			}
			parameterProvenance := evt1InitialParameterProvenance(env, resolvedParam, paramIndex, scope.depth)
			scope.declare(param.Name, evt1ValueBinding{
				t:          resolvedParam,
				mutable:    !param.Type.Const,
				state:      evt1StorageInitialized,
				comptime:   true,
				provenance: parameterProvenance,
				spanFacts:  evt1ParameterSpanFacts(env, param.Name, resolvedParam, parameterProvenance),
				valueFacts: evt1ParameterSemanticValueFacts(env, param.Name, resolvedParam, parameterProvenance),
			})
		}
		collectEscapedArmBindings(fn.Body, env)
		env.observationFunction = &fn
		scope.observationFunction = env.observationFunction
		if err := validateBlock(env, scope, resolvedReturn, *fn.Body, nil, true); err != nil {
			return nil, err
		}
		env.observationFunction = nil
		completeControlFlowObservation(env, fn)
	}
	if err := validateComptimeFunctionCycles(module, env); err != nil {
		return nil, err
	}
	for _, assertion := range module.Assertions {
		if evt1IsSharedAccessAnalysis(assertion.ConceptName) {
			continue // top-level synchronization requirements declare authority facts
		}
		conceptDecl, ok := env.concepts[assertion.ConceptName]
		if !ok {
			return nil, evt1Diagnostic("CV4151", fmt.Sprintf("unknown concept %s", assertion.ConceptName), assertion.Span)
		}
		declarationApplication := false
		for _, parameter := range evt1ConceptParameters(conceptDecl) {
			if parameter.Kind == "declaration" {
				declarationApplication = true
			}
		}
		for _, argument := range assertion.Arguments {
			if argument.Kind == "declaration" {
				declarationApplication = true
			}
		}
		if declarationApplication {
			if len(assertion.Arguments) != len(evt1ConceptParameters(conceptDecl)) {
				return nil, evt1Diagnostic("CV4151", fmt.Sprintf("concept %s expects %d argument(s), got %d", assertion.ConceptName, len(evt1ConceptParameters(conceptDecl)), len(assertion.Arguments)), assertion.Span)
			}
			subjects := make([]conceptAssertionSubject, 0, len(assertion.Arguments))
			for _, argument := range assertion.Arguments {
				if argument.Kind == "declaration" {
					subject, err := evt1ResolveConceptAssertionSubject(env, newEVT1Scope(nil), &NameExpr{Name: argument.Declaration, Span: argument.Span})
					if err != nil {
						return nil, err
					}
					subjects = append(subjects, subject)
				} else {
					if err := validateKnownType(env, argument.Type, argument.Span, "", false); err != nil {
						return nil, err
					}
					subjects = append(subjects, conceptAssertionSubject{description: ProofSubjectDescription{Kind: "type", Name: argument.Type.String(), Type: argument.Type.String()}, typeValue: argument.Type, span: argument.Span})
				}
			}
			graph, err := evt1BuildConceptAssertionGraph(env, assertion.ConceptName, nil, subjects, "top-level required concept", assertion.Span)
			if err != nil {
				return nil, err
			}
			env.proofGraphs = append(env.proofGraphs, graph)
			if graph.Outcome != FactProven {
				return nil, Diagnostic{Code: "CONCEPT_ASSERT_" + strings.ToUpper(string(graph.Outcome)), Message: fmt.Sprintf("%s %s", strings.ToUpper(string(graph.Outcome)), graph.Goal), Span: assertion.Span, Proof: &graph}
			}
			continue
		}
		arguments := assertion.TypeArgs
		if len(arguments) == 0 {
			arguments = []Type{assertion.ConcreteType}
		}
		if len(arguments) != len(evt1ConceptParameters(conceptDecl)) {
			return nil, evt1Diagnostic("CV4151", fmt.Sprintf("concept %s expects %d argument(s), got %d", assertion.ConceptName, len(evt1ConceptParameters(conceptDecl)), len(arguments)), assertion.Span)
		}
		for _, argument := range arguments {
			if err := validateKnownType(env, argument, assertion.Span, "", false); err != nil {
				return nil, err
			}
		}
		if err := checkConceptApplicationSatisfaction(env, assertion.ConceptName, arguments, nil, assertion.Span); err != nil {
			return nil, err
		}
	}
	if err := evt1EvaluateModuleComptime(env, module); err != nil {
		return nil, err
	}
	if err := evt1InstantiateGenericDrops(env); err != nil {
		return nil, err
	}
	if err := evt1ValidateGenericInstanceStructs(env, module); err != nil {
		return nil, err
	}
	if !env.innateAuthority {
		innate, err := evt1LoadInnate()
		if err != nil {
			return nil, err
		}
		if err := evt1ApplyInnateConcepts(env, module, innate); err != nil {
			return nil, err
		}
	}
	return env, nil
}

// evt1ValidateGenericInstanceStructs applies the declaration rules for
// structs to the closed generic instances this analysis materialized. Parse
// materializes them into the module only after analysis, and Generate
// re-analyzes the module with them in place; checking them here keeps
// `concept check` exactly as strict as code generation.
func evt1ValidateGenericInstanceStructs(env *semanticEnv, module Module) error {
	declared := map[string]bool{}
	for _, structDecl := range module.Structs {
		declared[structDecl.Name] = true
	}
	names := make([]string, 0, len(env.genericTypeInstances))
	for name := range env.genericTypeInstances {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		instance := env.genericTypeInstances[name]
		if declared[instance.Name] {
			continue
		}
		if err := evt1ValidateStructFieldEmbedding(env, instance); err != nil {
			return err
		}
	}
	return nil
}

func evt1ValidateStructFieldEmbedding(env *semanticEnv, structDecl StructDecl) error {
	for _, field := range structDecl.Fields {
		if field.Type.Kind == TypeCallable && field.Type.CallableProvenance != string(evt1ProvenanceStatic) && !structDecl.Ref {
			return evt1Diagnostic("CALLABLE_FIELD_REF_ESCAPE", fmt.Sprintf("unrestricted struct %s cannot contain lifetime-bound callable field %s; declare a ref struct", structDecl.Name, field.Name), field.Span)
		}
		if field.Type.isReference() && !structDecl.Ref {
			return evt1Diagnostic("CV4525", fmt.Sprintf("unrestricted struct %s cannot contain reference field %s; declare a ref struct", structDecl.Name, field.Name), field.Span)
		}
		if embedded, ok := env.structs[field.Type.valueType().Name]; ok && embedded.Ref && !structDecl.Ref {
			return evt1Diagnostic("CV4525", fmt.Sprintf("unrestricted struct %s cannot contain lifetime-bound ref struct field %s", structDecl.Name, field.Name), field.Span)
		}
	}
	return nil
}

func evt1OperationEffectKey(operation string, signature string) string {
	if signature == "" {
		return operation
	}
	return operation + "|" + signature
}

func evt1OperationEffectForFunction(env *semanticEnv, fn FunctionDecl) (OperationEffectDecl, bool) {
	if effect, ok := env.operationEffects[evt1OperationEffectKey(fn.Name, evt1FunctionParamSignature(fn))]; ok {
		return effect, true
	}
	effect, ok := env.operationEffects[fn.Name]
	return effect, ok
}

func evt1InvalidatingEffect(env *semanticEnv, operation, signature string) (OperationEffectDecl, bool) {
	if effect, ok := env.operationEffects[evt1OperationEffectKey(operation, signature)+"|InvalidatesBorrows"]; ok {
		return effect, true
	}
	effect, ok := env.operationEffects[operation+"|InvalidatesBorrows"]
	return effect, ok
}

func evt1DestructiveConflictDiagnostic(env *semanticEnv, effect OperationEffectDecl, borrowedName string, binding evt1ValueBinding, resource string, span Span) error {
	goal := "SafeInvalidation(" + effect.Operation + "," + resource + ")"
	graph := ProofGraph{Schema: ProofSchema, Source: env.sourcePath, Goal: goal, Outcome: FactDisproven, Subjects: []ProofSubjectDescription{{Kind: "resource", Name: resource}, {Kind: "value", Name: borrowedName, Type: binding.t.String()}}, Reason: "destructive operation conflicts with live resource borrow", SourceSpan: span}
	root := graph.addNode(ProofGoal, goal, "call-site safety", FactDisproven, FactOriginCompilerAnalysis, span)
	origin := FactOriginDeclaredEffect
	if effect.Origin == string(FactOriginModuleSummaryEffect) {
		origin = FactOriginModuleSummaryEffect
	} else if effect.Origin == string(FactOriginDeclaredForeign) {
		origin = FactOriginDeclaredForeign
	}
	declared := graph.addNode(ProofKnownFact, effect.Operation+" InvalidatesBorrows("+effect.Resource+")", "operation contract", FactProven, origin, effect.Span)
	borrow := graph.addNode(ProofKnownFact, borrowedName+" borrows "+resource, "live scoped authority", FactProven, FactOriginControlFlow, binding.declarationSpan)
	graph.addEdge(root, declared, ProofDependsOn)
	graph.addEdge(root, borrow, ProofDependsOn)
	graph.addEdge(declared, borrow, ProofConflictsWith)
	graph.normalize()
	return Diagnostic{Code: "DESTRUCTIVE_ACCESS_WITH_LIVE_BORROW", Message: fmt.Sprintf("cannot call %s while %s borrows storage from %s; the operation may invalidate that borrow", effect.Operation, borrowedName, resource), Span: span, Proof: &graph}
}

func evt1CarriesInvalidatableReference(env *semanticEnv, t Type) bool {
	resourceTypes := map[string]bool{}
	for _, effect := range env.operationEffects {
		if effect.Effect != "InvalidatesBorrows" {
			continue
		}
		for _, fn := range env.functions[effect.Operation] {
			if effect.Signature != "" && effect.Signature != evt1FunctionParamSignature(fn) {
				continue
			}
			for _, param := range fn.Params {
				if param.Name == effect.Resource {
					resourceTypes[param.Type.valueType().Name] = true
				}
			}
		}
		if template := env.templates[effect.Operation]; template.Name != "" {
			for _, param := range template.Params {
				if param.Name == effect.Resource {
					resourceTypes[param.Type.valueType().Name] = true
				}
			}
		}
	}
	seen := map[string]bool{}
	var visit func(Type) bool
	visit = func(current Type) bool {
		current = evt1CanonicalType(env, current)
		if current.isReference() && resourceTypes[current.valueType().Name] {
			return true
		}
		name := current.valueType().String()
		if seen[name] {
			return false
		}
		seen[name] = true
		if !evt1IsRefStructType(env, current) {
			return false
		}
		fields, _, err := evt1FieldSet(env, nil, current)
		if err != nil {
			return false
		}
		for _, field := range fields {
			if visit(field) {
				return true
			}
		}
		return false
	}
	return visit(t)
}

func evt1CheckInvalidatingCall(env *semanticEnv, scope *evt1Scope, operation, signature string, params []Param, args []Expr, span Span, templateInfo *evt1TemplateInfo) error {
	effect, declared := evt1InvalidatingEffect(env, operation, signature)
	if !declared {
		return nil
	}
	index := -1
	for i, param := range params {
		if param.Name == effect.Resource {
			index = i
			break
		}
	}
	if index < 0 || index >= len(args) {
		return evt1Diagnostic("OPERATION_EFFECT_RESOURCE_INVALID", "destructive operation resource parameter is unavailable at this call", span)
	}
	resource := args[index]
	if ref, ok := resource.(*RefExpr); ok {
		resource = ref.Value
	}
	var paths []string
	if name, ok := resource.(*NameExpr); ok {
		// A reference alias names its referent. A value that merely contains
		// references is still a distinct resource: invalidating that value's
		// derived borrows does not invalidate its referenced allocator.
		if binding, found := scope.lookup(name.Name); found && binding.t.isReference() && len(binding.objectBorrows) != 0 {
			paths = append(paths, binding.objectBorrows...)
		}
	}
	if len(paths) == 0 {
		if place, err := validateAssignable(env, scope, resource, templateInfo); err == nil {
			paths = append(paths, evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...)))
		}
	}
	for current := scope; current != nil; current = current.parent {
		names := make([]string, 0, len(current.values))
		for name := range current.values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			binding := current.values[name]
			if binding.state != evt1StorageInitialized {
				continue
			}
			for _, borrowed := range binding.objectBorrows {
				for _, path := range paths {
					if evt1BorrowPathsOverlap(path, borrowed) {
						return evt1DestructiveConflictDiagnostic(env, effect, name, binding, path, span)
					}
				}
				if len(paths) == 0 {
					return evt1Diagnostic("DESTRUCTIVE_ACCESS_UNKNOWN_RESOURCE", fmt.Sprintf("cannot prove %s targets storage separate from live borrow %s", operation, name), span)
				}
			}
		}
	}
	currentOperation := scope.functionName
	currentSignature := ""
	if templateInfo != nil {
		currentOperation, currentSignature = templateInfo.Decl.Name, "template"
	} else if currentOperation != "" && env.templates[currentOperation].Name != "" {
		currentSignature = "template"
	} else if currentOperation != "" && len(env.functions[currentOperation]) == 1 {
		currentSignature = evt1FunctionParamSignature(env.functions[currentOperation][0])
	}
	if currentOperation != "" && currentOperation != operation {
		for _, path := range paths {
			root := strings.Split(path, ".")[0]
			binding, found := scope.lookup(root)
			if !found || binding.provenance.Kind != evt1ProvenanceParameter {
				continue
			}
			propagated, ok := evt1InvalidatingEffect(env, currentOperation, currentSignature)
			if !ok || propagated.Resource != root {
				return evt1Diagnostic("DESTRUCTIVE_EFFECT_NOT_PROPAGATED", fmt.Sprintf("%s may invalidate borrows from parameter %s; declare compiler.InvalidatesBorrows(%s, %s)", currentOperation, root, currentOperation, root), span)
			}
		}
	}
	return nil
}

func evt1InstantiateGenericDrops(env *semanticEnv) error {
	decl, found := env.templates["Drop"]
	if !found || len(decl.Params) != 1 || !decl.Params[0].Type.isOwned() || len(decl.Parameters) == 0 {
		return nil
	}
	parameterType := decl.Params[0].Type.valueType()
	var identities []string
	for identity := range env.genericTypeApplications {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	for _, identity := range identities {
		application := env.genericTypeApplications[identity]
		if parameterType.Name != application.Name || len(application.TypeArgs) != len(decl.Parameters) {
			continue
		}
		open := false
		for _, argument := range application.TypeArgs {
			if argument.Kind == TypeConceptParam || evt1TypeDependsOnAnyParameter(argument, decl.Parameters) {
				open = true
			}
		}
		if open {
			continue
		}
		instance, err := instantiateTemplateArgs(env, "Drop", application.TypeArgs, application.Span)
		if err != nil {
			return err
		}
		duplicate := false
		for _, existing := range env.functions["Drop"] {
			if evt1FunctionParamSignature(existing) == evt1FunctionParamSignature(instance.Function) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			env.functions["Drop"] = append(env.functions["Drop"], instance.Function)
		}
	}
	return nil
}

func evt1ModuleScope(env *semanticEnv) *evt1Scope {
	scope := newEVT1Scope(nil)
	for _, decl := range env.comptimeDecls {
		resolved := evt1CanonicalType(env, decl.Type)
		if next, err := evt1ResolveType(env, nil, resolved); err == nil {
			resolved = next
		}
		scope.declare(decl.Name, evt1ValueBinding{
			t:        resolved,
			mutable:  false,
			comptime: true,
		})
	}
	return scope
}

func validateComptimeFunctionCycles(module Module, env *semanticEnv) error {
	graph := map[string][]string{}
	for _, fn := range module.ComptimeFns {
		if fn.Body == nil {
			continue
		}
		seen := map[string]bool{}
		for _, callee := range evt1CollectComptimeCallsFromBlock(*fn.Body, env) {
			if !seen[callee] {
				graph[fn.Name] = append(graph[fn.Name], callee)
				seen[callee] = true
			}
		}
	}
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var dfs func(name string, path []string) error
	dfs = func(name string, path []string) error {
		if visiting[name] {
			cycle := append(append([]string{}, path...), name)
			start := 0
			for i, step := range cycle {
				if step == name {
					start = i
					break
				}
			}
			// Recursion is admitted when every function on the cycle states
			// its bound, as a comptime while does.
			bounded := true
			for _, step := range cycle[start:] {
				bounded = bounded && env.comptimeFunctions[step].RecursionBound > 0
			}
			if bounded {
				return nil
			}
			return evt1Diagnostic("CV4217", "comptime recursion requires an explicit bound on every function in the cycle, such as `comptime int F(int n) bounded(8)`: "+strings.Join(cycle[start:], " -> "), env.comptimeFunctions[name].Span)
		}
		if visited[name] {
			return nil
		}
		visiting[name] = true
		visited[name] = true
		for _, callee := range graph[name] {
			if err := dfs(callee, append(path, name)); err != nil {
				return err
			}
		}
		visiting[name] = false
		return nil
	}
	for _, fn := range module.ComptimeFns {
		if err := dfs(fn.Name, nil); err != nil {
			return err
		}
	}
	return nil
}

func evt1CollectComptimeCallsFromBlock(block Block, env *semanticEnv) []string {
	var out []string
	for _, stmt := range block.Statements {
		switch s := stmt.(type) {
		case *VarDecl:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Value, env)...)
		case *InstanceDecl:
			continue
		case *AssignStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Target, env)...)
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Value, env)...)
		case *ReturnStmt:
			if s.Value != nil {
				out = append(out, evt1CollectComptimeCallsFromExpr(s.Value, env)...)
			}
		case *ExprStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Value, env)...)
		case *StaticAssertStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Condition, env)...)
			if s.Message != nil {
				out = append(out, evt1CollectComptimeCallsFromExpr(s.Message, env)...)
			}
		case *MatchStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Subject, env)...)
			for _, arm := range s.Arms {
				out = append(out, evt1CollectComptimeCallsFromBlock(arm.Block, env)...)
			}
		case *WhileStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Condition, env)...)
			if s.Bound != nil {
				out = append(out, evt1CollectComptimeCallsFromExpr(s.Bound, env)...)
			}
			out = append(out, evt1CollectComptimeCallsFromBlock(s.Body, env)...)
			if s.Else != nil {
				out = append(out, evt1CollectComptimeCallsFromBlock(*s.Else, env)...)
			}
		case *ForeachStmt:
			out = append(out, evt1CollectComptimeCallsFromExpr(s.Source, env)...)
			out = append(out, evt1CollectComptimeCallsFromBlock(s.Body, env)...)
		case *Block:
			out = append(out, evt1CollectComptimeCallsFromBlock(*s, env)...)
		}
	}
	return out
}

func evt1CollectComptimeCallsFromExpr(expr Expr, env *semanticEnv) []string {
	switch e := expr.(type) {
	case *ParenExpr:
		return evt1CollectComptimeCallsFromExpr(e.Value, env)
	case *UnaryExpr:
		return evt1CollectComptimeCallsFromExpr(e.Value, env)
	case *BindExpr:
		return evt1CollectComptimeCallsFromExpr(e.Source, env)
	case *FieldExpr:
		return evt1CollectComptimeCallsFromExpr(e.Receiver, env)
	case *IndexExpr:
		out := evt1CollectComptimeCallsFromExpr(e.Base, env)
		for _, index := range evt1StorageIndices(e) {
			out = append(out, evt1CollectComptimeCallsFromExpr(index, env)...)
		}
		return out
	case *BinaryExpr:
		return append(evt1CollectComptimeCallsFromExpr(e.Left, env), evt1CollectComptimeCallsFromExpr(e.Right, env)...)
	case *CallExpr:
		var out []string
		if _, ok := env.comptimeFunctions[e.Callee]; ok {
			out = append(out, e.Callee)
		}
		for _, arg := range e.Args {
			out = append(out, evt1CollectComptimeCallsFromExpr(arg, env)...)
		}
		return out
	case *TemplateCallExpr:
		var out []string
		for _, arg := range e.Args {
			out = append(out, evt1CollectComptimeCallsFromExpr(arg, env)...)
		}
		return out
	case *ConstructExpr:
		var out []string
		for _, arg := range e.Args {
			out = append(out, evt1CollectComptimeCallsFromExpr(arg, env)...)
		}
		return out
	case *StructConstructExpr:
		var out []string
		for _, arg := range e.Args {
			out = append(out, evt1CollectComptimeCallsFromExpr(arg, env)...)
		}
		return out
	case *WithExpr:
		out := evt1CollectComptimeCallsFromExpr(e.Base, env)
		for _, update := range e.Updates {
			out = append(out, evt1CollectComptimeCallsFromExpr(update.Value, env)...)
		}
		return out
	case *ArrayLiteralExpr:
		var out []string
		for _, arg := range e.Elements {
			out = append(out, evt1CollectComptimeCallsFromExpr(arg, env)...)
		}
		return out
	case *RepeatInitializer:
		out := evt1CollectComptimeCallsFromExpr(e.Value, env)
		if e.Count != nil {
			out = append(out, evt1CollectComptimeCallsFromExpr(e.Count, env)...)
		}
		return out
	case *MatchExpr:
		out := evt1CollectComptimeCallsFromExpr(e.Subject, env)
		for _, arm := range e.Arms {
			out = append(out, evt1CollectComptimeCallsFromExpr(arm.Value, env)...)
		}
		return out
	case *IfExpr:
		out := evt1CollectComptimeCallsFromExpr(e.Condition, env)
		out = append(out, evt1CollectComptimeCallsFromExpr(e.Then, env)...)
		out = append(out, evt1CollectComptimeCallsFromExpr(e.Else, env)...)
		return out
	default:
		return nil
	}
}

func validateFunctionSignature(env *semanticEnv, fn FunctionDecl) error {
	if _, _, err := evt1MachineIntrinsic(fn); err != nil {
		return err
	}
	if !fn.Comptime {
		if err := evt1RejectComptimeOnlyType(env, fn.ReturnType, fn.Span, "runtime return type"); err != nil {
			return err
		}
		for _, param := range fn.Params {
			if err := evt1RejectComptimeOnlyType(env, param.Type, param.Span, "runtime parameter "+param.Name+" of type"); err != nil {
				return err
			}
		}
	}
	if err := validateKnownType(env, fn.ReturnType, fn.Span, "", false); err != nil {
		return err
	}
	if err := validateByValueBoundary(env, fn.ReturnType, fn.Span, "return"); err != nil {
		return err
	}
	for _, param := range fn.Params {
		if err := validateKnownType(env, param.Type, param.Span, "", false); err != nil {
			return err
		}
		if err := validateByValueBoundary(env, param.Type, param.Span, "parameter"); err != nil {
			return err
		}
	}
	return nil
}

func evt1ValidateExternCSignature(env *semanticEnv, fn FunctionDecl) error {
	if fn.ExternABI == "" {
		return nil
	}
	compatible := func(t Type) (bool, string) {
		if evt1IsSpanType(t) {
			element := evt1CanonicalType(env, evt1SpanElement(t).valueType())
			if ok, reason := evt1CABIValue(env, element, map[string]bool{}); !ok {
				return false, "span element " + element.String() + ": " + reason
			}
			return true, ""
		}
		if t.PointerTo != nil {
			base := *t.PointerTo
			if base.PointerTo == nil && base.ArrayElem == nil && (base.Kind == TypeBuiltin || base.Name == "void") {
				return true, ""
			}
			return false, "pointer pointee has no supported foreign representation"
		}
		if t.isBorrowLike() || t.Kind == TypeDyn || t.Kind == TypeAsync || t.Kind == TypeCallable || t.Kind == TypeCallback || t.ArrayElem != nil || len(t.TypeArgs) != 0 {
			return false, "type has runtime, borrowed, or array representation"
		}
		if _, ok := evt1BuiltinDefinition(t.Name); ok {
			return true, ""
		}
		if _, ok := env.enums[t.Name]; ok {
			return false, "enum lacks an explicit fixed underlying C representation"
		}
		return evt1CABIValue(env, t, map[string]bool{})
	}
	if evt1IsSpanType(fn.ReturnType) {
		return evt1Diagnostic("EXTERN_C_ABI_TYPE_INVALID", fmt.Sprintf("cannot return %s across extern C: a foreign function cannot hand back a borrowed view", fn.ReturnType.String()), fn.ReturnType.Span)
	}
	if ok, reason := compatible(fn.ReturnType); !ok {
		return evt1Diagnostic("EXTERN_C_ABI_TYPE_INVALID", fmt.Sprintf("cannot return %s by value across extern C: %s", fn.ReturnType.String(), reason), fn.ReturnType.Span)
	}
	for _, param := range fn.Params {
		if ok, reason := compatible(param.Type); !ok {
			return evt1Diagnostic("EXTERN_C_ABI_TYPE_INVALID", fmt.Sprintf("cannot pass %s by value across extern C: %s", param.Type.String(), reason), param.Span)
		}
	}
	return nil
}

// A C ABI value has no hidden ownership or runtime representation. The C11
// backend emits the same field order and native compiler handles call lowering.
func evt1CABIValue(env *semanticEnv, t Type, visiting map[string]bool) (bool, string) {
	if t.isBorrowLike() || t.isOwned() || t.PointerTo != nil {
		return false, "borrowed, owned, or pointer fields need a separate explicit foreign contract"
	}
	if t.ArrayElem != nil {
		if evt1StorageHasRuntimeShape(t) {
			return false, "array extent is not fixed"
		}
		return evt1CABIValue(env, *t.ArrayElem, visiting)
	}
	if len(t.TypeArgs) != 0 || t.Kind == TypeDyn || t.Kind == TypeCallable || t.Kind == TypeCallback || t.Kind == TypeAsync {
		return false, "field has no fixed C value representation"
	}
	switch t.Name {
	case "int", "uint", "uint8", "uint16", "uint32", "byte", "uint64", "usize", "isize", "float", "double":
		return true, ""
	}
	if evt1IsHandle(env, t) {
		return true, ""
	}
	decl, ok := env.structs[t.Name]
	if !ok {
		return false, "type is not a supported C scalar or aggregate"
	}
	if !evt1HasCRepr(decl.Attributes) {
		return false, "aggregate lacks [[repr(C)]]"
	}
	if !decl.Record || decl.Ref || decl.Immovable || decl.Class || decl.Table || len(decl.Fields) == 0 {
		return false, "repr(C) requires a nonempty record struct"
	}
	if visiting[t.Name] {
		return false, "recursive value layout"
	}
	visiting[t.Name] = true
	defer delete(visiting, t.Name)
	for _, field := range decl.Fields {
		if ok, reason := evt1CABIValue(env, field.Type, visiting); !ok {
			return false, "field " + field.Name + ": " + reason
		}
	}
	// A Drop of its own or of any field: C would copy the value and never
	// run the release.
	if evt1StorageElementHasDrop(env, t.valueType()) {
		return false, "aggregate carries destruction authority"
	}
	return true, ""
}

func evt1HasCRepr(attributes []Attribute) bool {
	for _, attribute := range attributes {
		if attribute.Name == "repr" && len(attribute.Args) == 1 {
			if name, ok := attribute.Args[0].(*NameExpr); ok && name.Name == "C" {
				return true
			}
		}
	}
	return false
}

func validateTemplateSignature(env *semanticEnv, templateDecl TemplateDecl) error {
	parameterSet := templateDecl.TypeParam
	if len(templateDecl.Parameters) > 0 {
		var names []string
		for _, parameter := range templateDecl.Parameters {
			if parameter.Kind == "type" {
				names = append(names, parameter.Name)
			} else if parameter.ValueType.Name != "usize" || parameter.ValueType.Quantity != nil {
				return evt1Diagnostic("CV4165", fmt.Sprintf("non-type template parameter %s must use dimensionless usize in R6g", parameter.Name), parameter.Span)
			}
		}
		parameterSet = strings.Join(names, "|")
	}
	if templateDecl.Constraint.ConceptName != "" {
		constraintConcept, ok := env.concepts[templateDecl.Constraint.ConceptName]
		if !ok {
			return evt1Diagnostic("CV4169", fmt.Sprintf("unknown concept %s in template constraint", templateDecl.Constraint.ConceptName), templateDecl.Constraint.Span)
		}
		arguments := evt1ConstraintArguments(templateDecl.Constraint)
		if len(arguments) != len(evt1ConceptParameters(constraintConcept)) {
			return evt1Diagnostic("CV4171", fmt.Sprintf("template constraint %s expects %d argument(s), got %d", templateDecl.Constraint.ConceptName, len(evt1ConceptParameters(constraintConcept)), len(arguments)), templateDecl.Constraint.Span)
		}
		for _, argument := range arguments {
			if err := validateKnownType(env, argument, templateDecl.Constraint.Span, parameterSet, false); err != nil {
				return evt1Diagnostic("CV4170", fmt.Sprintf("template constraint %s has invalid argument %s", templateDecl.Constraint.ConceptName, argument.String()), templateDecl.Constraint.Span)
			}
		}
	}
	if err := validateKnownType(env, templateDecl.ReturnType, templateDecl.ReturnType.Span, parameterSet, false); err != nil {
		return err
	}
	if err := validateTemplateByValueBoundary(env, templateDecl.ReturnType, templateDecl.Span, "return", templateDecl.TypeParam); err != nil {
		return err
	}
	for _, param := range templateDecl.Params {
		if err := validateKnownType(env, param.Type, param.Span, parameterSet, false); err != nil {
			return err
		}
		if err := validateTemplateByValueBoundary(env, param.Type, param.Span, "parameter", templateDecl.TypeParam); err != nil {
			return err
		}
	}
	return nil
}

func validateByValueBoundary(env *semanticEnv, t Type, span Span, context string) error {
	if t.isBorrowLike() {
		return nil
	}
	if evt1IsImmovableValueType(env, t) {
		switch context {
		case "parameter":
			return evt1Diagnostic("CV4136", fmt.Sprintf("immovable type %s cannot be passed by value", t.String()), span)
		case "return":
			return evt1Diagnostic("CV4137", fmt.Sprintf("immovable type %s cannot be returned by value", t.String()), span)
		}
	}
	return nil
}

func validateTemplateByValueBoundary(env *semanticEnv, t Type, span Span, context, typeParam string) error {
	if evt1TypeDependsOnParam(t, typeParam) {
		return nil
	}
	return validateByValueBoundary(env, t, span, context)
}

func collectEscapedArmBindings(block *Block, env *semanticEnv) {
	for _, stmt := range block.Statements {
		switch s := stmt.(type) {
		case *MatchStmt:
			for _, arm := range s.Arms {
				for _, binding := range arm.Pattern.Bindings {
					env.escapedArmBinding[binding] = arm.Pattern.Span
				}
				collectEscapedArmBindings(&arm.Block, env)
			}
		case *Block:
			collectEscapedArmBindings(s, env)
		case *IfStmt:
			collectEscapedArmBindings(&s.Then, env)
			if s.Else != nil {
				collectEscapedArmBindings(s.Else, env)
			}
		}
	}
}

func validateBlock(env *semanticEnv, scope *evt1Scope, returnType Type, block Block, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	local := newEVT1Scope(scope)
	local.context = evt1ExpressionContext(templateInfo, inComptimeFn)
	if !inComptimeFn && local.staticExpansion == nil && evt1BlockHasStaticControl(block) {
		local.staticExpansion = newEVT1ComptimeState(env)
		if err := local.staticExpansion.push("static expansion " + local.functionName); err != nil {
			return err
		}
	}
	for statementIndex, stmt := range block.Statements {
		if !inComptimeFn {
			if expanded, handled, err := evt1ExpandStaticControl(env, local, stmt, templateInfo); handled {
				if err != nil {
					return err
				}
				if expanded == nil { // An open generic retains the parsed control.
					continue
				}
				block.Statements[statementIndex] = expanded
				stmt = expanded
			}
		}
		if local.staticExpansion != nil {
			if err := local.staticExpansion.spend(stmt.statementSpan(), 1); err != nil {
				return err
			}
		}
		switch s := stmt.(type) {
		case *AsmStmt:
			if err := evt1ValidateAsmStmt(env, local, s, inComptimeFn); err != nil {
				return err
			}
		case *VarDecl:
			typeParam := ""
			if templateInfo != nil {
				typeParam = templateInfo.Decl.TypeParam
			}
			if s.InlineTensor != nil {
				resolvedType, facts, err := validateInlineTensorDeclaration(env, local, s, templateInfo, inComptimeFn)
				if err != nil {
					return err
				}
				s.Type = resolvedType
				local.declare(s.Name, evt1ValueBinding{
					t: resolvedType, mutable: !s.Const, state: evt1StorageInitialized, comptime: inComptimeFn,
					provenance: evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: local.depth}, tensorFacts: facts,
					source: s.Value, declarationSpan: s.Span,
				})
				continue
			}
			if s.Type.Kind == TypeInferred && s.Comptime {
				valueType, err := validateExpr(env, local, s.Value, templateInfo, true)
				if err != nil {
					return err
				}
				if !evt1IsComptimeType(env, valueType) {
					return evt1Diagnostic("CV4216", fmt.Sprintf("comptime auto initializer type %s is not supported", valueType.String()), s.Span)
				}
				dependent, err := evt1StaticControlDependencies(local, s.Value, templateInfo)
				if err != nil {
					return err
				}
				if dependent {
					local.declare(s.Name, evt1ValueBinding{t: valueType, mutable: false, comptime: true, source: s.Value, state: evt1StorageInitialized})
					continue
				}
				s.Type = valueType
			}
			if s.Type.Kind == TypeInferred {
				valueType, err := validateExpr(env, local, s.Value, templateInfo, inComptimeFn)
				if err != nil {
					return err
				}
				if valueType.Kind != TypeCallable {
					return evt1Diagnostic("CV4009", "inferred locals are bounded to concrete callable initializers", s.Span)
				}
				if _, copiesNamedCallable := s.Value.(*NameExpr); copiesNamedCallable && !evt1TypeCopyable(env, valueType) {
					return evt1Diagnostic("CV4501", fmt.Sprintf("copy of non-copyable callable %s requires move", valueType.String()), s.Value.exprSpan())
				}
				s.Type = valueType
				valueFacts := evt1SemanticFactsForExpr(env, local, s.Value, valueType)
				local.declare(s.Name, evt1ValueBinding{t: valueType, mutable: !s.Const, state: evt1StorageInitialized, provenance: evt1ExprProvenance(env, local, s.Value), valueFacts: valueFacts, source: s.Value, declarationSpan: s.Span})
				evt1RecordTransportedFacts(env, local.functionName, s.Name, valueType, valueFacts, s.Span)
				continue
			}
			if err := validateKnownType(env, s.Type, s.Span, typeParam, false); err != nil {
				return err
			}
			resolvedType, err := evt1ResolveType(env, local, s.Type)
			if err != nil {
				return err
			}
			if !inComptimeFn && !s.Comptime {
				if err := evt1RejectComptimeOnlyType(env, resolvedType, s.Span, "runtime local "+s.Name+" of type"); err != nil {
					return err
				}
			}
			s.Type = resolvedType
			if resolvedType.Kind == TypeDyn {
				if err := evt1PrepareDynInitializer(env, resolvedType, s.Value, s.Span); err != nil {
					return err
				}
			}
			_, bindingRuntimeStorage := s.Value.(*BindExpr)
			if evt1StorageHasRuntimeShape(resolvedType) && !inComptimeFn && !s.Comptime && !(resolvedType.isReference() && bindingRuntimeStorage) &&
				!(templateInfo != nil && evt1StorageShapeDependsOnlyOnGenericValues(resolvedType, templateInfo.Decl.Parameters)) {
				code := "CV4558"
				family := "array"
				if resolvedType.StorageKind == StorageNDArray {
					code = "CV4559"
					family = "ndarray"
				}
				return evt1Diagnostic(code, fmt.Sprintf("runtime %s %s requires explicit storage; shape does not allocate", family, resolvedType.String()), s.Span)
			}
			if s.Value == nil {
				return evt1Diagnostic("CV4560", fmt.Sprintf("fixed storage local %s requires an initializer", s.Name), s.Span)
			}
			valueType, err := validateExprAgainstExpected(env, local, s.Value, resolvedType, templateInfo, inComptimeFn || s.Comptime)
			if err != nil {
				return err
			}
			if call, ok := s.Value.(*CallExpr); ok && evt1IsTensorType(resolvedType) && call.TensorFacts != nil && call.TensorFacts.Mutability == "readonly" {
				resolvedType.Const = true
				s.Type = resolvedType
				valueType.Const = true
			}
			if !evt1TypesCompatible(env, resolvedType, valueType, typeParam) {
				if binary, ok := s.Value.(*BinaryExpr); ok && binary.Tensor != nil && binary.Tensor.Kind == "tensor_scalar_contract" {
					return evt1Diagnostic("CV4632", fmt.Sprintf("tensor scalar contraction produces %s but destination is %s", valueType.String(), resolvedType.String()), s.Value.exprSpan())
				}
				return evt1Diagnostic("CV4106", fmt.Sprintf("constructor or initializer for %s expected %s but got %s", s.Name, resolvedType.String(), valueType.String()), s.Value.exprSpan())
			}
			if resolvedType.Kind == TypeAsync && valueType.AsyncOrigin != "" {
				resolvedType.AsyncOrigin = valueType.AsyncOrigin
				s.Type = resolvedType
			}
			if resolvedType.Kind == TypeAsync {
				if _, named := s.Value.(*NameExpr); named {
					return evt1Diagnostic("ASYNC_COPY_INVALID", "active Async values are movable-only; use move to transfer the operation", s.Value.exprSpan())
				}
			}
			if !s.Comptime && valueType.isOwned() && !evt1CanTransferInitialize(env, resolvedType, s.Value) && !evt1TypeDependsOnParam(valueType, typeParam) {
				return evt1Diagnostic("CV4501", fmt.Sprintf("copy of non-copyable type %s requires move", valueType.String()), s.Value.exprSpan())
			}
			if !s.Comptime && !evt1CanTransferInitialize(env, resolvedType, s.Value) && !evt1TypeCopyable(env, resolvedType) && !evt1TypeDependsOnParam(resolvedType, typeParam) {
				if evt1IsImmovableValueType(env, resolvedType) {
					return evt1Diagnostic("CV4134", fmt.Sprintf("immovable value %s must be constructed directly in final storage", resolvedType.String()), s.Span)
				}
				return evt1Diagnostic("CV4133", fmt.Sprintf("copy of non-copyable type %s is not allowed", resolvedType.String()), s.Span)
			}
			if s.Comptime {
				if !evt1IsComptimeType(env, resolvedType) {
					return evt1Diagnostic("CV4216", fmt.Sprintf("comptime declaration type %s is not supported", resolvedType.String()), s.Span)
				}
				value, err := evt1EvalExprTyped(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(local, env), s.Value, &resolvedType)
				if err != nil {
					return err
				}
				local.declare(s.Name, evt1ValueBinding{t: resolvedType, mutable: false, comptime: true, hasValue: true, value: value})
				continue
			}
			provenance := evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: local.depth, Scoped: resolvedType.Scoped}
			if resolvedType.isReference() || evt1IsRefStructType(env, resolvedType) || resolvedType.Kind == TypeDyn || resolvedType.Kind == TypeAsync {
				provenance = evt1ExprProvenance(env, local, s.Value)
				provenance.Scoped = provenance.Scoped || resolvedType.Scoped
			}
			objectState := evt1StorageInitialized
			if resolvedType.Kind == TypeTypedStorage {
				objectState = evt1StorageUninitialized
			}
			valueFacts := evt1SemanticFactsForExpr(env, local, s.Value, resolvedType)
			if valueFacts != nil && valueFacts.Provenance.Kind == "" {
				valueFacts.Provenance = provenance
			}
			storageStates := map[string]evt1StorageState{}
			evt1StorageStatesFromFacts(resolvedType, valueFacts, nil, storageStates, env)
			var objectBorrows []string
			if resolvedType.isReference() || evt1IsRefStructType(env, resolvedType) || evt1IsSpanType(resolvedType) {
				objectBorrows = evt1ObjectBorrowForExpr(env, local, s.Value, templateInfo)
			}
			local.declare(s.Name, evt1ValueBinding{
				t: resolvedType, mutable: !s.Const, state: evt1StorageInitialized, comptime: inComptimeFn,
				objectState:     objectState,
				storageStates:   storageStates,
				provenance:      provenance,
				spanFacts:       evt1SpanFactsForValue(env, local, s.Value, resolvedType),
				regionFacts:     evt1RegionFactsForValue(env, local, s.Value, resolvedType),
				tensorFacts:     evt1TensorFactsForValue(local, s.Value, resolvedType),
				valueFacts:      valueFacts,
				source:          s.Value,
				declarationSpan: s.Span,
				objectBorrows:   objectBorrows,
			})
			evt1RecordTransportedFacts(env, local.functionName, s.Name, resolvedType, valueFacts, s.Span)
		case *TransitionStmt:
			if !local.inAutomataState {
				return evt1Diagnostic("MACHINE_TRANSITION_INVALID", "transition is only valid inside a machine state body", s.Span)
			}
			if !local.transitionTargets[s.Target] {
				return evt1Diagnostic("MACHINE_UNKNOWN_STATE", fmt.Sprintf("unknown transition target %s in current machine", s.Target), s.Span)
			}
		case *YieldStmt:
			if !local.inAutomataState || inComptimeFn {
				return evt1Diagnostic("YIELD_OUTSIDE_STATE", "yield is only valid inside a runtime machine state body", s.Span)
			}
			for current := local; current != nil; current = current.parent {
				names := make([]string, 0, len(current.values))
				for name := range current.values {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					binding := current.values[name]
					if binding.state == evt1StorageInitialized && len(binding.objectBorrows) != 0 {
						return evt1Diagnostic("SCOPED_AUTHORITY_CROSSES_YIELD", fmt.Sprintf("scoped authority %s cannot cross yield", name), s.Span)
					}
				}
			}
		case *PushMachineStmt:
			if !local.inAutomataState {
				return evt1Diagnostic("MACHINE_FRAME_INVALID", "push is only valid inside a runtime machine state body", s.Span)
			}
			if !local.machineNames[s.Machine] {
				return evt1Diagnostic("MACHINE_PUSH_UNKNOWN", fmt.Sprintf("unknown pushed machine %s in automata %s", s.Machine, local.automataName), s.Span)
			}
			if !local.transitionTargets[s.ResumeState] {
				return evt1Diagnostic("MACHINE_UNKNOWN_STATE", fmt.Sprintf("unknown resume state %s in current machine", s.ResumeState), s.Span)
			}
		case *MachineCompleteStmt:
			if !local.inAutomataState {
				return evt1Diagnostic("MACHINE_FRAME_INVALID", "machine completion is only valid inside a runtime machine state body", s.Span)
			}
			expected := Type{Name: "void", Kind: TypeBuiltin}
			code := "MACHINE_COMPLETE_VALUE_TYPE_MISMATCH"
			if s.Kind == "success" {
				expected = local.machineResultType
			} else if s.Kind == "failure" {
				expected = local.machineErrorType
				code = "MACHINE_FAIL_ERROR_TYPE_MISMATCH"
			}
			if s.Kind == "neutral" {
				if s.Value != nil {
					return evt1Diagnostic(code, "neutral completion cannot carry a payload", s.Span)
				}
			} else {
				if expected.Name == "void" {
					return evt1Diagnostic(code, fmt.Sprintf("machine %s does not declare a %s payload type", local.machineName, s.Kind), s.Span)
				}
				actual, err := validateExprAgainstExpected(env, local, s.Value, expected, templateInfo, inComptimeFn)
				if err != nil {
					return evt1Diagnostic(code, err.Error(), s.Span)
				}
				if !evt1TypesCompatible(env, expected, actual, "") {
					return evt1Diagnostic(code, fmt.Sprintf("machine %s %s payload has type %s, expected %s", local.machineName, s.Kind, actual.String(), expected.String()), s.Span)
				}
				if expected.isOwned() && !evt1CanTransferInitialize(env, expected, s.Value) {
					return evt1Diagnostic("CV4506", fmt.Sprintf("machine %s %s payload of owned type %s requires explicit move", local.machineName, s.Kind, expected.String()), s.Span)
				}
			}
		case *ForeachStmt:
			if err := validateForeachStmt(env, local, s, returnType, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *TransitionMatchStmt:
			if err := validateTransitionMatchStmt(env, local, s, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *TransitionDecideStmt:
			if err := validateTransitionDecideStmt(env, local, s, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *TransitionInferStmt:
			if err := validateTransitionInferStmt(env, local, s, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *InstanceDecl:
			if inComptimeFn {
				return evt1Diagnostic("CV4271", fmt.Sprintf("instance %s cannot be declared in comptime code", s.Name), s.Span)
			}
			info, ok := env.automataInfo[s.AutomataName]
			if !ok {
				return evt1Diagnostic("CV4270", fmt.Sprintf("instance declaration requires an automata name, got %s", s.AutomataName), s.Span)
			}
			if len(s.StateArgs) != len(info.Decl.StateFields) {
				return evt1Diagnostic("AUTOMATA_CAPTURE_INVALID", fmt.Sprintf("instance %s of automata %s requires %d explicit state value(s), got %d", s.Name, s.AutomataName, len(info.Decl.StateFields), len(s.StateArgs)), s.Span)
			}
			for i, field := range info.Decl.StateFields {
				arg := s.StateArgs[i]
				if field.Type.Kind == TypeDyn {
					if err := evt1PrepareDynInitializer(env, field.Type, arg, field.Span); err != nil {
						return err
					}
				}
				argType, err := validateExprAgainstExpected(env, local, arg, field.Type, templateInfo, false)
				if err != nil {
					return err
				}
				if err := validateCallArgument(env, local, field.Type, arg, argType, templateInfo); err != nil {
					return err
				}
				if field.Type.isOwned() && !evt1CanTransferInitialize(env, field.Type, arg) {
					return evt1Diagnostic("AUTOMATA_CAPTURE_MOVE_REQUIRED", fmt.Sprintf("owned automata state field %s.%s requires explicit move", s.AutomataName, field.Name), arg.exprSpan())
				}
			}
			local.declare(s.Name, evt1ValueBinding{
				mutable:          true,
				instanceAutomata: info.Decl.Name,
			})
		case *AssignStmt:
			if s.CompoundOp != "" {
				// Compound mutation must use the ordinary place and arithmetic checks.
				// Tensor assignment has a separate backing/alias contract.
				if target, err := validateAssignable(env, local, s.Target, templateInfo); err != nil {
					return err
				} else if !evt1NumericRepresentation(evt1CanonicalType(env, target.t)) {
					return evt1Diagnostic("COMPOUND_TARGET_INVALID", "compound mutation requires a built-in numeric place", s.Span)
				}
			}
			if handled, err := validateTensorAssignment(env, local, s, templateInfo, inComptimeFn); handled {
				if err != nil {
					return err
				}
				continue
			}
			target, err := validateAssignable(env, local, s.Target, templateInfo)
			if err != nil {
				return err
			}
			if !target.mutable {
				if target.readOnlyReason == "record" {
					return evt1Diagnostic("CV4142", "record fields are read-only after construction", s.Target.exprSpan())
				}
				if target.readOnlyReason == "readonly_span" {
					return evt1Diagnostic("CV4605", "mutation through ReadOnlySpan is not allowed", s.Target.exprSpan())
				}
				if target.readOnlyReason == "ref_const" {
					return evt1Diagnostic("CV4513", "mutation through ref const is not allowed", s.Target.exprSpan())
				}
				if target.readOnlyReason == "readonly_dyn" {
					return evt1Diagnostic("DYN_READONLY_FIELD_MUTATION", "mutation through readonly dyn field is not allowed", s.Target.exprSpan())
				}
				return evt1Diagnostic("CV4128", "mutation through a const access path is not allowed", s.Target.exprSpan())
			}
			valueType, err := validateExprAgainstExpected(env, local, s.Value, target.t, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if name, isName := s.Target.(*NameExpr); isName && s.CompoundOp == "" {
				// A whole new value re-initializes a released handle binding.
				if binding, found := local.lookup(name.Name); found && (binding.state == evt1StorageReleased || binding.state == evt1StorageMaybeReleased) {
					local.setState(name.Name, evt1StorageInitialized)
				}
			}
			typeParam := ""
			if templateInfo != nil {
				typeParam = templateInfo.Decl.TypeParam
			}
			if !evt1TypesCompatible(env, target.t, valueType, typeParam) {
				return evt1Diagnostic("CV4107", fmt.Sprintf("assignment to %s expected %s but got %s", exprLabel(s.Target), target.t.String(), valueType.String()), s.Value.exprSpan())
			}
			if name, ok := s.Target.(*NameExpr); ok && (target.t.isReference() || evt1IsRefStructType(env, target.t)) {
				binding, _ := local.lookup(name.Name)
				sourceProvenance := evt1ExprProvenance(env, local, s.Value)
				if evt1LifetimeShorterThan(sourceProvenance, binding.provenance) {
					if sourceProvenance.Kind == evt1ProvenanceUnknown && evt1IsCallResultExpr(s.Value) {
						return evt1Diagnostic("CV4529", fmt.Sprintf("call result assigned to %s has unknown lifetime provenance", name.Name), s.Value.exprSpan())
					}
					if evt1IsCallResultExpr(s.Value) {
						return evt1Diagnostic("CV4530", fmt.Sprintf("call result assigned to %s would outlive its source", name.Name), s.Value.exprSpan())
					}
					return evt1Diagnostic("CV4523", fmt.Sprintf("value assigned to %s does not outlive its destination", name.Name), s.Value.exprSpan())
				}
				if binding.t.Scoped && !sourceProvenance.Scoped {
					sourceProvenance.Scoped = true
				}
				local.setProvenance(name.Name, sourceProvenance)
				local.setObjectBorrows(name.Name, evt1ObjectBorrowForExpr(env, local, s.Value, templateInfo))
				if evt1IsSpanType(target.t) {
					local.setSpanFacts(name.Name, evt1SpanFactsForValue(env, local, s.Value, target.t))
				}
			}
			if name, ok := s.Target.(*NameExpr); ok {
				valueFacts := evt1SemanticFactsForExpr(env, local, s.Value, target.t)
				if valueFacts != nil && valueFacts.RegionOrigin != "" {
					binding, _ := local.lookup(name.Name)
					if evt1LifetimeShorterThan(valueFacts.Provenance, binding.provenance) {
						return evt1Diagnostic("SEMANTIC_REGION_LIFETIME_OUTLIVES", fmt.Sprintf("semantic region assigned to %s would outlive its foreign storage authority", name.Name), s.Value.exprSpan())
					}
				}
				local.setValueFacts(name.Name, valueFacts)
				evt1RecordTransportedFacts(env, local.functionName, name.Name, target.t, valueFacts, s.Span)
			}
			if !evt1TypeCopyable(env, target.t) && !evt1TypeDependsOnParam(target.t, typeParam) {
				if evt1IsImmovableValueType(env, target.t) && target.wholeValue {
					return evt1Diagnostic("CV4135", fmt.Sprintf("immovable value %s cannot be assigned as a whole", target.t.String()), s.Span)
				}
				name, isName := s.Target.(*NameExpr)
				binding := evt1ValueBinding{}
				if isName {
					binding, _ = local.lookup(name.Name)
				}
				canReplaceOwned := isName && binding.state == evt1StorageInitialized && target.t.isOwned() && evt1CanTransferInitialize(env, target.t, s.Value)
				canReplaceProjected := !isName && evt1TypeHasDrop(env, target.t) && evt1CanTransferInitialize(env, target.t, s.Value)
				if !canReplaceProjected && (!isName || (binding.state != evt1StorageMoved && !canReplaceOwned) || !evt1CanTransferInitialize(env, target.t, s.Value)) {
					if target.t.isOwned() {
						return evt1Diagnostic("CV4501", fmt.Sprintf("assignment copies non-copyable type %s; use move from an initialized owner", target.t.String()), s.Span)
					}
					return evt1Diagnostic("CV4133", fmt.Sprintf("assignment copies non-copyable type %s", target.t.String()), s.Span)
				}
				if isName {
					local.setState(name.Name, evt1StorageInitialized)
				}
			}
		case *ReturnStmt:
			expectedReturn := returnType
			var inferredValue Type
			var inferenceErr error
			if returnType.Kind == TypeInferred && local.returnInference != nil {
				expectedReturn = *local.returnInference
				if expectedReturn.Name == "" {
					inferredValue = Type{Name: "void", Kind: TypeBuiltin, Span: s.Span}
					if s.Value != nil {
						inferredValue, inferenceErr = validateExpr(env, local, s.Value, templateInfo, inComptimeFn)
						if inferenceErr != nil {
							return inferenceErr
						}
					}
					expectedReturn = inferredValue
					*local.returnInference = expectedReturn
				}
			}
			if s.Value == nil {
				if expectedReturn.Name != "void" {
					if local.inAsync {
						return evt1Diagnostic("ASYNC_NEUTRAL_VALUE_MISMATCH", fmt.Sprintf("value-bearing async function requires a %s completion value", expectedReturn.String()), s.Span)
					}
					return evt1Diagnostic("CV4022", fmt.Sprintf("return requires a %s value", expectedReturn.String()), s.Span)
				}
				continue
			}
			valueType, err := inferredValue, inferenceErr
			if inferredValue.Name == "" {
				valueType, err = validateExprAgainstExpected(env, local, s.Value, expectedReturn, templateInfo, inComptimeFn)
			}
			if err != nil {
				return err
			}
			typeParam := ""
			if templateInfo != nil {
				typeParam = templateInfo.Decl.TypeParam
			}
			if !evt1TypesCompatible(env, expectedReturn, valueType, typeParam) {
				return evt1Diagnostic("CV4116", fmt.Sprintf("expression result type mismatch: expected %s but got %s", expectedReturn.String(), valueType.String()), s.Value.exprSpan())
			}
			if expectedReturn.isBorrowLike() {
				provenance := evt1ExprProvenance(env, local, s.Value)
				if provenance.Scoped {
					if evt1IsCallResultExpr(s.Value) {
						return evt1Diagnostic("CV4531", "call result derived from scoped provenance cannot escape through return", s.Value.exprSpan())
					}
					return evt1Diagnostic("CV4522", "scoped reference cannot escape through return", s.Value.exprSpan())
				}
				if provenance.Kind != evt1ProvenanceParameter && provenance.Kind != evt1ProvenanceStatic {
					return evt1Diagnostic("CV4511", "reference return would escape local storage", s.Value.exprSpan())
				}
			}
			if expectedReturn.Kind != TypeCallback && evt1IsRefStructType(env, expectedReturn) {
				provenance := evt1ExprProvenance(env, local, s.Value)
				if provenance.Scoped {
					if evt1IsCallResultExpr(s.Value) {
						return evt1Diagnostic("CV4531", "call result derived from scoped provenance cannot escape through return", s.Value.exprSpan())
					}
					return evt1Diagnostic("CV4522", "scoped lifetime-bound value cannot escape through return", s.Value.exprSpan())
				}
				if provenance.Kind != evt1ProvenanceParameter && provenance.Kind != evt1ProvenanceStatic {
					return evt1Diagnostic("CV4521", "ref struct return would escape referenced local storage", s.Value.exprSpan())
				}
			}
			if expectedReturn.Kind == TypeAsync {
				provenance := evt1ExprProvenance(env, local, s.Value)
				if provenance.Scoped || provenance.Kind == evt1ProvenanceLocal {
					return evt1Diagnostic("DYN_ASYNC_RECEIVER_LIFETIME_INVALID", "Async operation cannot escape the lifetime of its dyn receiver", s.Value.exprSpan())
				}
			}
			if expectedReturn.Kind == TypeCallable || expectedReturn.Kind == TypeCallback {
				provenance := evt1ExprProvenance(env, local, s.Value)
				concreteStatic := valueType.Kind == TypeCallable && valueType.CallableProvenance == string(evt1ProvenanceStatic) && !valueType.Scoped
				if !concreteStatic && (provenance.Scoped || provenance.Kind == evt1ProvenanceLocal) {
					return evt1Diagnostic("CALLABLE_CAPTURE_LIFETIME_INVALID", "callable cannot escape its captured environment lifetime", s.Value.exprSpan())
				}
			}
			if valueFacts := evt1SemanticFactsForExpr(env, local, s.Value, expectedReturn); valueFacts != nil && valueFacts.RegionOrigin != "" {
				if valueFacts.Provenance.Scoped || valueFacts.Provenance.Kind == evt1ProvenanceLocal {
					return evt1Diagnostic("SEMANTIC_REGION_LIFETIME_ESCAPE", "semantic region value cannot escape the lifetime of its backing storage", s.Value.exprSpan())
				}
			}
			if !evt1TypeCopyable(env, expectedReturn) && !evt1CanTransferInitialize(env, expectedReturn, s.Value) {
				return evt1Diagnostic("CV4506", fmt.Sprintf("return of non-copyable type %s requires an explicit move", expectedReturn.String()), s.Value.exprSpan())
			}
		case *ExprStmt:
			valueType, err := validateExpr(env, local, s.Value, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if !s.Discard && (evt1MustUseType(env, valueType) || evt1MustUseFunctionResult(s.Value)) {
				return evt1Diagnostic("MUST_USE_RESULT_IGNORED", fmt.Sprintf("value of %s must be used; handle or propagate it, or write `discard <expression>;` to discard it explicitly", valueType.String()), s.Span)
			}
		case *AssertStmt:
			conditionType, err := validateExpr(env, local, s.Condition, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if conditionType.Name != "bool" {
				return evt1Diagnostic("CV4546", "assert requires a bool condition", s.Condition.exprSpan())
			}
			if s.Reason != nil {
				reasonType, err := validateExpr(env, local, s.Reason, templateInfo, inComptimeFn)
				if err != nil {
					return err
				}
				if reasonType.Name != "string" {
					return evt1Diagnostic("CV4546", "assert reason must be string", s.Reason.exprSpan())
				}
			}
		case *TryStmt:
			handlers := map[string]Type{}
			combinedHandlers := map[string]Type{}
			for key, t := range local.tryHandlers {
				combinedHandlers[key] = t
			}
			for _, arm := range s.Except {
				if err := validateKnownType(env, arm.ErrorType, arm.Span, "", false); err != nil {
					return evt1Diagnostic("CV4550", fmt.Sprintf("unknown except error type %s", arm.ErrorType.String()), arm.Span)
				}
				resolved := evt1CanonicalType(env, arm.ErrorType)
				key := evt1TypeIdentity(resolved)
				if _, exists := handlers[key]; exists {
					return evt1Diagnostic("CV4547", fmt.Sprintf("duplicate except arm for %s", resolved.String()), arm.Span)
				}
				handlers[key] = resolved
				combinedHandlers[key] = resolved
			}
			tryScope := evt1CloneScope(local)
			tryScope.tryHandlers = combinedHandlers
			if err := validateBlock(env, tryScope, returnType, s.Body, templateInfo, inComptimeFn); err != nil {
				return err
			}
			for _, arm := range s.Except {
				armScope := evt1CloneScope(local)
				armScope.declare(arm.Binding, evt1ValueBinding{t: evt1CanonicalType(env, arm.ErrorType), mutable: false, state: evt1StorageInitialized})
				if err := validateBlock(env, armScope, returnType, arm.Body, templateInfo, inComptimeFn); err != nil {
					return err
				}
			}
		case *StaticAssertStmt:
			conditionType, err := validateExpr(env, local, s.Condition, templateInfo, true)
			if err != nil {
				return err
			}
			if conditionType.Name != "bool" {
				return evt1Diagnostic("CV4207", "static_assert condition must evaluate to bool", s.Condition.exprSpan())
			}
			if s.Message != nil {
				messageType, err := validateExpr(env, local, s.Message, templateInfo, true)
				if err != nil {
					return err
				}
				if messageType.Name != "string" {
					return evt1Diagnostic("CV4208", "static_assert message must evaluate to string", s.Message.exprSpan())
				}
			}
			// Open generic assertions are checked again after substitution.
			// Reuse static-control dependency validation so a runtime operand
			// cannot hide behind an unresolved template parameter.
			dependent, err := evt1StaticControlDependencies(local, s.Condition, templateInfo)
			if err != nil {
				return err
			}
			if s.Message != nil {
				messageDependent, err := evt1StaticControlDependencies(local, s.Message, templateInfo)
				if err != nil {
					return err
				}
				dependent = dependent || messageDependent
			}
			if dependent {
				continue
			}
			if err := evt1EvaluateStaticAssert(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(local, env), &StaticAssert{Condition: s.Condition, Message: s.Message, Span: s.Span}); err != nil {
				return err
			}
		case *MatchStmt:
			if err := validateMatchStmt(env, local, *s, returnType, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *WhileStmt:
			if err := validateWhileStmt(env, local, *s, returnType, templateInfo, inComptimeFn); err != nil {
				return err
			}
		case *IfStmt:
			conditionType, err := validateExpr(env, local, s.Condition, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if conditionType.Name != "bool" {
				return evt1Diagnostic("CV4186", "Concept conditions require bool; compare a pointer or number explicitly instead of relying on truthiness", s.Condition.exprSpan())
			}
			if env.options.observeControlFlow && env.observationFunction != nil && local.observationFunction == env.observationFunction {
				evt1ObserveIfLadder(env, local, s)
			}
			thenScope := evt1CloneScope(local)
			elseScope := evt1CloneScope(local)
			if err := validateBlock(env, thenScope, returnType, s.Then, templateInfo, inComptimeFn); err != nil {
				return err
			}
			if s.Else != nil {
				if err := validateBlock(env, elseScope, returnType, *s.Else, templateInfo, inComptimeFn); err != nil {
					return err
				}
			}
			evt1MergeScopeStates(local, thenScope, elseScope)
		case *Block:
			if err := validateBlock(env, local, returnType, *s, templateInfo, inComptimeFn); err != nil {
				return err
			}
		default:
			return evt1Diagnostic("CV4023", "unsupported statement", stmt.statementSpan())
		}
	}
	return evt1ValidateMaybeDropOwners(env, local)
}

func evt1ValidateMaybeDropOwners(env *semanticEnv, scope *evt1Scope) error {
	var names []string
	for name := range scope.values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		binding := scope.values[name]
		if binding.state == evt1StorageMaybeMoved && evt1TypeHasDrop(env, binding.t) {
			return evt1Diagnostic("CV4516", fmt.Sprintf("drop responsibility for %s is ambiguous after control-flow join", name), binding.t.Span)
		}
	}
	return nil
}

func evt1EvalScopeFromValidation(scope *evt1Scope, env *semanticEnv) *evt1EvalScope {
	var root *evt1EvalScope
	if scope.parent != nil {
		root = evt1EvalScopeFromValidation(scope.parent, env)
	} else {
		root = evt1SeedComptimeScope(env)
	}
	current := newEVT1EvalScope(root)
	for name, binding := range scope.values {
		if !binding.comptime {
			continue
		}
		if binding.hasValue {
			current.declare(name, evt1EvalBinding{value: binding.value, mutable: binding.mutable, comptime: true})
			continue
		}
		if value, ok := env.comptimeValues[name]; ok {
			current.declare(name, evt1EvalBinding{value: value, mutable: false, comptime: true})
		}
	}
	return current
}

func validateExprAgainstExpected(env *semanticEnv, scope *evt1Scope, expr Expr, expected Type, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	if paren, ok := expr.(*ParenExpr); ok && evt1NeedsCarrierContext(paren.Value) {
		return validateExprAgainstExpected(env, scope, paren.Value, expected, templateInfo, inComptimeFn)
	}
	restore := evt1EnterValidationContext(scope, templateInfo, inComptimeFn)
	defer restore()
	if err := evt1ContextualFloatTree(expr, expected); err != nil {
		return Type{}, err
	}
	if contextual, err := evt1ContextualComptimeInteger(env, expr, expected); err != nil {
		return Type{}, err
	} else if contextual {
		return expected.valueType(), nil
	}
	if templateInfo != nil && expected.Kind == TypeConceptParam {
		if literal, ok := expr.(*FloatLiteral); ok {
			// The requirement establishes the open type; every closed instance
			// rechecks the literal against its actual floating representation.
			literal.ResolvedType = expected.valueType()
			return expected.valueType(), nil
		}
	}
	if evt1NumericRepresentation(expected) {
		switch literal := expr.(type) {
		case *IntLiteral:
			if evt1IntegralRepresentation(expected) {
				if err := evt1ResolveIntegerLiteral(literal, expected); err != nil {
					return Type{}, err
				}
				return expected.valueType(), nil
			}
		case *FloatLiteral:
			if _, floating := evt1FloatRepresentationInfo(expected); floating {
				if err := evt1ResolveFloatLiteral(literal, expected); err != nil {
					return Type{}, err
				}
				return expected.valueType(), nil
			}
		}
	}
	if unary, ok := expr.(*UnaryExpr); ok && unary.Op == "-" && evt1IsFloating(expected) {
		if _, err := validateExprAgainstExpected(env, scope, unary.Value, expected, templateInfo, inComptimeFn); err != nil {
			return Type{}, err
		}
		return expected.valueType(), nil
	}
	if expected.Kind == TypeCallback {
		return evt1ValidateCallbackErasure(env, scope, expr, expected, templateInfo, inComptimeFn)
	}
	if inference, ok := expr.(*InferExpr); ok {
		return validateInferExpr(env, scope, inference, expected, templateInfo, inComptimeFn)
	}
	if decision, ok := expr.(*DecideExpr); ok {
		return validateDecideExpr(env, scope, decision, expected, templateInfo, inComptimeFn)
	}
	if call, ok := expr.(*CallExpr); ok && call.Callee == "Tensor" {
		return validateTensorConstruction(env, scope, call, expected, templateInfo, inComptimeFn)
	}
	if call, ok := expr.(*CallExpr); ok && (call.Callee == evt1SpanMutableName || call.Callee == evt1SpanReadonlyName || call.Callee == "Subspan" || call.Callee == "AsBytes") {
		return validateSpanCall(env, scope, call, &expected, templateInfo, inComptimeFn)
	}
	if call, ok := expr.(*CallExpr); ok && call.Callee == "Uninitialized" && (expected.StorageKind == StorageRaw || expected.StorageKind == StorageSparse) {
		if len(call.Args) != 0 || (evt1StorageHasRuntimeShape(expected) && (templateInfo == nil || !evt1StorageShapeDependsOnlyOnGenericValues(expected, templateInfo.Decl.Parameters))) {
			return Type{}, evt1Diagnostic("RAW_STORAGE_INITIALIZER", "Uninitialized requires a fixed raw storage target and no arguments", call.Span)
		}
		call.Intrinsic = "raw_empty"
		return expected, nil
	}
	if bind, ok := expr.(*BindExpr); ok {
		return validateBindExpr(env, scope, bind, expected, templateInfo)
	}
	if lit, ok := expr.(*ArrayLiteralExpr); ok && expected.ArrayElem != nil {
		return validateArrayLiteralExpr(env, scope, *lit, &expected, templateInfo, inComptimeFn)
	}
	if match, ok := expr.(*MatchExpr); ok {
		match.ExpectedType = expected
		return validateMatchExpr(env, scope, *match, templateInfo, inComptimeFn)
	}
	if construct, ok := expr.(*ConstructExpr); ok && evt1IsTypedVerdict(expected) {
		return evt1ValidateVerdictConstruct(env, scope, construct, expected, templateInfo, inComptimeFn)
	}
	if construct, ok := expr.(*ConstructExpr); ok && evt1IsFailureType(expected) {
		return validateFailureConstructExpr(env, scope, construct, expected, templateInfo, inComptimeFn)
	}
	if conditional, ok := expr.(*IfExpr); ok && (evt1IsFailureType(expected) || evt1IsTypedVerdict(expected)) {
		conditionType, err := validateExpr(env, scope, conditional.Condition, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if conditionType.Name != "bool" {
			return Type{}, evt1Diagnostic("CV4186", "if expression condition must be bool", conditional.Condition.exprSpan())
		}
		for _, arm := range []Expr{conditional.Then, conditional.Else} {
			actual, err := validateExprAgainstExpected(env, scope, arm, expected, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1TypesCompatible(env, expected, actual, "") {
				return Type{}, evt1Diagnostic("CV4116", fmt.Sprintf("if expression arm expected %s but got %s", expected.String(), actual.String()), arm.exprSpan())
			}
		}
		return expected, nil
	}
	return validateExpr(env, scope, expr, templateInfo, inComptimeFn)
}

func evt1ValidateStorageTemplateCall(env *semanticEnv, scope *evt1Scope, e *TemplateCallExpr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, bool, error) {
	switch e.Callee {
	case "EstablishExternalRegion":
		t, err := evt1ValidateExternalRegionEstablishment(env, scope, e, templateInfo, inComptimeFn)
		return t, true, err
	case "AddressFromBits", "AddressOf":
		if len(e.TypeArgs) > 1 || len(e.Args) != 1 {
			return Type{}, true, evt1Diagnostic("ADDRESS_OPERATION_ARGUMENTS", e.Callee+" expects one address-space type and one value argument", e.Span)
		}
		if err := validateKnownType(env, e.TypeArg, e.TypeArg.Span, "", false); err != nil {
			return Type{}, true, err
		}
		if e.TypeArg.Kind != TypeStruct {
			return Type{}, true, evt1Diagnostic("ADDRESS_SPACE_TAG_INVALID", "address-space argument must be a nominal struct tag", e.TypeArg.Span)
		}
		argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, true, err
		}
		if e.Callee == "AddressFromBits" && !(argType.Name == "usize" && evt1DimensionlessNumeric(argType)) {
			return Type{}, true, evt1Diagnostic("ADDRESS_FROM_BITS_REQUIRES_USIZE", fmt.Sprintf("AddressFromBits requires dimensionless usize, got %s", argType.String()), e.Args[0].exprSpan())
		}
		if e.Callee == "AddressOf" && !argType.isReference() {
			return Type{}, true, evt1Diagnostic("ADDRESS_OF_REQUIRES_REF", "AddressOf requires an explicit ref to live backing storage", e.Args[0].exprSpan())
		}
		return evt1AddressType(e.TypeArg, e.Span), true, nil
	case "bind":
		if len(e.TypeArgs) > 1 || (len(e.Args) != 1 && len(e.Args) != 2) {
			return Type{}, true, evt1Diagnostic("RAW_BIND_ARGUMENTS", "bind<T> expects MemoryRegion<SystemMemory>, or an address and usize<byte> extent", e.Span)
		}
		typeParam := ""
		if templateInfo != nil {
			typeParam = templateInfo.Decl.TypeParam
		}
		if err := validateKnownType(env, e.TypeArg, e.TypeArg.Span, typeParam, false); err != nil {
			return Type{}, true, err
		}
		addressType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, true, err
		}
		if len(e.Args) == 1 {
			if _, _, regionLike := evt1RegionStorageFields(env, addressType); !regionLike {
				return Type{}, true, evt1Diagnostic("RAW_BIND_REQUIRES_REGION", fmt.Sprintf("bind<T> requires MemoryRegion<SystemMemory>, got %s", addressType.String()), e.Args[0].exprSpan())
			}
			facts := evt1SemanticFactsForExpr(env, scope, e.Args[0], addressType)
			provenance := evt1ExprProvenance(env, scope, e.Args[0])
			if facts != nil && facts.Provenance.Kind != "" {
				provenance = facts.Provenance
			}
			symbolicParameter := templateInfo != nil
			if name, ok := e.Args[0].(*NameExpr); ok {
				if binding, found := scope.lookup(name.Name); found && binding.declarationSpan == (Span{}) {
					symbolicParameter = true
				}
			}
			if (facts == nil && !symbolicParameter) || (facts != nil && facts.RegionOrigin == "" && facts.HostAccessible != FactProven && provenance.Kind != evt1ProvenanceParameter && provenance.Kind != evt1ProvenanceStatic && !symbolicParameter) {
				return Type{}, true, evt1Diagnostic("RAW_BIND_PROVENANCE_UNKNOWN", "bind<T> requires a trusted live MemoryRegion<SystemMemory>", e.Args[0].exprSpan())
			}
			if facts != nil && facts.HostAccessible != FactProven && facts.AddressSpace != "SystemMemory" {
				return Type{}, true, evt1Diagnostic("ADDRESS_SPACE_NOT_HOST_ACCESSIBLE", "MemoryRegion<SystemMemory> is not proven HostAccessible", e.Args[0].exprSpan())
			}
			return evt1StorageType(e.TypeArg, e.Span), true, nil
		}
		extentType, err := validateExpr(env, scope, e.Args[1], templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, true, err
		}
		if addressType.Kind != TypeAddress || len(addressType.TypeArgs) != 1 {
			return Type{}, true, evt1Diagnostic("RAW_BIND_REQUIRES_ADDRESS", fmt.Sprintf("bind<T> requires Address<SystemMemory>, got %s", addressType.String()), e.Args[0].exprSpan())
		}
		if addressType.TypeArgs[0].Name != "SystemMemory" {
			return Type{}, true, evt1Diagnostic("ADDRESS_SPACE_NOT_HOST_ACCESSIBLE", fmt.Sprintf("address space %s is not established as HostAccessible", addressType.TypeArgs[0].String()), e.Args[0].exprSpan())
		}
		if !evt1AddressHasStorageOrigin(env, scope, e.Args[0], addressType) {
			return Type{}, true, evt1Diagnostic("RAW_BIND_PROVENANCE_UNKNOWN", "bind<T> requires an address derived from live backing storage; an arbitrary or reconstructed address does not establish storage provenance", e.Args[0].exprSpan())
		}
		if facts := evt1SemanticFactsForExpr(env, scope, e.Args[0], addressType); facts != nil && facts.lifetimeAuthority != "" {
			owner, found := scope.lookup(facts.lifetimeAuthority)
			if !found || owner.state != evt1StorageInitialized {
				return Type{}, true, evt1Diagnostic("FOREIGN_STORAGE_AUTHORITY_ENDED", fmt.Sprintf("foreign storage authority %s is no longer live", facts.lifetimeAuthority), e.Args[0].exprSpan())
			}
		}
		if !evt1ByteDisplacement(extentType) {
			return Type{}, true, evt1Diagnostic("RAW_BIND_EXTENT_UNIT", fmt.Sprintf("bind<T> extent requires usize<byte>, got %s", extentType.String()), e.Args[1].exprSpan())
		}
		if !evt1TypeDependsOnParam(e.TypeArg, typeParam) {
			if _, _, err := evt1TypeGeometry(env, e.TypeArg); err != nil {
				return Type{}, true, err
			}
		}
		return evt1StorageType(e.TypeArg, e.Span), true, nil
	case "Convert":
		targetUnit, ok := quantityFromUnit(e.TypeArg.Name)
		if !ok || len(e.Args) != 1 {
			return Type{}, true, evt1Diagnostic("QUANTITY_CONVERSION_INVALID", "Convert<Unit> expects one value and a known unit", e.Span)
		}
		source, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, true, err
		}
		if source.Quantity == nil || !source.Quantity.SameDimension(targetUnit) {
			return Type{}, true, evt1Diagnostic("QUANTITY_CONVERSION_INVALID", fmt.Sprintf("cannot convert %s to %s", source.String(), e.TypeArg.Name), e.Span)
		}
		if _, _, ok := source.Quantity.ScaleRatioToChecked(targetUnit); !ok {
			return Type{}, true, evt1Diagnostic("QUANTITY_SCALE_OVERFLOW", "exact unit scale ratio exceeds the bounded compile-time rational range", e.Span)
		}
		return evt1QuantityResult(source, targetUnit, e.Span), true, nil
	case "AssumeQuantity":
		if len(e.Args) != 1 || e.TypeArg.Quantity == nil || !evt1NumericRepresentation(e.TypeArg) {
			return Type{}, true, evt1Diagnostic("QUANTITY_ATTACHMENT_INVALID", "AssumeQuantity<T> expects one scalar and a numeric quantity type T", e.Span)
		}
		source, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, true, err
		}
		if source.Quantity != nil || source.Name != e.TypeArg.Name || source.Kind != e.TypeArg.Kind {
			return Type{}, true, evt1Diagnostic("QUANTITY_ATTACHMENT_INVALID", fmt.Sprintf("AssumeQuantity<%s> requires an unqualified %s scalar", e.TypeArg.String(), e.TypeArg.Name), e.Span)
		}
		return e.TypeArg, true, nil
	default:
		return Type{}, false, nil
	}
}

func evt1StorageBindingForCall(env *semanticEnv, scope *evt1Scope, call *CallExpr, templateInfo *evt1TemplateInfo) (evt1LValue, evt1ValueBinding, bool) {
	if len(call.Args) == 0 {
		return evt1LValue{}, evt1ValueBinding{}, false
	}
	place, err := validateAssignable(env, scope, call.Args[0], templateInfo)
	if err != nil {
		return evt1LValue{}, evt1ValueBinding{}, false
	}
	binding, ok := scope.lookup(place.path.Root)
	return place, binding, ok && place.t.Kind == TypeTypedStorage && len(place.t.TypeArgs) == 1
}

func evt1AddressHasStorageOrigin(env *semanticEnv, scope *evt1Scope, expr Expr, addressType Type) bool {
	if facts := evt1SemanticFactsForExpr(env, scope, expr, addressType); facts != nil && facts.RegionOrigin != "" && facts.Provenance.Kind != evt1ProvenanceUnknown {
		return true
	}
	switch e := expr.(type) {
	case *TemplateCallExpr:
		return e.Callee == "AddressOf"
	case *NameExpr:
		if binding, ok := scope.lookup(e.Name); ok && binding.source != nil {
			return evt1AddressHasStorageOrigin(env, scope, binding.source, addressType)
		}
	case *ParenExpr:
		return evt1AddressHasStorageOrigin(env, scope, e.Value, addressType)
	case *BinaryExpr:
		return evt1AddressHasStorageOrigin(env, scope, e.Left, addressType) || evt1AddressHasStorageOrigin(env, scope, e.Right, addressType)
	}
	return false
}

func validateBindExpr(env *semanticEnv, scope *evt1Scope, bind *BindExpr, expected Type, templateInfo *evt1TemplateInfo) (Type, error) {
	if expected.Kind == TypeStream || env.streams[expected.Name].Name != "" {
		if !expected.isReference() {
			return Type{}, evt1Diagnostic("CV4584", "stream bind target must be ref or ref const", bind.Span)
		}
		stream := env.streams[expected.Name]
		sourceExprType, err := validateExpr(env, scope, bind.Source, templateInfo, evt1ValidationIsComptime(scope))
		if err != nil {
			return Type{}, err
		}
		sourcePlace, err := validateAssignable(env, scope, bind.Source, templateInfo)
		if err != nil || sourcePlace.t.Kind != TypeLayout || sourcePlace.t.Name != stream.LayoutName {
			return Type{}, evt1Diagnostic("CV4585", fmt.Sprintf("stream %s requires a bound %s layout", stream.Name, stream.LayoutName), bind.Source.exprSpan())
		}
		if !expected.Const && !sourcePlace.mutable {
			return Type{}, evt1Diagnostic("CV4586", "mutable stream bind cannot originate from a const layout", bind.Source.exprSpan())
		}
		provenance := evt1ExprProvenance(env, scope, bind.Source)
		bind.BindKind, bind.LayoutName = "stream", stream.LayoutName
		bind.TargetType, bind.SourceType = expected, sourceExprType
		bind.ProvenanceKind, bind.ProvenanceScoped = string(provenance.Kind), provenance.Scoped
		return expected, nil
	}
	if expected.Kind == TypeLayout || env.layouts[expected.Name].Name != "" {
		if !expected.isReference() {
			return Type{}, evt1Diagnostic("CV4577", "layout bind target must be ref or ref const", bind.Span)
		}
		layout := env.layouts[expected.Name]
		sourceExprType, err := validateExpr(env, scope, bind.Source, templateInfo, evt1ValidationIsComptime(scope))
		if err != nil {
			return Type{}, err
		}
		sourcePlace, err := validateAssignable(env, scope, bind.Source, templateInfo)
		if err != nil || sourcePlace.t.ArrayElem == nil || !sourcePlace.t.Contiguous {
			return Type{}, evt1Diagnostic("CV4578", "layout bind source must be existing contiguous storage", bind.Source.exprSpan())
		}
		if !expected.Const && !sourcePlace.mutable {
			return Type{}, evt1Diagnostic("CV4579", "mutable layout bind cannot originate from const storage", bind.Source.exprSpan())
		}
		sourceBytes, _, err := evt1TypeGeometry(env, sourcePlace.t)
		if err != nil {
			return Type{}, err
		}
		if sourceBytes != layout.Size {
			return Type{}, evt1Diagnostic("CV4590", fmt.Sprintf("layout %s requires %d backing bytes but source has %d", layout.Name, layout.Size, sourceBytes), bind.Span)
		}
		if layout.Alignment > evt1InlineStorageAlignment {
			return Type{}, evt1Diagnostic("CV4591", fmt.Sprintf("layout %s requires alignment %d but fixed inline storage guarantees %d", layout.Name, layout.Alignment, evt1InlineStorageAlignment), bind.Span)
		}
		provenance := evt1ExprProvenance(env, scope, bind.Source)
		bind.BindKind, bind.LayoutName = "layout", layout.Name
		bind.TargetType, bind.SourceType = expected, sourceExprType
		bind.ProvenanceKind, bind.ProvenanceScoped = string(provenance.Kind), provenance.Scoped
		return expected, nil
	}
	if !expected.isReference() || expected.ArrayElem == nil {
		return Type{}, evt1Diagnostic("CV4563", fmt.Sprintf("bind target must be ref or ref const array/ndarray storage, got %s", expected.String()), bind.Span)
	}
	sourceExprType, err := validateExpr(env, scope, bind.Source, templateInfo, evt1ValidationIsComptime(scope))
	if err != nil {
		return Type{}, err
	}
	sourcePlace, err := validateAssignable(env, scope, bind.Source, templateInfo)
	if err != nil || sourcePlace.t.ArrayElem == nil || !sourcePlace.t.Contiguous {
		return Type{}, evt1Diagnostic("CV4564", "bind source must be an existing contiguous array or ndarray storage place", bind.Source.exprSpan())
	}
	if binding, ok := scope.lookup(sourcePlace.path.Root); ok {
		if err := evt1CheckReadableBinding(sourcePlace.path.Root, binding, bind.Source.exprSpan()); err != nil {
			return Type{}, err
		}
	}
	if !expected.Const && !sourcePlace.mutable {
		return Type{}, evt1Diagnostic("CV4567", "mutable bind cannot originate from const or read-only storage", bind.Source.exprSpan())
	}
	sourceElement := evt1CanonicalType(env, sourcePlace.t.ArrayElem.valueType())
	targetElement := evt1CanonicalType(env, expected.ArrayElem.valueType())
	if !sourceElement.Equal(targetElement) {
		return Type{}, evt1Diagnostic("CV4565", fmt.Sprintf("bind element type mismatch: source %s cannot back target %s", sourceElement.String(), targetElement.String()), bind.Source.exprSpan())
	}
	runtimeCheck := evt1StorageHasRuntimeShape(sourcePlace.t) || evt1StorageHasRuntimeShape(expected)
	if !runtimeCheck {
		sourceCount := evt1StorageElementCount(sourcePlace.t)
		targetCount := evt1StorageElementCount(expected)
		if sourceCount != targetCount {
			return Type{}, evt1Diagnostic("CV4566", fmt.Sprintf("bind target shape has %d elements but source storage has %d", targetCount, sourceCount), bind.Span)
		}
	}
	provenance := evt1ExprProvenance(env, scope, bind.Source)
	bind.TargetType = expected
	bind.BindKind = "storage"
	bind.SourceType = sourceExprType
	bind.RuntimeCheck = runtimeCheck
	bind.ProvenanceKind = string(provenance.Kind)
	bind.ProvenanceScoped = provenance.Scoped
	return expected, nil
}

func evt1ResolveType(env *semanticEnv, scope *evt1Scope, t Type) (Type, error) {
	t.TypeArgs = append([]Type(nil), t.TypeArgs...)
	if alias, ok := env.typeAliases[t.Name]; ok && t.PointerTo == nil && t.ArrayElem == nil && len(t.TypeArgs) == 0 {
		resolved := alias
		resolved.Ownership = t.Ownership
		resolved.Const = t.Const
		resolved.Scoped = t.Scoped
		resolved.Imported = t.Imported
		resolved.Unsafe = t.Unsafe
		resolved.Span = t.Span
		return resolved, nil
	}
	if t.PointerTo != nil {
		base, err := evt1ResolveType(env, scope, *t.PointerTo)
		if err != nil {
			return Type{}, err
		}
		t.PointerTo = &base
		return evt1CanonicalType(env, t), nil
	}
	for i := range t.TypeArgs {
		if decl, ok := env.genericTypes[t.Name]; ok && i < len(decl.Parameters) && decl.Parameters[i].Kind == "value" {
			if scope != nil && t.TypeArgs[i].Kind == TypeTemplateValue && evt1TypeContainsConceptParameter(t.TypeArgs[i]) {
				if binding, found := scope.lookup(t.TypeArgs[i].Name); found {
					if !binding.t.Equal(decl.Parameters[i].ValueType) {
						return Type{}, evt1Diagnostic("GENERIC_ARGUMENT_KIND", "symbolic value parameter type does not match "+decl.Parameters[i].ValueType.String(), t.TypeArgs[i].Span)
					}
					continue
				}
			}
			resolved, err := evt1ResolveGenericValueArgument(env, t.TypeArgs[i], decl.Parameters[i].ValueType)
			if err != nil {
				return Type{}, err
			}
			t.TypeArgs[i] = resolved
			continue
		}
		resolved, err := evt1ResolveType(env, scope, t.TypeArgs[i])
		if err != nil {
			return Type{}, err
		}
		t.TypeArgs[i] = resolved
	}
	if t.Name == "Range" && len(t.TypeArgs) > 0 {
		t.Kind = TypeRange
		return t, nil
	}
	if len(t.TypeArgs) > 0 {
		if _, ok := env.genericTypes[t.Name]; ok {
			return evt1InstantiateGenericType(env, t)
		}
	}
	if t.ArrayElem != nil {
		elem, err := evt1ResolveType(env, scope, *t.ArrayElem)
		if err != nil {
			return Type{}, err
		}
		dimensions := t.Shape
		if len(dimensions) == 0 && t.ArrayLengthExpr != nil {
			dimensions = []StorageDimension{{Expr: t.ArrayLengthExpr}}
		}
		if len(dimensions) == 0 {
			return Type{}, evt1Diagnostic("CV4220", "storage types require an explicit shape", t.Span)
		}
		resolvedShape := make([]StorageDimension, 0, len(dimensions))
		for _, dimension := range dimensions {
			expr := dimension.Expr
			if expr == nil {
				resolvedShape = append(resolvedShape, dimension)
				continue
			}
			evalScope := evt1SeedComptimeScope(env)
			if scope != nil {
				evalScope = evt1EvalScopeFromValidation(scope, env)
			}
			value, evalErr := evt1EvalExpr(newEVT1ComptimeState(env), evalScope, expr)
			if evalErr == nil {
				if value.Kind != ValueInt {
					return Type{}, evt1Diagnostic("CV4221", "storage extent must evaluate to int", expr.exprSpan())
				}
				if value.IntValue < 0 {
					return Type{}, evt1Diagnostic("CV4222", fmt.Sprintf("storage extent %d must be non-negative", value.IntValue), expr.exprSpan())
				}
				if value.IntValue > evt1StorageMaxFixedExtent {
					return Type{}, evt1Diagnostic("CV4223", fmt.Sprintf("storage extent %d exceeds limit %d", value.IntValue, evt1StorageMaxFixedExtent), expr.exprSpan())
				}
				resolvedShape = append(resolvedShape, StorageDimension{Extent: value.IntValue, Expression: fmt.Sprintf("%d", value.IntValue), Expr: expr})
				continue
			}
			if scope == nil {
				return Type{}, evalErr
			}
			extentType, typeErr := validateExpr(env, scope, expr, scope.context.Template, evt1ValidationIsComptime(scope))
			if typeErr != nil {
				return Type{}, typeErr
			}
			if extentType.Name != "int" && extentType.Name != "usize" {
				return Type{}, evt1Diagnostic("CV4221", "runtime storage extent must be int or usize", expr.exprSpan())
			}
			resolvedShape = append(resolvedShape, StorageDimension{Runtime: true, Dependencies: evt1StorageExpressionDependencies(scope, expr), Expression: evt1ExprIdentity(expr), Expr: expr})
		}
		kind := t.StorageKind
		if kind == "" {
			kind = StorageArray
		}
		resolved := Type{
			Name:        elem.String() + "[]",
			Kind:        TypeArray,
			Ownership:   t.Ownership,
			Const:       t.Const,
			Scoped:      t.Scoped,
			ArrayElem:   &elem,
			StorageKind: kind,
			Shape:       resolvedShape,
			Contiguous:  kind != StorageRaw && kind != StorageSparse,
			Layout:      "row-major",
			Column:      t.Column,
			Span:        t.Span,
		}
		if kind == StorageNDArray {
			resolved.Kind = TypeNDArray
		}
		if len(resolvedShape) == 1 && !resolvedShape[0].Runtime {
			resolved.ArrayLength = resolvedShape[0].Extent
		}
		if (kind == StorageRaw || kind == StorageSparse) && len(resolvedShape) == 1 && !resolvedShape[0].Runtime && resolved.ArrayLength == 0 && !evt1TypeContainsConceptParameter(t) {
			return Type{}, evt1Diagnostic("RAW_STORAGE_SHAPE", "partially initialized inline storage requires positive capacity", t.Span)
		}
		if len(resolvedShape) > evt1ComptimeMaxArrayNesting {
			return Type{}, evt1Diagnostic("CV4223", fmt.Sprintf("storage rank %d exceeds limit %d", len(resolvedShape), evt1ComptimeMaxArrayNesting), t.Span)
		}
		if !evt1StorageHasRuntimeShape(resolved) && !resolved.Column {
			cells := evt1StorageElementCount(resolved)
			if cells > evt1ComptimeMaxArrayCells {
				return Type{}, evt1Diagnostic("CV4224", fmt.Sprintf("storage cell count %d exceeds limit %d", cells, evt1ComptimeMaxArrayCells), t.Span)
			}
		}
		return resolved, nil
	}
	return evt1CanonicalType(env, t), nil
}

func evt1ResolveArrayLength(env *semanticEnv, scope *evt1Scope, expr Expr, span Span) (int, error) {
	if expr == nil {
		return 0, evt1Diagnostic("CV4220", "fixed-array types require an explicit length expression", span)
	}
	evalScope := evt1SeedComptimeScope(env)
	if scope != nil {
		evalScope = evt1EvalScopeFromValidation(scope, env)
	}
	value, err := evt1EvalExpr(newEVT1ComptimeState(env), evalScope, expr)
	if err != nil {
		return 0, err
	}
	if value.Kind != ValueInt {
		return 0, evt1Diagnostic("CV4221", "fixed-array length must evaluate to int", expr.exprSpan())
	}
	if value.IntValue < 0 {
		return 0, evt1Diagnostic("CV4222", fmt.Sprintf("fixed-array length %d must be non-negative", value.IntValue), expr.exprSpan())
	}
	if value.IntValue > evt1ComptimeMaxArrayLength {
		return 0, evt1Diagnostic("CV4223", fmt.Sprintf("fixed-array length %d exceeds limit %d", value.IntValue, evt1ComptimeMaxArrayLength), expr.exprSpan())
	}
	return value.IntValue, nil
}

func evt1ArrayDepth(t Type) int {
	if t.ArrayElem == nil {
		return 0
	}
	return 1 + evt1ArrayDepth(*t.ArrayElem)
}

func evt1TypeContainsArray(env *semanticEnv, t Type) bool {
	if t.ArrayElem != nil {
		return true
	}
	if t.PointerTo != nil && evt1TypeContainsArray(env, *t.PointerTo) {
		return true
	}
	for _, arg := range t.TypeArgs {
		if evt1TypeContainsArray(env, arg) {
			return true
		}
	}
	if structDecl, ok := env.structs[t.Name]; ok {
		for _, field := range structDecl.Fields {
			if evt1TypeContainsArray(env, field.Type) {
				return true
			}
		}
	}
	if enumDecl, ok := env.enums[t.Name]; ok {
		for _, variant := range enumDecl.Variants {
			for _, field := range variant.Payload {
				if evt1TypeContainsArray(env, field.Type) {
					return true
				}
			}
		}
	}
	return false
}

func evt1ComptimeTypeCellCount(env *semanticEnv, t Type) (int, error) {
	if t.ArrayElem != nil {
		elemCells, err := evt1ComptimeTypeCellCount(env, *t.ArrayElem)
		if err != nil {
			return 0, err
		}
		if elemCells == 0 || t.ArrayLength == 0 {
			return 0, nil
		}
		if elemCells > evt1ComptimeMaxArrayCells/t.ArrayLength {
			return 0, evt1Diagnostic("CV4224", fmt.Sprintf("array cell count overflows the limit %d", evt1ComptimeMaxArrayCells), t.Span)
		}
		return elemCells * t.ArrayLength, nil
	}
	if structDecl, ok := env.structs[t.Name]; ok {
		total := 0
		for _, field := range structDecl.Fields {
			fieldType, err := evt1ResolveType(env, nil, field.Type)
			if err != nil {
				return 0, err
			}
			cells, err := evt1ComptimeTypeCellCount(env, fieldType)
			if err != nil {
				return 0, err
			}
			if cells < 1 {
				cells = 1
			}
			total += cells
		}
		return total, nil
	}
	return 1, nil
}

func evt1TypeEqualityAvailable(env *semanticEnv, t Type) bool {
	if t.ArrayElem != nil {
		return evt1TypeEqualityAvailable(env, *t.ArrayElem)
	}
	if _, ok := env.profile.builtinType(t.Name, t.Span); ok {
		return t.Name == "int" || t.Name == "bool" || t.Name == "string"
	}
	if evt1IsHandle(env, t) {
		return true
	}
	if _, ok := env.enums[t.Name]; ok {
		return true
	}
	if structDecl, ok := env.structs[t.Name]; ok {
		for _, field := range structDecl.Fields {
			fieldType, err := evt1ResolveType(env, nil, field.Type)
			if err != nil || !evt1TypeEqualityAvailable(env, fieldType) {
				return false
			}
		}
		return true
	}
	return false
}

func validateArrayLiteralExpr(env *semanticEnv, scope *evt1Scope, expr ArrayLiteralExpr, expected *Type, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	if expected != nil && expected.StorageKind == StorageNDArray {
		return validateNDArrayLiteralExpr(env, scope, expr, *expected, templateInfo, inComptimeFn)
	}
	if len(expr.Elements) > evt1ComptimeMaxLiteralElements {
		return Type{}, evt1Diagnostic("CV4224", fmt.Sprintf("array literal element count %d exceeds limit %d", len(expr.Elements), evt1ComptimeMaxLiteralElements), expr.Span)
	}
	openRepetition := evt1HasOpenInitializerRepetition(expr, templateInfo)
	expandedCount := len(expr.Elements)
	if !openRepetition {
		var err error
		expandedCount, err = evt1ResolveInitializerRepetitions(env, scope, &expr, expected)
		if err != nil {
			return Type{}, err
		}
	} else if expected == nil || expected.ArrayElem == nil {
		return Type{}, evt1Diagnostic("REPETITION_COUNT_NOT_INFERABLE", "generic ellipsis repetition requires an explicitly sized destination type", expr.Span)
	}
	var arrayType Type
	if expected != nil && expected.ArrayElem != nil {
		arrayType = evt1CanonicalType(env, *expected)
		if !openRepetition && expandedCount != arrayType.ArrayLength {
			return Type{}, evt1Diagnostic("CV4226", fmt.Sprintf("array literal expected %d elements but got %d", arrayType.ArrayLength, expandedCount), expr.Span)
		}
	} else if expandedCount == 0 && len(expr.Elements) == 0 {
		return Type{}, evt1Diagnostic("CV4225", "empty array literal requires an explicit fixed-array type", expr.Span)
	}
	var err error
	for i, element := range expr.Elements {
		repeat, repeated := element.(*RepeatInitializer)
		if repeated {
			element = repeat.Value
		}
		var elemExpected *Type
		if arrayType.ArrayElem != nil {
			elemExpected = arrayType.ArrayElem
		}
		var elementType Type
		if elemExpected != nil {
			elementType, err = validateExprAgainstExpected(env, scope, element, *elemExpected, templateInfo, inComptimeFn)
		} else {
			elementType, err = validateExpr(env, scope, element, templateInfo, inComptimeFn)
		}
		if err != nil {
			return Type{}, err
		}
		if repeated && (repeat.ResolvedCount > 1 || openRepetition) && !evt1InitializerMayRepeatIndependently(env, element, elementType) {
			return Type{}, evt1Diagnostic("REPETITION_OWNERSHIP_INVALID", "initializer repetition requires every conceptual initialization to be independently legal", repeat.Span)
		}
		if i == 0 && arrayType.ArrayElem == nil {
			elem := evt1CanonicalType(env, elementType.valueType())
			arrayType = Type{
				Name:        elem.String() + "[]",
				Kind:        TypeArray,
				ArrayElem:   &elem,
				ArrayLength: expandedCount,
				StorageKind: StorageArray,
				Shape:       []StorageDimension{{Extent: expandedCount, Expression: fmt.Sprintf("%d", expandedCount)}},
				Contiguous:  true,
				Layout:      "row-major",
				Span:        expr.Span,
			}
		}
		if elemExpected != nil && !elemExpected.valueType().Equal(elementType.valueType()) {
			return Type{}, evt1Diagnostic("CV4227", fmt.Sprintf("array literal element %d expected %s but got %s", i+1, elemExpected.String(), elementType.String()), element.exprSpan())
		}
		if elemExpected == nil && arrayType.ArrayElem != nil && !arrayType.ArrayElem.valueType().Equal(elementType.valueType()) {
			return Type{}, evt1Diagnostic("CV4227", fmt.Sprintf("array literal element %d expected %s but got %s", i+1, arrayType.ArrayElem.String(), elementType.String()), element.exprSpan())
		}
	}
	if arrayType.ArrayElem == nil {
		return Type{}, evt1Diagnostic("CV4225", "empty array literal requires an explicit fixed-array type", expr.Span)
	}
	return arrayType, nil
}

func evt1HasOpenInitializerRepetition(expr ArrayLiteralExpr, templateInfo *evt1TemplateInfo) bool {
	if templateInfo == nil {
		return false
	}
	valueParams := map[string]bool{}
	for _, parameter := range templateInfo.Decl.Parameters {
		if parameter.Kind == "value" {
			valueParams[parameter.Name] = true
		}
	}
	for _, element := range expr.Elements {
		repeat, ok := element.(*RepeatInitializer)
		if !ok {
			continue
		}
		if repeat.Count == nil {
			return true
		}
		if name, ok := repeat.Count.(*NameExpr); ok && valueParams[name.Name] {
			return true
		}
	}
	return false
}

func evt1ResolveInitializerRepetitions(env *semanticEnv, scope *evt1Scope, expr *ArrayLiteralExpr, expected *Type) (int, error) {
	total, bareIndex := 0, -1
	for i, element := range expr.Elements {
		repeat, ok := element.(*RepeatInitializer)
		if !ok {
			total++
			continue
		}
		if repeat.Count == nil {
			if bareIndex >= 0 {
				return 0, evt1Diagnostic("REPETITION_COUNT_NOT_INFERABLE", "an initializer may contain only one fill-remainder ellipsis", repeat.Span)
			}
			bareIndex = i
			continue
		}
		evalScope := evt1SeedComptimeScope(env)
		if scope != nil {
			evalScope = evt1EvalScopeFromValidation(scope, env)
		}
		value, err := evt1EvalExpr(newEVT1ComptimeState(env), evalScope, repeat.Count)
		if err != nil || value.Kind != ValueInt {
			return 0, evt1Diagnostic("REPETITION_COUNT_NOT_COMPTIME", "ellipsis repetition count must be a compile-time integer", repeat.Count.exprSpan())
		}
		if value.IntValue < 0 {
			return 0, evt1Diagnostic("REPETITION_COUNT_NEGATIVE", "ellipsis repetition count must be nonnegative", repeat.Count.exprSpan())
		}
		if value.IntValue > evt1StorageMaxFixedExtent {
			return 0, evt1Diagnostic("REPETITION_COUNT_TOO_LARGE", fmt.Sprintf("ellipsis repetition count %d exceeds limit %d", value.IntValue, evt1StorageMaxFixedExtent), repeat.Count.exprSpan())
		}
		repeat.ResolvedCount = value.IntValue
		total += value.IntValue
	}
	if bareIndex >= 0 {
		if expected == nil || expected.ArrayElem == nil || evt1StorageHasRuntimeShape(*expected) {
			return 0, evt1Diagnostic("REPETITION_COUNT_NOT_INFERABLE", "bare ellipsis requires a statically known destination extent", expr.Elements[bareIndex].exprSpan())
		}
		if bareIndex != len(expr.Elements)-1 {
			return 0, evt1Diagnostic("REPETITION_COUNT_NOT_INFERABLE", "fill-remainder ellipsis must be the final initializer element", expr.Elements[bareIndex].exprSpan())
		}
		remaining := expected.ArrayLength - total
		if remaining < 0 {
			return 0, evt1Diagnostic("INITIALIZER_TOO_LARGE", fmt.Sprintf("initializer expands to at least %d elements for extent %d", total, expected.ArrayLength), expr.Elements[bareIndex].exprSpan())
		}
		repeat := expr.Elements[bareIndex].(*RepeatInitializer)
		repeat.ResolvedCount = remaining
		total += remaining
	}
	if expected != nil && expected.ArrayElem != nil && total > expected.ArrayLength {
		return 0, evt1Diagnostic("INITIALIZER_TOO_LARGE", fmt.Sprintf("initializer expands to %d elements for extent %d", total, expected.ArrayLength), expr.Span)
	}
	return total, nil
}

func evt1InitializerMayRepeatIndependently(env *semanticEnv, expr Expr, t Type) bool {
	if _, moved := expr.(*MoveExpr); moved {
		return false
	}
	if evt1TypeCopyable(env, t) {
		return true
	}
	switch expr.(type) {
	case *CallExpr, *TemplateCallExpr, *ConstructExpr, *StructConstructExpr:
		return true
	default:
		return false
	}
}

func validateNDArrayLiteralExpr(env *semanticEnv, scope *evt1Scope, expr ArrayLiteralExpr, expected Type, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	shape, leaves, ragged, rankMismatch := evt1NestedLiteralShape(&expr)
	if ragged {
		return Type{}, evt1Diagnostic("CV4556", "ndarray literal is ragged; every dimension must be rectangular", expr.Span)
	}
	if rankMismatch || len(shape) != evt1StorageRank(expected) {
		return Type{}, evt1Diagnostic("CV4554", fmt.Sprintf("ndarray literal rank %d does not match rank %d", len(shape), evt1StorageRank(expected)), expr.Span)
	}
	for i := range shape {
		if expected.Shape[i].Runtime || shape[i] != expected.Shape[i].Extent {
			return Type{}, evt1Diagnostic("CV4555", fmt.Sprintf("ndarray literal shape %v does not match %s", shape, expected.String()), expr.Span)
		}
	}
	for i, leaf := range leaves {
		leafType, err := validateExprAgainstExpected(env, scope, leaf, *expected.ArrayElem, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if !expected.ArrayElem.valueType().Equal(leafType.valueType()) {
			return Type{}, evt1Diagnostic("CV4227", fmt.Sprintf("ndarray literal element %d expected %s but got %s", i+1, expected.ArrayElem.String(), leafType.String()), leaf.exprSpan())
		}
	}
	return expected, nil
}

func evt1NestedLiteralShape(expr Expr) ([]int, []Expr, bool, bool) {
	literal, ok := expr.(*ArrayLiteralExpr)
	if !ok {
		return nil, []Expr{expr}, false, false
	}
	shape := []int{len(literal.Elements)}
	var leaves []Expr
	var childShape []int
	childrenAreLiterals := false
	childrenAreScalars := false
	for i, element := range literal.Elements {
		_, childIsLiteral := element.(*ArrayLiteralExpr)
		childrenAreLiterals = childrenAreLiterals || childIsLiteral
		childrenAreScalars = childrenAreScalars || !childIsLiteral
		subShape, subLeaves, ragged, rankMismatch := evt1NestedLiteralShape(element)
		if ragged || rankMismatch {
			return nil, nil, ragged, rankMismatch
		}
		if i == 0 {
			childShape = subShape
		} else if !slices.Equal(childShape, subShape) {
			return nil, nil, true, false
		}
		leaves = append(leaves, subLeaves...)
	}
	if childrenAreLiterals && childrenAreScalars {
		return nil, nil, true, false
	}
	return append(shape, childShape...), leaves, false, false
}

func validateKnownType(env *semanticEnv, t Type, span Span, conceptParam string, allowConceptApp bool) error {
	if t.Scoped && !t.isReference() && t.Kind != TypeConceptParam && t.Kind != TypeCallable && t.Kind != TypeCallback && !evt1IsRefStructType(env, evt1CanonicalType(env, t)) && t.Kind != TypeDyn {
		return evt1Diagnostic("CV4525", "scoped requires a reference or ref struct type; remove scoped or use scoped ref "+t.Name, span)
	}
	if t.Kind == TypeRange || (t.Name == "Range" && len(t.TypeArgs) > 0) {
		if len(t.TypeArgs) != 1 || !evt1IntegralRepresentation(t.TypeArgs[0]) || t.TypeArgs[0].Quantity != nil {
			return evt1Diagnostic("RANGE_TYPE_INVALID", "Range requires one dimensionless integer element type", span)
		}
		return nil
	}
	if t.Kind == TypeAddress || t.Kind == TypeTypedStorage {
		if len(t.TypeArgs) != 1 {
			return evt1Diagnostic("STORAGE_TYPE_ARITY", fmt.Sprintf("%s requires exactly one type argument", t.Name), span)
		}
		if err := validateKnownType(env, t.TypeArgs[0], span, conceptParam, false); err != nil {
			return err
		}
		if t.Kind == TypeAddress && t.TypeArgs[0].Kind != TypeStruct && t.TypeArgs[0].Kind != TypeConceptParam {
			return evt1Diagnostic("ADDRESS_SPACE_TAG_INVALID", fmt.Sprintf("Address space must be a nominal struct tag, got %s", t.TypeArgs[0].String()), span)
		}
		return nil
	}
	if decl, ok := env.structs[t.Name]; ok && len(t.TypeArgs) == 0 {
		if decl.Table && !decl.TableSized {
			return evt1Diagnostic("TABLE_CARDINALITY_REQUIRED", "unsized table is a schema only; owning storage requires table<N>", span)
		}
		return nil
	}
	if _, ok := env.genericTypeInstances[t.Name]; ok {
		return nil
	}
	if len(t.TypeArgs) > 0 {
		if _, ok := env.genericTypes[t.Name]; ok {
			_, err := evt1InstantiateGenericType(env, t)
			return err
		}
	}
	if t.Kind == TypeInferred {
		return evt1Diagnostic("CALLABLE_AUTO_FIELD_EXISTENTIAL", "`auto` is only permitted for local bindings and inferred function returns; stored fields and parameters require an exact type", span)
	}
	if alias, ok := env.typeAliases[t.Name]; ok {
		return validateKnownType(env, alias, span, conceptParam, allowConceptApp)
	}
	if t.Kind == TypeCallable {
		return nil
	}
	if t.Kind == TypeCallback {
		for _, param := range t.CallableParams {
			if err := validateKnownType(env, param, span, conceptParam, false); err != nil {
				return err
			}
		}
		if t.CallableResult == nil {
			return evt1Diagnostic("CALLBACK_SIGNATURE_INVALID", "callback signature requires a result type", span)
		}
		return validateKnownType(env, *t.CallableResult, span, conceptParam, false)
	}
	if evt1IsTensorType(t) {
		return evt1ValidateTensorType(env, t, span, conceptParam)
	}
	if t.Kind == TypeDyn {
		decl, ok := env.concepts[t.Name]
		if !ok || !decl.Interface {
			return evt1Diagnostic("DYN_REQUIRES_INTERFACE", fmt.Sprintf("dyn requires an interface, got %s", t.Name), span)
		}
		return nil
	}
	if t.PointerTo != nil {
		return validateKnownType(env, *t.PointerTo, span, conceptParam, allowConceptApp)
	}
	if t.ArrayElem != nil {
		if err := validateKnownType(env, *t.ArrayElem, span, conceptParam, allowConceptApp); err != nil {
			return err
		}
		if len(t.Shape) == 0 && t.ArrayLengthExpr == nil {
			return evt1Diagnostic("CV4220", "storage types require an explicit shape", span)
		}
		return nil
	}
	if t.Kind == TypeConceptParam {
		if conceptParam != "" && slices.Contains(strings.Split(conceptParam, "|"), t.Name) {
			return nil
		}
		return evt1Diagnostic("CV4148", fmt.Sprintf("unknown concept parameter %s", t.Name), span)
	}
	if len(t.TypeArgs) > 0 {
		if t.Name == "Verdict" {
			if len(t.TypeArgs) != 2 {
				return evt1Diagnostic("VERDICT_TYPE_INVALID", "Verdict requires Evidence and Refutation type arguments", span)
			}
			for _, arg := range t.TypeArgs {
				if err := validateKnownType(env, arg, span, conceptParam, false); err != nil {
					return err
				}
				if !evt1TypeContainsConceptParameter(arg) && !evt1IsComptimeType(env, arg) {
					return evt1Diagnostic("VERDICT_PAYLOAD_INVALID", "Verdict payload must be a closed resource-free comptime value: "+arg.String(), span)
				}
			}
			return nil
		}
		if t.Name == "Async" {
			if len(t.TypeArgs) != 1 {
				return evt1Diagnostic("ASYNC_RETURN_TYPE_INVALID", "Async requires exactly one eventual value type", span)
			}
			if err := validateKnownType(env, t.TypeArgs[0], span, conceptParam, false); err != nil {
				return err
			}
			return nil
		}
		if t.Name == evt1InferenceName {
			if len(t.TypeArgs) != 1 {
				return evt1Diagnostic("INFERENCE_TYPE_INVALID", "Inference requires exactly one candidate type", span)
			}
			if err := validateKnownType(env, t.TypeArgs[0], span, conceptParam, false); err != nil {
				return err
			}
			decl, ok := env.enums[t.TypeArgs[0].Name]
			if !ok {
				return evt1Diagnostic("INFERENCE_TYPE_INVALID", fmt.Sprintf("Inference candidate type must be an enum, got %s", t.TypeArgs[0].String()), span)
			}
			for _, variant := range decl.Variants {
				if len(variant.Payload) != 0 {
					return evt1Diagnostic("INFERENCE_TYPE_INVALID", fmt.Sprintf("Inference candidate enum %s must contain only payload-free variants", decl.Name), variant.Span)
				}
			}
			return nil
		}
		if t.Name == evt1SpanMutableName || t.Name == evt1SpanReadonlyName {
			if len(t.TypeArgs) != 1 {
				return evt1Diagnostic("CV4601", fmt.Sprintf("%s requires exactly one element type", t.Name), span)
			}
			if err := validateKnownType(env, t.TypeArgs[0], span, conceptParam, false); err != nil {
				return err
			}
			if t.TypeArgs[0].Name == "void" || t.TypeArgs[0].isReference() || evt1IsSpanType(t.TypeArgs[0]) {
				return evt1Diagnostic("CV4601", fmt.Sprintf("%s element type %s is not a fixed scalar element", t.Name, t.TypeArgs[0].String()), span)
			}
			return nil
		}
		if t.Name == "Option" || t.Name == "Result" {
			required := 1
			if t.Name == "Result" {
				required = 2
			}
			if len(t.TypeArgs) != required {
				return evt1Diagnostic("CV4540", fmt.Sprintf("%s requires exactly %d type argument(s), got %d", t.Name, required, len(t.TypeArgs)), span)
			}
			for _, arg := range t.TypeArgs {
				if err := validateKnownType(env, arg, span, conceptParam, false); err != nil {
					return err
				}
				if evt1IsImmovableValueType(env, arg) {
					return evt1Diagnostic("CV4549", fmt.Sprintf("%s payload type %s is immovable and cannot be embedded by value", t.Name, arg.String()), span)
				}
			}
			return nil
		}
		if _, ok := env.concepts[t.Name]; ok {
			if !allowConceptApp {
				return evt1Diagnostic("CV4164", fmt.Sprintf("concept %s cannot be used as a runtime type", t.String()), span)
			}
			if len(t.TypeArgs) != 1 {
				return evt1Diagnostic("CV4149", fmt.Sprintf("concept %s requires exactly one type argument", t.Name), span)
			}
			return validateKnownType(env, t.TypeArgs[0], span, conceptParam, false)
		}
		if evt1IsFloating(Type{Name: t.Name, Kind: TypeBuiltin}) {
			return evt1Diagnostic("CV4102", fmt.Sprintf("%s: <...> here is a unit/dimension expression, not a precision parameter; use half / float16, float / float32, or double / float64 for representation", t.String()), span)
		}
		return evt1Diagnostic("CV4102", fmt.Sprintf("unknown type application %s", t.String()), span)
	}
	if _, ok := env.profile.builtinType(t.Name, span); ok {
		return nil
	}
	if _, ok := env.handles[t.Name]; ok {
		return nil
	}
	if _, ok := env.enums[t.Name]; ok {
		return nil
	}
	if _, ok := env.structs[t.Name]; ok {
		return nil
	}
	if _, ok := env.layouts[t.Name]; ok {
		if !t.isReference() {
			return evt1Diagnostic("CV4577", fmt.Sprintf("layout %s is a non-owning view and must be used through ref or ref const", t.Name), span)
		}
		return nil
	}
	if _, ok := env.streams[t.Name]; ok {
		if !t.isReference() {
			return evt1Diagnostic("CV4584", fmt.Sprintf("stream %s is a zero-storage view and must be used through ref or ref const", t.Name), span)
		}
		return nil
	}
	if _, ok := env.automata[t.Name]; ok {
		return evt1Diagnostic("CV4263", fmt.Sprintf("automata %s cannot be used as a runtime type", t.Name), span)
	}
	switch t.Name {
	case "bfloat16", "float8e4m3", "float8e5m2", "float8", "float4":
		return evt1Diagnostic("FLOAT_REPRESENTATION_UNSUPPORTED", fmt.Sprintf("%s has no qualified EVT1 C11 representation and arithmetic lowering; float8/float4 also require an explicit encoding", t.Name), span)
	}
	return evt1Diagnostic("CV4102", fmt.Sprintf("unknown enum or type %s", t.Name), span)
}

func validateExpr(env *semanticEnv, scope *evt1Scope, expr Expr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	restore := evt1EnterValidationContext(scope, templateInfo, inComptimeFn)
	defer restore()
	switch e := expr.(type) {
	case *ComptimeValueExpr:
		if !inComptimeFn {
			return Type{}, evt1Diagnostic("CV4200", "an evaluator value is only valid in a comptime binding", e.Span)
		}
		return e.Value.Type, nil
	case *InterpretExpr:
		if err := validateKnownType(env, e.Target, e.Span, "", false); err != nil {
			return Type{}, err
		}
		e.Target = evt1CanonicalType(env, e.Target)
		source, err := validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		source = evt1CanonicalType(env, source)
		e.SourceType = source
		if templateInfo != nil && evt1TypeDependsOnParam(source, templateInfo.Decl.TypeParam) {
			// An open generic has no concrete representation yet. Every
			// instantiation rechecks this node after substitution.
			return e.Target, nil
		}
		if source.Quantity != nil {
			if e.Target.Quantity == nil && evt1NumericRepresentation(source) && evt1NumericRepresentation(e.Target) {
				return Type{}, evt1Diagnostic("INTERPRET_USE_MAGNITUDE", "quantity stripping uses Magnitude(value)", e.Span)
			}
			if e.Target.Quantity != nil && source.Quantity.SameDimension(*e.Target.Quantity) {
				if source.Quantity.Equal(*e.Target.Quantity) {
					return Type{}, evt1Diagnostic("INTERPRET_INVALID", "source already has the target quantity meaning; use the value directly", e.Span)
				}
				return Type{}, evt1Diagnostic("INTERPRET_USE_AS", "this is a unit conversion; use value as T", e.Span)
			}
			return Type{}, evt1Diagnostic("INTERPRET_INVALID", "interpret cannot change an existing quantity's semantic dimension", e.Span)
		}
		if e.Target.Quantity == nil || !evt1NumericRepresentation(source) || !evt1NumericRepresentation(e.Target) {
			return Type{}, evt1Diagnostic("INTERPRET_INVALID", "interpret only attaches a quantity to a matching numeric scalar; it cannot reinterpret bits, authority, storage, or address spaces", e.Span)
		}
		if source.Name != e.Target.Name || source.Kind != e.Target.Kind || source.Const != e.Target.Const {
			return Type{}, evt1Diagnostic("INTERPRET_REPRESENTATION", "source and target scalar representations must match; convert first with `as` (for example, interpret (raw as double) as double<m>)", e.Span)
		}
		return e.Target, nil
	case *CastExpr:
		if err := validateKnownType(env, e.Target, e.Span, "", false); err != nil {
			return Type{}, err
		}
		e.Target = evt1CanonicalType(env, e.Target)
		var source Type
		if _, literal := e.Value.(*FloatLiteral); literal && e.Target.Quantity == nil && e.Target.Name == "double" {
			// A floating literal is context-typed by binary64 when the cast
			// directly names that representation; do not round it through float.
			source = e.Target
		} else {
			var err error
			source, err = validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
		}
		source = evt1CanonicalType(env, source)
		e.SourceType = source
		if !evt1NumericRepresentation(source) || !evt1NumericRepresentation(e.Target) {
			return Type{}, evt1Diagnostic("NUMERIC_CAST_REQUIRED", "as requires numeric source and target representations", e.Span)
		}
		if (source.Quantity == nil) != (e.Target.Quantity == nil) {
			if source.Quantity == nil {
				return Type{}, evt1Diagnostic("CAST_QUANTITY_SEMANTICS", "scalar-to-quantity conversion does not derive a unit; use an explicit semantic boundary: interpret value as T", e.Span)
			}
			return Type{}, evt1Diagnostic("CAST_QUANTITY_SEMANTICS", "as cannot erase a quantity; use Magnitude(value) to extract its current-unit scalar", e.Span)
		}
		if source.Quantity != nil && !source.Quantity.SameDimension(*e.Target.Quantity) {
			return Type{}, evt1Diagnostic("CAST_QUANTITY_SEMANTICS", "as cannot change a quantity dimension; source and target dimensions differ", e.Span)
		}
		if source.Quantity != nil && !source.Quantity.Equal(*e.Target.Quantity) {
			if !evt1IsFloating(e.Target) {
				return Type{}, evt1Diagnostic("CAST_QUANTITY_SEMANTICS", "scaled integer quantity casts require an explicit exactness policy; use a floating representation", e.Span)
			}
			if _, _, ok := source.Quantity.ScaleRatioToChecked(*e.Target.Quantity); !ok {
				return Type{}, evt1Diagnostic("QUANTITY_SCALE_OVERFLOW", "exact unit scale ratio exceeds the bounded compile-time rational range", e.Span)
			}
			e.Kind = "unit_scaled_float"
			return e.Target, nil
		}
		if evt1IsFloating(source) && evt1IntegralRepresentation(e.Target) {
			return Type{}, evt1Diagnostic("FLOAT_TO_INT_ROUNDING_REQUIRED", "floating-point to integer conversion requires TruncTo<T>, FloorTo<T>, CeilTo<T>, or RoundTo<T>", e.Span)
		}
		if evt1IntegralRepresentation(source) && evt1IntegralRepresentation(e.Target) {
			e.Kind = "integer_checked_range"
		} else if evt1IntegralRepresentation(source) {
			e.Kind = "integer_to_float"
		} else {
			e.Kind = "float_representation"
		}
		return e.Target, nil
	case *CallableExpr:
		return evt1ValidateCallableExpr(env, scope, e, templateInfo, inComptimeFn)
	case *AwaitExpr:
		if !scope.inAsync || inComptimeFn || scope.inAutomataState {
			return Type{}, evt1Diagnostic("AWAIT_OUTSIDE_ASYNC", "await is only valid inside an async function", e.Span)
		}
		if name, named := e.Value.(*NameExpr); named {
			if binding, found := scope.lookup(name.Name); found && binding.t.Kind == TypeAsync {
				return Type{}, evt1Diagnostic("ASYNC_COPY_INVALID", "awaiting a named Async operation transfers it into the machine stack; use await move operation", e.Span)
			}
		}
		operand, err := validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if operand.Kind != TypeAsync || operand.Name != "Async" || len(operand.TypeArgs) != 1 {
			return Type{}, evt1Diagnostic("AWAIT_REQUIRES_ASYNC_VALUE", fmt.Sprintf("await requires Async<T>, got %s", operand.String()), e.Span)
		}
		e.ResultType = evt1CanonicalType(env, operand.TypeArgs[0])
		return e.ResultType, nil
	case *IntLiteral:
		t, _ := evt1BuiltinType("int", e.Span)
		if e.Unsigned {
			t, _ = evt1BuiltinType("uint", e.Span)
		}
		if err := evt1ResolveIntegerLiteral(e, t); err != nil {
			return Type{}, err
		}
		return t, nil
	case *FloatLiteral:
		if e.ResolvedType.Name != "" {
			return e.ResolvedType, nil
		}
		t, _ := evt1BuiltinType("float", e.Span)
		return t, nil
	case *StringLiteral:
		t, _ := evt1BuiltinType("string", e.Span)
		return t, nil
	case *BoolLiteral:
		t, _ := evt1BuiltinType("bool", e.Span)
		return t, nil
	case *ArrayLiteralExpr:
		return validateArrayLiteralExpr(env, scope, *e, nil, templateInfo, inComptimeFn)
	case *InferExpr:
		return Type{}, evt1Diagnostic("INFER_REQUIRES_INFERENCE_CONTEXT", "infer requires an expected Inference<T> type", e.Span)
	case *DecideExpr:
		return Type{}, evt1Diagnostic("DECIDE_REQUIRES_ENUM_CONTEXT", "decide requires an expected enum type", e.Span)
	case *ParenExpr:
		return validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
	case *NameExpr:
		if binding, ok := scope.lookup(e.Name); ok {
			if err := evt1CheckReadableBinding(e.Name, binding, e.Span); err != nil {
				return Type{}, err
			}
			if binding.isInstance() {
				return Type{}, evt1Diagnostic("AUTOMATA_CAPTURE_LIFETIME_INVALID", fmt.Sprintf("automata instance %s cannot escape its explicit captured state lifetime", e.Name), e.Span)
			}
			if binding.t.isReference() {
				return evt1CanonicalType(env, binding.t.borrowBase()), nil
			}
			return evt1CanonicalType(env, binding.t), nil
		}
		if _, ok := env.automata[e.Name]; ok {
			return Type{}, evt1Diagnostic("CV4263", fmt.Sprintf("automata %s cannot be used as a runtime expression", e.Name), e.Span)
		}
		if bindingSpan, ok := env.escapedArmBinding[e.Name]; ok {
			return Type{}, evt1Diagnostic("CV4114", fmt.Sprintf("payload binding %s is scoped to its match arm", e.Name), bindingSpan)
		}
		if scope.inAutomataState {
			return Type{}, evt1Diagnostic("AUTOMATA_CAPTURE_IMPLICIT_FORBIDDEN", fmt.Sprintf("name %s is not explicit automata state, machine state, or a transient local", e.Name), e.Span)
		}
		if scope.callableOuter != nil {
			if _, outer := scope.callableOuter.lookup(e.Name); outer {
				return Type{}, evt1Diagnostic("CALLABLE_CAPTURE_REQUIRED", fmt.Sprintf("outer lexical value %s must be listed in callable `with (...)`", e.Name), e.Span)
			}
		}
		return Type{}, evt1Diagnostic("CV4024", fmt.Sprintf("unknown name %s", e.Name), e.Span)
	case *FieldExpr:
		if qualifier, ok := e.Receiver.(*FieldExpr); ok {
			if instance, ok := qualifier.Receiver.(*NameExpr); ok {
				if binding, found := scope.lookup(instance.Name); found && binding.isInstance() {
					info := env.automataInfo[binding.instanceAutomata]
					if qualifier.Field == "state" {
						for _, field := range info.Decl.StateFields {
							if field.Name == e.Field {
								e.AutomataStorage = "state:" + instance.Name
								return evt1CanonicalType(env, field.Type), nil
							}
						}
						return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("unknown automata state field %s.%s", info.Decl.Name, e.Field), e.Span)
					}
					for _, machine := range info.Decl.Machines {
						if machine.Name == qualifier.Field {
							for _, field := range machine.Fields {
								if field.Name == e.Field {
									e.AutomataStorage = "machine:" + instance.Name + ":" + machine.Name
									return evt1CanonicalType(env, field.Type), nil
								}
							}
							return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("unknown machine field %s.%s", machine.Name, e.Field), e.Span)
						}
					}
				}
			}
		}
		receiverType, err := validateExpr(env, scope, e.Receiver, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if region, ok := evt1LayoutRegion(env, receiverType.Name, e.Field); ok {
			layoutName := receiverType.Name
			if stream, isStream := env.streams[receiverType.Name]; isStream {
				layoutName = stream.LayoutName
			}
			e.RegionID, e.LayoutName, e.RegionOffset, e.RegionExtent, e.RegionAlignment = region.ID, layoutName, region.Offset, region.ByteExtent, region.Alignment
		}
		if templateInfo != nil && evt1TypeDependsOnParam(receiverType, templateInfo.Decl.TypeParam) && !evt1OpenGenericFieldSetAvailable(env, receiverType) {
			return Type{}, evt1Diagnostic("CV4172", "dependent field access is not allowed in EVT1 M1B-B templates", e.Span)
		}
		if receiverType.Kind == TypeDyn {
			_, requirements, _ := evt1InterfaceRuntimeRequirements(env, receiverType.Name, map[string]bool{})
			for _, req := range requirements {
				if req.Name == e.Field {
					e.DynInterface, e.DynReadonly = receiverType.Name, req.Readonly || receiverType.Const
					out := evt1CanonicalType(env, req.Type.valueType())
					return out, nil
				}
			}
			return Type{}, evt1Diagnostic("DYN_FIELD_NOT_IN_INTERFACE", fmt.Sprintf("field %s is not in interface %s", e.Field, receiverType.Name), e.Span)
		}
		fields, baseName, err := evt1FieldSet(env, scope, receiverType)
		if err != nil {
			return Type{}, evt1Diagnostic("CV4025", err.Error(), e.Span)
		}
		fieldType, ok := fields[e.Field]
		if !ok {
			return Type{}, evt1Diagnostic("CV4026", fmt.Sprintf("unknown field %s on %s", e.Field, baseName), e.Span)
		}
		if decl, ok := env.structs[baseName]; ok && evt1FieldVisibility(decl, e.Field) == "private" && env.validatingMethod != baseName {
			return Type{}, evt1Diagnostic("CLASS_PRIVATE_MEMBER_ACCESS", fmt.Sprintf("field %s.%s is private", baseName, e.Field), e.Span)
		}
		if fieldType.isReference() {
			return evt1CanonicalType(env, fieldType.borrowBase()), nil
		}
		return evt1CanonicalType(env, fieldType), nil
	case *CallExpr:
		if evt1IsObservationCall(e) {
			if _, shadowed := scope.lookup("compiler"); !shadowed {
				return validateObservationCall(env, scope, e, templateInfo, inComptimeFn)
			}
		}
		if e.Callee == "Magnitude" && evt1ValueIntrinsicInScope(env, scope, e) {
			if len(e.Args) != 1 {
				return Type{}, evt1Diagnostic("QUANTITY_MAGNITUDE_INVALID", "Magnitude expects one unit-bearing numeric value", e.Span)
			}
			source, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1NumericRepresentation(source) || source.Quantity == nil {
				return Type{}, evt1Diagnostic("QUANTITY_MAGNITUDE_INVALID", "Magnitude expects a unit-bearing numeric value", e.Span)
			}
			e.Intrinsic = "quantity_magnitude"
			source.Quantity = nil
			return source, nil
		}
		if result, handled, err := evt1ValidateRawStorageCall(env, scope, e, templateInfo, inComptimeFn); handled {
			return result, err
		}
		if e.Callee == "VerifyPoisonReleasedRegion" {
			if len(e.Args) != 2 {
				return Type{}, evt1Diagnostic("VERIFY_POISON_ARGUMENTS", "VerifyPoisonReleasedRegion requires a SystemMemory address and byte extent", e.Span)
			}
			address, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			extent, err := validateExpr(env, scope, e.Args[1], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if address.Kind != TypeAddress || len(address.TypeArgs) != 1 || address.TypeArgs[0].Name != "SystemMemory" || !evt1ByteDisplacement(extent) {
				return Type{}, evt1Diagnostic("VERIFY_POISON_ARGUMENTS", "VerifyPoisonReleasedRegion requires Address<SystemMemory> and usize<byte>", e.Span)
			}
			e.Intrinsic = "verify_poison_released_region"
			out, _ := evt1BuiltinType("void", e.Span)
			return out, nil
		}
		if e.Callee == "OptionValue" && len(e.Args) == 1 {
			optionType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !optionType.isReference() || !evt1IsOptionType(optionType) || len(optionType.TypeArgs) != 1 {
				return Type{}, evt1Diagnostic("OPTION_VALUE_ARGUMENT", "OptionValue requires ref Option<T> or ref const Option<T>", e.Span)
			}
			e.Intrinsic = "option_value"
			result := optionType.TypeArgs[0].valueType()
			result.Ownership = "ref"
			result.Const = optionType.Const
			result.Span = e.Span
			return result, nil
		}
		storagePlace, _, storageCall := evt1StorageBindingForCall(env, scope, e, templateInfo)
		if (e.Callee == "Initialize" || e.Callee == "Destroy" || e.Callee == "Value") && storageCall {
			element := storagePlace.t.TypeArgs[0]
			storageName := storagePlace.path.Root
			if len(storagePlace.path.Fields) != 0 {
				storageName += "." + strings.Join(storagePlace.path.Fields, ".")
			}
			objectState := scope.storageState(storagePlace.path, evt1StorageInitialized)
			if e.Callee == "Initialize" {
				if len(e.Args) != 2 {
					return Type{}, evt1Diagnostic("STORAGE_LIFETIME_ARGUMENTS", "Initialize requires storage and one initial value", e.Span)
				}
				if objectState == evt1StorageInitialized {
					return Type{}, evt1Diagnostic("STORAGE_DOUBLE_INITIALIZE", fmt.Sprintf("Storage %s already contains a live %s", storageName, element.String()), e.Span)
				}
				if objectState == evt1StorageMaybeInitialized {
					return Type{}, evt1Diagnostic("STORAGE_MAYBE_INITIALIZED", fmt.Sprintf("Storage %s is initialized on some control-flow paths", storageName), e.Span)
				}
				valueType, err := validateExprAgainstExpected(env, scope, e.Args[1], element, templateInfo, inComptimeFn)
				if err != nil {
					return Type{}, err
				}
				if !evt1TypesCompatible(env, element, valueType, "") {
					return Type{}, evt1Diagnostic("STORAGE_INITIALIZER_TYPE", fmt.Sprintf("Initialize expected %s but got %s", element.String(), valueType.String()), e.Args[1].exprSpan())
				}
				scope.setStorageState(storagePlace.path, evt1StorageInitialized)
				scope.setStorageInitializedFact(storagePlace.path, FactProven)
				out := element.valueType()
				out.Ownership = "ref"
				out.Span = e.Span
				return out, nil
			}
			if e.Callee == "Value" {
				if len(e.Args) != 1 {
					return Type{}, evt1Diagnostic("STORAGE_LIFETIME_ARGUMENTS", "Value requires one Storage<T>", e.Span)
				}
				if objectState == evt1StorageMaybeInitialized {
					return Type{}, evt1Diagnostic("STORAGE_VALUE_MAYBE_UNINITIALIZED", fmt.Sprintf("Storage %s is not initialized on every control-flow path", storageName), e.Span)
				}
				if objectState != evt1StorageInitialized {
					return Type{}, evt1Diagnostic("STORAGE_VALUE_UNINITIALIZED", fmt.Sprintf("Storage %s does not contain a live %s", storageName, element.String()), e.Span)
				}
				out := element.valueType()
				out.Ownership = "ref"
				out.Const = !storagePlace.mutable
				out.Span = e.Span
				return out, nil
			}
			if len(e.Args) != 1 {
				return Type{}, evt1Diagnostic("STORAGE_LIFETIME_ARGUMENTS", "Destroy requires one Storage<T>", e.Span)
			}
			if objectState == evt1StorageMaybeInitialized {
				return Type{}, evt1Diagnostic("STORAGE_DESTROY_MAYBE_UNINITIALIZED", fmt.Sprintf("Storage %s is not initialized on every control-flow path", storageName), e.Span)
			}
			if objectState != evt1StorageInitialized {
				return Type{}, evt1Diagnostic("STORAGE_DESTROY_UNINITIALIZED", fmt.Sprintf("Storage %s does not contain a live %s", storageName, element.String()), e.Span)
			}
			scope.setStorageState(storagePlace.path, evt1StorageUninitialized)
			scope.setStorageInitializedFact(storagePlace.path, FactDisproven)
			scope.invalidateObjectBorrows(storagePlace.path)
			out, _ := evt1BuiltinType("void", e.Span)
			return out, nil
		}
		if e.Callee == "AddressBits" && len(e.Args) == 1 {
			addressType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if addressType.Kind != TypeAddress {
				return Type{}, evt1Diagnostic("ADDRESS_BITS_REQUIRES_ADDRESS", fmt.Sprintf("AddressBits requires Address<Space>, got %s", addressType.String()), e.Span)
			}
			out, _ := evt1BuiltinType("usize", e.Span)
			return out, nil
		}
		if e.ConceptGoal != "" {
			return evt1ValidateConceptAssertion(env, scope, e)
		}
		if result, handled, err := evt1ValidateAtomicIntrinsic(env, scope, e, templateInfo, inComptimeFn); handled {
			return result, err
		}
		if !e.Member {
			if binding, ok := scope.lookup(e.Callee); ok && (binding.t.Kind == TypeCallable || binding.t.Kind == TypeCallback) {
				return evt1ValidateCallableInvocation(env, scope, e, binding, templateInfo, inComptimeFn)
			}
		}
		if e.Member {
			return evt1ValidateMemberCall(env, scope, e, templateInfo, inComptimeFn)
		}
		if e.Callee == "Step" || e.Callee == "Complete" || e.Callee == "Result" {
			asyncOperand := false
			if len(e.Args) == 1 {
				switch arg := e.Args[0].(type) {
				case *NameExpr:
					binding, found := scope.lookup(arg.Name)
					asyncOperand = found && binding.t.Kind == TypeAsync
				case *CallExpr:
					for _, candidate := range env.functions[arg.Callee] {
						if candidate.Async {
							asyncOperand = true
							break
						}
					}
				}
			}
			if len(e.Args) == 1 && asyncOperand {
				if e.Callee == "Result" {
					if name, ok := e.Args[0].(*NameExpr); ok {
						binding, _ := scope.lookup(name.Name)
						if len(binding.t.TypeArgs) == 1 && !evt1TypeCopyable(env, binding.t.TypeArgs[0]) && binding.state == evt1StorageMoved {
							return Type{}, evt1Diagnostic("ASYNC_DOUBLE_RESULT_CONSUME", "movable-only async result was already consumed", e.Span)
						}
					}
				}
				argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
				if err != nil {
					return Type{}, err
				}
				if argType.Kind == TypeAsync && len(argType.TypeArgs) == 1 {
					if e.Callee == "Step" {
						e.Intrinsic = "async_step"
						return Type{Name: "void", Kind: TypeBuiltin, Span: e.Span}, nil
					}
					if e.Callee == "Complete" {
						e.Intrinsic = "async_complete"
						return Type{Name: "bool", Kind: TypeBuiltin, Span: e.Span}, nil
					}
					e.Intrinsic = "async_result"
					if name, ok := e.Args[0].(*NameExpr); ok && !evt1TypeCopyable(env, argType.TypeArgs[0]) {
						scope.setState(name.Name, evt1StorageMoved)
					}
					return evt1CanonicalType(env, argType.TypeArgs[0]), nil
				}
			}
		}
		if e.Callee == "Result" {
			if inComptimeFn {
				return Type{}, evt1Diagnostic("MACHINE_RESULT_BEFORE_COMPLETION", "machine Result is a runtime completion query", e.Span)
			}
			var info *evt1AutomataInfo
			var automataName string
			var machineName *NameExpr
			if len(e.Args) == 1 && scope.inAutomataState {
				machineName, _ = e.Args[0].(*NameExpr)
				automataName = scope.automataName
				e.Intrinsic = "machine_result_inner"
			} else if len(e.Args) == 2 {
				instanceName, ok := e.Args[0].(*NameExpr)
				if !ok {
					return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", "Result requires a local automata instance", e.Span)
				}
				binding, ok := scope.lookup(instanceName.Name)
				if !ok || !binding.isInstance() {
					return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", "Result requires a local automata instance", instanceName.Span)
				}
				info = env.automataInfo[binding.instanceAutomata]
				automataName = binding.instanceAutomata
				machineName, _ = e.Args[1].(*NameExpr)
				e.Intrinsic = "machine_result"
			} else {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", "Result requires Result(Child) in a state or Result(instance, Machine) externally", e.Span)
			}
			if machineName == nil || automataName == "" {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", "Result requires a declared machine name", e.Span)
			}
			known := scope.machineNames[machineName.Name]
			if info != nil {
				_, known = info.MachineOrdinal[machineName.Name]
			}
			if !known {
				return Type{}, evt1Diagnostic("MACHINE_PUSH_UNKNOWN", fmt.Sprintf("unknown machine %s in Result", machineName.Name), machineName.Span)
			}
			return Type{Name: evt1MachineOutcomeTypeName(automataName, machineName.Name), Kind: TypeStruct, Span: e.Span}, nil
		}
		if e.Callee == "Step" || e.Callee == "State" {
			if inComptimeFn {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", e.Callee+" is not available during comptime evaluation", e.Span)
			}
			if len(e.Args) != 2 && !(e.Callee == "Step" && len(e.Args) == 3) {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("%s requires an automata instance and machine name", e.Callee), e.Span)
			}
			instanceName, instanceOK := e.Args[0].(*NameExpr)
			machineName, machineOK := e.Args[1].(*NameExpr)
			if !instanceOK || !machineOK {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("%s requires local instance and declared machine names", e.Callee), e.Span)
			}
			binding, ok := scope.lookup(instanceName.Name)
			if !ok || !binding.isInstance() {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("%s requires a local automata instance", e.Callee), instanceName.Span)
			}
			info := env.automataInfo[binding.instanceAutomata]
			if _, ok := info.MachineOrdinal[machineName.Name]; !ok {
				return Type{}, evt1Diagnostic("MACHINE_STATE_ACCESS_INVALID", fmt.Sprintf("unknown machine %s in automata %s", machineName.Name, info.Decl.Name), machineName.Span)
			}
			if e.Callee == "Step" {
				hasInput := info.Decl.InputType.Name != ""
				if hasInput && len(e.Args) != 3 {
					return Type{}, evt1Diagnostic("MACHINE_STEP_REQUIRES_INPUT", fmt.Sprintf("automata %s is declared `with input %s`; step it with Step(%s, %s, input)", info.Decl.Name, info.Decl.InputType.String(), instanceName.Name, machineName.Name), e.Span)
				}
				if !hasInput && len(e.Args) == 3 {
					return Type{}, evt1Diagnostic("MACHINE_STEP_INPUT_UNEXPECTED", fmt.Sprintf("automata %s has no `with input`; step it with Step(%s, %s)", info.Decl.Name, instanceName.Name, machineName.Name), e.Args[2].exprSpan())
				}
				if hasInput {
					inputType, err := validateExprAgainstExpected(env, scope, e.Args[2], info.Decl.InputType, templateInfo, inComptimeFn)
					if err != nil {
						return Type{}, err
					}
					if !evt1TypesCompatible(env, info.Decl.InputType, inputType, "") {
						return Type{}, evt1Diagnostic("MACHINE_STEP_INPUT_TYPE", fmt.Sprintf("Step input for %s must be %s, got %s", info.Decl.Name, info.Decl.InputType.String(), inputType.String()), e.Args[2].exprSpan())
					}
					e.Intrinsic = "step_machine_input"
					e.MustUseResult = true
					return Type{Name: evt1StepOutcomeTypeName, Kind: TypeEnum, Span: e.Span}, nil
				}
				e.Intrinsic = "step_machine"
				return Type{Name: "void", Kind: TypeBuiltin, Span: e.Span}, nil
			}
			e.Intrinsic = "state_machine"
			return Type{Name: "int", Kind: TypeBuiltin, Span: e.Span}, nil
		}
		if e.Callee == "Tensor" {
			return Type{}, evt1Diagnostic("CV4611", "Tensor(source) requires an explicit tensor<T, Rank> destination type", e.Span)
		}
		if (e.Callee == "HardMax" || e.Callee == "ArgMax" || e.Callee == "Confidence") && evt1ValueIntrinsicInScope(env, scope, e) {
			if len(e.Args) != 1 {
				return Type{}, evt1Diagnostic("INFERENCE_QUERY_INVALID", fmt.Sprintf("%s requires exactly one Inference argument", e.Callee), e.Span)
			}
			argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1IsInferenceType(argType) {
				return Type{}, evt1Diagnostic("INFERENCE_QUERY_INVALID", fmt.Sprintf("%s requires Inference<T>, got %s", e.Callee, argType.String()), e.Args[0].exprSpan())
			}
			e.Intrinsic = "inference_" + e.Callee
			if e.Callee == "ArgMax" {
				e.Intrinsic = "inference_HardMax"
			}
			if e.Callee == "Confidence" {
				out, _ := evt1BuiltinType("float", e.Span)
				return out, nil
			}
			return evt1CanonicalType(env, evt1InferenceCandidateType(argType)), nil
		}
		if e.Callee == evt1SpanMutableName || e.Callee == evt1SpanReadonlyName || e.Callee == "Subspan" || e.Callee == "AsBytes" {
			return validateSpanCall(env, scope, e, nil, templateInfo, inComptimeFn)
		}
		if e.Callee == "Len" && evt1ValueIntrinsicInScope(env, scope, e) {
			if len(e.Args) != 1 {
				return Type{}, evt1Diagnostic("CV4234", fmt.Sprintf("Len expects exactly one argument, got %d", len(e.Args)), e.Span)
			}
			argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1IsSpanType(argType) && (argType.ArrayElem == nil || evt1StorageRank(argType) != 1) {
				return Type{}, evt1Diagnostic("CV4235", "Len requires a rank-1 array argument", e.Args[0].exprSpan())
			}
			out, _ := evt1BuiltinType("int", e.Span)
			return out, nil
		}
		if e.Callee == "Rank" && evt1ValueIntrinsicInScope(env, scope, e) {
			if len(e.Args) != 1 {
				return Type{}, evt1Diagnostic("CV4551", fmt.Sprintf("Rank expects exactly one argument, got %d", len(e.Args)), e.Span)
			}
			argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if argType.ArrayElem == nil {
				return Type{}, evt1Diagnostic("CV4551", "Rank requires array or ndarray storage", e.Args[0].exprSpan())
			}
			out, _ := evt1BuiltinType("int", e.Span)
			return out, nil
		}
		if e.Callee == "Shape" && evt1ValueIntrinsicInScope(env, scope, e) {
			if len(e.Args) != 2 {
				return Type{}, evt1Diagnostic("CV4552", fmt.Sprintf("Shape expects storage and dimension arguments, got %d argument(s)", len(e.Args)), e.Span)
			}
			argType, err := validateExpr(env, scope, e.Args[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if argType.ArrayElem == nil {
				return Type{}, evt1Diagnostic("CV4552", "Shape requires array or ndarray storage", e.Args[0].exprSpan())
			}
			dimType, err := validateExpr(env, scope, e.Args[1], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if dimType.Name != "int" {
				return Type{}, evt1Diagnostic("CV4552", "Shape dimension must be int", e.Args[1].exprSpan())
			}
			if value, err := evt1EvalExpr(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(scope, env), e.Args[1]); err == nil && (value.IntValue < 0 || value.IntValue >= evt1StorageRank(argType)) {
				return Type{}, evt1Diagnostic("CV4553", fmt.Sprintf("shape dimension %d is out of range for rank %d", value.IntValue, evt1StorageRank(argType)), e.Args[1].exprSpan())
			}
			out, _ := evt1BuiltinType("int", e.Span)
			return out, nil
		}
		if _, comptimeCallee := env.comptimeFunctions[e.Callee]; templateInfo != nil && !comptimeCallee {
			return validateTemplateCallExpr(env, scope, e, templateInfo)
		}
		if _, exists := env.comptimeFunctions[e.Callee]; exists && !inComptimeFn {
			return Type{}, evt1Diagnostic("CV4210", fmt.Sprintf("comptime function %s cannot be called from runtime code", e.Callee), e.Span)
		}
		// A unique declaration supplies parameter context before literals are
		// defaulted or range-checked. Overload scoring retains its existing law.
		if candidates := env.functions[e.Callee]; len(candidates) == 1 && len(candidates[0].Params) == len(e.Args) {
			for i, arg := range e.Args {
				if err := evt1ContextualFloatTree(arg, candidates[0].Params[i].Type); err != nil {
					return Type{}, err
				}
			}
		}
		argTypes := make([]Type, len(e.Args))
		for i, arg := range e.Args {
			if evt1NeedsCarrierContext(arg) {
				continue
			}
			if literal, ok := arg.(*IntLiteral); ok {
				// Integer literals remain target-neutral until overload candidates
				// provide an expected parameter type.
				argTypes[i] = Type{Name: "int", Kind: TypeBuiltin, Span: literal.Span}
				continue
			}
			argType, err := validateExpr(env, scope, arg, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			argTypes[i] = argType
		}
		if err := evt1ContextualizeCarrierArguments(env, scope, e.Callee, e.Args, argTypes, templateInfo, inComptimeFn); err != nil {
			return Type{}, err
		}
		if inComptimeFn {
			if comptimeFn, ok := env.comptimeFunctions[e.Callee]; ok {
				if len(comptimeFn.Params) != len(e.Args) {
					return Type{}, evt1Diagnostic("CV4106", fmt.Sprintf("wrong constructor or call payload count for %s: expected %d but got %d", e.Callee, len(comptimeFn.Params), len(e.Args)), e.Span)
				}
				for i, arg := range e.Args {
					parameterType, err := evt1ResolveType(env, scope, comptimeFn.Params[i].Type)
					if err != nil {
						return Type{}, err
					}
					if err := validateCallArgument(env, scope, parameterType, arg, argTypes[i], templateInfo); err != nil {
						return Type{}, err
					}
				}
				return evt1ResolveType(env, scope, comptimeFn.ReturnType)
			}
		}
		fn, err := evt1ResolveOrdinaryCall(env, scope, e.Callee, e.Args, argTypes, templateInfo, e.Span)
		if err != nil {
			if decl, exists := env.templates[e.Callee]; exists {
				if templateInfo != nil && evt1AnyTypeDependsOnParameters(argTypes, templateInfo.Decl.Parameters) {
					// Inside a template body with dependent arguments: type the
					// call symbolically; the caller's instantiations close it.
					if result, ok := evt1DependentTemplateCallResult(env, decl, argTypes); ok {
						return evt1CanonicalType(env, result), nil
					}
					return Type{}, evt1Diagnostic("CV4173", fmt.Sprintf("template call %s cannot infer its arguments from the dependent call", e.Callee), e.Span)
				}
				if inferred, ok := evt1InferClosedTemplateArguments(env, decl, argTypes); ok {
					instance, instanceErr := instantiateTemplateArgs(env, e.Callee, inferred, e.Span)
					if instanceErr != nil {
						return Type{}, instanceErr
					}
					for i, arg := range e.Args {
						if argErr := validateCallArgument(env, scope, instance.Function.Params[i].Type, arg, argTypes[i], templateInfo); argErr != nil {
							return Type{}, argErr
						}
					}
					e.InferredTemplateArgs = inferred
					e.MustUseResult = evt1HasNamedAttribute(instance.Function.Attributes, "must_use")
					instance.InvocationSpans = append(instance.InvocationSpans, e.Span)
					return evt1CanonicalType(env, instance.Function.ReturnType), nil
				}
				return Type{}, evt1Diagnostic("CV4173", fmt.Sprintf("template call %s cannot infer all concrete arguments", e.Callee), e.Span)
			}
			return Type{}, err
		}
		e.MustUseResult = evt1HasNamedAttribute(fn.Attributes, "must_use")
		e.resolvedSignature = evt1FunctionParamSignature(fn)
		if spec, machine, machineErr := evt1MachineIntrinsic(fn); machine {
			if machineErr != nil {
				return Type{}, machineErr
			}
			if inComptimeFn {
				return Type{}, evt1Diagnostic("MACHINE_COMPTIME_INVALID", "machine intrinsic requires runtime execution", e.Span)
			}
			e.Intrinsic = spec.id
		}
		if fn.ExternABI != "" {
			boundaryTypes := []Type{fn.ReturnType}
			for _, param := range fn.Params {
				boundaryTypes = append(boundaryTypes, param.Type)
			}
			for _, boundaryType := range boundaryTypes {
				if env.importedABIRequired[boundaryType.Name] {
					if _, ok := env.importedABIEvidence[boundaryType.Name]; !ok {
						return Type{}, evt1Diagnostic("NATIVE_ABI_EVIDENCE_MISSING", fmt.Sprintf("%s requires validated native ABI evidence for %s", fn.Name, boundaryType.Name), e.Span)
					}
				}
			}
		}
		for i, arg := range e.Args {
			if err := validateCallArgument(env, scope, fn.Params[i].Type, arg, argTypes[i], templateInfo); err != nil {
				return Type{}, err
			}
		}
		if err := evt1CheckInvalidatingCall(env, scope, fn.Name, evt1FunctionParamSignature(fn), fn.Params, e.Args, e.Span, templateInfo); err != nil {
			return Type{}, err
		}
		evt1RecordForeignRelease(env, scope, fn, e.Args, e.Span)
		if fn.Async {
			return Type{Name: "Async", Kind: TypeAsync, TypeArgs: []Type{evt1CanonicalType(env, fn.ReturnType)}, AsyncOrigin: fn.Name, Span: e.Span}, nil
		}
		return evt1CanonicalType(env, fn.ReturnType), nil
	case *TemplateCallExpr:
		if evt1IsNumericRoundOperation(e.Callee) {
			return evt1ValidateNumericRoundCall(env, scope, e, templateInfo, inComptimeFn)
		}
		if result, handled, err := evt1ValidateMmioCall(env, scope, e, templateInfo, inComptimeFn); handled {
			return result, err
		}
		if evt1IsTypeLayoutQuery(e.Callee) {
			if templateInfo != nil && e.TypeArg.Kind == TypeConceptParam && (e.Callee == "SizeOf" || e.Callee == "AlignOf") {
				return evt1ByteQuantityType(e.Span), nil
			}
			if _, err := evt1LayoutQuery(env, e.Callee, e.TypeArg, e.Args); err != nil {
				return Type{}, err
			}
			return evt1ByteQuantityType(e.Span), nil
		}
		if result, handled, storageErr := evt1ValidateStorageTemplateCall(env, scope, e, templateInfo, inComptimeFn); handled {
			return result, storageErr
		}
		if inComptimeFn && templateInfo == nil {
			for _, arg := range evt1TemplateCallArgs(e) {
				binding, subject := scope.lookup(arg.Name)
				if evt1TypeContainsConceptParameter(arg) || subject && binding.t.Name == evt1TypenameTypeName {
					return Type{}, evt1Diagnostic("COMPTIME_TEMPLATE_CLOSURE_REQUIRED", "comptime calls require a closed template instantiation", e.Span)
				}
			}
		}
		if err := evt1CloseScopedTemplateValueArguments(env, scope, e); err != nil {
			return Type{}, err
		}
		if templateInfo != nil {
			return evt1ValidateOpenNestedTemplateCall(env, scope, e, templateInfo)
		}
		instance, err := instantiateTemplateArgs(env, e.Callee, evt1TemplateCallArgs(e), e.Span)
		if err != nil {
			return Type{}, err
		}
		if len(instance.Function.Params) != len(e.Args) {
			return Type{}, evt1Diagnostic("CV4106", fmt.Sprintf("wrong constructor or call payload count for %s: expected %d but got %d", e.Callee, len(instance.Function.Params), len(e.Args)), e.Span)
		}
		for i, arg := range e.Args {
			argType, err := validateExprAgainstExpected(env, scope, arg, instance.Function.Params[i].Type, nil, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if err := validateCallArgument(env, scope, instance.Function.Params[i].Type, arg, argType, nil); err != nil {
				return Type{}, err
			}
		}
		if err := evt1CheckInvalidatingCall(env, scope, e.Callee, "template", instance.Function.Params, e.Args, e.Span, nil); err != nil {
			return Type{}, err
		}
		instance.InvocationSpans = append(instance.InvocationSpans, e.Span)
		if instance.Function.Comptime && !inComptimeFn {
			return Type{}, evt1Diagnostic("COMPTIME_TEMPLATE_RUNTIME", "comptime template must be evaluated in a comptime context", e.Span)
		}
		e.MustUseResult = evt1HasNamedAttribute(instance.Function.Attributes, "must_use")
		if instance.Function.Async {
			return evt1AsyncType(evt1CanonicalType(env, instance.Function.ReturnType), instance.GeneratedSymbol, e.Span), nil
		}
		return evt1CanonicalType(env, instance.Function.ReturnType), nil
	case *IndexExpr:
		e.BoundsProven = false
		if facts, ok := evt1TensorFactsForExpr(scope, e.Base); ok {
			return validateOrdinaryTensorIndex(env, scope, e, facts, templateInfo, inComptimeFn)
		}
		baseType, err := validateExpr(env, scope, e.Base, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if evt1IsInferenceType(baseType) {
			indices := evt1StorageIndices(e)
			if len(indices) != 1 {
				return Type{}, evt1Diagnostic("INFERENCE_UNKNOWN_CANDIDATE", "Inference access requires exactly one semantic candidate", e.Span)
			}
			candidate, ok := indices[0].(*ConstructExpr)
			candidateType := evt1InferenceCandidateType(baseType)
			if !ok || candidate.EnumName != candidateType.Name || len(candidate.Args) != 0 {
				return Type{}, evt1Diagnostic("INFERENCE_UNKNOWN_CANDIDATE", fmt.Sprintf("Inference<%s> access requires a %s::Candidate identity", candidateType.Name, candidateType.Name), indices[0].exprSpan())
			}
			variant, exists := evt1EnumVariant(env, candidateType, candidate.VariantName)
			if !exists || len(variant.Payload) != 0 {
				return Type{}, evt1Diagnostic("INFERENCE_UNKNOWN_CANDIDATE", fmt.Sprintf("unknown candidate %s::%s", candidate.EnumName, candidate.VariantName), candidate.Span)
			}
			e.InferenceIndex, e.CandidateTag = true, variant.Tag
			out, _ := evt1BuiltinType("float", e.Span)
			return out, nil
		}
		if evt1IsSpanType(baseType) {
			indices := evt1StorageIndices(e)
			if len(indices) != 1 {
				return Type{}, evt1Diagnostic("CV4604", fmt.Sprintf("Span index requires exactly one index, got %d", len(indices)), e.Span)
			}
			indexType, err := validateExpr(env, scope, indices[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1IndexInteger(indexType) {
				return Type{}, evt1Diagnostic("CV4604", "Span index must be an integer scalar; use an explicit rounding operation for floating values", indices[0].exprSpan())
			}
			facts, known := evt1KnownSpanFacts(scope, e.Base)
			if index, err := evt1EvalExpr(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(scope, env), indices[0]); err == nil && known && facts.LengthStatic && evt1IndexOutOfBounds(index, facts.StaticLength) {
				return Type{}, evt1Diagnostic("CV4604", fmt.Sprintf("Span index %s is out of bounds for length %d", index.Render(), facts.StaticLength), indices[0].exprSpan())
			}
			element := evt1SpanElement(baseType)
			e.SpanIndex, e.SpanElementType = true, &element
			e.SpanMutability = "readonly"
			if evt1SpanMutable(baseType) {
				e.SpanMutability = "mutable"
			}
			if known {
				e.RegionID, e.LengthExpression, e.SpanAlignment = facts.RegionID, facts.LengthExpression, facts.Alignment
				e.ProvenanceKind, e.ProvenanceScoped = string(facts.Provenance.Kind), facts.Provenance.Scoped
			} else {
				e.RegionID, e.LengthExpression, e.SpanAlignment = "derived:"+exprLabel(e.Base), "runtime", 1
				e.ProvenanceKind = string(evt1ExprProvenance(env, scope, e.Base).Kind)
			}
			return evt1CanonicalType(env, element), nil
		}
		if baseType.Name == "string" && baseType.Kind == TypeBuiltin {
			indices := evt1StorageIndices(e)
			if len(indices) != 1 {
				return Type{}, evt1Diagnostic("STRING_INDEX_INVALID", "string byte access requires exactly one index", e.Span)
			}
			indexType, err := validateExpr(env, scope, indices[0], templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1IndexInteger(indexType) {
				return Type{}, evt1Diagnostic("STRING_INDEX_INVALID", "string byte index must be an integer scalar", indices[0].exprSpan())
			}
			out, _ := evt1BuiltinType("byte", e.Span)
			return out, nil
		}
		if baseType.ArrayElem == nil {
			return Type{}, evt1Diagnostic("CV4231", fmt.Sprintf("index target %s is not array or ndarray storage", baseType.String()), e.Base.exprSpan())
		}
		if baseType.StorageKind == StorageRaw || baseType.StorageKind == StorageSparse {
			return Type{}, evt1Diagnostic("RAW_STORAGE_ACCESS", "raw storage has no live element access; use a checked initialized view", e.Span)
		}
		indices := evt1StorageIndices(e)
		rank := evt1StorageRank(baseType)
		if len(indices) != rank {
			code := "CV4550"
			if baseType.StorageKind == StorageNDArray {
				code = "CV4557"
			}
			return Type{}, evt1Diagnostic(code, fmt.Sprintf("%s index requires %d index(es), got %d", baseType.StorageKind, rank, len(indices)), e.Span)
		}
		allStatic := true
		for i, indexExpr := range indices {
			indexType, err := validateExpr(env, scope, indexExpr, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
			if !evt1IndexInteger(indexType) {
				return Type{}, evt1Diagnostic("CV4232", "storage index must be an integer scalar; use an explicit rounding operation for floating values", indexExpr.exprSpan())
			}
			indexValue, evalErr := evt1EvalExpr(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(scope, env), indexExpr)
			allStatic = allStatic && evalErr == nil && !baseType.Shape[i].Runtime
			if evalErr == nil && !baseType.Shape[i].Runtime {
				if indexValue.Kind != ValueInt {
					return Type{}, evt1Diagnostic("CV4232", "storage index must evaluate to int", indexExpr.exprSpan())
				}
				if evt1IndexOutOfBounds(indexValue, baseType.Shape[i].Extent) {
					code := "CV4233"
					if baseType.StorageKind == StorageNDArray {
						code = "CV4561"
					}
					return Type{}, evt1Diagnostic(code, fmt.Sprintf("%s index %s is out of bounds for dimension %d extent %d", baseType.StorageKind, indexValue.Render(), i, baseType.Shape[i].Extent), indexExpr.exprSpan())
				}
			}
		}
		e.BoundsProven = allStatic
		return evt1CanonicalType(env, *baseType.ArrayElem), nil
	case *UnaryExpr:
		valueType, err := validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		switch e.Op {
		case "-":
			if templateInfo != nil && evt1TypeDependsOnAnyParameter(valueType, templateInfo.Decl.Parameters) {
				return evt1ValidateOpenRequiredOperator(env, templateInfo, "operator-", []Type{valueType}, e.Span)
			}
			if _, floating := evt1FloatRepresentationInfo(valueType); valueType.Name != "int" && !floating {
				return Type{}, evt1Diagnostic("CV4028", "unary - requires int or a floating scalar", e.Span)
			}
			return valueType, nil
		case "not":
			if valueType.Name != "bool" {
				return Type{}, evt1Diagnostic("CV4028", "not requires bool", e.Span)
			}
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		case "~":
			if templateInfo != nil && evt1TypeDependsOnAnyParameter(valueType, templateInfo.Decl.Parameters) {
				return evt1ValidateOpenRequiredOperator(env, templateInfo, "operator~", []Type{valueType}, e.Span)
			}
			if !evt1IntegralRepresentation(valueType) || valueType.Quantity != nil {
				return Type{}, evt1Diagnostic("CV4028", "bitwise ~ requires an integer scalar representation", e.Span)
			}
			return valueType.valueType(), nil
		default:
			return Type{}, evt1Diagnostic("CV4028", "unsupported unary operator "+e.Op, e.Span)
		}
	case *MoveExpr:
		place, placeErr := validateAssignable(env, scope, e.Value, templateInfo)
		if placeErr != nil || (len(place.path.Fields) != 0 && place.t.Kind != TypeTypedStorage) {
			return Type{}, evt1Diagnostic("CV4507", "move requires a whole local or parameter place, or a typed-storage field", e.Value.exprSpan())
		}
		binding, ok := scope.lookup(place.path.Root)
		if !ok {
			return Type{}, evt1Diagnostic("CV4024", fmt.Sprintf("unknown name %s", place.path.Root), e.Value.exprSpan())
		}
		if binding.state == evt1StorageMoved {
			return Type{}, evt1Diagnostic("CV4504", fmt.Sprintf("%s was already moved", place.path.Root), e.Span)
		}
		if binding.state == evt1StorageMaybeMoved {
			return Type{}, evt1Diagnostic("CV4503", fmt.Sprintf("%s is moved on some control-flow paths", place.path.Root), e.Span)
		}
		if len(place.path.Fields) != 0 {
			fieldState := scope.storageState(place.path, evt1StorageInitialized)
			if fieldState == evt1StorageMoved || fieldState == evt1StorageMaybeMoved {
				return Type{}, evt1Diagnostic("CV4504", fmt.Sprintf("%s was already moved", evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...))), e.Span)
			}
		}
		if scope.hasObjectBorrow(place.path) {
			return Type{}, evt1Diagnostic("STORAGE_MOVE_WITH_LIVE_REFERENCE", fmt.Sprintf("cannot move %s while a reference to its initialized object is live", evt1StoragePathKey(append([]string{place.path.Root}, place.path.Fields...))), e.Span)
		}
		if evt1IsImmovableValueType(env, place.t) {
			return Type{}, evt1Diagnostic("CV4505", fmt.Sprintf("immovable type %s cannot be relocated", place.t.String()), e.Span)
		}
		if !evt1TypeMovable(env, place.t) {
			return Type{}, evt1Diagnostic("CV4505", fmt.Sprintf("type %s is not movable", place.t.String()), e.Span)
		}
		if !evt1TypeCopyable(env, place.t) {
			if !place.mutable {
				return Type{}, evt1Diagnostic("CV4128", "move requires a mutable owning place", e.Span)
			}
			if len(place.path.Fields) == 0 {
				scope.setState(place.path.Root, evt1StorageMoved)
			} else {
				scope.setStorageState(place.path, evt1StorageMoved)
			}
		}
		return evt1CanonicalType(env, place.t), nil
	case *BindExpr:
		return Type{}, evt1Diagnostic("CV4562", "bind requires an explicit contextual ref array/ndarray target type", e.Span)
	case *RefExpr:
		if name, ok := e.Value.(*NameExpr); ok {
			if binding, found := scope.lookup(name.Name); found && binding.t.Kind == TypeCallable {
				if err := evt1CheckReadableBinding(name.Name, binding, e.Span); err != nil {
					return Type{}, err
				}
				out := binding.t
				out.Ownership = "ref"
				out.Const = e.Const || !binding.mutable
				return out, nil
			}
		}
		lvalue, err := validateAssignable(env, scope, e.Value, templateInfo)
		if err != nil {
			return Type{}, evt1Diagnostic("CV4508", "ref requires an existing place; temporaries are not referenceable", e.Value.exprSpan())
		}
		if binding, ok := scope.lookup(lvalue.path.Root); ok {
			if err := evt1CheckReadableBinding(lvalue.path.Root, binding, e.Value.exprSpan()); err != nil {
				return Type{}, err
			}
		}
		if !e.Const && !lvalue.mutable {
			return Type{}, evt1Diagnostic("CV4509", "mutable ref cannot bind a const or read-only place", e.Value.exprSpan())
		}
		if e.DynInterface != "" {
			concrete := evt1CanonicalType(env, lvalue.t.valueType())
			witness, err := evt1BuildInterfaceWitness(env, e.DynInterface, concrete, e.Span)
			if err != nil {
				return Type{}, err
			}
			e.DynConcrete, e.WitnessID = concrete, witness.ID
			if binding, ok := scope.lookup(lvalue.path.Root); ok {
				e.DynProvenance, e.DynScoped = string(binding.provenance.Kind), binding.provenance.Scoped
			}
			return Type{Name: e.DynInterface, Kind: TypeDyn, Const: e.Const || !lvalue.mutable, Span: e.Span}, nil
		}
		out := lvalue.t.valueType()
		out.Ownership = "ref"
		out.Const = e.Const || !lvalue.mutable
		out.Span = e.Span
		// Retain the existing checker's decision, not a user proposition or a
		// new borrow analysis in LIR. This in-memory witness is not serialized AST.
		e.checkedBorrow = &checkedBorrowOrigin{Target: out.valueType(), Root: lvalue.path.Root, Provenance: evt1ExprProvenance(env, scope, e.Value), Mutable: !out.Const}
		return out, nil
	case *BinaryExpr:
		if e.Op == ".." || e.Op == "step" || e.Op == "descend" {
			return evt1ValidateRangeExpr(env, scope, e, templateInfo, inComptimeFn)
		}
		var leftType, rightType Type
		var err error
		leftLiteral, leftIsLiteral := e.Left.(*IntLiteral)
		rightLiteral, rightIsLiteral := e.Right.(*IntLiteral)
		if leftIsLiteral && !rightIsLiteral {
			rightType, err = validateExpr(env, scope, e.Right, templateInfo, inComptimeFn)
			if err == nil && evt1IntegralRepresentation(rightType) {
				err = evt1ResolveIntegerLiteral(leftLiteral, rightType)
				leftType = rightType
			} else if err == nil {
				leftType, err = validateExpr(env, scope, e.Left, templateInfo, inComptimeFn)
			}
		} else {
			leftType, err = validateExpr(env, scope, e.Left, templateInfo, inComptimeFn)
			if err == nil && rightIsLiteral && evt1IntegralRepresentation(leftType) {
				err = evt1ResolveIntegerLiteral(rightLiteral, leftType)
				rightType = leftType
			} else if err == nil {
				rightType, err = validateExpr(env, scope, e.Right, templateInfo, inComptimeFn)
			}
		}
		if err != nil {
			return Type{}, err
		}
		if contextual, contextErr := evt1ContextualComptimeInteger(env, e.Right, leftType); contextErr != nil {
			return Type{}, contextErr
		} else if contextual {
			rightType = leftType.valueType()
		}
		if contextual, contextErr := evt1ContextualComptimeInteger(env, e.Left, rightType); contextErr != nil {
			return Type{}, contextErr
		} else if contextual {
			leftType = rightType.valueType()
		}
		if evt1IsFloating(leftType) && evt1FloatLiteralArithmetic(e.Right) {
			if err := evt1ContextualFloatTree(e.Right, leftType); err != nil {
				return Type{}, err
			}
			rightType, err = validateExpr(env, scope, e.Right, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
		}
		if evt1IsFloating(rightType) && evt1FloatLiteralArithmetic(e.Left) {
			if err := evt1ContextualFloatTree(e.Left, rightType); err != nil {
				return Type{}, err
			}
			leftType, err = validateExpr(env, scope, e.Left, templateInfo, inComptimeFn)
			if err != nil {
				return Type{}, err
			}
		}
		// A literal has no unit independently; in a binary expression its
		// quantity is supplied by the other operand when the representations
		// agree. This makes `bytes + 1` explicit in representation but safe in
		// dimension, without inventing runtime unit values.
		if rightIsLiteral && evt1IntegralRepresentation(leftType) {
			rightType = leftType
			if e.Op == "*" || e.Op == "/" {
				rightType.Quantity = nil
			}
		}
		if literal := evt1ContextualFloatLiteral(e.Right); literal != nil && evt1IsFloating(leftType) {
			if err := evt1ResolveFloatLiteral(literal, leftType); err != nil {
				return Type{}, err
			}
			rightType = leftType
			if e.Op == "*" || e.Op == "/" {
				rightType.Quantity = nil
			}
		}
		if leftIsLiteral && evt1IntegralRepresentation(rightType) {
			leftType = rightType
			if e.Op == "*" || e.Op == "/" {
				leftType.Quantity = nil
			}
		}
		if literal := evt1ContextualFloatLiteral(e.Left); literal != nil && evt1IsFloating(rightType) {
			if err := evt1ResolveFloatLiteral(literal, rightType); err != nil {
				return Type{}, err
			}
			leftType = rightType
			if e.Op == "*" || e.Op == "/" {
				leftType.Quantity = nil
			}
		}
		if templateInfo != nil && (evt1TypeDependsOnAnyParameter(leftType, templateInfo.Decl.Parameters) || evt1TypeDependsOnAnyParameter(rightType, templateInfo.Decl.Parameters)) {
			result, err := evt1ValidateOpenRequiredOperator(env, templateInfo, "operator"+e.Op, []Type{leftType, rightType}, e.Span)
			if err != nil {
				return Type{}, err
			}
			e.ResolvedType = result
			return result, nil
		}
		if e.Op == "/" || e.Op == "%" {
			if literal, ok := e.Right.(*IntLiteral); ok && literal.Magnitude == 0 {
				return Type{}, evt1Diagnostic("CV4645", "constant division or modulo by zero is not allowed; provide a nonzero divisor", literal.Span)
			}
		}
		if e.Op == "<<" || e.Op == ">>" {
			if literal, ok := e.Right.(*IntLiteral); ok {
				_, _, _, width, known := evt1IntegerTypeRange(leftType)
				if literal.Negative || (known && literal.Magnitude >= uint64(width)) {
					return Type{}, evt1Diagnostic("CV4646", fmt.Sprintf("shift count %s is invalid for %s; expected 0 <= count < %d", literal.Source(), leftType.String(), width), literal.Span)
				}
			}
		}
		if e.Op == "@" {
			leftName, leftFacts, leftTensor := tensorNameFacts(scope, e.Left)
			rightName, rightFacts, rightTensor := tensorNameFacts(scope, e.Right)
			if !leftTensor || !rightTensor {
				return Type{}, evt1Diagnostic("CV4624", "@ requires two tensor operands", e.Span)
			}
			if leftFacts.Rank != 1 || rightFacts.Rank != 1 {
				return Type{}, evt1Diagnostic("CV4624", "a tensor-valued @ result must be assigned into an existing tensor destination", e.Span)
			}
			if !evt1CanonicalType(env, leftFacts.ElementType).Equal(evt1CanonicalType(env, rightFacts.ElementType)) {
				return Type{}, evt1Diagnostic("CV4615", "tensor contraction operands require identical element type", e.Span)
			}
			if equal, _ := tensorShapeEqual(leftFacts.Shape, rightFacts.Shape); !equal {
				return Type{}, evt1Diagnostic("CV4624", "vector contraction extents must match exactly", e.Span)
			}
			e.Tensor = &TensorSemantic{
				Kind:          "tensor_scalar_contract",
				Output:        MIRTensorOperand{Name: "scalar", ElementType: leftFacts.ElementType, Rank: 0, Mutability: "value"},
				Operands:      []MIRTensorOperand{tensorOperand(leftName, nil, leftFacts), tensorOperand(rightName, nil, rightFacts)},
				ReduceIndices: []string{"k"}, ElementOp: "multiply_add", AliasPolicy: "scalar result has no backing region",
				Lowering: "dedicated tensor lowering to strict-C11 scalar reduction", SourceSpan: e.Span,
			}
			if leftFacts.Shape[0].Runtime || rightFacts.Shape[0].Runtime {
				e.Tensor.ShapeGuards = []string{"left.shape[0] == right.shape[0]"}
			}
			return evt1CanonicalType(env, leftFacts.ElementType), nil
		}
		if leftType.Kind == TypeAddress || rightType.Kind == TypeAddress {
			if leftType.Kind == TypeAddress && rightType.Kind == TypeAddress {
				if len(leftType.TypeArgs) != 1 || len(rightType.TypeArgs) != 1 || !leftType.TypeArgs[0].Equal(rightType.TypeArgs[0]) {
					return Type{}, evt1Diagnostic("ADDRESS_SPACE_MISMATCH", fmt.Sprintf("address operation mixes %s and %s", leftType.String(), rightType.String()), e.Span)
				}
				if e.Op == "+" {
					return Type{}, evt1Diagnostic("ADDRESS_AFFINE_INVALID", "Address + Address is invalid; add a usize<byte> displacement", e.Span)
				}
				if e.Op == "-" {
					out := evt1ByteQuantityType(e.Span)
					out.Name = "isize"
					e.ResolvedType = out
					return out, nil
				}
				if e.Op == "==" || e.Op == "!=" || e.Op == "<" || e.Op == ">" || e.Op == "<=" || e.Op == ">=" {
					out, _ := evt1BuiltinType("bool", e.Span)
					e.ResolvedType = out
					return out, nil
				}
			}
			if leftType.Kind == TypeAddress && (e.Op == "+" || e.Op == "-") && evt1ByteDisplacement(rightType) {
				e.ResolvedType = leftType
				return leftType, nil
			}
			if rightType.Kind == TypeAddress && e.Op == "+" && evt1ByteDisplacement(leftType) {
				e.ResolvedType = rightType
				return rightType, nil
			}
			return Type{}, evt1Diagnostic("ADDRESS_AFFINE_INVALID", fmt.Sprintf("invalid address operation %s %s %s", leftType.String(), e.Op, rightType.String()), e.Span)
		}
		if leftType.Name == "bool" && rightType.Name == "bool" && (e.Op == "and" || e.Op == "or" || e.Op == "==" || e.Op == "!=") {
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if result, handled, numericErr := evt1ValidateNumericBinary(leftType, rightType, e.Op, e.Span); handled {
			if numericErr != nil {
				return Type{}, numericErr
			}
			if result.Name == "int" {
				if left, leftOK := e.Left.(*IntLiteral); leftOK {
					if right, rightOK := e.Right.(*IntLiteral); rightOK {
						leftValue, lok := left.signed64()
						rightValue, rok := right.signed64()
						if lok && rok {
							var value int64
							check := true
							switch e.Op {
							case "+":
								value = leftValue + rightValue
							case "-":
								value = leftValue - rightValue
							case "*":
								value = leftValue * rightValue
							case "/":
								if leftValue == evt1IntMin && rightValue == -1 {
									return Type{}, evt1Diagnostic("CV4649", "constant int division overflows the defined 32-bit range", e.Span)
								}
								check = false
							default:
								check = false
							}
							if check && (value < evt1IntMin || value > evt1IntMax) {
								return Type{}, evt1Diagnostic("CV4649", fmt.Sprintf("constant int arithmetic result %d is outside the defined 32-bit range", value), e.Span)
							}
						}
					}
				}
			}
			if (e.Op == "*" || e.Op == "/") && result.Quantity == nil && leftType.Quantity != nil && rightType.Quantity != nil {
				var composed QuantityDimension
				var ok bool
				if e.Op == "*" {
					composed, ok = leftType.Quantity.MultiplyChecked(*rightType.Quantity)
				} else {
					composed, ok = leftType.Quantity.DivideChecked(*rightType.Quantity)
				}
				if ok && composed.IsDimensionless() && !composed.Equal(dimensionlessQuantity()) {
					e.UnitScaleNumerator, e.UnitScaleDenominator = composed.ScaleNumerator, composed.ScaleDenominator
				}
			}
			e.ResolvedType = result
			return result, nil
		}
		if leftType.Name == "string" && rightType.Name == "string" && (e.Op == "==" || e.Op == "!=") {
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if (leftType.ArrayElem != nil || rightType.ArrayElem != nil) && (e.Op == "<" || e.Op == ">" || e.Op == "<=" || e.Op == ">=") {
			return Type{}, evt1Diagnostic("CV4236", "array ordering comparisons are not supported", e.Span)
		}
		if leftType.Name == "int" && rightType.Name == "int" {
			if e.Op == "<" || e.Op == ">" || e.Op == "<=" || e.Op == ">=" || e.Op == "==" || e.Op == "!=" {
				out, _ := evt1BuiltinType("bool", e.Span)
				return out, nil
			}
			if e.Op == "+" || e.Op == "-" || e.Op == "*" {
				return leftType, nil
			}
		}
		if leftType.Name == rightType.Name && (evt1IsFloating(leftType) || leftType.Name == "uint" || leftType.Name == "uint8" || leftType.Name == "uint16" || leftType.Name == "uint32" || leftType.Name == "byte") {
			if e.Op == "<" || e.Op == ">" || e.Op == "<=" || e.Op == ">=" || e.Op == "==" || e.Op == "!=" {
				out, _ := evt1BuiltinType("bool", e.Span)
				return out, nil
			}
			if (e.Op == "+" || e.Op == "-" || e.Op == "*") && leftType.Name != "uint16" {
				return leftType, nil
			}
		}
		if leftType.Name == "bool" && rightType.Name == "bool" {
			if e.Op == "==" || e.Op == "!=" {
				out, _ := evt1BuiltinType("bool", e.Span)
				return out, nil
			}
		}
		if leftType.Name == rightType.Name && leftType.Kind == TypeEnum && (e.Op == "==" || e.Op == "!=") {
			enumDecl, ok := env.enums[leftType.Name]
			if !ok {
				enumDecl, ok = evt1FailureEnumDecl(leftType)
			}
			if !ok {
				return Type{}, evt1Diagnostic("CV4830", "enum equality requires a known tag-only enum or an explicit comparison operation", e.Span)
			}
			for _, variant := range enumDecl.Variants {
				if len(variant.Payload) != 0 {
					return Type{}, evt1Diagnostic("CV4830", "payload enum equality requires an explicit comparison operation", e.Span)
				}
			}
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if leftType.Name == rightType.Name && leftType.Kind == TypeStruct && (e.Op == "==" || e.Op == "!=") && evt1IsComptimeType(env, leftType) {
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if leftType.Name == rightType.Name && leftType.Kind == TypeStruct && (e.Op == "==" || e.Op == "!=") && env.structs[leftType.Name].BitsRepresentation != "" {
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if leftType.ArrayElem != nil || rightType.ArrayElem != nil {
			if e.Op != "==" && e.Op != "!=" {
				return Type{}, evt1Diagnostic("CV4236", "fixed compile-time arrays only support == and !=", e.Span)
			}
			if !evt1CanonicalType(env, leftType).Equal(evt1CanonicalType(env, rightType)) {
				return Type{}, evt1Diagnostic("CV4238", fmt.Sprintf("array equality requires identical fixed-array types, got %s and %s", leftType.String(), rightType.String()), e.Span)
			}
			if !evt1TypeEqualityAvailable(env, leftType) {
				return Type{}, evt1Diagnostic("CV4239", fmt.Sprintf("array equality is unavailable for element type %s", leftType.ArrayElem.String()), e.Span)
			}
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if leftType.Name == "uint64" && rightType.Name == "uint64" {
			if e.Op == "<" || e.Op == ">" || e.Op == "<=" || e.Op == ">=" {
				out, _ := evt1BuiltinType("bool", e.Span)
				return out, nil
			}
			return leftType, nil
		}
		if evt1IsSubjectTypeName(leftType.valueType().Name) || evt1IsSubjectTypeName(rightType.valueType().Name) {
			if leftType.valueType().Name != rightType.valueType().Name || (e.Op != "==" && e.Op != "!=") {
				return Type{}, evt1Diagnostic("SUBJECT_OPERATION_INVALID", fmt.Sprintf("%s values support only == and != with the same kind, got %s %s %s", leftType.valueType().Name, leftType.String(), e.Op, rightType.String()), e.Span)
			}
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		if e.Op == "+" && leftType.valueType().Name == "string" && rightType.valueType().Name == "string" && leftType.ArrayElem == nil && rightType.ArrayElem == nil {
			// Concatenation builds a new compile-time string. Runtime strings
			// are borrowed C literals with no allocation authority to build one.
			if !inComptimeFn {
				return Type{}, evt1Diagnostic("STRING_CONCAT_RUNTIME", "string + string is compile-time only; runtime strings are borrowed literals", e.Span)
			}
			out, _ := evt1BuiltinType("string", e.Span)
			return out, nil
		}
		if evt1IsHandle(env, leftType) || evt1IsHandle(env, rightType) {
			if leftType.Name != rightType.Name || !evt1IsHandle(env, leftType) || !evt1IsHandle(env, rightType) {
				return Type{}, evt1Diagnostic("HANDLE_OPERATION_INVALID", fmt.Sprintf("handles compare only with the same handle type, got %s and %s", leftType.String(), rightType.String()), e.Span)
			}
			if e.Op != "==" && e.Op != "!=" {
				return Type{}, evt1Diagnostic("HANDLE_OPERATION_INVALID", fmt.Sprintf("handle %s supports only == and !=; `%s` has no meaning for an opaque handle", leftType.Name, e.Op), e.Span)
			}
			out, _ := evt1BuiltinType("bool", e.Span)
			return out, nil
		}
		return Type{}, evt1Diagnostic("CV4028", "only identical scalar arithmetic and comparison operands are supported in EVT1", e.Span)
	case *ConstructExpr:
		if e.EnumName == "Option" || e.EnumName == "Result" {
			if evt1IsFailureType(e.ResolvedType) {
				return e.ResolvedType, nil
			}
			return Type{}, evt1Diagnostic("CV4540", fmt.Sprintf("%s constructor requires an Option/Result expected type", e.EnumName), e.Span)
		}
		return validateConstructExpr(env, scope, *e, inComptimeFn)
	case *FailureExpr:
		operand, err := validateExpr(env, scope, e.Value, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if !evt1IsFailureType(operand) {
			code := "CV4541"
			if e.Op == "!" {
				code = "CV4544"
			}
			return Type{}, evt1Diagnostic(code, fmt.Sprintf("%s requires Option or Result, got %s", e.Op, operand.String()), e.Span)
		}
		e.ResolvedType = operand
		if !evt1TypeCopyable(env, operand) && !evt1CanTransferInitialize(env, operand, e.Value) {
			return Type{}, evt1Diagnostic("CV4548", fmt.Sprintf("%s consumes non-copyable %s; use move for an existing owner", e.Op, operand.String()), e.Value.exprSpan())
		}
		if e.Op == "?" {
			if e.Else != nil {
				if !evt1IsResultType(operand) || !evt1IsResultType(scope.returnType) {
					return Type{}, evt1Diagnostic("CV4543", "? else requires a Result operand and a Result-returning function", e.Span)
				}
				expectedError := evt1CanonicalType(env, evt1FailureErrorType(scope.returnType))
				actualError, err := validateExprAgainstExpected(env, scope, e.Else, expectedError, templateInfo, inComptimeFn)
				if err != nil {
					return Type{}, err
				}
				if !evt1TypesCompatible(env, expectedError, actualError, "") {
					return Type{}, evt1Diagnostic("CV4543", fmt.Sprintf("? else remap expected %s but got %s", expectedError.String(), actualError.String()), e.Else.exprSpan())
				}
				return evt1CanonicalType(env, evt1FailureSuccessType(operand)), nil
			}
			if evt1IsOptionType(operand) {
				if !evt1IsOptionType(scope.returnType) {
					return Type{}, evt1Diagnostic("CV4542", "Option propagation requires an Option-returning function", e.Span)
				}
			} else {
				errType := evt1FailureErrorType(operand)
				if handled, ok := scope.tryHandlers[evt1TypeIdentity(evt1CanonicalType(env, errType))]; !ok || !handled.Equal(evt1CanonicalType(env, errType)) {
					if !evt1IsResultType(scope.returnType) {
						if scope.tryHandlers != nil {
							return Type{}, evt1Diagnostic("CV4545", fmt.Sprintf("try has no except arm for %s", errType.String()), e.Span)
						}
						return Type{}, evt1Diagnostic("CV4542", "Result propagation requires a Result-returning function or matching local except arm", e.Span)
					}
					if !evt1CanonicalType(env, evt1FailureErrorType(scope.returnType)).Equal(evt1CanonicalType(env, errType)) {
						return Type{}, evt1Diagnostic("CV4543", fmt.Sprintf("Result error type mismatch: %s cannot propagate into %s", errType.String(), evt1FailureErrorType(scope.returnType).String()), e.Span)
					}
				}
			}
		}
		return evt1CanonicalType(env, evt1FailureSuccessType(operand)), nil
	case *StructConstructExpr:
		if len(e.Args) == 0 && len(e.ArgNames) == 0 {
			if err := evt1ExpandEmptyAggregate(env, scope, e); err != nil {
				return Type{}, err
			}
		}
		return validateStructConstructExpr(env, scope, e, templateInfo, inComptimeFn)
	case *WithExpr:
		return validateWithExpr(env, scope, *e, templateInfo, inComptimeFn)
	case *IfExpr:
		conditionType, err := validateExpr(env, scope, e.Condition, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if conditionType.Name != "bool" {
			return Type{}, evt1Diagnostic("CV4186", "if expression condition must be bool", e.Condition.exprSpan())
		}
		thenType, err := validateExpr(env, scope, e.Then, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		elseType, err := validateExpr(env, scope, e.Else, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if !evt1TypesCompatible(env, thenType, elseType, "") {
			return Type{}, evt1Diagnostic("CV4116", fmt.Sprintf("if expression arms must have the same type: got %s and %s", thenType.String(), elseType.String()), e.Span)
		}
		return evt1CanonicalType(env, thenType), nil
	case *MatchExpr:
		return validateMatchExpr(env, scope, *e, templateInfo, inComptimeFn)
	default:
		return Type{}, evt1Diagnostic("CV4029", fmt.Sprintf("unsupported expression %s", evt1Unexpected(expr)), expr.exprSpan())
	}
}

func validateCallArgument(env *semanticEnv, scope *evt1Scope, paramType Type, arg Expr, argType Type, templateInfo *evt1TemplateInfo) error {
	if contextual, err := evt1ContextualComptimeInteger(env, arg, paramType); err != nil {
		return err
	} else if contextual {
		return nil
	}
	if literal := evt1ContextualFloatLiteral(arg); literal != nil && evt1IsFloating(paramType) {
		return evt1ResolveFloatLiteral(literal, paramType)
	}
	if literal, ok := arg.(*IntLiteral); ok && evt1IntegralRepresentation(paramType) {
		if err := evt1ResolveIntegerLiteral(literal, evt1CanonicalType(env, paramType)); err != nil {
			return evt1Diagnostic("CV4644", fmt.Sprintf("call argument literal %s is out of range for expected %s", literal.Source(), paramType.String()), literal.Span)
		}
		return nil
	}
	if paramType.Kind == TypeCallback {
		_, err := evt1ValidateCallbackErasure(env, scope, arg, paramType, templateInfo, evt1ValidationIsComptime(scope))
		return err
	}
	if evt1IsFloating(paramType) && !evt1TypesCompatible(env, paramType, argType, "") {
		if err := evt1ContextualFloatTree(arg, paramType); err != nil {
			return err
		}
		switch arg.(type) {
		case *IfExpr, *BinaryExpr, *ParenExpr:
			actual, err := validateExprAgainstExpected(env, scope, arg, paramType, templateInfo, evt1ValidationIsComptime(scope))
			if err != nil {
				return err
			}
			argType = actual
		}
	}
	typeParam := ""
	if templateInfo != nil {
		typeParam = evt1TemplateParameterSet(templateInfo.Decl.Parameters)
	}
	if lit, ok := arg.(*ArrayLiteralExpr); ok && paramType.ArrayElem != nil {
		validatedType, err := validateArrayLiteralExpr(env, scope, *lit, &paramType, templateInfo, evt1ValidationIsComptime(scope))
		if err != nil {
			return err
		}
		argType = validatedType
	}
	if paramType.isReference() {
		if _, ok := arg.(*RefExpr); !ok {
			return evt1Diagnostic("CV4508", fmt.Sprintf("reference parameter %s requires an explicit ref argument", paramType.String()), arg.exprSpan())
		}
		required := paramType.borrowBase()
		if !argType.isReference() || !evt1TypesCompatible(env, required, argType.borrowBase(), typeParam) {
			return evt1Diagnostic("CV4510", fmt.Sprintf("reference argument expected %s but got %s", paramType.String(), argType.String()), arg.exprSpan())
		}
		if !paramType.Const && argType.Const {
			return evt1Diagnostic("CV4509", fmt.Sprintf("mutable reference parameter %s cannot accept a ref const argument", paramType.String()), arg.exprSpan())
		}
		return nil
	}
	if paramType.isBorrow() {
		required := paramType.borrowBase()
		if argType.isBorrowLike() {
			if !evt1TypesCompatible(env, required, argType.borrowBase(), typeParam) {
				return evt1Diagnostic("CV4154", fmt.Sprintf("borrow argument expected %s but got %s", paramType.String(), argType.String()), arg.exprSpan())
			}
			if !paramType.Const && argType.Const {
				return evt1Diagnostic("CV4155", fmt.Sprintf("mutable borrow argument for %s cannot accept const %s", required.String(), argType.String()), arg.exprSpan())
			}
			return nil
		}
		if !evt1TypesCompatible(env, required, argType.valueType(), typeParam) {
			return evt1Diagnostic("CV4154", fmt.Sprintf("borrow argument expected %s but got %s", paramType.String(), argType.String()), arg.exprSpan())
		}
		lvalue, err := validateAssignable(env, scope, arg, templateInfo)
		if err != nil {
			return evt1Diagnostic("CV4127", fmt.Sprintf("borrow argument for %s requires an assignable access path", required.String()), arg.exprSpan())
		}
		if !paramType.Const && !lvalue.mutable {
			return evt1Diagnostic("CV4155", fmt.Sprintf("mutable borrow argument for %s cannot bind a const access path", required.String()), arg.exprSpan())
		}
		return nil
	}
	if !evt1TypesCompatible(env, paramType, argType, typeParam) {
		return evt1Diagnostic("CV4107", fmt.Sprintf("wrong payload type for call argument: expected %s but got %s", paramType.String(), argType.String()), arg.exprSpan())
	}
	if !evt1TypeCopyable(env, argType) && !evt1TypeDependsOnParam(argType, typeParam) && !evt1CanTransferInitialize(env, paramType, arg) {
		return evt1Diagnostic("CV4512", fmt.Sprintf("call would copy non-copyable type %s; pass it with move", argType.String()), arg.exprSpan())
	}
	return nil
}

func validateAssignable(env *semanticEnv, scope *evt1Scope, expr Expr, templateInfo *evt1TemplateInfo) (evt1LValue, error) {
	switch e := expr.(type) {
	case *NameExpr:
		binding, ok := scope.lookup(e.Name)
		if !ok {
			return evt1LValue{}, evt1Diagnostic("CV4127", fmt.Sprintf("unknown assignable target %s", e.Name), e.Span)
		}
		if binding.isInstance() {
			return evt1LValue{}, evt1Diagnostic("CV4272", fmt.Sprintf("instance %s of automata %s cannot be assigned or copied as a value", e.Name, binding.instanceAutomata), e.Span)
		}
		resolvedType := evt1CanonicalType(env, binding.t)
		mutable := binding.mutable
		wholeValue := true
		if binding.t.isReference() {
			resolvedType = evt1CanonicalType(env, binding.t.borrowBase())
			mutable = !binding.t.Const
			wholeValue = false
		}
		readOnlyReason := ""
		if binding.t.isReference() && binding.t.Const {
			readOnlyReason = "ref_const"
		}
		return evt1LValue{
			t:              resolvedType,
			mutable:        mutable,
			wholeValue:     wholeValue,
			readOnlyReason: readOnlyReason,
			path: evt1AccessPath{
				Root: e.Name,
				Span: e.Span,
			},
		}, nil
	case *FieldExpr:
		receiver, err := validateAssignable(env, scope, e.Receiver, templateInfo)
		if err != nil {
			return evt1LValue{}, err
		}
		if templateInfo != nil && evt1TypeDependsOnParam(receiver.t, templateInfo.Decl.TypeParam) && !evt1OpenGenericFieldSetAvailable(env, receiver.t) {
			return evt1LValue{}, evt1Diagnostic("CV4172", "dependent field access is not allowed in EVT1 M1B-B templates", e.Span)
		}
		if receiver.t.Kind == TypeDyn {
			_, requirements, _ := evt1InterfaceRuntimeRequirements(env, receiver.t.Name, map[string]bool{})
			for _, req := range requirements {
				if req.Name != e.Field {
					continue
				}
				e.DynInterface, e.DynReadonly = receiver.t.Name, req.Readonly || receiver.t.Const
				return evt1LValue{t: evt1CanonicalType(env, req.Type.valueType()), mutable: receiver.mutable && !e.DynReadonly, wholeValue: false, readOnlyReason: map[bool]string{true: "readonly_dyn", false: ""}[e.DynReadonly], path: receiver.path}, nil
			}
			return evt1LValue{}, evt1Diagnostic("DYN_FIELD_NOT_IN_INTERFACE", fmt.Sprintf("field %s is not in interface %s", e.Field, receiver.t.Name), e.Span)
		}
		fields, baseName, err := evt1FieldSet(env, scope, receiver.t)
		if err != nil {
			return evt1LValue{}, evt1Diagnostic("CV4025", err.Error(), e.Span)
		}
		fieldType, ok := fields[e.Field]
		if !ok {
			return evt1LValue{}, evt1Diagnostic("CV4026", fmt.Sprintf("unknown field %s on %s", e.Field, baseName), e.Span)
		}
		if decl, ok := env.structs[baseName]; ok && evt1FieldVisibility(decl, e.Field) == "private" && env.validatingMethod != baseName {
			return evt1LValue{}, evt1Diagnostic("CLASS_PRIVATE_MEMBER_ACCESS", fmt.Sprintf("field %s.%s is private", baseName, e.Field), e.Span)
		}
		if region, ok := evt1LayoutRegion(env, receiver.t.Name, e.Field); ok {
			layoutName := receiver.t.Name
			if stream, isStream := env.streams[receiver.t.Name]; isStream {
				layoutName = stream.LayoutName
			}
			e.RegionID, e.LayoutName, e.RegionOffset, e.RegionExtent, e.RegionAlignment = region.ID, layoutName, region.Offset, region.ByteExtent, region.Alignment
		}
		path := receiver.path
		path.Fields = append(append([]string{}, receiver.path.Fields...), e.Field)
		path.Span = e.Span
		mutable := receiver.mutable
		readOnlyReason := receiver.readOnlyReason
		if decl, ok := env.structs[receiver.t.borrowBase().Name]; ok && decl.Record {
			mutable = false
			readOnlyReason = "record"
		}
		if fieldType.isReference() {
			mutable = mutable && !fieldType.Const
			if fieldType.Const {
				readOnlyReason = "ref_const"
			}
			fieldType = fieldType.borrowBase()
		}
		return evt1LValue{t: evt1CanonicalType(env, fieldType), mutable: mutable, wholeValue: false, readOnlyReason: readOnlyReason, path: path}, nil
	case *IndexExpr:
		receiver, err := validateAssignable(env, scope, e.Base, templateInfo)
		if err != nil {
			return evt1LValue{}, evt1Diagnostic("CV4231", "array index assignment requires an assignable storage place", expr.exprSpan())
		}
		if facts, ok := evt1TensorFactsForExpr(scope, e.Base); ok {
			if _, err := validateOrdinaryTensorIndex(env, scope, e, facts, templateInfo, evt1ValidationIsComptime(scope)); err != nil {
				return evt1LValue{}, err
			}
			path := receiver.path
			path.Fields = append(append([]string{}, path.Fields...), "[tensor_index]")
			path.Span = e.Span
			reason := receiver.readOnlyReason
			mutable := receiver.mutable && facts.Mutability == "mutable"
			if facts.Mutability != "mutable" {
				reason = "readonly_tensor"
			}
			return evt1LValue{t: evt1CanonicalType(env, facts.ElementType), mutable: mutable, wholeValue: false, readOnlyReason: reason, path: path}, nil
		}
		if evt1IsSpanType(receiver.t) {
			if _, err := validateExpr(env, scope, e, templateInfo, evt1ValidationIsComptime(scope)); err != nil {
				return evt1LValue{}, err
			}
			mutable := receiver.mutable && evt1SpanMutable(receiver.t)
			reason := receiver.readOnlyReason
			if !evt1SpanMutable(receiver.t) {
				reason = "readonly_span"
			}
			path := receiver.path
			path.Fields = append(append([]string{}, path.Fields...), "[span_index]")
			path.Span = e.Span
			return evt1LValue{t: evt1CanonicalType(env, evt1SpanElement(receiver.t)), mutable: mutable, wholeValue: false, readOnlyReason: reason, path: path}, nil
		}
		if receiver.t.ArrayElem == nil {
			return evt1LValue{}, evt1Diagnostic("CV4231", "array index assignment requires array or ndarray storage", expr.exprSpan())
		}
		if receiver.t.StorageKind == StorageRaw || receiver.t.StorageKind == StorageSparse {
			return evt1LValue{}, evt1Diagnostic("RAW_STORAGE_ACCESS", "raw storage elements cannot be accessed as live values", e.Span)
		}
		if _, err := validateExpr(env, scope, e, templateInfo, evt1ValidationIsComptime(scope)); err != nil {
			return evt1LValue{}, err
		}
		path := receiver.path
		path.Fields = append(append([]string{}, path.Fields...), "[index]")
		path.Span = e.Span
		return evt1LValue{t: evt1CanonicalType(env, *receiver.t.ArrayElem), mutable: receiver.mutable, wholeValue: false, readOnlyReason: receiver.readOnlyReason, path: path}, nil
	default:
		return evt1LValue{}, evt1Diagnostic("CV4127", "assignment requires a local or field access target", expr.exprSpan())
	}
}

func validateWithExpr(env *semanticEnv, scope *evt1Scope, expr WithExpr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	baseType, err := validateExpr(env, scope, expr.Base, templateInfo, inComptimeFn)
	if err != nil {
		return Type{}, err
	}
	baseType = evt1CanonicalType(env, baseType.valueType())
	decl, ok := env.structs[baseType.Name]
	if !ok || !decl.Record {
		return Type{}, evt1Diagnostic("CV4143", fmt.Sprintf("with requires a record struct value, got %s", baseType.String()), expr.Span)
	}
	if !evt1TypeCopyable(env, baseType) {
		return Type{}, evt1Diagnostic("CV4146", fmt.Sprintf("with cannot copy non-copyable record %s", baseType.String()), expr.Span)
	}
	seen := map[string]bool{}
	for _, update := range expr.Updates {
		fieldType, exists := env.fieldSets[decl.Name][update.Name]
		if !exists {
			return Type{}, evt1Diagnostic("CV4144", fmt.Sprintf("unknown field %s in with update for %s", update.Name, decl.Name), update.NameSpan)
		}
		if seen[update.Name] {
			return Type{}, evt1Diagnostic("CV4145", fmt.Sprintf("duplicate field %s in with update for %s", update.Name, decl.Name), update.NameSpan)
		}
		seen[update.Name] = true
		valueType, err := validateExprAgainstExpected(env, scope, update.Value, evt1CanonicalType(env, fieldType), templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if !evt1TypesCompatible(env, fieldType, valueType, "") {
			return Type{}, evt1Diagnostic("CV4147", fmt.Sprintf("with update for %s.%s expected %s but got %s", decl.Name, update.Name, fieldType.String(), valueType.String()), update.Value.exprSpan())
		}
		if bit, isBit := evt1BitField(decl, update.Name); isBit && bit.Start != bit.End {
			if value, known := evt1StaticInt(env, scope, update.Value); known && (value < 0 || (bit.End-bit.Start+1 < 64 && uint64(value) > bitRangeMask(0, bit.End-bit.Start))) {
				return Type{}, evt1Diagnostic("BITS_FIELD_VALUE_OUT_OF_RANGE", fmt.Sprintf("value does not fit %d-bit field %s", bit.End-bit.Start+1, update.Name), update.Value.exprSpan())
			}
		}
	}
	return baseType, nil
}

func evt1AccessPathsOverlap(a, b evt1AccessPath) bool {
	if a.Root == "" || b.Root == "" || a.Root != b.Root {
		return false
	}
	shared := len(a.Fields)
	if len(b.Fields) < shared {
		shared = len(b.Fields)
	}
	for i := 0; i < shared; i++ {
		if a.Fields[i] != b.Fields[i] {
			return false
		}
	}
	return true
}

func evt1FieldSet(env *semanticEnv, scope *evt1Scope, t Type) (map[string]Type, string, error) {
	base := t
	if t.isBorrowLike() {
		base = t.borrowBase()
	}
	fields, ok := env.fieldSets[base.Name]
	baseName := base.Name
	if !ok && len(base.TypeArgs) > 0 {
		if decl, found := evt1StructView(env, base); found {
			fields = map[string]Type{}
			for _, field := range decl.Fields {
				fields[field.Name] = evt1CanonicalType(env, field.Type)
			}
			baseName, ok = decl.Name, true
		}
	}
	if !ok {
		if decl, declared := env.structs[base.Name]; declared {
			fields = map[string]Type{}
			for _, field := range decl.Fields {
				fields[field.Name] = evt1CanonicalType(env, field.Type)
			}
			ok = true
		}
	}
	if !ok {
		return nil, baseName, fmt.Errorf("type %s has no fields", baseName)
	}
	if scope != nil {
		resolved := make(map[string]Type, len(fields))
		var names []string
		for name := range fields {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			field := fields[name]
			value, err := evt1ResolveType(env, scope, field)
			if err != nil {
				return nil, baseName, err
			}
			resolved[name] = value
		}
		fields = resolved
	}
	return fields, baseName, nil
}

func evt1OpenGenericFieldSetAvailable(env *semanticEnv, t Type) bool {
	base := t
	if t.isBorrowLike() {
		base = t.borrowBase()
	}
	_, ok := env.genericTypes[base.Name]
	return ok && len(base.TypeArgs) > 0
}

func validateConstructExpr(env *semanticEnv, scope *evt1Scope, expr ConstructExpr, inComptimeFn bool) (Type, error) {
	enumDecl, ok := env.enums[expr.EnumName]
	if !ok {
		return Type{}, evt1Diagnostic("CV4102", fmt.Sprintf("unknown enum type %s in qualified construction", expr.EnumName), expr.Span)
	}
	variant, ok := evt1LookupVariant(enumDecl, expr.VariantName)
	if !ok {
		return Type{}, evt1Diagnostic("CV4103", fmt.Sprintf("unknown variant %s::%s", expr.EnumName, expr.VariantName), expr.Span)
	}
	if len(variant.Payload) == 0 && len(expr.Args) > 0 {
		return Type{}, evt1Diagnostic("CV4104", fmt.Sprintf("unit variant %s::%s does not accept payload arguments", expr.EnumName, expr.VariantName), expr.Span)
	}
	if len(variant.Payload) > 0 && len(expr.Args) == 0 {
		return Type{}, evt1Diagnostic("CV4104", fmt.Sprintf("payload variant %s::%s requires construction arguments", expr.EnumName, expr.VariantName), expr.Span)
	}
	if len(variant.Payload) != len(expr.Args) {
		return Type{}, evt1Diagnostic("CV4106", fmt.Sprintf("wrong constructor payload count for %s::%s: expected %d but got %d", expr.EnumName, expr.VariantName, len(variant.Payload), len(expr.Args)), expr.Span)
	}
	for i, arg := range expr.Args {
		argType, err := validateExprAgainstExpected(env, scope, arg, variant.Payload[i].Type, nil, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if !evt1CanInitializeStoredType(env, variant.Payload[i].Type, argType) {
			return Type{}, evt1Diagnostic("CV4107", fmt.Sprintf("wrong constructor payload type for %s::%s position %d: expected %s but got %s", expr.EnumName, expr.VariantName, i+1, variant.Payload[i].Type.String(), argType.String()), arg.exprSpan())
		}
		if !evt1TypeCopyable(env, argType) {
			return Type{}, evt1Diagnostic("CV4133", fmt.Sprintf("enum construction copies non-copyable type %s", argType.String()), arg.exprSpan())
		}
	}
	return Type{Name: enumDecl.Name, Kind: TypeEnum, Span: expr.Span}, nil
}

func validateStructConstructExpr(env *semanticEnv, scope *evt1Scope, expr *StructConstructExpr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	resolvedType := evt1CanonicalType(env, Type{Name: expr.StructName, Kind: TypeStruct, Span: expr.Span})
	if expr.StructType.Name != "" {
		resolved, err := evt1ResolveType(env, scope, expr.StructType)
		if err != nil {
			return Type{}, err
		}
		resolvedType = resolved
		expr.StructType = resolved
		expr.StructName = resolved.Name
	}
	structDecl, ok := env.structs[expr.StructName]
	if !ok && resolvedType.Kind == TypeApplied {
		structDecl, ok = evt1StructView(env, resolvedType)
	}
	if !ok {
		return Type{}, evt1Diagnostic("CV4125", fmt.Sprintf("unknown struct type %s", expr.StructName), expr.Span)
	}
	if structDecl.Class && env.validatingMethod != structDecl.Name {
		for _, field := range structDecl.Fields {
			if evt1FieldVisibility(structDecl, field.Name) == "private" {
				return Type{}, evt1Diagnostic("CLASS_PRIVATE_MEMBER_ACCESS", fmt.Sprintf("aggregate construction cannot initialize private field %s.%s", structDecl.Name, field.Name), expr.Span)
			}
		}
	}
	if len(structDecl.Fields) != len(expr.Args) {
		if len(expr.ArgNames) == 0 {
			return Type{}, evt1Diagnostic("CV4126", fmt.Sprintf("wrong initializer count for %s: expected %d but got %d", expr.StructName, len(structDecl.Fields), len(expr.Args)), expr.Span)
		}
	}
	fieldIndex := make(map[string]int, len(structDecl.Fields))
	for i, field := range structDecl.Fields {
		fieldIndex[field.Name] = i
	}
	seen := make(map[string]bool, len(expr.ArgNames))
	for i, arg := range expr.Args {
		var field Field
		if len(expr.ArgNames) != 0 {
			name := expr.ArgNames[i]
			index, ok := fieldIndex[name]
			if !ok {
				return Type{}, evt1Diagnostic("AGGREGATE_FIELD_UNKNOWN", fmt.Sprintf("unknown field %s.%s", expr.StructName, name), arg.exprSpan())
			}
			if seen[name] {
				return Type{}, evt1Diagnostic("AGGREGATE_FIELD_DUPLICATE", fmt.Sprintf("duplicate field %s.%s", expr.StructName, name), arg.exprSpan())
			}
			seen[name] = true
			field = structDecl.Fields[index]
		} else {
			field = structDecl.Fields[i]
		}
		resolvedField, err := evt1ResolveType(env, scope, field.Type)
		if err != nil {
			return Type{}, err
		}
		field.Type = resolvedField
		argType, err := validateExprAgainstExpected(env, scope, arg, field.Type, templateInfo, inComptimeFn)
		if err != nil {
			return Type{}, err
		}
		if field.Type.isReference() {
			if err := validateCallArgument(env, scope, field.Type, arg, argType, templateInfo); err != nil {
				return Type{}, err
			}
		} else if !evt1CanInitializeStoredType(env, field.Type, argType) {
			return Type{}, evt1Diagnostic("CV4107", fmt.Sprintf("wrong initializer type for %s field %s: expected %s but got %s", expr.StructName, field.Name, field.Type.String(), argType.String()), arg.exprSpan())
		}
		if !evt1TypeCopyable(env, argType) && !evt1CanTransferInitialize(env, field.Type, arg) {
			return Type{}, evt1Diagnostic("CV4501", fmt.Sprintf("construction of %s.%s would copy non-copyable type %s", expr.StructName, field.Name, argType.String()), arg.exprSpan())
		}
	}
	if len(expr.ArgNames) != 0 {
		for _, field := range structDecl.Fields {
			if !seen[field.Name] {
				return Type{}, evt1Diagnostic("AGGREGATE_FIELD_MISSING", fmt.Sprintf("missing field %s.%s", expr.StructName, field.Name), expr.Span)
			}
		}
	}
	if resolvedType.Kind == TypeApplied {
		return resolvedType, nil
	}
	return evt1CanonicalType(env, Type{Name: structDecl.Name, Kind: TypeStruct, Span: expr.Span}), nil
}

func evt1IsRefStructType(env *semanticEnv, t Type) bool {
	if evt1IsSpanType(t) || evt1IsTensorType(t) || t.Kind == TypeCallback {
		return true
	}
	if evt1IsFailureType(t) {
		for _, arg := range t.TypeArgs {
			if arg.isReference() || evt1IsRefStructType(env, arg) {
				return true
			}
		}
		return false
	}
	decl, ok := env.structs[t.valueType().Name]
	return ok && decl.Ref
}

func evt1InitialParameterProvenance(env *semanticEnv, t Type, index, depth int) evt1LifetimeProvenance {
	_, _, regionLike := evt1RegionStorageFields(env, t)
	if t.isReference() || evt1IsRefStructType(env, t) || t.Kind == TypeDyn || t.Kind == TypeAddress || t.Kind == TypeTypedStorage || regionLike {
		return evt1LifetimeProvenance{Kind: evt1ProvenanceParameter, ParameterIndex: index, Scoped: t.Scoped}
	}
	return evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: depth, Scoped: t.Scoped}
}

func evt1IsCallResultExpr(expr Expr) bool {
	switch e := expr.(type) {
	case *ParenExpr:
		return evt1IsCallResultExpr(e.Value)
	case *MoveExpr:
		return evt1IsCallResultExpr(e.Value)
	case *CallExpr:
		if e.Callee == evt1SpanMutableName || e.Callee == evt1SpanReadonlyName || e.Callee == "Subspan" || e.Callee == "Tensor" {
			return false
		}
		return true
	default:
		return false
	}
}

func evt1FunctionProvenanceKey(fn FunctionDecl) string {
	return fn.Name + "|" + evt1FunctionParamSignature(fn)
}

func evt1UnknownResultProvenance() evt1ResultProvenanceSummary {
	return evt1ResultProvenanceSummary{Kind: evt1ResultProvenanceUnknown}
}

func evt1ParameterResultProvenance(index int) evt1ResultProvenanceSummary {
	return evt1ResultProvenanceSummary{Kind: evt1ResultProvenanceParameter, ParameterIndices: []int{index}}
}

func evt1NormalizeResultProvenance(indices []int) evt1ResultProvenanceSummary {
	if len(indices) == 0 {
		return evt1ResultProvenanceSummary{Kind: evt1ResultProvenanceStatic}
	}
	seen := map[int]bool{}
	unique := make([]int, 0, len(indices))
	for _, index := range indices {
		if !seen[index] {
			seen[index] = true
			unique = append(unique, index)
		}
	}
	sort.Ints(unique)
	kind := evt1ResultProvenanceParameter
	if len(unique) > 1 {
		kind = evt1ResultProvenanceShortestOf
	}
	return evt1ResultProvenanceSummary{Kind: kind, ParameterIndices: unique}
}

func evt1CombineResultProvenance(parts ...evt1ResultProvenanceSummary) evt1ResultProvenanceSummary {
	var indices []int
	for _, part := range parts {
		if part.Kind == evt1ResultProvenanceUnknown {
			return evt1UnknownResultProvenance()
		}
		indices = append(indices, part.ParameterIndices...)
	}
	return evt1NormalizeResultProvenance(indices)
}

func evt1SameResultProvenance(left, right evt1ResultProvenanceSummary) bool {
	if left.Kind != right.Kind || len(left.ParameterIndices) != len(right.ParameterIndices) {
		return false
	}
	for i := range left.ParameterIndices {
		if left.ParameterIndices[i] != right.ParameterIndices[i] {
			return false
		}
	}
	return true
}

// evt1DeriveResultProvenanceSummaries performs a bounded, syntax-directed
// summary pass. Calls are followed on demand, while recursive cycles and
// non-straight-line returns remain Unknown rather than starting region solving.
func evt1DeriveResultProvenanceSummaries(env *semanticEnv, functions []FunctionDecl) {
	state := map[string]uint8{}
	var derive func(FunctionDecl) evt1ResultProvenanceSummary
	derive = func(fn FunctionDecl) evt1ResultProvenanceSummary {
		key := evt1FunctionProvenanceKey(fn)
		if state[key] == 2 {
			return env.resultProvenance[key]
		}
		if state[key] == 1 {
			return evt1UnknownResultProvenance()
		}
		if fn.Body == nil || (!fn.ReturnType.isReference() && !evt1IsRefStructType(env, fn.ReturnType)) {
			summary := evt1UnknownResultProvenance()
			env.resultProvenance[key] = summary
			state[key] = 2
			return summary
		}
		state[key] = 1
		bindings := map[string]evt1ResultProvenanceSummary{}
		for i, param := range fn.Params {
			if param.Type.isReference() || evt1IsRefStructType(env, param.Type) {
				bindings[param.Name] = evt1ParameterResultProvenance(i)
			} else {
				bindings[param.Name] = evt1UnknownResultProvenance()
			}
		}
		summary, found := evt1DeriveBlockResultProvenance(env, *fn.Body, bindings, derive)
		if !found {
			summary = evt1UnknownResultProvenance()
		}
		env.resultProvenance[key] = summary
		state[key] = 2
		return summary
	}
	for _, fn := range functions {
		derive(fn)
	}
}

func evt1DeriveBlockResultProvenance(env *semanticEnv, block Block, inherited map[string]evt1ResultProvenanceSummary, derive func(FunctionDecl) evt1ResultProvenanceSummary) (evt1ResultProvenanceSummary, bool) {
	bindings := make(map[string]evt1ResultProvenanceSummary, len(inherited))
	for name, summary := range inherited {
		bindings[name] = summary
	}
	var result evt1ResultProvenanceSummary
	found := false
	for _, stmt := range block.Statements {
		switch s := stmt.(type) {
		case *VarDecl:
			if s.Type.isReference() || evt1IsRefStructType(env, s.Type) {
				bindings[s.Name] = evt1DeriveExprResultProvenance(env, s.Value, bindings, derive)
			}
		case *AssignStmt:
			if name, ok := s.Target.(*NameExpr); ok {
				if _, tracked := bindings[name.Name]; tracked {
					bindings[name.Name] = evt1DeriveExprResultProvenance(env, s.Value, bindings, derive)
				}
			}
		case *ReturnStmt:
			if s.Value == nil {
				continue
			}
			candidate := evt1DeriveExprResultProvenance(env, s.Value, bindings, derive)
			if found {
				result = evt1CombineResultProvenance(result, candidate)
			} else {
				result = candidate
			}
			found = true
		case *IfStmt:
			thenResult, thenFound := evt1DeriveBlockResultProvenance(env, s.Then, bindings, derive)
			if thenFound {
				if found {
					result = evt1CombineResultProvenance(result, thenResult)
				} else {
					result = thenResult
				}
				found = true
			}
			if s.Else != nil {
				elseResult, elseFound := evt1DeriveBlockResultProvenance(env, *s.Else, bindings, derive)
				if elseFound {
					if found {
						result = evt1CombineResultProvenance(result, elseResult)
					} else {
						result = elseResult
					}
					found = true
				}
			}
		case *MatchStmt, *WhileStmt:
			return evt1UnknownResultProvenance(), true
		}
	}
	return result, found
}

func evt1DeriveExprResultProvenance(env *semanticEnv, expr Expr, bindings map[string]evt1ResultProvenanceSummary, derive func(FunctionDecl) evt1ResultProvenanceSummary) evt1ResultProvenanceSummary {
	switch e := expr.(type) {
	case *CallableExpr:
		var parts []evt1ResultProvenanceSummary
		for _, capture := range e.Captures {
			if evt1CaptureCarriesProvenance(env, capture) {
				if summary, ok := bindings[capture.Name]; ok {
					parts = append(parts, summary)
				}
			}
		}
		if len(parts) == 0 {
			return evt1ResultProvenanceSummary{Kind: evt1ResultProvenanceStatic}
		}
		return evt1CombineResultProvenance(parts...)
	case *ParenExpr:
		return evt1DeriveExprResultProvenance(env, e.Value, bindings, derive)
	case *MoveExpr:
		return evt1DeriveExprResultProvenance(env, e.Value, bindings, derive)
	case *BindExpr:
		return evt1DeriveExprResultProvenance(env, e.Source, bindings, derive)
	case *FailureExpr:
		return evt1DeriveExprResultProvenance(env, e.Value, bindings, derive)
	case *NameExpr:
		if summary, ok := bindings[e.Name]; ok {
			return summary
		}
	case *RefExpr:
		return evt1DeriveExprResultProvenance(env, e.Value, bindings, derive)
	case *FieldExpr:
		return evt1DeriveExprResultProvenance(env, e.Receiver, bindings, derive)
	case *StructConstructExpr:
		decl, ok := env.structs[e.StructName]
		if !ok || !decl.Ref {
			break
		}
		parts := make([]evt1ResultProvenanceSummary, 0, len(e.Args))
		for i, arg := range e.Args {
			if i < len(decl.Fields) && (decl.Fields[i].Type.isReference() || evt1IsRefStructType(env, decl.Fields[i].Type)) {
				parts = append(parts, evt1DeriveExprResultProvenance(env, arg, bindings, derive))
			}
		}
		if len(parts) > 0 {
			return evt1CombineResultProvenance(parts...)
		}
	case *ConstructExpr:
		if e.EnumName == "Result" && e.VariantName == "Ok" && len(e.Args) > 0 {
			return evt1DeriveExprResultProvenance(env, e.Args[0], bindings, derive)
		}
		if (e.EnumName == "Result" && e.VariantName == "Error") || (e.EnumName == "Option" && e.VariantName == "None") {
			return evt1ResultProvenanceSummary{Kind: evt1ResultProvenanceStatic}
		}
	case *TemplateCallExpr:
		if e.Callee == "bind" && len(e.Args) > 0 {
			return evt1DeriveExprResultProvenance(env, e.Args[0], bindings, derive)
		}
		if decl, ok := env.templates[e.Callee]; ok {
			fn := FunctionDecl{Name: decl.Name, ReturnType: decl.ReturnType, Params: decl.Params, Body: decl.Body}
			calleeSummary := derive(fn)
			parts := make([]evt1ResultProvenanceSummary, 0, len(calleeSummary.ParameterIndices))
			for _, index := range calleeSummary.ParameterIndices {
				if index < 0 || index >= len(e.Args) {
					return evt1UnknownResultProvenance()
				}
				parts = append(parts, evt1DeriveExprResultProvenance(env, e.Args[index], bindings, derive))
			}
			if calleeSummary.Kind != evt1ResultProvenanceUnknown {
				return evt1CombineResultProvenance(parts...)
			}
		}
	case *CallExpr:
		if (e.Callee == evt1SpanMutableName || e.Callee == evt1SpanReadonlyName || e.Callee == "Subspan" || e.Callee == "Tensor" || e.Callee == "Initialize" || e.Callee == "Value" || e.Callee == "RawGet" || e.Callee == "RawValues" || e.Callee == "SparseGet") && len(e.Args) > 0 {
			return evt1DeriveExprResultProvenance(env, e.Args[0], bindings, derive)
		}
		var candidates []FunctionDecl
		for _, fn := range env.functions[e.Callee] {
			if len(fn.Params) == len(e.Args) {
				candidates = append(candidates, fn)
			}
		}
		if len(candidates) != 1 {
			break
		}
		calleeSummary := derive(candidates[0])
		if calleeSummary.Kind == evt1ResultProvenanceUnknown {
			return calleeSummary
		}
		parts := make([]evt1ResultProvenanceSummary, 0, len(calleeSummary.ParameterIndices))
		for _, index := range calleeSummary.ParameterIndices {
			if index < 0 || index >= len(e.Args) {
				return evt1UnknownResultProvenance()
			}
			parts = append(parts, evt1DeriveExprResultProvenance(env, e.Args[index], bindings, derive))
		}
		return evt1CombineResultProvenance(parts...)
	}
	return evt1UnknownResultProvenance()
}

func evt1ExprProvenance(env *semanticEnv, scope *evt1Scope, expr Expr) evt1LifetimeProvenance {
	switch e := expr.(type) {
	case *CallableExpr:
		result := evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
		for _, capture := range e.Captures {
			// Copy/move captures of ordinary values are owned by the generated
			// environment. Only borrow-carrying captures constrain the callable
			// value's lifetime.
			if !evt1CaptureCarriesProvenance(env, capture) {
				continue
			}
			if binding, ok := scope.lookup(capture.Name); ok {
				p := binding.provenance
				if p.Kind == evt1ProvenanceLocal || (result.Kind != evt1ProvenanceLocal && p.Kind == evt1ProvenanceParameter) {
					result = p
				}
			}
		}
		return result
	case *ParenExpr:
		return evt1ExprProvenance(env, scope, e.Value)
	case *MoveExpr:
		return evt1ExprProvenance(env, scope, e.Value)
	case *BindExpr:
		return evt1ExprProvenance(env, scope, e.Source)
	case *FieldExpr:
		return evt1ExprProvenance(env, scope, e.Receiver)
	case *IndexExpr:
		return evt1ExprProvenance(env, scope, e.Base)
	case *FailureExpr:
		return evt1ExprProvenance(env, scope, e.Value)
	case *NameExpr:
		if binding, ok := scope.lookup(e.Name); ok {
			if binding.provenance.Kind != "" {
				return binding.provenance
			}
			return evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: scope.depth}
		}
	case *RefExpr:
		if e.CallbackErase {
			if name, ok := e.Value.(*NameExpr); ok {
				for owner := scope; owner != nil; owner = owner.parent {
					if binding, ok := owner.values[name.Name]; ok {
						if binding.t.isBorrowLike() {
							return binding.provenance
						}
						// Erasure borrows storage of the concrete environment,
						// even when all values owned by that environment are static.
						return evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: owner.depth}
					}
				}
			}
		}

		if lvalue, err := validateAssignable(env, scope, e.Value, nil); err == nil {
			if binding, ok := scope.lookup(lvalue.path.Root); ok {
				if binding.provenance.Kind != "" {
					return binding.provenance
				}
				for owner := scope; owner != nil; owner = owner.parent {
					if _, ok := owner.values[lvalue.path.Root]; ok {
						return evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: owner.depth}
					}
				}
			}
		}
	case *StructConstructExpr:
		if decl, ok := env.structs[e.StructName]; ok && decl.Ref {
			result := evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
			found := false
			for i, arg := range e.Args {
				if i >= len(decl.Fields) || (!decl.Fields[i].Type.isReference() && !evt1IsRefStructType(env, decl.Fields[i].Type)) {
					continue
				}
				p := evt1ExprProvenance(env, scope, arg)
				if !found || evt1ProvenanceIsShorter(p, result) {
					result = p
				}
				result.Scoped = result.Scoped || p.Scoped
				found = true
			}
			if found {
				return result
			}
		}
	case *ConstructExpr:
		if evt1IsFailureType(e.ResolvedType) && (e.VariantName == "Some" || e.VariantName == "Ok") && len(e.Args) > 0 && (evt1FailureSuccessType(e.ResolvedType).isBorrowLike() || evt1IsRefStructType(env, evt1FailureSuccessType(e.ResolvedType))) {
			return evt1ExprProvenance(env, scope, e.Args[0])
		}
		if evt1IsFailureType(e.ResolvedType) && (e.VariantName == "None" || e.VariantName == "Error") {
			return evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
		}
	case *TemplateCallExpr:
		if e.Callee == "bind" && len(e.Args) > 0 {
			return evt1ExprProvenance(env, scope, e.Args[0])
		}
		// An open generic call cannot be instantiated here: its type arguments
		// may still be type parameters. Derive the lifetime relation from the
		// template body, whose parameter positions are stable under closing.
		if decl, ok := env.templates[e.Callee]; ok {
			fn := FunctionDecl{Name: decl.Name, ReturnType: decl.ReturnType, Params: decl.Params, Body: decl.Body}
			evt1DeriveResultProvenanceSummaries(env, []FunctionDecl{fn})
			return evt1CallResultLifetimeProvenance(env, scope, e.Args, fn.Params, env.resultProvenance[evt1FunctionProvenanceKey(fn)])
		}
	case *CallExpr:
		if (e.Callee == "Initialize" || e.Callee == "Value" || e.Callee == "OptionValue" || e.Callee == "RawGet" || e.Callee == "RawValues" || e.Callee == "SparseGet") && len(e.Args) > 0 {
			return evt1ExprProvenance(env, scope, e.Args[0])
		}
		if e.Member && e.Receiver != nil {
			return evt1ExprProvenance(env, scope, e.Receiver)
		}
		if (e.Callee == evt1SpanMutableName || e.Callee == evt1SpanReadonlyName || e.Callee == "Subspan" || e.Callee == "Tensor") && len(e.Args) > 0 {
			return evt1ExprProvenance(env, scope, e.Args[0])
		}
		argTypes := make([]Type, 0, len(e.Args))
		for _, arg := range e.Args {
			argType, err := validateExpr(env, scope, arg, nil, false)
			if err != nil {
				return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
			}
			argTypes = append(argTypes, argType)
		}
		fn, err := evt1ResolveOrdinaryCall(env, scope, e.Callee, e.Args, argTypes, nil, e.Span)
		if err != nil {
			return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
		}
		if fn.Async {
			carriesLifetime := false
			for _, param := range fn.Params {
				t := param.Type
				carriesLifetime = carriesLifetime || t.isBorrowLike() || t.Kind == TypeDyn || evt1IsRefStructType(env, t) || evt1IsSpanType(t) || evt1IsTensorType(t)
			}
			if !carriesLifetime {
				return evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
			}
		}
		return evt1CallResultLifetimeProvenance(env, scope, e.Args, fn.Params, env.resultProvenance[evt1FunctionProvenanceKey(fn)])
	}
	return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
}

func evt1CallResultLifetimeProvenance(env *semanticEnv, scope *evt1Scope, args []Expr, params []Param, summary evt1ResultProvenanceSummary) evt1LifetimeProvenance {
	if summary.Kind == evt1ResultProvenanceStatic {
		return evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
	}
	if summary.Kind != evt1ResultProvenanceParameter && summary.Kind != evt1ResultProvenanceShortestOf {
		return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
	}
	result := evt1LifetimeProvenance{Kind: evt1ProvenanceStatic}
	found := false
	for _, index := range summary.ParameterIndices {
		if index < 0 || index >= len(args) || index >= len(params) {
			return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
		}
		p := evt1ExprProvenance(env, scope, args[index])
		p.Scoped = p.Scoped || params[index].Type.Scoped
		if !found || evt1ProvenanceIsShorter(p, result) {
			result = p
		}
		result.Scoped = result.Scoped || p.Scoped
		found = true
	}
	if found {
		return result
	}
	return evt1LifetimeProvenance{Kind: evt1ProvenanceUnknown, Depth: scope.depth, Scoped: true}
}

func evt1LifetimeShorterThan(source, destination evt1LifetimeProvenance) bool {
	if source.Scoped && !destination.Scoped {
		return true
	}
	if source.Kind == evt1ProvenanceUnknown {
		return true
	}
	if destination.Kind == evt1ProvenanceParameter || destination.Kind == evt1ProvenanceStatic {
		return source.Kind == evt1ProvenanceLocal
	}
	return source.Kind == evt1ProvenanceLocal && source.Depth > destination.Depth
}

func evt1ProvenanceIsShorter(left, right evt1LifetimeProvenance) bool {
	if left.Scoped != right.Scoped {
		return left.Scoped
	}
	if left.Kind == evt1ProvenanceUnknown {
		return true
	}
	if right.Kind == evt1ProvenanceUnknown {
		return false
	}
	if left.Kind == evt1ProvenanceLocal {
		if right.Kind != evt1ProvenanceLocal {
			return true
		}
		return left.Depth > right.Depth
	}
	return left.Kind == evt1ProvenanceParameter && right.Kind == evt1ProvenanceStatic
}

func validateMatchExpr(env *semanticEnv, scope *evt1Scope, expr MatchExpr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, error) {
	subjectType, enumDecl, err := validateMatchSubject(env, scope, expr.Subject, templateInfo, inComptimeFn)
	if err != nil {
		return Type{}, err
	}
	seen := map[string]bool{}
	var resultType Type
	for index, arm := range expr.Arms {
		armScope, _, err := validatePattern(env, scope, subjectType, enumDecl, arm.Pattern, seen)
		if err != nil {
			return Type{}, err
		}
		for _, binding := range arm.Pattern.Bindings {
			armScope.setProvenance(binding, evt1ExprProvenance(env, scope, expr.Subject))
		}
		var valueType Type
		if expr.ExpectedType.Name != "" {
			valueType, err = validateExprAgainstExpected(env, armScope, arm.Value, expr.ExpectedType, templateInfo, inComptimeFn)
		} else {
			valueType, err = validateExpr(env, armScope, arm.Value, templateInfo, inComptimeFn)
		}
		if err != nil {
			return Type{}, err
		}
		if expr.ExpectedType.Name != "" && !evt1TypesCompatible(env, expr.ExpectedType, valueType, "") {
			return Type{}, evt1Diagnostic("CV4116", fmt.Sprintf("match expression arm expected %s but got %s", expr.ExpectedType.String(), valueType.String()), arm.Value.exprSpan())
		}
		if index == 0 {
			resultType = evt1CanonicalType(env, valueType)
		} else if !evt1CanonicalType(env, resultType).Equal(evt1CanonicalType(env, valueType)) {
			return Type{}, evt1Diagnostic("CV4116", fmt.Sprintf("incompatible expression-arm result types: expected %s but got %s", resultType.String(), valueType.String()), arm.Value.exprSpan())
		}
	}
	if evt1IntegralRepresentation(subjectType) && !seen["*"] {
		return Type{}, evt1Diagnostic("CV4115", "integer match requires a wildcard arm", expr.Span)
	}
	if missing := evt1MissingVariants(enumDecl, seen); len(missing) > 0 {
		return Type{}, evt1Diagnostic("CV4115", "non-exhaustive match, missing variants: "+strings.Join(missing, ", "), expr.Span)
	}
	return resultType, nil
}

func validateMatchStmt(env *semanticEnv, scope *evt1Scope, stmt MatchStmt, returnType Type, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	subjectType, enumDecl, err := validateMatchSubject(env, scope, stmt.Subject, templateInfo, inComptimeFn)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, arm := range stmt.Arms {
		armScope, _, err := validatePattern(env, scope, subjectType, enumDecl, arm.Pattern, seen)
		if err != nil {
			return err
		}
		for _, binding := range arm.Pattern.Bindings {
			armScope.setProvenance(binding, evt1ExprProvenance(env, scope, stmt.Subject))
		}
		if err := validateBlock(env, armScope, returnType, arm.Block, templateInfo, inComptimeFn); err != nil {
			return err
		}
	}
	if evt1IntegralRepresentation(subjectType) && !seen["*"] {
		return evt1Diagnostic("CV4115", "integer match requires a wildcard arm", stmt.Span)
	}
	if missing := evt1MissingVariants(enumDecl, seen); len(missing) > 0 {
		return evt1Diagnostic("CV4115", "non-exhaustive match, missing variants: "+strings.Join(missing, ", "), stmt.Span)
	}
	return nil
}

func validateTransitionMatchStmt(env *semanticEnv, scope *evt1Scope, stmt *TransitionMatchStmt, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	if !scope.inAutomataState {
		return evt1Diagnostic("MACHINE_TRANSITION_INVALID", "transition match is only valid inside a machine state body", stmt.Span)
	}
	subjectType, enumDecl, err := validateMatchSubject(env, scope, stmt.Subject, templateInfo, inComptimeFn)
	if err != nil {
		return evt1Diagnostic("TRANSITION_MATCH_REQUIRES_MATCHABLE", err.Error(), stmt.Subject.exprSpan())
	}
	if evt1IntegralRepresentation(subjectType) && subjectType.Quantity == nil {
		return evt1Diagnostic("TRANSITION_MATCH_REQUIRES_MATCHABLE", "machine transition match requires an enum signal", stmt.Subject.exprSpan())
	}
	// seen holds variants closed by an unguarded arm; guarded holds variants
	// that so far have only guarded arms.
	seen := map[string]bool{}
	guarded := map[string]bool{}
	for _, arm := range stmt.Arms {
		key := arm.Pattern.EnumName + "::" + arm.Pattern.VariantName
		if seen[key] {
			if arm.Guard != nil {
				return evt1Diagnostic("TRANSITION_MATCH_UNREACHABLE_ARM", fmt.Sprintf("guarded transition match arm %s follows an unguarded arm for the same variant and can never be taken", key), arm.Pattern.Span)
			}
			return evt1Diagnostic("TRANSITION_MATCH_DUPLICATE_ARM", fmt.Sprintf("duplicate transition match arm %s", key), arm.Pattern.Span)
		}
		// Enum payloads are always copyable (CV4133), so guards may read
		// payload bindings without affecting ownership of the subject.
		armScope, _, err := validatePattern(env, scope, subjectType, enumDecl, arm.Pattern, map[string]bool{})
		if err != nil {
			return err
		}
		if arm.Guard != nil {
			guardType, err := validateExpr(env, armScope, arm.Guard, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if guardType.Name != "bool" {
				return evt1Diagnostic("TRANSITION_MATCH_GUARD_REQUIRES_BOOL", fmt.Sprintf("transition match guard must be bool, got %s", guardType.String()), arm.Guard.exprSpan())
			}
			guarded[key] = true
		} else {
			seen[key] = true
			delete(guarded, key)
		}
		if !scope.transitionTargets[arm.Target] {
			return evt1Diagnostic("TRANSITION_MATCH_UNKNOWN_TARGET", fmt.Sprintf("unknown transition match target %s in current machine", arm.Target), arm.Span)
		}
	}
	if len(guarded) > 0 {
		keys := make([]string, 0, len(guarded))
		for key := range guarded {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return evt1Diagnostic("TRANSITION_MATCH_NONEXHAUSTIVE", "non-exhaustive transition match, guarded variants need a final unguarded arm: "+strings.Join(keys, ", "), stmt.Span)
	}
	if missing := evt1MissingVariants(enumDecl, seen); len(missing) > 0 {
		return evt1Diagnostic("TRANSITION_MATCH_NONEXHAUSTIVE", "non-exhaustive transition match, missing variants: "+strings.Join(missing, ", "), stmt.Span)
	}
	return nil
}

func validateTransitionDecideStmt(env *semanticEnv, scope *evt1Scope, stmt *TransitionDecideStmt, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	if !scope.inAutomataState {
		return evt1Diagnostic("MACHINE_TRANSITION_INVALID", "transition decide is only valid inside a machine state body", stmt.Span)
	}
	if len(stmt.Candidates) == 0 {
		return evt1Diagnostic("TRANSITION_DECIDE_EMPTY", "transition decide requires at least one candidate", stmt.Span)
	}
	var scoreType Type
	for i, candidate := range stmt.Candidates {
		if candidate.DeclarationOrder != i {
			return evt1Diagnostic("TRANSITION_DECIDE_MIR_INVALID", "transition decide candidate order is not declaration order", candidate.Span)
		}
		if !scope.transitionTargets[candidate.Identity] {
			return evt1Diagnostic("TRANSITION_DECIDE_UNKNOWN_TARGET", fmt.Sprintf("unknown transition decide target %s in current machine", candidate.Identity), candidate.Span)
		}
		if candidate.Guard != nil {
			guardType, err := validateExpr(env, scope, candidate.Guard, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if guardType.Name != "bool" {
				return evt1Diagnostic("TRANSITION_DECIDE_GUARD_REQUIRES_BOOL", fmt.Sprintf("transition decide guard must be bool, got %s", guardType.String()), candidate.Guard.exprSpan())
			}
		}
		candidateType, err := validateExpr(env, scope, candidate.Score, templateInfo, inComptimeFn)
		if err != nil {
			return err
		}
		if candidateType.Name != "int" && candidateType.Name != "float" {
			return evt1Diagnostic("TRANSITION_DECIDE_SCORE_TYPE_INVALID", fmt.Sprintf("transition decide score must be int or float, got %s", candidateType.String()), candidate.Score.exprSpan())
		}
		if i == 0 {
			scoreType = candidateType
		} else if evt1TypeIdentity(candidateType) != evt1TypeIdentity(scoreType) {
			return evt1Diagnostic("TRANSITION_DECIDE_SCORE_TYPE_MISMATCH", fmt.Sprintf("transition decide scores must have one exact type; first is %s but candidate %d is %s", scoreType.String(), i+1, candidateType.String()), candidate.Score.exprSpan())
		}
	}
	stmt.ScoreType = scoreType
	return nil
}

func validateTransitionInferStmt(env *semanticEnv, scope *evt1Scope, stmt *TransitionInferStmt, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	if !scope.inAutomataState {
		return evt1Diagnostic("MACHINE_TRANSITION_INVALID", "transition infer is only valid inside a machine state body", stmt.Span)
	}
	if stmt.Policy != "HardMax" && stmt.Policy != "ArgMax" {
		return evt1Diagnostic("TRANSITION_INFER_UNKNOWN_POLICY", fmt.Sprintf("unknown transition inference policy %s", stmt.Policy), stmt.Span)
	}
	// Both spellings select the same deterministic policy and artifact identity.
	stmt.Policy = "HardMax"
	if len(stmt.Candidates) == 0 {
		return evt1Diagnostic("INFER_EMPTY", "transition infer requires at least one candidate", stmt.Span)
	}
	for i, candidate := range stmt.Candidates {
		if candidate.DeclarationOrder != i {
			return evt1Diagnostic("TRANSITION_INFER_MIR_INVALID", "transition infer candidate order is not declaration order", candidate.Span)
		}
		if !scope.transitionTargets[candidate.Identity] {
			return evt1Diagnostic("TRANSITION_INFER_UNKNOWN_TARGET", fmt.Sprintf("unknown transition infer target %s in current machine", candidate.Identity), candidate.Span)
		}
		if candidate.Guard != nil {
			guardType, err := validateExpr(env, scope, candidate.Guard, templateInfo, inComptimeFn)
			if err != nil {
				return err
			}
			if guardType.Name != "bool" {
				return evt1Diagnostic("INFER_GUARD_REQUIRES_BOOL", fmt.Sprintf("transition infer guard must be bool, got %s", guardType.String()), candidate.Guard.exprSpan())
			}
		}
		scoreType, err := validateExpr(env, scope, candidate.Score, templateInfo, inComptimeFn)
		if err != nil {
			return err
		}
		if scoreType.Name != "float" {
			return evt1Diagnostic("INFER_SCORE_REQUIRES_FLOAT", fmt.Sprintf("transition infer score must be float, got %s", scoreType.String()), candidate.Score.exprSpan())
		}
	}
	return nil
}

func validateMatchSubject(env *semanticEnv, scope *evt1Scope, subject Expr, templateInfo *evt1TemplateInfo, inComptimeFn bool) (Type, EnumDecl, error) {
	subjectType, err := validateExpr(env, scope, subject, templateInfo, inComptimeFn)
	if err != nil {
		return Type{}, EnumDecl{}, err
	}
	if !evt1TypeCopyable(env, subjectType) {
		if _, moving := subject.(*MoveExpr); !moving {
			return Type{}, EnumDecl{}, evt1Diagnostic("CV4548", fmt.Sprintf("matching %s by value requires explicit move", subjectType.String()), subject.exprSpan())
		}
	}
	if decl, ok := evt1FailureEnumDecl(subjectType); ok {
		return subjectType, decl, nil
	}
	if evt1IsTypedVerdict(subjectType) {
		return subjectType, evt1VerdictEnum(subjectType), nil
	}
	if evt1IntegralRepresentation(subjectType) && subjectType.Quantity == nil {
		return subjectType, EnumDecl{}, nil
	}
	if subjectType.Kind != TypeEnum {
		enumDecl, ok := env.enums[subjectType.Name]
		if !ok {
			return Type{}, EnumDecl{}, evt1Diagnostic("CV4108", fmt.Sprintf("match subject must be an enum, got %s", subjectType.String()), subject.exprSpan())
		}
		return subjectType, enumDecl, nil
	}
	return subjectType, env.enums[subjectType.Name], nil
}

func validatePattern(env *semanticEnv, scope *evt1Scope, subjectType Type, enumDecl EnumDecl, pattern Pattern, seen map[string]bool) (*evt1Scope, VariantDecl, error) {
	if evt1IntegralRepresentation(subjectType) && subjectType.Quantity == nil {
		if seen["*"] {
			return nil, VariantDecl{}, evt1Diagnostic("CV4113", "integer match arm after wildcard is unreachable", pattern.Span)
		}
		if pattern.Wildcard {
			seen["*"] = true
			return newEVT1Scope(scope), VariantDecl{}, nil
		}
		if pattern.Literal == nil {
			return nil, VariantDecl{}, evt1Diagnostic("CV4109", "integer match requires a literal or wildcard pattern", pattern.Span)
		}
		if err := evt1ResolveIntegerLiteral(pattern.Literal, subjectType); err != nil {
			return nil, VariantDecl{}, err
		}
		key := fmt.Sprintf("integer:%t:%d", pattern.Literal.Negative && pattern.Literal.Magnitude != 0, pattern.Literal.Magnitude)
		if seen[key] {
			return nil, VariantDecl{}, evt1Diagnostic("CV4113", "duplicate integer match arm "+pattern.Literal.Source(), pattern.Span)
		}
		seen[key] = true
		return newEVT1Scope(scope), VariantDecl{}, nil
	}
	if pattern.Wildcard || pattern.Literal != nil {
		return nil, VariantDecl{}, evt1Diagnostic("CV4109", "enum match requires an enum variant pattern", pattern.Span)
	}
	if pattern.EnumName != enumDecl.Name {
		if _, ok := env.enums[pattern.EnumName]; ok {
			return nil, VariantDecl{}, evt1Diagnostic("CV4109", fmt.Sprintf("match arm pattern uses %s on subject of type %s", pattern.EnumName, subjectType.Name), pattern.Span)
		}
		return nil, VariantDecl{}, evt1Diagnostic("CV4102", fmt.Sprintf("unknown enum type %s in match arm", pattern.EnumName), pattern.Span)
	}
	variant, ok := evt1LookupVariant(enumDecl, pattern.VariantName)
	if !ok {
		return nil, VariantDecl{}, evt1Diagnostic("CV4110", fmt.Sprintf("unknown match variant %s::%s", pattern.EnumName, pattern.VariantName), pattern.Span)
	}
	key := pattern.EnumName + "::" + pattern.VariantName
	if seen[key] {
		return nil, VariantDecl{}, evt1Diagnostic("CV4113", fmt.Sprintf("duplicate match arm %s", key), pattern.Span)
	}
	seen[key] = true
	if len(variant.Payload) == 0 && len(pattern.Bindings) > 0 {
		return nil, VariantDecl{}, evt1Diagnostic("CV4112", fmt.Sprintf("unit variant %s::%s cannot bind payload names", pattern.EnumName, pattern.VariantName), pattern.Span)
	}
	if len(variant.Payload) != len(pattern.Bindings) {
		return nil, VariantDecl{}, evt1Diagnostic("CV4111", fmt.Sprintf("payload binding count mismatch for %s::%s: expected %d but got %d", pattern.EnumName, pattern.VariantName, len(variant.Payload), len(pattern.Bindings)), pattern.Span)
	}
	armScope := newEVT1Scope(scope)
	seenBindings := map[string]bool{}
	for i, binding := range pattern.Bindings {
		if seenBindings[binding] {
			return nil, VariantDecl{}, evt1Diagnostic("CV4112", fmt.Sprintf("duplicate payload binding name %s", binding), pattern.Span)
		}
		seenBindings[binding] = true
		payloadType := evt1MatchPayloadType(env, subjectType, variant.Payload[i].Type)
		provenance := evt1LifetimeProvenance{Kind: evt1ProvenanceLocal, Depth: armScope.depth}
		armScope.declare(binding, evt1ValueBinding{t: payloadType, mutable: true, state: evt1StorageInitialized, provenance: provenance})
	}
	return armScope, variant, nil
}

// A borrowed match projects the active payload; it never gains its ownership.
func evt1MatchPayloadType(env *semanticEnv, subject, payload Type) Type {
	t := evt1CanonicalType(env, payload)
	if subject.isReference() {
		t.Ownership = "ref"
		t.Const = t.Const || subject.Const
	}
	return t
}

func validateWhileStmt(env *semanticEnv, scope *evt1Scope, stmt WhileStmt, returnType Type, templateInfo *evt1TemplateInfo, inComptimeFn bool) error {
	conditionType, err := validateExpr(env, scope, stmt.Condition, templateInfo, inComptimeFn)
	if err != nil {
		return err
	}
	if conditionType.Name != "bool" {
		return evt1Diagnostic("CV4187", "while condition must be bool", stmt.Condition.exprSpan())
	}
	if inComptimeFn && stmt.Bound == nil {
		return evt1Diagnostic("CV4205", "comptime while requires an explicit bounded(limit) clause", stmt.Span)
	}
	if stmt.Bound != nil {
		boundType, err := validateExpr(env, scope, stmt.Bound, templateInfo, true)
		if err != nil {
			return err
		}
		if boundType.Name != "int" {
			return evt1Diagnostic("CV4205", "bounded while requires a compile-time int bound", stmt.Bound.exprSpan())
		}
		value, err := evt1EvalExpr(newEVT1ComptimeState(env), evt1EvalScopeFromValidation(scope, env), stmt.Bound)
		if err != nil {
			return err
		}
		if value.Kind != ValueInt || value.IntValue < 0 {
			return evt1Diagnostic("CV4205", "bounded while requires a non-negative compile-time int bound", stmt.Bound.exprSpan())
		}
		if inComptimeFn && value.IntValue > evt1ComptimeMaxLoopBound {
			return evt1Diagnostic("CV4206", fmt.Sprintf("comptime loop bound %d exceeds limit %d", value.IntValue, evt1ComptimeMaxLoopBound), stmt.Bound.exprSpan())
		}
	}
	bodyScope, err := evt1ValidateLoopBody(scope, func(entry *evt1Scope) (*evt1Scope, error) {
		body := evt1CloneScope(entry)
		return body, validateBlock(env, body, returnType, stmt.Body, templateInfo, inComptimeFn)
	})
	if err != nil {
		return err
	}
	if stmt.Else != nil {
		if stmt.Bound == nil {
			return evt1Diagnostic("CV4205", "while else requires bounded(limit)", stmt.Span)
		}
		elseScope := evt1CloneScope(scope)
		if err := validateBlock(env, elseScope, returnType, *stmt.Else, templateInfo, inComptimeFn); err != nil {
			return err
		}
		evt1MergeScopeStates(scope, evt1CloneScope(scope), elseScope)
	}
	beforeScope := evt1CloneScope(scope)
	evt1MergeScopeStates(scope, beforeScope, bodyScope)
	return nil
}

// evt1ValidateLoopBody validates a loop body once from the loop-entry state.
// When that pass leaves an outer binding moved or released, the next
// iteration starts from that state, so the body is validated again from the
// join of entry and first-pass exit. The lattice has height two, so one more
// pass reaches the fixpoint. The common case pays for a single pass.
func evt1ValidateLoopBody(entry *evt1Scope, validate func(*evt1Scope) (*evt1Scope, error)) (*evt1Scope, error) {
	body, err := validate(entry)
	if err != nil || !evt1LoopEndsOuterBinding(entry, body) {
		return body, err
	}
	carried := evt1CloneScope(entry)
	evt1MergeScopeStates(carried, evt1CloneScope(entry), body)
	return validate(carried)
}

func evt1LoopEndsOuterBinding(entry, body *evt1Scope) bool {
	for before, after := entry, body; before != nil && after != nil; before, after = before.parent, after.parent {
		for name, binding := range before.values {
			if binding.state != evt1StorageInitialized {
				continue
			}
			switch after.values[name].state {
			case evt1StorageMoved, evt1StorageMaybeMoved, evt1StorageReleased, evt1StorageMaybeReleased:
				return true
			}
		}
	}
	return false
}

func evt1ExprIdentity(expr Expr) string {
	switch e := expr.(type) {
	case *InterpretExpr:
		return "(interpret " + evt1ExprIdentity(e.Value) + " as " + e.Target.String() + ")"
	case *CastExpr:
		return "(" + evt1ExprIdentity(e.Value) + " as " + e.Target.String() + ")"
	case *NameExpr:
		return e.Name
	case *IntLiteral:
		return e.Source()
	case *FloatLiteral:
		return fmt.Sprintf("%g", e.Value)
	case *StringLiteral:
		return fmt.Sprintf("%q", e.Value)
	case *BoolLiteral:
		if e.Value {
			return "true"
		}
		return "false"
	case *FieldExpr:
		return evt1ExprIdentity(e.Receiver) + "." + e.Field
	case *CallExpr:
		var args []string
		for _, arg := range e.Args {
			args = append(args, evt1ExprIdentity(arg))
		}
		return e.Callee + "(" + strings.Join(args, ",") + ")"
	case *TemplateCallExpr:
		var args []string
		for _, arg := range e.Args {
			args = append(args, evt1ExprIdentity(arg))
		}
		return e.Callee + "<" + e.TypeArg.String() + ">(" + strings.Join(args, ",") + ")"
	case *BinaryExpr:
		return "(" + evt1ExprIdentity(e.Left) + " " + e.Op + " " + evt1ExprIdentity(e.Right) + ")"
	case *UnaryExpr:
		return "(" + e.Op + " " + evt1ExprIdentity(e.Value) + ")"
	case *BindExpr:
		return "bind " + evt1ExprIdentity(e.Source)
	case *ConstructExpr:
		var args []string
		for _, arg := range e.Args {
			args = append(args, evt1ExprIdentity(arg))
		}
		return e.EnumName + "::" + e.VariantName + "(" + strings.Join(args, ",") + ")"
	case *StructConstructExpr:
		var args []string
		for i, arg := range e.Args {
			part := evt1ExprIdentity(arg)
			if len(e.ArgNames) != 0 {
				part = e.ArgNames[i] + "=" + part
			}
			args = append(args, part)
		}
		return e.StructName + "{" + strings.Join(args, ",") + "}"
	case *WithExpr:
		parts := []string{evt1ExprIdentity(e.Base)}
		for _, update := range e.Updates {
			parts = append(parts, update.Name+"="+evt1ExprIdentity(update.Value))
		}
		return "with(" + strings.Join(parts, ",") + ")"
	case *InferExpr:
		return fmt.Sprintf("infer<%s:%d>", e.CandidateType.Name, len(e.Candidates))
	case *DecideExpr:
		return fmt.Sprintf("decide<%s:%d>", e.CandidateType.Name, len(e.Candidates))
	case *ArrayLiteralExpr:
		var parts []string
		for _, element := range e.Elements {
			parts = append(parts, evt1ExprIdentity(element))
		}
		return "[" + strings.Join(parts, ",") + "]"
	case *RepeatInitializer:
		if e.Count != nil {
			return evt1ExprIdentity(e.Value) + "..." + evt1ExprIdentity(e.Count)
		}
		return evt1ExprIdentity(e.Value) + "..."
	case *IndexExpr:
		indices := make([]string, 0, len(evt1StorageIndices(e)))
		for _, index := range evt1StorageIndices(e) {
			indices = append(indices, evt1ExprIdentity(index))
		}
		return evt1ExprIdentity(e.Base) + "[" + strings.Join(indices, ",") + "]"
	case *MatchExpr:
		var arms []string
		for _, arm := range e.Arms {
			arms = append(arms, arm.Pattern.EnumName+"::"+arm.Pattern.VariantName+"=>"+evt1ExprIdentity(arm.Value))
		}
		return "match(" + evt1ExprIdentity(e.Subject) + "){" + strings.Join(arms, ",") + "}"
	case *IfExpr:
		return "if(" + evt1ExprIdentity(e.Condition) + ") " + evt1ExprIdentity(e.Then) + " else " + evt1ExprIdentity(e.Else)
	case *ParenExpr:
		return "(" + evt1ExprIdentity(e.Value) + ")"
	default:
		return "<expr>"
	}
}

func validateValueLayoutCycles(env *semanticEnv) error {
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var dfs func(name string, span Span) error
	dfs = func(name string, span Span) error {
		if visiting[name] {
			return evt1Diagnostic("CV4129", fmt.Sprintf("recursive by-value type cycle involving %s", name), span)
		}
		if visited[name] {
			return nil
		}
		visiting[name] = true
		visited[name] = true
		if structDecl, ok := env.structs[name]; ok {
			for _, field := range structDecl.Fields {
				if target, ok := evt1ByValueTypeName(field.Type); ok {
					if err := dfs(target, field.Span); err != nil {
						return err
					}
				}
			}
		}
		if enumDecl, ok := env.enums[name]; ok {
			for _, variant := range enumDecl.Variants {
				for _, field := range variant.Payload {
					if target, ok := evt1ByValueTypeName(field.Type); ok {
						if err := dfs(target, field.Span); err != nil {
							return err
						}
					}
				}
			}
		}
		visiting[name] = false
		return nil
	}
	for _, structDecl := range env.structs {
		if err := dfs(structDecl.Name, structDecl.Span); err != nil {
			return err
		}
	}
	return nil
}

func evt1ByValueTypeName(t Type) (string, bool) {
	if t.ArrayElem != nil {
		return evt1ByValueTypeName(*t.ArrayElem)
	}
	if t.isBorrowLike() {
		return "", false
	}
	if len(t.TypeArgs) > 0 {
		return "", false
	}
	if t.Kind == TypeBuiltin || t.Kind == TypeConceptParam {
		return "", false
	}
	return t.Name, true
}

func evt1TypeCopyable(env *semanticEnv, t Type) bool {
	return evt1TypeCopyableVisiting(env, t, map[string]bool{})
}

func evt1TypeCopyableVisiting(env *semanticEnv, t Type, visiting map[string]bool) bool {
	if evt1IsTypedVerdict(t) {
		return evt1IsComptimeType(env, t)
	}
	if t.Kind == TypeCallable {
		return t.CallableCopyable
	}
	if t.Kind == TypeCallback {
		return true
	}
	if t.Kind == TypeAsync || t.Name == "Async" {
		return false
	}
	if evt1IsTensorType(t) {
		return true
	}
	if evt1IsInferenceType(t) {
		return true
	}
	if t.isBorrowLike() {
		return true
	}
	if t.isOwned() {
		return false
	}
	if t.ArrayElem != nil {
		if t.StorageKind == StorageRaw || t.StorageKind == StorageSparse {
			return false
		}
		return evt1TypeCopyableVisiting(env, *t.ArrayElem, visiting)
	}
	if evt1IsFailureType(t) {
		for _, arg := range t.TypeArgs {
			if !evt1TypeCopyableVisiting(env, arg, visiting) {
				return false
			}
		}
		return true
	}
	if evt1IsSpanType(t) {
		return true
	}
	if t.Kind == TypeRange {
		return true
	}
	if t.Kind == TypeAddress {
		return true
	}
	if len(t.TypeArgs) > 0 {
		key := t.String()
		if visiting[key] {
			return false
		}
		visiting[key] = true
		defer delete(visiting, key)
		if decl, ok := evt1StructView(env, t); ok {
			if decl.Immovable {
				return false
			}
			for _, field := range decl.Fields {
				if !evt1TypeCopyableVisiting(env, field.Type, visiting) {
					return false
				}
			}
			return true
		}
		return false
	}
	if _, ok := env.profile.builtinType(t.Name, t.Span); ok {
		return true
	}
	if evt1IsHandle(env, t) {
		return true
	}
	if cached, ok := env.copyableCache[t.Name]; ok {
		return cached
	}
	if structDecl, ok := env.structs[t.Name]; ok {
		if structDecl.Immovable {
			env.copyableCache[t.Name] = false
			return false
		}
		env.copyableCache[t.Name] = true
		for _, field := range structDecl.Fields {
			if !evt1TypeCopyableVisiting(env, field.Type, visiting) {
				env.copyableCache[t.Name] = false
				return false
			}
		}
		return true
	}
	if enumDecl, ok := env.enums[t.Name]; ok {
		env.copyableCache[t.Name] = true
		for _, variant := range enumDecl.Variants {
			for _, field := range variant.Payload {
				if !evt1TypeCopyableVisiting(env, field.Type, visiting) {
					env.copyableCache[t.Name] = false
					return false
				}
			}
		}
		return true
	}
	return true
}

func evt1TypeMovable(env *semanticEnv, t Type) bool {
	return !evt1IsImmovableValueType(env, t)
}

func evt1DropFunction(env *semanticEnv, t Type) *FunctionDecl {
	for i := range env.functions["Drop"] {
		fn := &env.functions["Drop"][i]
		if fn.ReturnType.Name != "void" || len(fn.Params) != 1 || !fn.Params[0].Type.isOwned() {
			continue
		}
		if evt1SemanticTypeEqual(env, fn.Params[0].Type.valueType(), t.valueType()) {
			return fn
		}
	}
	if application, ok := evt1GenericApplicationOf(env, t.valueType()); ok {
		if decl, found := env.templates["Drop"]; found && len(decl.Params) == 1 && decl.Params[0].Type.isOwned() {
			parameterType := decl.Params[0].Type.valueType()
			if parameterType.Name == application.Name && len(application.TypeArgs) == len(decl.Parameters) {
				if instance, err := instantiateTemplateArgs(env, "Drop", application.TypeArgs, t.Span); err == nil {
					env.functions["Drop"] = append(env.functions["Drop"], instance.Function)
					return &env.functions["Drop"][len(env.functions["Drop"])-1]
				}
			}
		}
	}
	return nil
}

func evt1TypeHasDrop(env *semanticEnv, t Type) bool {
	return evt1TypeHasDropVisiting(env, t, map[string]bool{})
}

func evt1TypeHasDropVisiting(env *semanticEnv, t Type, visiting map[string]bool) bool {
	if t.isReference() {
		return false
	}
	if t.Kind == TypeCallable {
		return t.CallableHasDrop
	}
	if evt1IsFailureType(t) {
		return evt1FailureNeedsDrop(env, t)
	}
	if t.isOwned() && evt1DropFunction(env, t) != nil {
		return true
	}
	if t.ArrayElem != nil {
		return evt1StorageElementHasDrop(env, *t.ArrayElem)
	}
	decl, ok := env.structs[t.Name]
	if !ok || visiting[t.Name] {
		return false
	}
	visiting[t.Name] = true
	defer delete(visiting, t.Name)
	for _, field := range decl.Fields {
		if evt1TypeHasDropVisiting(env, field.Type, visiting) {
			return true
		}
	}
	return false
}

func evt1StorageElementHasDrop(env *semanticEnv, t Type) bool {
	if evt1IsFailureType(t) {
		return evt1FailureNeedsDrop(env, t)
	}
	if evt1DropFunction(env, t) != nil {
		return true
	}
	return evt1TypeHasDrop(env, t)
}

func evt1IsImmovableValueType(env *semanticEnv, t Type) bool {
	if t.isBorrowLike() {
		return false
	}
	if t.ArrayElem != nil {
		return evt1IsImmovableValueType(env, *t.ArrayElem)
	}
	if evt1IsFailureType(t) {
		for _, arg := range t.TypeArgs {
			if evt1IsImmovableValueType(env, arg) {
				return true
			}
		}
		return false
	}
	if len(t.TypeArgs) > 0 {
		return false
	}
	if structDecl, ok := env.structs[t.Name]; ok {
		if structDecl.Immovable {
			return true
		}
		for _, field := range structDecl.Fields {
			if (field.Type.StorageKind == StorageRaw || field.Type.StorageKind == StorageSparse) && field.Type.ArrayElem != nil && evt1IsImmovableValueType(env, *field.Type.ArrayElem) {
				return true
			}
		}
	}
	return false
}

func evt1CanDirectInitialize(env *semanticEnv, t Type, expr Expr) bool {
	if lit, ok := expr.(*ArrayLiteralExpr); ok {
		if t.ArrayElem == nil {
			return false
		}
		if len(lit.Elements) == t.ArrayLength {
			return true
		}
		// Repetition initializes each destination element independently. The
		// array-literal validator checks its exact extent and element moves.
		for _, element := range lit.Elements {
			if _, repeated := element.(*RepeatInitializer); repeated {
				return true
			}
		}
		return false
	}
	construct, ok := expr.(*StructConstructExpr)
	if !ok {
		if e, ok := expr.(*ConstructExpr); ok {
			return evt1IsFailureType(t) && evt1IsFailureType(e.ResolvedType) && t.SameValueType(e.ResolvedType)
		}
		return false
	}
	if construct.StructType.Name != "" {
		_, known := evt1StructView(env, t)
		return known && evt1SemanticTypeEqual(env, construct.StructType.valueType(), t.valueType())
	}
	return construct.StructName == t.Name && evt1LookupStruct(env, t.Name)
}

func evt1CanTransferInitialize(env *semanticEnv, t Type, expr Expr) bool {
	if evt1CanDirectInitialize(env, t, expr) {
		return true
	}
	switch e := expr.(type) {
	case *MoveExpr, *CallExpr, *TemplateCallExpr, *ConstructExpr, *FailureExpr, *CallableExpr:
		return true
	case *ParenExpr:
		return evt1CanTransferInitialize(env, t, e.Value)
	default:
		return false
	}
}

func evt1LookupStruct(env *semanticEnv, name string) bool {
	_, ok := env.structs[name]
	return ok
}

func validateConceptCycles(env *semanticEnv) error {
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var dfs func(name string, span Span) error
	dfs = func(name string, span Span) error {
		if visiting[name] {
			return evt1Diagnostic("CV4162", fmt.Sprintf("concept dependency cycle involving %s", name), span)
		}
		if visited[name] {
			return nil
		}
		visiting[name] = true
		visited[name] = true
		for _, req := range env.concepts[name].Requirements {
			ref, ok := req.(*PrerequisiteRequirement)
			if !ok {
				continue
			}
			if err := dfs(ref.ConceptName, ref.Span); err != nil {
				return err
			}
		}
		visiting[name] = false
		return nil
	}
	for _, conceptDecl := range env.concepts {
		if err := dfs(conceptDecl.Name, conceptDecl.Span); err != nil {
			return err
		}
	}
	return nil
}

func evt1ResolveOrdinaryCall(env *semanticEnv, scope *evt1Scope, name string, args []Expr, argTypes []Type, templateInfo *evt1TemplateInfo, span Span) (FunctionDecl, error) {
	candidates, ok := env.functions[name]
	if !ok || len(candidates) == 0 {
		return FunctionDecl{}, evt1Diagnostic("CV4027", fmt.Sprintf("unknown function %s", name), span)
	}
	var matches []FunctionDecl
	var matchScores []int
	var semanticArgumentError error
	for _, fn := range candidates {
		if len(fn.Params) != len(args) {
			continue
		}
		match := true
		score := 0
		for i, arg := range args {
			if err := validateCallArgument(env, scope, fn.Params[i].Type, arg, argTypes[i], templateInfo); err != nil {
				if diagnostic, ok := err.(Diagnostic); ok && strings.HasPrefix(diagnostic.Code, "CV45") {
					semanticArgumentError = err
				}
				match = false
				break
			}
			if _, literal := arg.(*IntLiteral); !literal && !evt1CanonicalType(env, fn.Params[i].Type).Equal(evt1CanonicalType(env, argTypes[i])) {
				score++
			}
		}
		if match {
			matches = append(matches, fn)
			matchScores = append(matchScores, score)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		best := 0
		unique := true
		for i := 1; i < len(matches); i++ {
			if matchScores[i] < matchScores[best] {
				best = i
				unique = true
			} else if matchScores[i] == matchScores[best] {
				unique = false
			}
		}
		if unique {
			return matches[best], nil
		}
		return FunctionDecl{}, evt1Diagnostic("CV4182", fmt.Sprintf("call %s is ambiguous under exact-signature matching", name), span)
	}
	if semanticArgumentError != nil {
		return FunctionDecl{}, semanticArgumentError
	}
	return FunctionDecl{}, evt1Diagnostic("CV4107", fmt.Sprintf("no exact call target matched %s", name), span)
}

func checkConceptSatisfaction(env *semanticEnv, conceptName string, concreteType Type, path []string, span Span) error {
	return checkConceptApplicationSatisfaction(env, conceptName, []Type{concreteType}, path, span)
}

func checkConceptApplicationSatisfaction(env *semanticEnv, conceptName string, arguments []Type, path []string, span Span) error {
	conceptDecl := env.concepts[conceptName]
	bindings, ok := evt1ConceptBindings(conceptDecl, arguments)
	if !ok {
		return evt1Diagnostic("CV4152", fmt.Sprintf("concept %s expects %d argument(s), got %d", conceptName, len(evt1ConceptParameters(conceptDecl)), len(arguments)), span)
	}
	path = append(path, evt1ConceptApplicationLabel(conceptName, arguments))
	concreteType := arguments[0]
	for _, req := range conceptDecl.Requirements {
		switch r := req.(type) {
		case *PredicateRequirement:
			outcome, detail, at, verdict := evt1EvaluateDeclaredPredicate(env, conceptDecl, r, bindings, nil)
			if outcome != FactProven {
				if verdict != nil {
					detail = evt1VerdictDiagnosticDetail(*verdict)
				}
				code := "PREDICATE_REQUIREMENT_UNSATISFIED"
				if outcome == FactUnknown {
					code = "PREDICATE_REQUIREMENT_UNDECIDED"
				}
				return evt1Diagnostic(code, fmt.Sprintf("%s requires %s: %s", strings.Join(path, " -> "), r.Predicate, detail), at)
			}
		case *PrerequisiteRequirement:
			nestedArguments := evt1SubstituteArguments(evt1RequirementArguments(r), bindings)
			if err := checkConceptApplicationSatisfaction(env, r.ConceptName, nestedArguments, path, span); err != nil {
				return err
			}
		case *OperationRequirement:
			required := evt1SubstituteRequirementBindings(*r, bindings)
			implementation, err := evt1LookupRequiredOperation(env, required, span, strings.Join(path, " -> "))
			if err != nil {
				return err
			}
			if effect, ok := evt1OperationEffectForFunction(env, implementation); ok && effect.Effect == "Allocates" && !evt1ConceptOperationAllowsAllocation(conceptDecl, r.Name) {
				return evt1Diagnostic("INTERFACE_EFFECT_MISMATCH", fmt.Sprintf("%s operation %s may allocate but the interface does not allow allocation", strings.Join(path, " -> "), r.Name), span)
			}
		case *FieldRequirement:
			decl, ok := env.structs[concreteType.valueType().Name]
			if !ok {
				return evt1Diagnostic("INTERFACE_REQUIREMENT_UNSATISFIED", fmt.Sprintf("%s requires field %s", strings.Join(path, " -> "), r.Name), span)
			}
			actual, ok := env.fieldSets[decl.Name][r.Name]
			if !ok {
				return evt1Diagnostic("INTERFACE_REQUIREMENT_UNSATISFIED", fmt.Sprintf("%s requires field %s", strings.Join(path, " -> "), r.Name), span)
			}
			if evt1FieldVisibility(decl, r.Name) == "private" {
				return evt1Diagnostic("INTERFACE_PRIVATE_MEMBER_CANNOT_SATISFY", fmt.Sprintf("%s requires accessible field %s", strings.Join(path, " -> "), r.Name), span)
			}
			expected := evt1SubstituteBindings(r.Type.valueType(), bindings)
			if !evt1CanonicalType(env, actual.valueType()).Equal(evt1CanonicalType(env, expected)) {
				return evt1Diagnostic("INTERFACE_REQUIREMENT_UNSATISFIED", fmt.Sprintf("%s field %s requires %s but found %s", strings.Join(path, " -> "), r.Name, expected.String(), actual.String()), span)
			}
			if !r.Readonly && decl.Record {
				return evt1Diagnostic("INTERFACE_REQUIREMENT_UNSATISFIED", fmt.Sprintf("%s requires mutable field %s but %s is readonly", strings.Join(path, " -> "), r.Name, decl.Name), span)
			}
		case *CompilerAnalysisRequirement:
			if r.Analysis == "Allocates" {
				// This is an allowance on the selected required operation, not a
				// promise that every implementation allocates.
				continue
			}
			analysis := evt1SemanticAnalysisRegistry[r.Analysis]
			proof := MIRSemanticProof{Concept: conceptName, Analysis: r.Analysis, FactKind: evt1FactKind(r.Analysis), ConcreteType: evt1ConceptApplicationLabel(conceptName, arguments), Parameters: append([]int{}, r.Parameters...), SourceSpan: r.Span}
			if len(r.SubjectArgs) > 0 {
				subjects, err := evt1BindRelationalRequirementSubjectsApplication(env, conceptDecl, arguments, r.SubjectArgs, span)
				if err != nil {
					return err
				}
				outcome, facts := analysis.CheckSubjects(env, subjects)
				proof.Subjects = evt1MIRSemanticSubjects(subjects)
				proof.Outcome = string(outcome)
				proof.Satisfied = outcome == evt1AnalysisProven
				proof.ProvenanceFacts = facts
				proof.Origin = FactOriginCompilerAnalysis
				proof.ID = evt1SemanticProofID(conceptName, arguments, r.Analysis, proof.Subjects, r.Parameters)
				env.semanticProofs = append(env.semanticProofs, proof)
				if outcome == evt1AnalysisUnknown {
					if r.Analysis != "Outlives" {
						return evt1Diagnostic("CV4641", fmt.Sprintf("%s requires %s, but the semantic fact is unknown", strings.Join(path, " -> "), r.Analysis), span)
					}
					return evt1Diagnostic("CV4528", fmt.Sprintf("%s requires %s, but result provenance is unknown", strings.Join(path, " -> "), r.Analysis), span)
				}
				if outcome != evt1AnalysisProven {
					if r.Analysis != "Outlives" {
						return evt1Diagnostic(evt1SemanticFactDiagnostic(r.Analysis, FactDisproven), fmt.Sprintf("%s failed semantic fact requirement %s", strings.Join(path, " -> "), r.Analysis), span)
					}
					return evt1Diagnostic("CV4527", fmt.Sprintf("%s failed relational requirement %s", strings.Join(path, " -> "), r.Analysis), span)
				}
				continue
			}
			args := make([]Type, len(r.TypeArgs))
			for i, arg := range r.TypeArgs {
				args[i] = evt1SubstituteBindings(arg, bindings)
			}
			for _, arg := range args {
				proof.Subjects = append(proof.Subjects, MIRSemanticSubject{Kind: "type", Name: arg.String(), Type: arg.String()})
			}
			proof.ID = evt1SemanticProofID(conceptName, arguments, r.Analysis, proof.Subjects, r.Parameters)
			result := analysis.CheckTypes(env, args, r.Parameters)
			proof.Satisfied = result.Outcome == FactProven
			proof.Outcome = string(result.Outcome)
			proof.Origin = result.Origin
			proof.Evidence = &result.Evidence
			proof.RegionIDs = append([]string{}, result.Evidence.RegionIDs...)
			env.semanticProofs = append(env.semanticProofs, proof)
			if !proof.Satisfied {
				code := "CV4524"
				if r.Analysis != "LifetimeSafe" && r.Analysis != "NonEscaping" {
					code = evt1SemanticFactDiagnostic(r.Analysis, result.Outcome)
				}
				return evt1Diagnostic(code, fmt.Sprintf("%s requires %s for %s, but the fact is %s", strings.Join(path, " -> "), r.Analysis, concreteType.String(), result.Outcome), span)
			}
		}
	}
	return nil
}

type evt1SemanticAnalysis struct {
	TypeArity          int
	SubjectArity       int
	ParameterArity     int
	ValidateParameters func([]int, Span) error
	CheckTypes         func(*semanticEnv, []Type, []int) semanticFactResult
	CheckSubjects      func(*semanticEnv, []evt1BoundSemanticSubject) (evt1SemanticAnalysisOutcome, []string)
}

type evt1SemanticAnalysisOutcome string

const (
	evt1AnalysisProven    evt1SemanticAnalysisOutcome = "proven"
	evt1AnalysisDisproven evt1SemanticAnalysisOutcome = "disproven"
	evt1AnalysisUnknown   evt1SemanticAnalysisOutcome = "unknown"
)

type evt1BoundSemanticSubject struct {
	Kind           string
	Name           string
	Function       FunctionDecl
	ParameterIndex int
	Type           Type
}

var evt1SemanticAnalysisRegistry = map[string]evt1SemanticAnalysis{}

func init() {
	unitFact := func(outcome SemanticFactCertainty, detail string) semanticFactResult {
		return semanticFactResult{Outcome: outcome, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: detail}}
	}
	unitOf := func(t Type) QuantityDimension {
		if t.Quantity != nil {
			return t.Quantity.normalized()
		}
		return dimensionlessQuantity()
	}
	evt1SemanticAnalysisRegistry["SameDimension"] = evt1SemanticAnalysis{TypeArity: 2, CheckTypes: func(_ *semanticEnv, args []Type, _ []int) semanticFactResult {
		if !evt1NumericRepresentation(args[0]) || !evt1NumericRepresentation(args[1]) {
			return unitFact(FactDisproven, "subjects must be numeric")
		}
		a, b := unitOf(args[0]), unitOf(args[1])
		outcome := FactDisproven
		if a.SameDimension(b) {
			outcome = FactProven
		}
		return unitFact(outcome, fmt.Sprintf("normalized dimensions %v and %v", a.Exponents, b.Exponents))
	}}
	evt1SemanticAnalysisRegistry["Dimensionless"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(_ *semanticEnv, args []Type, _ []int) semanticFactResult {
		outcome := FactDisproven
		if evt1NumericRepresentation(args[0]) && unitOf(args[0]).IsDimensionless() {
			outcome = FactProven
		}
		return unitFact(outcome, fmt.Sprintf("normalized dimension %v", unitOf(args[0]).Exponents))
	}}
	evt1SemanticAnalysisRegistry["UnitScale"] = evt1SemanticAnalysis{TypeArity: 2, ParameterArity: 2, ValidateParameters: func(parameters []int, span Span) error {
		if parameters[0] <= 0 || parameters[1] <= 0 {
			return evt1Diagnostic("UNIT_SCALE_RATIO_INVALID", "UnitScale ratio requires positive numerator and denominator", span)
		}
		return nil
	}, CheckTypes: func(_ *semanticEnv, args []Type, parameters []int) semanticFactResult {
		if !evt1NumericRepresentation(args[0]) || !evt1NumericRepresentation(args[1]) {
			return unitFact(FactDisproven, "subjects must be numeric")
		}
		a, b := unitOf(args[0]), unitOf(args[1])
		if !a.SameDimension(b) {
			return unitFact(FactDisproven, "normalized dimensions differ")
		}
		n, d, ok := a.ScaleRatioToChecked(b)
		if !ok {
			return unitFact(FactUnknown, "exact unit scale ratio exceeds the bounded compile-time rational range")
		}
		outcome := FactDisproven
		if n == parameters[0] && d == parameters[1] {
			outcome = FactProven
		}
		return unitFact(outcome, fmt.Sprintf("same normalized dimension %v; exact scale ratio %d/%d", a.Exponents, n, d))
	}}
	evt1SemanticAnalysisRegistry["ExactConversion"] = evt1SemanticAnalysis{TypeArity: 2, CheckTypes: func(_ *semanticEnv, args []Type, _ []int) semanticFactResult {
		return evt1ExactConversionFact(args[0], args[1])
	}}
	floatFact := func(args []Type, check func(FloatRepresentationInfo) bool) semanticFactResult {
		info, ok := evt1FloatRepresentationInfo(args[0])
		outcome := FactDisproven
		if ok && check(info) {
			outcome = FactProven
		}
		return semanticFactResult{Outcome: outcome, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: fmt.Sprintf("floating representation %s", info.Representation)}}
	}
	evt1SemanticAnalysisRegistry["Floating"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(_ *semanticEnv, args []Type, _ []int) semanticFactResult {
		return floatFact(args, func(FloatRepresentationInfo) bool { return true })
	}}
	evt1SemanticAnalysisRegistry["BinaryFloat"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(_ *semanticEnv, args []Type, _ []int) semanticFactResult {
		return floatFact(args, func(info FloatRepresentationInfo) bool {
			return info.Representation == FloatBinary16 || info.Representation == FloatBinary32 || info.Representation == FloatBinary64
		})
	}}
	for name, selectBits := range map[string]func(FloatRepresentationInfo) int{
		"ScalarBits":        func(info FloatRepresentationInfo) int { return info.Bits },
		"FloatExponentBits": func(info FloatRepresentationInfo) int { return info.ExponentBits },
		"FloatMantissaBits": func(info FloatRepresentationInfo) int { return info.MantissaBits },
	} {
		selector := selectBits
		evt1SemanticAnalysisRegistry[name] = evt1SemanticAnalysis{TypeArity: 1, ParameterArity: 1, CheckTypes: func(_ *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return floatFact(args, func(info FloatRepresentationInfo) bool { return selector(info) == parameters[0] })
		}}
	}
	evt1SemanticAnalysisRegistry["CAbiLayout"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
		if env.importedABIRequired[args[0].Name] {
			evidence, ok := env.importedABIEvidence[args[0].Name]
			if !ok {
				return semanticFactResult{Outcome: FactUnknown, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: "imported repr(C) declaration has no validated native ABI evidence"}}
			}
			if ok, reason := evt1CABIValue(env, args[0], map[string]bool{}); !ok {
				return semanticFactResult{Outcome: FactDisproven, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: reason}}
			}
			return semanticFactResult{Outcome: FactProven, Origin: FactOriginNativeToolchainProbe, Evidence: SemanticFactEvidence{Detail: fmt.Sprintf("repr(C); NativeToolchainProbe size %d align %d offsets %v; %s %s; target %s/%s/%s; input %s; source %s", evidence.Size, evidence.Alignment, evidence.Offsets, evidence.Identity.CompilerFamily, evidence.Identity.CompilerVersion, evidence.Identity.TargetTriple, evidence.Identity.OperatingSystem, evidence.Identity.Architecture, evidence.Identity.BuildInputHash, evidence.SourceSHA256), Alignment: evidence.Alignment}}
		}
		ok, reason := evt1CABIValue(env, args[0], map[string]bool{})
		if !ok {
			return semanticFactResult{Outcome: FactDisproven, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: reason}}
		}
		size, alignment, err := evt1TypeGeometry(env, args[0])
		if err != nil {
			return semanticFactResult{Outcome: FactDisproven, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: err.Error()}}
		}
		return semanticFactResult{Outcome: FactProven, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: fmt.Sprintf("repr(C) C ABI value; compiler layout size %d align %d; native measurements require project ABI probe", size, alignment), Alignment: alignment}}
	}}
	for name, arity := range evt1SharedAccessArities {
		analysisName, typeArity := name, arity
		evt1SemanticAnalysisRegistry[analysisName] = evt1SemanticAnalysis{TypeArity: typeArity, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return evt1CheckSharedAccessFact(env, evt1FactKind(analysisName), args)
		}}
	}
	evt1SemanticAnalysisRegistry["LifetimeSafe"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
		return evt1TypeFact(env, FactLifetimeSafe, args[0], parameters)
	}}
	evt1SemanticAnalysisRegistry["NonEscaping"] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
		return evt1TypeFact(env, FactNonEscaping, args[0], parameters)
	}}
	evt1SemanticAnalysisRegistry["Outlives"] = evt1SemanticAnalysis{SubjectArity: 2, CheckSubjects: func(env *semanticEnv, subjects []evt1BoundSemanticSubject) (evt1SemanticAnalysisOutcome, []string) {
		if len(subjects) != 2 || subjects[0].Kind != "parameter" || subjects[1].Kind != "result" || evt1FunctionProvenanceKey(subjects[0].Function) != evt1FunctionProvenanceKey(subjects[1].Function) {
			return evt1AnalysisDisproven, []string{"Outlives requires a parameter and result from one selected operation"}
		}
		summary := env.resultProvenance[evt1FunctionProvenanceKey(subjects[1].Function)]
		fact := evt1ResultProvenanceFact(subjects[1].Function.Name, summary)
		if summary.Kind == evt1ResultProvenanceUnknown {
			return evt1AnalysisUnknown, []string{fact}
		}
		for _, index := range summary.ParameterIndices {
			if index == subjects[0].ParameterIndex {
				return evt1AnalysisProven, []string{fact}
			}
		}
		return evt1AnalysisDisproven, []string{fact}
	}}
	for _, kind := range []SemanticFactKind{FactContiguous, FactBounded, FactMutable, FactReadonly, FactFixedShape, FactRuntimeShape, FactNoAllocation, FactNoCopy, FactNoOwnershipTransfer, FactAddressSpace, FactRegionOrigin, FactParentRegion, FactByteInterval, FactByteExtent, FactHostAccessible, FactInitialized} {
		factKind := kind
		evt1SemanticAnalysisRegistry[string(kind)] = evt1SemanticAnalysis{TypeArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return evt1TypeFact(env, factKind, args[0], parameters)
		}}
	}
	for _, kind := range []SemanticFactKind{FactHardwareRead, FactHardwareWrite, FactPrivileged} {
		factKind := kind
		evt1SemanticAnalysisRegistry[string(kind)] = evt1SemanticAnalysis{SubjectArity: 1, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return semanticFactResult{Outcome: FactUnknown, Origin: FactOriginCompilerAnalysis, Evidence: SemanticFactEvidence{Detail: string(factKind) + " requires an operation subject"}}
		}}
	}
	for _, kind := range []SemanticFactKind{FactAligned, FactRank, FactStaticExtent} {
		factKind := kind
		evt1SemanticAnalysisRegistry[string(kind)] = evt1SemanticAnalysis{TypeArity: 1, ParameterArity: 1, ValidateParameters: func(parameters []int, span Span) error {
			if factKind == FactStaticExtent {
				if len(parameters) != 1 || parameters[0] < 0 || parameters[0] > evt1StorageMaxFixedExtent {
					return evt1Diagnostic("CV4643", "StaticExtent requires an integer extent from 0 through 1048576", span)
				}
				return nil
			}
			if len(parameters) != 1 || parameters[0] <= 0 {
				return evt1Diagnostic("CV4643", string(factKind)+" requires a positive integer parameter", span)
			}
			if factKind == FactAligned && (parameters[0] > 4096 || parameters[0]&(parameters[0]-1) != 0) {
				return evt1Diagnostic("CV4643", "Aligned requires a power-of-two byte alignment from 1 through 4096", span)
			}
			return nil
		}, CheckTypes: func(env *semanticEnv, args []Type, parameters []int) semanticFactResult {
			return evt1TypeFact(env, factKind, args[0], parameters)
		}}
	}
	evt1SemanticAnalysisRegistry[string(FactSameRegion)] = evt1SemanticAnalysis{SubjectArity: 2, CheckSubjects: evt1CheckSameRegionSubjects}
	evt1SemanticAnalysisRegistry[string(FactDisjoint)] = evt1SemanticAnalysis{SubjectArity: 2, CheckSubjects: func(env *semanticEnv, subjects []evt1BoundSemanticSubject) (evt1SemanticAnalysisOutcome, []string) {
		if len(subjects) == 2 && subjects[0].Kind == "parameter" && subjects[1].Kind == "result" && evt1FunctionProvenanceKey(subjects[0].Function) == evt1FunctionProvenanceKey(subjects[1].Function) {
			summary := env.resultProvenance[evt1FunctionProvenanceKey(subjects[1].Function)]
			if len(summary.ParameterIndices) == 1 && summary.ParameterIndices[0] == subjects[0].ParameterIndex {
				return evt1AnalysisDisproven, []string{"result preserves the source region and cannot be disjoint from it"}
			}
		}
		return evt1AnalysisUnknown, []string{"distinct parameter bindings do not prove disjoint storage"}
	}}
}

func evt1CheckSameRegionSubjects(env *semanticEnv, subjects []evt1BoundSemanticSubject) (evt1SemanticAnalysisOutcome, []string) {
	if len(subjects) != 2 {
		return evt1AnalysisDisproven, []string{"SameRegion requires two semantic subjects"}
	}
	if subjects[0].Kind == "parameter" && subjects[1].Kind == "result" && evt1FunctionProvenanceKey(subjects[0].Function) == evt1FunctionProvenanceKey(subjects[1].Function) {
		summary := env.resultProvenance[evt1FunctionProvenanceKey(subjects[1].Function)]
		if summary.Kind == evt1ResultProvenanceUnknown {
			return evt1AnalysisUnknown, []string{evt1ResultProvenanceFact(subjects[1].Function.Name, summary)}
		}
		if len(summary.ParameterIndices) == 1 && summary.ParameterIndices[0] == subjects[0].ParameterIndex {
			return evt1AnalysisProven, []string{"result preserves source region identity"}
		}
		return evt1AnalysisDisproven, []string{"result is not derived solely from the selected source"}
	}
	return evt1AnalysisUnknown, []string{"region identity is unavailable for these semantic subjects"}
}

func evt1SemanticFactDiagnostic(name string, outcome SemanticFactCertainty) string {
	if outcome == FactUnknown {
		return "CV4641"
	}
	switch SemanticFactKind(name) {
	case FactAligned:
		return "CV4644"
	case FactDisjoint:
		return "CV4645"
	case FactContiguous:
		return "CV4646"
	case FactFixedShape, FactRuntimeShape, FactRank, FactShape:
		return "CV4647"
	case FactMutable, FactReadonly:
		return "CV4648"
	default:
		return "CV4640"
	}
}

func evt1FindRelationalRequirementOperation(conceptDecl ConceptDecl, refs []SemanticSubjectRef, span Span) (*OperationRequirement, error) {
	var matches []*OperationRequirement
	for _, requirement := range conceptDecl.Requirements {
		operation, ok := requirement.(*OperationRequirement)
		if !ok {
			continue
		}
		matched := true
		for _, ref := range refs {
			if ref.Name == "result" {
				continue
			}
			found := false
			for _, param := range operation.Params {
				found = found || param.Name == ref.Name
			}
			matched = matched && found
		}
		if matched {
			matches = append(matches, operation)
		}
	}
	if len(matches) != 1 {
		return nil, evt1Diagnostic("CV4532", "relational requirement subjects must identify exactly one required operation", span)
	}
	return matches[0], nil
}

func evt1FindEffectRequirementOperation(conceptDecl ConceptDecl, name string) *OperationRequirement {
	for _, requirement := range conceptDecl.Requirements {
		if operation, ok := requirement.(*OperationRequirement); ok && operation.Name == name {
			return operation
		}
	}
	return nil
}

func evt1ConceptOperationAllowsAllocation(conceptDecl ConceptDecl, operation string) bool {
	for _, requirement := range conceptDecl.Requirements {
		analysis, ok := requirement.(*CompilerAnalysisRequirement)
		if ok && analysis.Analysis == "Allocates" && len(analysis.SubjectArgs) == 1 && analysis.SubjectArgs[0].Name == operation {
			return true
		}
	}
	return false
}

func evt1BindRelationalRequirementSubjects(env *semanticEnv, conceptDecl ConceptDecl, concreteType Type, refs []SemanticSubjectRef, span Span) ([]evt1BoundSemanticSubject, error) {
	return evt1BindRelationalRequirementSubjectsApplication(env, conceptDecl, []Type{concreteType}, refs, span)
}

func evt1BindRelationalRequirementSubjectsApplication(env *semanticEnv, conceptDecl ConceptDecl, arguments []Type, refs []SemanticSubjectRef, span Span) ([]evt1BoundSemanticSubject, error) {
	operation, err := evt1FindRelationalRequirementOperation(conceptDecl, refs, span)
	if err != nil {
		return nil, err
	}
	bindings, ok := evt1ConceptBindings(conceptDecl, arguments)
	if !ok {
		return nil, evt1Diagnostic("CV4152", fmt.Sprintf("concept %s expects %d argument(s), got %d", conceptDecl.Name, len(evt1ConceptParameters(conceptDecl)), len(arguments)), span)
	}
	required := evt1SubstituteRequirementBindings(*operation, bindings)
	fn, err := evt1LookupRequiredOperation(env, required, span, evt1ConceptApplicationLabel(conceptDecl.Name, arguments))
	if err != nil {
		return nil, err
	}
	subjects := make([]evt1BoundSemanticSubject, 0, len(refs))
	for _, ref := range refs {
		if ref.Name == "result" {
			subjects = append(subjects, evt1BoundSemanticSubject{Kind: "result", Name: ref.Name, Function: fn, ParameterIndex: -1, Type: fn.ReturnType})
			continue
		}
		index := -1
		for i, param := range operation.Params {
			if param.Name == ref.Name {
				index = i
				break
			}
		}
		if index < 0 || index >= len(fn.Params) {
			return nil, evt1Diagnostic("CV4532", fmt.Sprintf("semantic subject %s is not a parameter of the selected operation", ref.Name), ref.Span)
		}
		subjects = append(subjects, evt1BoundSemanticSubject{Kind: "parameter", Name: ref.Name, Function: fn, ParameterIndex: index, Type: fn.Params[index].Type})
	}
	return subjects, nil
}

func evt1MIRSemanticSubjects(subjects []evt1BoundSemanticSubject) []MIRSemanticSubject {
	result := make([]MIRSemanticSubject, 0, len(subjects))
	for _, subject := range subjects {
		entry := MIRSemanticSubject{Kind: subject.Kind, Name: subject.Name, Function: subject.Function.Name, Type: subject.Type.String()}
		if subject.Kind == "parameter" {
			index := subject.ParameterIndex
			entry.ParameterIndex = &index
		}
		result = append(result, entry)
	}
	return result
}

func evt1SemanticProofID(conceptName string, arguments []Type, analysis string, subjects []MIRSemanticSubject, parameters []int) string {
	parts := []string{evt1ConceptApplicationLabel(conceptName, arguments), analysis}
	for _, subject := range subjects {
		label := subject.Function + "." + subject.Kind
		if subject.Kind == "type" {
			label = "type[" + subject.Type + "]"
		}
		if subject.ParameterIndex != nil {
			label += fmt.Sprintf("[%d]", *subject.ParameterIndex)
		}
		parts = append(parts, label)
	}
	for _, parameter := range parameters {
		parts = append(parts, fmt.Sprintf("parameter[%d]", parameter))
	}
	return strings.Join(parts, "|")
}

func evt1ResultProvenanceFact(functionName string, summary evt1ResultProvenanceSummary) string {
	if summary.Kind == evt1ResultProvenanceUnknown {
		return functionName + " result provenance is unknown"
	}
	if summary.Kind == evt1ResultProvenanceStatic {
		return functionName + " result provenance is static"
	}
	indices := make([]string, 0, len(summary.ParameterIndices))
	for _, index := range summary.ParameterIndices {
		indices = append(indices, fmt.Sprintf("parameter[%d]", index))
	}
	return functionName + " result derives_from " + strings.Join(indices, ",")
}

func evt1LookupRequiredOperation(env *semanticEnv, required OperationRequirement, span Span, prefix string) (FunctionDecl, error) {
	if _, ok := evt1RequiredOperatorToken(required.Name); ok {
		return evt1LookupBuiltinOperatorWitness(env, required, span, prefix)
	}
	if len(required.GenericParams) > 0 {
		implementation, ok := env.templates[required.Name]
		if !ok {
			return FunctionDecl{}, evt1Diagnostic("CV4153", fmt.Sprintf("%s is missing required generic operation %s", prefix, required.Name), span)
		}
		if len(implementation.Parameters) != len(required.GenericParams) || implementation.Constraint.ConceptName != "" || len(implementation.Params) != len(required.Params) {
			return FunctionDecl{}, evt1Diagnostic("CV4154", fmt.Sprintf("%s has incompatible generic operation %s", prefix, required.Name), span)
		}
		closeType := func(t Type) Type {
			for i, parameter := range implementation.Parameters {
				if parameter.Kind != "type" || required.GenericParams[i].Kind != "type" {
					return Type{}
				}
				t = evt1SubstituteType(t, parameter.Name, Type{Name: required.GenericParams[i].Name, Kind: TypeConceptParam})
			}
			return t
		}
		result := closeType(implementation.ReturnType)
		if result.Name == "" || !evt1SymbolicTypeEqual(result, required.ReturnType, "") {
			return FunctionDecl{}, evt1Diagnostic("CV4156", fmt.Sprintf("%s generic operation %s has wrong result type", prefix, required.Name), span)
		}
		for i, parameter := range implementation.Params {
			if !evt1SymbolicTypeEqual(closeType(parameter.Type), required.Params[i].Type, "") {
				return FunctionDecl{}, evt1Diagnostic("CV4155", fmt.Sprintf("%s generic operation %s has wrong parameter type", prefix, required.Name), span)
			}
		}
		return FunctionDecl{Name: required.Name, ReturnType: result, Params: required.Params}, nil
	}
	var candidates []FunctionDecl
	for _, fn := range env.functions[required.Name] {
		if fn.Visibility == "private" && evt1FunctionParamSignature(fn) == evt1FunctionParamSignature(FunctionDecl{Name: required.Name, Params: required.Params}) && evt1RequiredOperationTypeEqual(env, evt1CallableReturnType(fn), required.ReturnType) {
			return FunctionDecl{}, evt1Diagnostic("INTERFACE_PRIVATE_MEMBER_CANNOT_SATISFY", fmt.Sprintf("%s requires public capability %s, but the matching member is private", prefix, required.Name), span)
		}
		if fn.Visibility != "private" {
			candidates = append(candidates, fn)
		}
	}
	var exact []FunctionDecl
	for _, fn := range candidates {
		if len(fn.Params) != len(required.Params) {
			continue
		}
		paramsMatch := true
		qualifierMismatch := false
		for i := range fn.Params {
			if !evt1RequiredOperationTypeEqual(env, fn.Params[i].Type, required.Params[i].Type) {
				if evt1RequiredOperationTypeEqual(env, fn.Params[i].Type.valueType(), required.Params[i].Type.valueType()) {
					qualifierMismatch = true
				}
				paramsMatch = false
				break
			}
		}
		if !paramsMatch {
			if qualifierMismatch {
				return FunctionDecl{}, evt1Diagnostic("CV4155", fmt.Sprintf("%s requires %s but found %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params), evt1FunctionSignature(fn)), span)
			}
			continue
		}
		if !evt1RequiredOperationTypeEqual(env, evt1CallableReturnType(fn), required.ReturnType) {
			return FunctionDecl{}, evt1Diagnostic("CV4156", fmt.Sprintf("%s requires %s but found %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params), evt1FunctionSignature(fn)), span)
		}
		exact = append(exact, fn)
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		return FunctionDecl{}, evt1Diagnostic("CV4182", fmt.Sprintf("%s has ambiguous required operation %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params)), span)
	}
	if witness, ok := evt1ClosedTemplateRequiredWitness(env, required); ok {
		return witness, nil
	}
	if len(candidates) == 0 {
		return FunctionDecl{}, evt1Diagnostic("CV4153", fmt.Sprintf("%s is missing required operation %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params)), span)
	}
	for _, fn := range candidates {
		if len(fn.Params) == len(required.Params) {
			code := "CV4154"
			for i := range fn.Params {
				if i < len(required.Params) && evt1RequiredOperationTypeEqual(env, fn.Params[i].Type.valueType(), required.Params[i].Type.valueType()) && !evt1RequiredOperationTypeEqual(env, fn.Params[i].Type, required.Params[i].Type) {
					code = "CV4155"
					break
				}
			}
			return FunctionDecl{}, evt1Diagnostic(code, fmt.Sprintf("%s requires %s but found %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params), evt1FunctionSignature(fn)), span)
		}
	}
	return FunctionDecl{}, evt1Diagnostic("CV4153", fmt.Sprintf("%s is missing required operation %s", prefix, evt1Signature(required.ReturnType, required.Name, required.Params)), span)
}

// A closed requirement and an ordinary call infer the same template arguments.
func evt1ClosedTemplateRequiredWitness(env *semanticEnv, required OperationRequirement) (FunctionDecl, bool) {
	template, ok := env.templates[required.Name]
	if !ok || len(template.Params) != len(required.Params) {
		return FunctionDecl{}, false
	}
	parameters := template.Parameters
	if len(parameters) == 0 {
		parameters = []GenericParameter{{Name: template.TypeParam, Kind: "type"}}
	}
	actual := make([]Type, len(required.Params))
	for i, param := range required.Params {
		actual[i] = param.Type
	}
	args, ok := evt1InferClosedTemplateArguments(env, template, actual)
	if !ok {
		return FunctionDecl{}, false
	}
	if template.Constraint.ConceptName != "" {
		bindings := evt1TemplateBindings(parameters, args)
		constraintArgs := evt1SubstituteArguments(evt1ConstraintArguments(template.Constraint), bindings)
		if err := checkConceptApplicationSatisfaction(env, template.Constraint.ConceptName, constraintArgs, nil, required.Span); err != nil {
			return FunctionDecl{}, false
		}
	}
	instance, err := evt1InstantiateTemplateFunctionArgs(template, parameters, args)
	if err != nil {
		return FunctionDecl{}, false
	}
	actualReturn, err := evt1ResolveType(env, nil, instance.ReturnType)
	if err != nil {
		return FunctionDecl{}, false
	}
	expectedReturn, err := evt1ResolveType(env, nil, required.ReturnType)
	if err != nil || !evt1RequiredOperationTypeEqual(env, actualReturn, expectedReturn) {
		return FunctionDecl{}, false
	}
	for i := range instance.Params {
		actual, actualErr := evt1ResolveType(env, nil, instance.Params[i].Type)
		expected, expectedErr := evt1ResolveType(env, nil, required.Params[i].Type)
		if actualErr != nil || expectedErr != nil || !evt1RequiredOperationTypeEqual(env, actual, expected) {
			return FunctionDecl{}, false
		}
	}
	return instance, true
}

func evt1RequiredOperationTypeEqual(env *semanticEnv, left Type, right Type) bool {
	return evt1SemanticTypeEqual(env, left, right)
}

func evt1TypeWithoutImportMarkers(t Type) Type {
	t.Imported = false
	if t.PointerTo != nil {
		base := evt1TypeWithoutImportMarkers(*t.PointerTo)
		t.PointerTo = &base
	}
	if t.ArrayElem != nil {
		element := evt1TypeWithoutImportMarkers(*t.ArrayElem)
		t.ArrayElem = &element
	}
	for i := range t.TypeArgs {
		t.TypeArgs[i] = evt1TypeWithoutImportMarkers(t.TypeArgs[i])
	}
	for i := range t.CallableParams {
		t.CallableParams[i] = evt1TypeWithoutImportMarkers(t.CallableParams[i])
	}
	if t.CallableResult != nil {
		result := evt1TypeWithoutImportMarkers(*t.CallableResult)
		t.CallableResult = &result
	}
	return t
}

func evt1SubstituteRequirement(req OperationRequirement, typeParam string, concreteType Type) OperationRequirement {
	out := req
	out.ReturnType = evt1SubstituteType(req.ReturnType, typeParam, concreteType)
	out.Params = make([]Param, 0, len(req.Params))
	for _, param := range req.Params {
		out.Params = append(out.Params, Param{
			Type: evt1SubstituteType(param.Type, typeParam, concreteType),
			Name: param.Name,
			Span: param.Span,
		})
	}
	return out
}

func evt1Signature(retType Type, name string, params []Param) string {
	var parts []string
	for _, param := range params {
		parts = append(parts, param.Type.String())
	}
	return fmt.Sprintf("%s %s(%s)", retType.String(), name, strings.Join(parts, ", "))
}

func evt1FunctionSignature(fn FunctionDecl) string {
	return evt1Signature(evt1CallableReturnType(fn), fn.Name, fn.Params)
}

func evt1CallableReturnType(fn FunctionDecl) Type {
	if fn.Async {
		return evt1AsyncType(fn.ReturnType, fn.Name, fn.Span)
	}
	return fn.ReturnType
}

func evt1FunctionParamSignature(fn FunctionDecl) string {
	var parts []string
	for _, param := range fn.Params {
		parts = append(parts, param.Type.String())
	}
	return fmt.Sprintf("%s(%s)", fn.Name, strings.Join(parts, ", "))
}

func exprLabel(expr Expr) string {
	switch e := expr.(type) {
	case *NameExpr:
		return e.Name
	case *FieldExpr:
		return exprLabel(e.Receiver) + "." + e.Field
	case *IndexExpr:
		return exprLabel(e.Base) + "[index]"
	case *ArrayLiteralExpr:
		return "array_literal"
	default:
		return "expression"
	}
}

func evt1CanonicalType(env *semanticEnv, t Type) Type {
	if t.PointerTo != nil {
		base := evt1CanonicalType(env, *t.PointerTo)
		t.PointerTo = &base
		return t
	}
	if t.ArrayElem != nil {
		elem := evt1CanonicalType(env, *t.ArrayElem)
		t.ArrayElem = &elem
		if t.StorageKind == StorageNDArray {
			t.Kind = TypeNDArray
		} else {
			t.Kind = TypeArray
		}
		return t
	}
	for i := range t.TypeArgs {
		t.TypeArgs[i] = evt1CanonicalType(env, t.TypeArgs[i])
	}
	if env != nil && len(t.TypeArgs) > 0 && !evt1TypeContainsConceptParameter(t) {
		if _, generic := env.genericTypes[t.Name]; generic {
			if resolved, err := evt1ResolveType(env, nil, t); err == nil {
				return resolved
			}
		}
	}
	if evt1IsSpanType(t) {
		t.Kind = TypeSpan
		return t
	}
	if t.Kind == TypeConceptParam || len(t.TypeArgs) > 0 || t.Application != nil {
		return t
	}
	if env == nil {
		return t
	}
	if _, ok := env.profile.builtinType(t.Name, t.Span); ok {
		t.Kind = TypeBuiltin
		return t
	}
	if _, ok := env.handles[t.Name]; ok {
		t.Kind = TypeHandle
		return t
	}
	if _, ok := env.enums[t.Name]; ok {
		t.Kind = TypeEnum
		return t
	}
	if decl, ok := env.structs[t.Name]; ok {
		t.Kind = TypeStruct
		t.Application = decl.Application
		return t
	}
	if _, ok := env.layouts[t.Name]; ok {
		t.Kind = TypeLayout
		return t
	}
	if _, ok := env.streams[t.Name]; ok {
		t.Kind = TypeStream
		return t
	}
	return t
}

func evt1CanInitializeStoredType(env *semanticEnv, expected Type, actual Type) bool {
	return evt1SemanticTypeEqual(env, expected.valueType(), actual.valueType())
}

func evt1SemanticTypeEqual(env *semanticEnv, left Type, right Type) bool {
	left = evt1TypeWithoutImportMarkers(evt1CanonicalType(env, left))
	right = evt1TypeWithoutImportMarkers(evt1CanonicalType(env, right))
	if evt1TypeHasGenericApplication(left) || evt1TypeHasGenericApplication(right) {
		return left.Equal(right)
	}
	return left.Equal(right) || left.String() == right.String()
}

func evt1TypeDependsOnParam(t Type, typeParam string) bool {
	if typeParam == "" {
		return false
	}
	if strings.Contains(typeParam, "|") {
		for _, parameter := range strings.Split(typeParam, "|") {
			if evt1TypeDependsOnParam(t, parameter) {
				return true
			}
		}
		return false
	}
	if (t.Kind == TypeConceptParam || t.Kind == TypeTemplateValue) && t.Name == typeParam {
		return true
	}
	if t.PointerTo != nil && evt1TypeDependsOnParam(*t.PointerTo, typeParam) {
		return true
	}
	if t.ArrayElem != nil && evt1TypeDependsOnParam(*t.ArrayElem, typeParam) {
		return true
	}
	depends := false
	inspect := func(expr Expr) {
		evt1WalkTypedExpr(expr, func(e Expr) {
			if name, ok := e.(*NameExpr); ok && name.Name == typeParam {
				depends = true
			}
			if call, ok := e.(*TemplateCallExpr); ok {
				if evt1TypeDependsOnParam(call.TypeArg, typeParam) {
					depends = true
				}
				for _, arg := range call.TypeArgs {
					if evt1TypeDependsOnParam(arg, typeParam) {
						depends = true
					}
				}
			}
		})
	}
	inspect(t.ArrayLengthExpr)
	for _, dimension := range t.Shape {
		for _, dependency := range dimension.Dependencies {
			if evt1TypeDependsOnParam(dependency, typeParam) {
				return true
			}
		}
		inspect(dimension.Expr)
	}
	if depends {
		return true
	}
	for _, arg := range t.TypeArgs {
		if evt1TypeDependsOnParam(arg, typeParam) {
			return true
		}
	}
	return false
}

func evt1TypesCompatible(env *semanticEnv, expected Type, actual Type, typeParam string) bool {
	expected = evt1CanonicalType(env, expected.valueType())
	actual = evt1CanonicalType(env, actual.valueType())
	if !evt1TypeDependsOnParam(expected, typeParam) && !evt1TypeDependsOnParam(actual, typeParam) {
		return expected.Equal(actual) || expected.String() == actual.String()
	}
	return evt1SymbolicTypeEqual(expected, actual, typeParam)
}

func evt1SymbolicTypeEqual(a Type, b Type, typeParam string) bool {
	if a.Kind == TypeConceptParam || b.Kind == TypeConceptParam {
		return a.Kind == b.Kind && a.Name == b.Name
	}
	if (a.PointerTo == nil) != (b.PointerTo == nil) {
		return false
	}
	if a.PointerTo != nil {
		return a.Const == b.Const && evt1SymbolicTypeEqual(*a.PointerTo, *b.PointerTo, typeParam)
	}
	if (a.ArrayElem == nil) != (b.ArrayElem == nil) {
		return false
	}
	if a.ArrayElem != nil {
		return a.ArrayLength == b.ArrayLength && a.StorageKind == b.StorageKind && slices.EqualFunc(a.Shape, b.Shape, func(left, right StorageDimension) bool {
			return left.Extent == right.Extent && left.Runtime == right.Runtime && slices.EqualFunc(left.Dependencies, right.Dependencies, func(a, b Type) bool { return a.Equal(b) }) && left.Expression == right.Expression
		}) && evt1SymbolicTypeEqual(*a.ArrayElem, *b.ArrayElem, typeParam)
	}
	if a.Name != b.Name || a.Kind != b.Kind || a.Ownership != b.Ownership || a.Const != b.Const || a.Imported != b.Imported || a.Unsafe != b.Unsafe || len(a.TypeArgs) != len(b.TypeArgs) || (a.Quantity == nil) != (b.Quantity == nil) {
		return false
	}
	if a.Quantity != nil && !a.Quantity.Equal(*b.Quantity) {
		return false
	}
	for i := range a.TypeArgs {
		if !evt1SymbolicTypeEqual(a.TypeArgs[i], b.TypeArgs[i], typeParam) {
			return false
		}
	}
	return true
}

func buildTemplateInfo(env *semanticEnv, templateDecl TemplateDecl) (*evt1TemplateInfo, error) {
	info := &evt1TemplateInfo{
		Decl:         templateDecl,
		CallBindings: map[string]evt1TemplateCallBinding{},
	}
	seenConcepts := map[string]bool{}
	seenRequirements := map[string]bool{}
	var walk func(conceptName string, arguments []Type, path []string) error
	walk = func(conceptName string, arguments []Type, path []string) error {
		application := evt1ConceptApplicationLabel(conceptName, arguments)
		if !seenConcepts[application] {
			info.Closure = append(info.Closure, evt1TemplateClosureEntry{
				Concept:   application,
				Name:      conceptName,
				Arguments: append([]Type{}, arguments...),
				Path:      append([]string{}, path...),
			})
			seenConcepts[application] = true
		}
		conceptDecl := env.concepts[conceptName]
		bindings, ok := evt1ConceptBindings(conceptDecl, arguments)
		if !ok {
			return evt1Diagnostic("CV4171", fmt.Sprintf("concept %s expects %d argument(s), got %d", conceptName, len(evt1ConceptParameters(conceptDecl)), len(arguments)), templateDecl.Constraint.Span)
		}
		for _, rawReq := range conceptDecl.Requirements {
			switch req := rawReq.(type) {
			case *PrerequisiteRequirement:
				nestedArguments := evt1SubstituteArguments(evt1RequirementArguments(req), bindings)
				nextApplication := evt1ConceptApplicationLabel(req.ConceptName, nestedArguments)
				nextPath := append(append([]string{}, path...), nextApplication)
				if err := walk(req.ConceptName, nestedArguments, nextPath); err != nil {
					return err
				}
			case *OperationRequirement:
				substituted := evt1SubstituteRequirementBindings(*req, bindings)
				key := evt1RequirementKey(substituted)
				if seenRequirements[key] {
					continue
				}
				seenRequirements[key] = true
				info.Requirements = append(info.Requirements, evt1TemplateRequirement{
					ID:          fmt.Sprintf("%s.req.%02d", templateDecl.Name, len(info.Requirements)+1),
					Path:        append([]string{}, path...),
					Concept:     conceptName,
					Operation:   substituted,
					MayAllocate: evt1ConceptOperationAllowsAllocation(conceptDecl, req.Name),
				})
			}
		}
		return nil
	}
	if templateDecl.Constraint.ConceptName != "" {
		arguments := evt1ConstraintArguments(templateDecl.Constraint)
		rootApplication := evt1ConceptApplicationLabel(templateDecl.Constraint.ConceptName, arguments)
		rootPath := []string{rootApplication}
		if err := walk(templateDecl.Constraint.ConceptName, arguments, rootPath); err != nil {
			return nil, err
		}
	}
	return info, nil
}

func evt1RequirementKey(req OperationRequirement) string {
	return evt1Signature(req.ReturnType, req.Name, req.Params)
}

func evt1SpanKey(span Span) string {
	return fmt.Sprintf("%d:%d", span.Line, span.Column)
}

// An open template can call another template when its explicit arguments close
// from the caller's parameters. The ordinary instantiator checks the complete
// concrete body after outer substitution; this pass checks the open signature.
func evt1ValidateOpenNestedTemplateCall(env *semanticEnv, scope *evt1Scope, call *TemplateCallExpr, caller *evt1TemplateInfo) (Type, error) {
	for _, requirement := range caller.Requirements {
		req := requirement.Operation
		if req.Name != call.Callee || len(req.GenericParams) == 0 {
			continue
		}
		args := evt1TemplateCallArgs(call)
		if len(args) != len(req.GenericParams) {
			return Type{}, evt1Diagnostic("CV4179", fmt.Sprintf("required generic operation %s expects %d arguments but got %d", call.Callee, len(req.GenericParams), len(args)), call.Span)
		}
		if len(call.Args) != len(req.Params) {
			return Type{}, evt1Diagnostic("CV4106", fmt.Sprintf("required generic operation %s expects %d operands but got %d", call.Callee, len(req.Params), len(call.Args)), call.Span)
		}
		bindings := evt1TemplateBindings(req.GenericParams, args)
		for i, arg := range call.Args {
			actual, err := validateExpr(env, scope, arg, caller, evt1ValidationIsComptime(scope))
			if err != nil {
				return Type{}, err
			}
			expected := evt1SubstituteBindings(req.Params[i].Type, bindings)
			if err := validateCallArgument(env, scope, expected, arg, actual, caller); err != nil {
				return Type{}, err
			}
		}
		return evt1SubstituteBindings(req.ReturnType, bindings), nil
	}
	callee, ok := env.templates[call.Callee]
	if !ok {
		return Type{}, evt1Diagnostic("CV4178", fmt.Sprintf("unknown template %s", call.Callee), call.Span)
	}
	if callee.Comptime && !caller.Decl.Comptime {
		return Type{}, evt1Diagnostic("COMPTIME_TEMPLATE_RUNTIME", "comptime template must be evaluated in a comptime context", call.Span)
	}
	params := callee.Parameters
	if len(params) == 0 {
		params = []GenericParameter{{Name: callee.TypeParam, Kind: "type"}}
	}
	args := evt1TemplateCallArgs(call)
	if len(args) != len(params) {
		return Type{}, evt1Diagnostic("CV4179", fmt.Sprintf("template %s expects %d arguments but got %d", call.Callee, len(params), len(args)), call.Span)
	}
	if callee.Constraint.ConceptName != "" {
		inner := evt1SubstituteArguments(evt1ConstraintArguments(callee.Constraint), evt1TemplateBindings(params, args))
		guaranteed := false
		for _, entry := range caller.Closure {
			if entry.Name != callee.Constraint.ConceptName || len(entry.Arguments) != len(inner) {
				continue
			}
			match := true
			for i := range inner {
				if !evt1SymbolicTypeEqual(inner[i], entry.Arguments[i], caller.Decl.TypeParam) {
					match = false
					break
				}
			}
			if match {
				guaranteed = true
				break
			}
		}
		if !guaranteed {
			return Type{}, evt1Diagnostic("CV4176", fmt.Sprintf("nested template %s requires %s, which is not guaranteed by the caller", call.Callee, callee.Constraint.ConceptName), call.Span)
		}
	}
	closeType := func(t Type) Type {
		return evt1SubstituteBindings(t, evt1TemplateBindings(params, args))
	}
	if len(call.Args) != len(callee.Params) {
		return Type{}, evt1Diagnostic("CV4106", fmt.Sprintf("wrong call payload count for %s: expected %d but got %d", call.Callee, len(callee.Params), len(call.Args)), call.Span)
	}
	for i, arg := range call.Args {
		actual, err := validateExpr(env, scope, arg, caller, evt1ValidationIsComptime(scope))
		if err != nil {
			return Type{}, err
		}
		if err := validateCallArgument(env, scope, closeType(callee.Params[i].Type), arg, actual, caller); err != nil {
			return Type{}, err
		}
	}
	return closeType(callee.ReturnType), nil
}

func validateTemplateCallExpr(env *semanticEnv, scope *evt1Scope, call *CallExpr, templateInfo *evt1TemplateInfo) (Type, error) {
	argTypes := make([]Type, len(call.Args))
	dependent := false
	for i, arg := range call.Args {
		if evt1NeedsCarrierContext(arg) {
			continue
		}
		argType, err := validateExpr(env, scope, arg, templateInfo, evt1ValidationIsComptime(scope))
		if err != nil {
			return Type{}, err
		}
		if evt1TypeDependsOnAnyParameter(argType, templateInfo.Decl.Parameters) {
			dependent = true
		}
		argTypes[i] = argType
	}
	if err := evt1ContextualizeCarrierArguments(env, scope, call.Callee, call.Args, argTypes, templateInfo, evt1ValidationIsComptime(scope)); err != nil {
		return Type{}, err
	}
	for _, argType := range argTypes {
		dependent = dependent || evt1TypeDependsOnAnyParameter(argType, templateInfo.Decl.Parameters)
	}
	// A descriptive predicate does not erase ordinary named operations from a
	// template's lexical environment. Only operations on an otherwise unknown
	// dependent type need to be supplied by an operation requirement.
	_, knownTemplate := env.templates[call.Callee]
	for _, requirement := range templateInfo.Requirements {
		if requirement.Operation.Name == call.Callee {
			// The operation supplied by a constraint takes precedence over a
			// same-named generic wrapper in the surrounding module.
			knownTemplate = false
			break
		}
	}
	if !dependent || templateInfo.Decl.Constraint.ConceptName == "" || knownTemplate {
		fn, err := evt1ResolveOrdinaryCall(env, scope, call.Callee, call.Args, argTypes, templateInfo, call.Span)
		if err != nil {
			if calleeDecl, exists := env.templates[call.Callee]; exists {
				// A template may call another template. The call is typed here
				// by inferring the callee's parameters from the (possibly
				// dependent) argument types; each concrete instantiation of
				// the caller re-validates the body and instantiates the callee
				// with closed types.
				if result, ok := evt1DependentTemplateCallResult(env, calleeDecl, argTypes); ok {
					return result, nil
				}
				return Type{}, evt1Diagnostic("CV4174", fmt.Sprintf("cannot infer the template arguments of %s from this call", call.Callee), call.Span)
			}
			return Type{}, err
		}
		for i, arg := range call.Args {
			if err := validateCallArgument(env, scope, fn.Params[i].Type, arg, argTypes[i], templateInfo); err != nil {
				return Type{}, err
			}
		}
		call.resolvedSignature = evt1FunctionParamSignature(fn)
		return evt1CanonicalType(env, fn.ReturnType), nil
	}
	var matches []evt1TemplateRequirement
	var mismatch error
	for _, req := range templateInfo.Requirements {
		if req.Operation.Name != call.Callee || len(req.Operation.Params) != len(call.Args) {
			continue
		}
		ok := true
		for i, arg := range call.Args {
			if err := validateCallArgument(env, scope, req.Operation.Params[i].Type, arg, argTypes[i], templateInfo); err != nil {
				mismatch = err
				ok = false
				break
			}
		}
		if ok {
			matches = append(matches, req)
		}
	}
	if len(matches) == 0 {
		var available []string
		for _, requirement := range templateInfo.Requirements {
			available = append(available, evt1Signature(requirement.Operation.ReturnType, requirement.Operation.Name, requirement.Operation.Params))
		}
		detail := ""
		if mismatch != nil {
			detail = "; mismatch: " + mismatch.Error()
		}
		return Type{}, evt1Diagnostic("CV4176", fmt.Sprintf("template body call %s is not guaranteed by constraint %s (available: %s; arguments: %v%s)", call.Callee, templateInfo.Decl.Constraint.ConceptName, strings.Join(available, "; "), argTypes, detail), call.Span)
	}
	if len(matches) > 1 {
		return Type{}, evt1Diagnostic("CV4177", fmt.Sprintf("template body call %s is ambiguously guaranteed by constraint %s", call.Callee, templateInfo.Decl.Constraint.ConceptName), call.Span)
	}
	templateInfo.CallBindings[evt1SpanKey(call.Span)] = evt1TemplateCallBinding{
		CallSpan:    call.Span,
		Requirement: matches[0],
	}
	return evt1CanonicalType(env, matches[0].Operation.ReturnType), nil
}

func instantiateTemplate(env *semanticEnv, templateName string, concreteType Type, span Span) (*evt1TemplateInstance, error) {
	return instantiateTemplateArgs(env, templateName, []Type{concreteType}, span)
}

func evt1TemplateCallArgs(call *TemplateCallExpr) []Type {
	if len(call.TypeArgs) > 0 {
		return call.TypeArgs
	}
	return []Type{call.TypeArg}
}

func instantiateTemplateArgs(env *semanticEnv, templateName string, concreteArgs []Type, span Span) (*evt1TemplateInstance, error) {
	templateDecl, ok := env.templates[templateName]
	if !ok {
		return nil, evt1Diagnostic("CV4178", fmt.Sprintf("unknown template %s", templateName), span)
	}
	parameters := templateDecl.Parameters
	if len(parameters) == 0 {
		parameters = []GenericParameter{{Name: templateDecl.TypeParam, Kind: "type", Span: templateDecl.TypeParamSpan}}
	}
	if len(parameters) != len(concreteArgs) {
		return nil, evt1Diagnostic("CV4179", fmt.Sprintf("template %s expects %d arguments but got %d", templateName, len(parameters), len(concreteArgs)), span)
	}
	for i, parameter := range parameters {
		if parameter.Kind == "type" {
			resolved, err := evt1ResolveType(env, nil, concreteArgs[i])
			if err != nil {
				return nil, err
			}
			concreteArgs[i] = resolved
			if err := validateTemplateTypeArgument(env, concreteArgs[i], span); err != nil {
				return nil, err
			}
		} else {
			resolved, err := evt1ResolveGenericValueArgument(env, concreteArgs[i], parameter.ValueType)
			if err != nil {
				return nil, err
			}
			concreteArgs[i] = resolved
		}
		concreteArgs[i] = evt1CanonicalType(env, concreteArgs[i])
	}
	concreteType := concreteArgs[0]
	var identities []string
	for _, arg := range concreteArgs {
		identities = append(identities, evt1TypeIdentity(arg))
	}
	typeIdentity := strings.Join(identities, "__")
	key := templateName + "|" + typeIdentity
	if instance, ok := env.templateInstances[key]; ok {
		return instance, nil
	}
	if env.templateInstantiating[key] || env.templateDepth >= 128 {
		if templateDecl.Comptime && env.templateInstantiating[key] {
			return nil, evt1Diagnostic("CV4217", "recursive comptime template requires bounded(N)", span)
		}
		return nil, evt1Diagnostic("GENERIC_INSTANTIATION_RECURSIVE", fmt.Sprintf("recursive or excessive generic instantiation of %s", templateName), span)
	}
	env.templateInstantiating[key] = true
	env.templateDepth++
	defer func() {
		delete(env.templateInstantiating, key)
		env.templateDepth--
	}()
	if templateDecl.Constraint.ConceptName != "" {
		templateBindings := evt1TemplateBindings(parameters, concreteArgs)
		constraintArguments := evt1SubstituteArguments(evt1ConstraintArguments(templateDecl.Constraint), templateBindings)
		if err := checkConceptApplicationSatisfaction(env, templateDecl.Constraint.ConceptName, constraintArguments, nil, span); err != nil {
			return nil, err
		}
	}
	info := env.templateInfos[templateName]
	if info == nil {
		// Exact callable type inference runs before template requirements are
		// prepared. Unsupported early queries must diagnose, never dereference
		// an absent requirement environment or manufacture an empty one.
		return nil, evt1Diagnostic("CALLABLE_TYPE_QUERY_INVALID", "template instantiation is unavailable during early exact callable type inference", span)
	}
	templateBindings := evt1TemplateBindings(parameters, concreteArgs)
	var bindings []evt1InstanceRequirementBinding
	for _, req := range info.Requirements {
		concreteReq := evt1SubstituteRequirementBindings(req.Operation, templateBindings)
		if len(concreteReq.GenericParams) > 0 {
			// A generic required operation is checked structurally against its
			// template witness by concept satisfaction. Its concrete callable is
			// selected when an operation-local invocation closes.
			continue
		}
		if err := evt1RequireClosedType(concreteReq.ReturnType, templateName+" required operation "+concreteReq.Name+" result", span); err != nil {
			return nil, err
		}
		for _, parameter := range concreteReq.Params {
			if err := evt1RequireClosedType(parameter.Type, templateName+" required operation "+concreteReq.Name+" parameter "+parameter.Name, span); err != nil {
				return nil, err
			}
		}
		fn, err := evt1LookupRequiredOperation(env, concreteReq, span, templateName+"<"+strings.Join(identities, ", ")+">")
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, evt1InstanceRequirementBinding{
			Requirement: req,
			Function:    fn,
		})
	}
	instFn, err := evt1InstantiateTemplateFunctionArgs(templateDecl, parameters, concreteArgs)
	if err != nil {
		return nil, err
	}
	if err := validateFunctionSignature(env, instFn); err != nil {
		return nil, err
	}
	resolvedReturn, err := evt1ResolveType(env, nil, instFn.ReturnType)
	if err != nil {
		return nil, err
	}
	instFn.ReturnType = resolvedReturn
	scope := evt1ModuleScope(env)
	scope.returnType = instFn.ReturnType
	scope.inAsync = instFn.Async
	scope.functionName = templateName
	scope.callableContext = templateName + "<" + strings.Join(identities, ", ") + ">"
	for paramIndex, param := range instFn.Params {
		resolvedParam, err := evt1ResolveType(env, scope, param.Type)
		if err != nil {
			return nil, err
		}
		instFn.Params[paramIndex].Type = resolvedParam
		parameterProvenance := evt1InitialParameterProvenance(env, resolvedParam, paramIndex, scope.depth)
		scope.declare(param.Name, evt1ValueBinding{
			t:          evt1CanonicalType(env, resolvedParam),
			mutable:    !param.Type.Const,
			state:      evt1StorageInitialized,
			provenance: parameterProvenance,
			spanFacts:  evt1ParameterSpanFacts(env, param.Name, resolvedParam, parameterProvenance),
			valueFacts: evt1ParameterSemanticValueFacts(env, param.Name, resolvedParam, parameterProvenance),
		})
	}
	if err := evt1RequireClosedType(instFn.ReturnType, templateName+" result", span); err != nil {
		return nil, err
	}
	for _, parameter := range instFn.Params {
		if err := evt1RequireClosedType(parameter.Type, templateName+" parameter "+parameter.Name, span); err != nil {
			return nil, err
		}
	}
	if instFn.Comptime {
		if !evt1IsComptimeType(env, instFn.ReturnType) {
			return nil, evt1Diagnostic("CV4216", "closed comptime template return type is not supported", span)
		}
		for _, param := range instFn.Params {
			if !evt1IsComptimeType(env, param.Type) {
				return nil, evt1Diagnostic("CV4216", "closed comptime template parameter type is not supported", span)
			}
		}
	}
	// Only explicitly bounded comptime cycles can refer to a provisional
	// closed signature. It is rolled back if validation fails.
	if instFn.Comptime && instFn.RecursionBound > 0 {
		env.templateInstances[key] = &evt1TemplateInstance{Key: key, TemplateName: templateName, Function: instFn}
		defer func() {
			if instance := env.templateInstances[key]; instance != nil && instance.GeneratedSymbol == "" {
				delete(env.templateInstances, key)
			}
		}()
	}
	if err := validateBlock(env, scope, instFn.ReturnType, *instFn.Body, nil, instFn.Comptime); err != nil {
		return nil, err
	}
	if err := evt1ValidateAsyncShape(instFn); err != nil {
		return nil, err
	}
	if err := evt1ValidateAsyncPersistence(env, instFn); err != nil {
		return nil, err
	}
	concreteClosure := make([]evt1TemplateClosureEntry, len(info.Closure))
	for i, entry := range info.Closure {
		arguments := evt1SubstituteArguments(entry.Arguments, templateBindings)
		for _, argument := range arguments {
			if err := evt1RequireClosedType(argument, templateName+" concept requirement "+entry.Name, span); err != nil {
				return nil, err
			}
		}
		concreteClosure[i] = evt1TemplateClosureEntry{Concept: evt1ConceptApplicationLabel(entry.Name, arguments), Name: entry.Name, Arguments: arguments, Path: evt1SubstituteRequirementPath(entry.Path, templateBindings)}
	}
	instance := &evt1TemplateInstance{
		Key:                 key,
		TemplateName:        templateName,
		ConcreteType:        concreteType,
		ConcreteArgs:        append([]Type{}, concreteArgs...),
		TypeIdentity:        typeIdentity,
		GeneratedSymbol:     "concept_template_" + evt1CName(templateName)[len("concept_"):] + "__" + typeIdentity,
		ConstraintConcept:   templateDecl.Constraint.ConceptName,
		Closure:             concreteClosure,
		RequirementBindings: bindings,
		Function:            instFn,
		SourceSpan:          templateDecl.Span,
	}
	env.templateInstances[key] = instance
	return instance, nil
}

func validateTemplateTypeArgument(env *semanticEnv, concreteType Type, span Span) error {
	if concreteType.Kind == TypeConceptParam || evt1TypeContainsConceptParameter(concreteType) {
		return evt1Diagnostic("CV4179", "template calls require closed concrete type arguments", span)
	}
	return validateKnownType(env, concreteType, span, "", false)
}

func evt1TypeIdentity(t Type) string {
	if t.Application != nil {
		return evt1GenericCName(t.Application)[len("concept_"):]
	}
	if t.Quantity != nil {
		d := t.Quantity.normalized()
		parts := make([]string, len(d.Exponents))
		for i, exponent := range d.Exponents {
			if exponent < 0 {
				parts[i] = fmt.Sprintf("neg%d", -exponent)
			} else {
				parts[i] = fmt.Sprintf("%d", exponent)
			}
		}
		return evt1CName(t.Name)[len("concept_"):] + "_quantity_" + strings.Join(parts, "_") + fmt.Sprintf("_scale_%d_%d", d.ScaleNumerator, d.ScaleDenominator)
	}
	if evt1IsTensorType(t) && len(t.TypeArgs) == 1 {
		return fmt.Sprintf("tensor_%s_%d", evt1TypeIdentity(t.TypeArgs[0]), t.TensorRank)
	}
	if t.PointerTo != nil {
		return "ptr_" + evt1TypeIdentity(*t.PointerTo)
	}
	if t.ArrayElem != nil {
		shape := make([]string, 0, len(t.Shape))
		for _, dimension := range t.Shape {
			if dimension.Runtime {
				shape = append(shape, "runtime")
			} else {
				shape = append(shape, fmt.Sprintf("%d", dimension.Extent))
			}
		}
		kind := t.StorageKind
		if kind == "" {
			kind = StorageArray
		}
		return string(kind) + "_" + strings.Join(shape, "_x_") + "_" + evt1TypeIdentity(*t.ArrayElem)
	}
	if len(t.TypeArgs) > 0 {
		var parts []string
		for _, arg := range t.TypeArgs {
			parts = append(parts, evt1TypeIdentity(arg))
		}
		return evt1CName(t.Name)[len("concept_"):] + "_" + strings.Join(parts, "_")
	}
	identity := evt1CName(t.Name)[len("concept_"):]
	// A declared type such as Double must not share its identity with the
	// builtin double: identities name composite C types (Result<Double, E>
	// versus Result<double, E>).
	if identity != t.Name {
		if _, builtin := evt1BuiltinDefinition(identity); builtin {
			return "type_" + identity
		}
	}
	return identity
}

func evt1TemplateInstanceSymbol(templateName string, concreteType Type) string {
	return "concept_template_" + evt1CName(templateName)[len("concept_"):] + "__" + evt1TypeIdentity(concreteType)
}

func evt1InstantiateTemplateFunction(templateDecl TemplateDecl, concreteType Type) (FunctionDecl, error) {
	parameters := templateDecl.Parameters
	if len(parameters) == 0 {
		parameters = []GenericParameter{{Name: templateDecl.TypeParam, Kind: "type"}}
	}
	return evt1InstantiateTemplateFunctionArgs(templateDecl, parameters, []Type{concreteType})
}

func evt1InstantiateTemplateFunctionArgs(templateDecl TemplateDecl, parameters []GenericParameter, concreteArgs []Type) (FunctionDecl, error) {
	bindings := evt1TemplateBindings(parameters, concreteArgs)
	body, err := evt1SubstituteBlockBindings(*templateDecl.Body, bindings)
	if err != nil {
		return FunctionDecl{}, err
	}
	returnType := evt1SubstituteBindings(templateDecl.ReturnType, bindings)
	fn := FunctionDecl{
		Comptime:       templateDecl.Comptime,
		RecursionBound: templateDecl.RecursionBound,
		Async:          templateDecl.Async,
		Name:           templateDecl.Name,
		ReturnType:     returnType,
		Span:           templateDecl.Span,
		Body:           &body,
	}
	for _, param := range templateDecl.Params {
		paramType := evt1SubstituteBindings(param.Type, bindings)
		fn.Params = append(fn.Params, Param{
			Type: paramType,
			Name: param.Name,
			Span: param.Span,
		})
	}
	return fn, nil
}

func evt1SubstituteBlock(block Block, typeParam string, concreteType Type) (Block, error) {
	return evt1SubstituteBlockBindings(block, map[string]Type{typeParam: concreteType})
}

func evt1SubstituteBlockBindings(block Block, bindings map[string]Type) (Block, error) {
	out := Block{Span: block.Span}
	for _, stmt := range block.Statements {
		sub, err := evt1SubstituteStatementBindings(stmt, bindings)
		if err != nil {
			return Block{}, err
		}
		out.Statements = append(out.Statements, sub)
	}
	return out, nil
}

func evt1SubstituteStatement(stmt Statement, typeParam string, concreteType Type) (Statement, error) {
	return evt1SubstituteStatementBindings(stmt, map[string]Type{typeParam: concreteType})
}

func evt1SubstituteStatementBindings(stmt Statement, bindings map[string]Type) (Statement, error) {
	switch s := stmt.(type) {
	case *VarDecl:
		var value Expr
		if s.Value != nil {
			var err error
			value, err = evt1SubstituteExprBindings(s.Value, bindings)
			if err != nil {
				return nil, err
			}
		}
		out := *s
		out.Type, out.Value = evt1SubstituteBindings(s.Type, bindings), value
		if literal, ok := s.Value.(*CallableExpr); ok && s.Type.Kind == TypeCallable && s.Type.CallableID == literal.Identity {
			// The open body's inferred literal type belongs to that open
			// environment. Rebind it in the closed lexical function identity.
			out.Type = Type{Name: "auto", Kind: TypeInferred, Span: s.Type.Span}
		}
		return &out, nil
	case *InstanceDecl:
		return &InstanceDecl{AutomataName: s.AutomataName, Name: s.Name, Span: s.Span}, nil
	case *AssignStmt:
		target, err := evt1SubstituteExprBindings(s.Target, bindings)
		if err != nil {
			return nil, err
		}
		value, err := evt1SubstituteExprBindings(s.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &AssignStmt{Target: target, Value: value, CompoundOp: s.CompoundOp, Span: s.Span}, nil
	case *ReturnStmt:
		if s.Value == nil {
			return &ReturnStmt{Span: s.Span}, nil
		}
		value, err := evt1SubstituteExprBindings(s.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &ReturnStmt{Value: value, Span: s.Span}, nil
	case *ExprStmt:
		value, err := evt1SubstituteExprBindings(s.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &ExprStmt{Value: value, Discard: s.Discard, Span: s.Span}, nil
	case *AssertStmt:
		condition, err := evt1SubstituteExprBindings(s.Condition, bindings)
		if err != nil {
			return nil, err
		}
		var reason Expr
		if s.Reason != nil {
			if reason, err = evt1SubstituteExprBindings(s.Reason, bindings); err != nil {
				return nil, err
			}
		}
		return &AssertStmt{Condition: condition, Reason: reason, Span: s.Span}, nil
	case *StaticAssertStmt:
		condition, err := evt1SubstituteExprBindings(s.Condition, bindings)
		if err != nil {
			return nil, err
		}
		var message Expr
		if s.Message != nil {
			if message, err = evt1SubstituteExprBindings(s.Message, bindings); err != nil {
				return nil, err
			}
		}
		return &StaticAssertStmt{Condition: condition, Message: message, Span: s.Span}, nil
	case *TryStmt:
		body, err := evt1SubstituteBlockBindings(s.Body, bindings)
		if err != nil {
			return nil, err
		}
		out := &TryStmt{Body: body, Span: s.Span}
		for _, arm := range s.Except {
			armBody, err := evt1SubstituteBlockBindings(arm.Body, bindings)
			if err != nil {
				return nil, err
			}
			out.Except = append(out.Except, ExceptArm{ErrorType: evt1SubstituteBindings(arm.ErrorType, bindings), Binding: arm.Binding, Body: armBody, Span: arm.Span})
		}
		return out, nil
	case *MatchStmt:
		subject, err := evt1SubstituteExprBindings(s.Subject, bindings)
		if err != nil {
			return nil, err
		}
		out := &MatchStmt{Subject: subject, Span: s.Span}
		for _, arm := range s.Arms {
			block, err := evt1SubstituteBlockBindings(arm.Block, bindings)
			if err != nil {
				return nil, err
			}
			out.Arms = append(out.Arms, StatementArm{Pattern: arm.Pattern, Block: block, Span: arm.Span})
		}
		return out, nil
	case *Block:
		block, err := evt1SubstituteBlockBindings(*s, bindings)
		if err != nil {
			return nil, err
		}
		return &block, nil
	case *IfStmt:
		condition, err := evt1SubstituteExprBindings(s.Condition, bindings)
		if err != nil {
			return nil, err
		}
		thenBlock, err := evt1SubstituteBlockBindings(s.Then, bindings)
		if err != nil {
			return nil, err
		}
		out := &IfStmt{Comptime: s.Comptime, Condition: condition, Then: thenBlock, Span: s.Span}
		if s.Else != nil {
			elseBlock, err := evt1SubstituteBlockBindings(*s.Else, bindings)
			if err != nil {
				return nil, err
			}
			out.Else = &elseBlock
		}
		return out, nil
	case *WhileStmt:
		condition, err := evt1SubstituteExprBindings(s.Condition, bindings)
		if err != nil {
			return nil, err
		}
		body, err := evt1SubstituteBlockBindings(s.Body, bindings)
		if err != nil {
			return nil, err
		}
		out := &WhileStmt{Condition: condition, Body: body, Span: s.Span}
		if s.Bound != nil {
			bound, err := evt1SubstituteExprBindings(s.Bound, bindings)
			if err != nil {
				return nil, err
			}
			out.Bound = bound
		}
		if s.Else != nil {
			exhausted, err := evt1SubstituteBlockBindings(*s.Else, bindings)
			if err != nil {
				return nil, err
			}
			out.Else = &exhausted
		}
		return out, nil
	case *ForeachStmt:
		source, err := evt1SubstituteExprBindings(s.Source, bindings)
		if err != nil {
			return nil, err
		}
		body, err := evt1SubstituteBlockBindings(s.Body, bindings)
		if err != nil {
			return nil, err
		}
		return &ForeachStmt{
			Comptime:     s.Comptime,
			ItemType:     evt1SubstituteBindings(s.ItemType, bindings),
			ItemName:     s.ItemName,
			Source:       source,
			Body:         body,
			SourceType:   evt1SubstituteBindings(s.SourceType, bindings),
			IteratorType: evt1SubstituteBindings(s.IteratorType, bindings),
			ElementType:  evt1SubstituteBindings(s.ElementType, bindings),
			SourceKind:   s.SourceKind,
			Span:         s.Span,
		}, nil
	default:
		return nil, evt1Diagnostic("CV4180", "unsupported template statement during instantiation", stmt.statementSpan())
	}
}

func evt1SubstituteExpr(expr Expr, typeParam string, concreteType Type) (Expr, error) {
	return evt1SubstituteExprBindings(expr, map[string]Type{typeParam: concreteType})
}

func evt1SubstituteExprBindings(expr Expr, bindings map[string]Type) (Expr, error) {
	switch e := expr.(type) {
	case *ComptimeValueExpr:
		out := *e
		return &out, nil
	case *InterpretExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &InterpretExpr{Value: value, Target: evt1SubstituteBindings(e.Target, bindings), Span: e.Span}, nil
	case *CastExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &CastExpr{Value: value, Target: evt1SubstituteBindings(e.Target, bindings), Span: e.Span}, nil
	case *AwaitExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &AwaitExpr{Value: value, ResultType: evt1SubstituteBindings(e.ResultType, bindings), Span: e.Span}, nil
	case *FailureExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		var remap Expr
		if e.Else != nil {
			remap, err = evt1SubstituteExprBindings(e.Else, bindings)
			if err != nil {
				return nil, err
			}
		}
		return &FailureExpr{Value: value, Else: remap, Op: e.Op, ResolvedType: evt1SubstituteBindings(e.ResolvedType, bindings), Span: e.Span}, nil
	case *ParenExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &ParenExpr{Value: value, Span: e.Span}, nil
	case *UnaryExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: e.Op, Value: value, Span: e.Span}, nil
	case *NameExpr:
		if concreteType, bound := bindings[e.Name]; bound && concreteType.Kind == TypeTemplateValue {
			if isIdentifier(concreteType.Name) {
				return &NameExpr{Name: concreteType.Name, Span: e.Span}, nil
			}
			value, err := strconv.Atoi(concreteType.Name)
			if err == nil {
				if value < 0 {
					return &IntLiteral{Magnitude: uint64(-int64(value)), Negative: true, Lexeme: concreteType.Name, Span: e.Span}, nil
				}
				return &IntLiteral{Magnitude: uint64(value), Lexeme: concreteType.Name, Span: e.Span}, nil
			}
		}
		return &NameExpr{Name: e.Name, Span: e.Span}, nil
	case *IntLiteral:
		return &IntLiteral{Magnitude: e.Magnitude, Negative: e.Negative, Lexeme: e.Lexeme, ResolvedType: e.ResolvedType, Span: e.Span}, nil
	case *FloatLiteral:
		return &FloatLiteral{Value: e.Value, ResolvedType: evt1SubstituteBindings(e.ResolvedType, bindings), Span: e.Span}, nil
	case *StringLiteral:
		return &StringLiteral{Value: e.Value, Span: e.Span}, nil
	case *BoolLiteral:
		return &BoolLiteral{Value: e.Value, Span: e.Span}, nil
	case *FieldExpr:
		receiver, err := evt1SubstituteExprBindings(e.Receiver, bindings)
		if err != nil {
			return nil, err
		}
		return &FieldExpr{Receiver: receiver, Field: e.Field, DynInterface: e.DynInterface, DynReadonly: e.DynReadonly, Span: e.Span}, nil
	case *CallExpr:
		out := &CallExpr{Callee: e.Callee, Member: e.Member, DynDispatch: e.DynDispatch, DynInterface: e.DynInterface, WitnessID: e.WitnessID, ConceptGoal: e.ConceptGoal, ConceptParameters: append([]int(nil), e.ConceptParameters...), Span: e.Span}
		if e.Receiver != nil {
			receiver, err := evt1SubstituteExprBindings(e.Receiver, bindings)
			if err != nil {
				return nil, err
			}
			out.Receiver = receiver
		}
		for _, arg := range e.Args {
			sub, err := evt1SubstituteExprBindings(arg, bindings)
			if err != nil {
				return nil, err
			}
			out.Args = append(out.Args, sub)
		}
		return out, nil
	case *TemplateCallExpr:
		{
			out := &TemplateCallExpr{Callee: e.Callee, TypeArg: evt1SubstituteBindings(e.TypeArg, bindings), Span: e.Span}
			for _, typeArg := range e.TypeArgs {
				out.TypeArgs = append(out.TypeArgs, evt1SubstituteBindings(typeArg, bindings))
			}
			for _, arg := range e.Args {
				sub, err := evt1SubstituteExprBindings(arg, bindings)
				if err != nil {
					return nil, err
				}
				out.Args = append(out.Args, sub)
			}
			return out, nil
		}
	case *BinaryExpr:
		left, err := evt1SubstituteExprBindings(e.Left, bindings)
		if err != nil {
			return nil, err
		}
		right, err := evt1SubstituteExprBindings(e.Right, bindings)
		if err != nil {
			return nil, err
		}
		return &BinaryExpr{Op: e.Op, Left: left, Right: right, Span: e.Span}, nil
	case *ConstructExpr:
		out := &ConstructExpr{EnumName: e.EnumName, VariantName: e.VariantName, ResolvedType: evt1SubstituteBindings(e.ResolvedType, bindings), Span: e.Span}
		for _, arg := range e.Args {
			sub, err := evt1SubstituteExprBindings(arg, bindings)
			if err != nil {
				return nil, err
			}
			out.Args = append(out.Args, sub)
		}
		return out, nil
	case *StructConstructExpr:
		structType := evt1SubstituteBindings(e.StructType, bindings)
		structName := e.StructName
		if structType.Name != "" {
			structName = structType.String()
		}
		out := &StructConstructExpr{StructName: structName, StructType: structType, ArgNames: append([]string(nil), e.ArgNames...), Span: e.Span}
		if e.GeneratedFields != nil {
			statement, err := evt1SubstituteStatementBindings(e.GeneratedFields, bindings)
			if err != nil {
				return nil, err
			}
			out.GeneratedFields = statement.(*ForeachStmt)
		}
		for _, arg := range e.Args {
			sub, err := evt1SubstituteExprBindings(arg, bindings)
			if err != nil {
				return nil, err
			}
			out.Args = append(out.Args, sub)
		}
		return out, nil
	case *WithExpr:
		base, err := evt1SubstituteExprBindings(e.Base, bindings)
		if err != nil {
			return nil, err
		}
		out := &WithExpr{Base: base, Span: e.Span}
		for _, update := range e.Updates {
			value, err := evt1SubstituteExprBindings(update.Value, bindings)
			if err != nil {
				return nil, err
			}
			out.Updates = append(out.Updates, FieldUpdate{Name: update.Name, NameSpan: update.NameSpan, Value: value})
		}
		return out, nil
	case *MoveExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &MoveExpr{Value: value, Span: e.Span}, nil
	case *BindExpr:
		source, err := evt1SubstituteExprBindings(e.Source, bindings)
		if err != nil {
			return nil, err
		}
		return &BindExpr{Source: source, Span: e.Span}, nil
	case *RefExpr:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		return &RefExpr{Value: value, Const: e.Const, DynInterface: e.DynInterface, DynConcrete: e.DynConcrete, DynProvenance: e.DynProvenance, DynScoped: e.DynScoped, WitnessID: e.WitnessID, Span: e.Span}, nil
	case *CallableExpr:
		out := &CallableExpr{Identity: e.Identity, EnvironmentID: e.EnvironmentID, ResultType: evt1SubstituteBindings(e.ResultType, bindings), RequiresMutable: e.RequiresMutable, Consumes: e.Consumes, Ordinal: e.Ordinal, Span: e.Span}
		for _, parameter := range e.Params {
			parameter.Type = evt1SubstituteBindings(parameter.Type, bindings)
			out.Params = append(out.Params, parameter)
		}
		for _, capture := range e.Captures {
			capture.Type = evt1SubstituteBindings(capture.Type, bindings)
			if capture.Source != nil {
				source, err := evt1SubstituteExprBindings(capture.Source, bindings)
				if err != nil {
					return nil, err
				}
				capture.Source = source
			}
			out.Captures = append(out.Captures, capture)
		}
		body, err := evt1SubstituteBlockBindings(e.Body, bindings)
		if err != nil {
			return nil, err
		}
		out.Body = body
		return out, nil
	case *ArrayLiteralExpr:
		out := &ArrayLiteralExpr{Span: e.Span}
		for _, element := range e.Elements {
			value, err := evt1SubstituteExprBindings(element, bindings)
			if err != nil {
				return nil, err
			}
			out.Elements = append(out.Elements, value)
		}
		return out, nil
	case *RepeatInitializer:
		value, err := evt1SubstituteExprBindings(e.Value, bindings)
		if err != nil {
			return nil, err
		}
		out := &RepeatInitializer{Value: value, ResolvedCount: e.ResolvedCount, FillRemainder: e.FillRemainder, Span: e.Span}
		if e.Count != nil {
			out.Count, err = evt1SubstituteExprBindings(e.Count, bindings)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	case *IndexExpr:
		base, err := evt1SubstituteExprBindings(e.Base, bindings)
		if err != nil {
			return nil, err
		}
		out := *e
		out.Base = base
		out.Indices = nil
		if e.Index != nil {
			out.Index, err = evt1SubstituteExprBindings(e.Index, bindings)
			if err != nil {
				return nil, err
			}
		}
		for _, index := range e.Indices {
			value, err := evt1SubstituteExprBindings(index, bindings)
			if err != nil {
				return nil, err
			}
			out.Indices = append(out.Indices, value)
		}
		if e.SpanElementType != nil {
			element := evt1SubstituteBindings(*e.SpanElementType, bindings)
			out.SpanElementType = &element
		}
		return &out, nil
	case *IfExpr:
		condition, err := evt1SubstituteExprBindings(e.Condition, bindings)
		if err != nil {
			return nil, err
		}
		thenValue, err := evt1SubstituteExprBindings(e.Then, bindings)
		if err != nil {
			return nil, err
		}
		elseValue, err := evt1SubstituteExprBindings(e.Else, bindings)
		if err != nil {
			return nil, err
		}
		return &IfExpr{Condition: condition, Then: thenValue, Else: elseValue, Span: e.Span}, nil
	case *MatchExpr:
		subject, err := evt1SubstituteExprBindings(e.Subject, bindings)
		if err != nil {
			return nil, err
		}
		out := &MatchExpr{Subject: subject, ExpectedType: evt1SubstituteBindings(e.ExpectedType, bindings), Span: e.Span}
		for _, arm := range e.Arms {
			value, err := evt1SubstituteExprBindings(arm.Value, bindings)
			if err != nil {
				return nil, err
			}
			out.Arms = append(out.Arms, ExprArm{Pattern: arm.Pattern, Value: value, Span: arm.Span})
		}
		return out, nil
	default:
		return nil, evt1Diagnostic("CV4181", "unsupported template expression during instantiation", expr.exprSpan())
	}
}

// evt1DependentTemplateCallResult types a call to template decl from inside
// another template's body. Argument types may mention the caller's template
// parameters; the callee's parameters are inferred from them structurally.
func evt1DependentTemplateCallResult(env *semanticEnv, decl TemplateDecl, argTypes []Type) (Type, bool) {
	parameters := decl.Parameters
	if len(parameters) == 0 {
		parameters = []GenericParameter{{Name: decl.TypeParam, Kind: "type"}}
	}
	if len(decl.Params) != len(argTypes) {
		return Type{}, false
	}
	bindings := make(map[string]Type, len(parameters))
	for i, parameter := range decl.Params {
		if !evt1TypeDependsOnAnyParameter(parameter.Type, parameters) {
			continue
		}
		if !evt1InferTemplatePattern(env, parameter.Type, argTypes[i], parameters, bindings) {
			return Type{}, false
		}
	}
	for _, parameter := range parameters {
		if _, ok := bindings[parameter.Name]; !ok {
			return Type{}, false
		}
	}
	return evt1SubstituteBindings(decl.ReturnType, bindings), true
}

func evt1AnyTypeDependsOnParameters(types []Type, parameters []GenericParameter) bool {
	for _, t := range types {
		if evt1TypeDependsOnAnyParameter(t, parameters) {
			return true
		}
	}
	return false
}
