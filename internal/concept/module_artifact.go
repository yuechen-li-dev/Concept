package concept

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
)

const SemanticModuleSchema = "concept-module.v2"
const GenericApplicationSchema = "concept-generic-application.v1"

type SemanticModuleDependency struct {
	ModuleIdentity string `json:"module_identity"`
	ContentSHA256  string `json:"content_sha256"`
}

type SemanticModuleEffectSummary struct {
	Operation string `json:"operation"`
	Signature string `json:"signature,omitempty"`
	Effect    string `json:"effect"`
	Resource  string `json:"resource,omitempty"`
	Origin    string `json:"origin"`
}

type SemanticModuleHardwareEffectSummary struct {
	Operation string `json:"operation"`
	Signature string `json:"signature"`
	Read      bool   `json:"read"`
	Write     bool   `json:"write"`
	Known     bool   `json:"known"`
}

type SemanticModuleTypeSummary struct {
	Name        string `json:"name"`
	Copyable    bool   `json:"copyable"`
	Movable     bool   `json:"movable"`
	HasDrop     bool   `json:"has_drop"`
	Ref         bool   `json:"ref,omitempty"`
	Table       bool   `json:"table,omitempty"`
	Cardinality int    `json:"cardinality,omitempty"`
	Columnar    bool   `json:"columnar,omitempty"`
}

// SemanticInterpretationSite keeps an auditable declaration of externally
// supplied quantity meaning in the artifact's inspectable envelope.
type SemanticInterpretationSite struct {
	Function string             `json:"function"`
	Source   string             `json:"source"`
	Target   string             `json:"target"`
	Detail   string             `json:"detail"`
	Origin   SemanticFactOrigin `json:"origin"`
	Span     Span               `json:"span"`
}

type SemanticModuleExports struct {
	Types                []string                    `json:"types,omitempty"`
	ReflectableTypes     []string                    `json:"reflectable_types,omitempty"`
	Functions            []string                    `json:"functions,omitempty"`
	Concepts             []string                    `json:"concepts,omitempty"`
	Interfaces           []string                    `json:"interfaces,omitempty"`
	GenericTypes         []string                    `json:"generic_types,omitempty"`
	GenericFunctions     []string                    `json:"generic_functions,omitempty"`
	TypeAliases          []string                    `json:"type_aliases,omitempty"`
	NormalizedSignatures []string                    `json:"normalized_signatures,omitempty"`
	TypeSummaries        []SemanticModuleTypeSummary `json:"type_summaries,omitempty"`
	QualifiedSymbols     []string                    `json:"qualified_symbols,omitempty"`
}

// SemanticModuleArtifact is compiler-semantic data. SemanticPayload is a
// compiler-private encoding of the typed AST, not source text or backend code.
// The surrounding JSON stays inspectable and carries compatibility, integrity,
// dependency, export, effect, ownership, and diagnostic-origin summaries.
type SemanticModuleArtifact struct {
	SchemaVersion            string                                `json:"schema_version"`
	GenericApplicationSchema string                                `json:"generic_application_schema"`
	GenericApplications      []SemanticGenericApplication          `json:"generic_applications,omitempty"`
	CompilerIdentity         string                                `json:"compiler_identity"`
	InnateIdentity           string                                `json:"innate_identity"`
	ModuleIdentity           string                                `json:"module_identity"`
	SourceIdentity           string                                `json:"source_identity"`
	SourceSHA256             string                                `json:"source_sha256"`
	ContentSHA256            string                                `json:"content_sha256"`
	Dependencies             []SemanticModuleDependency            `json:"dependencies,omitempty"`
	Exports                  SemanticModuleExports                 `json:"exports"`
	OperationEffects         []SemanticModuleEffectSummary         `json:"operation_effect_summaries,omitempty"`
	HardwareEffects          []SemanticModuleHardwareEffectSummary `json:"hardware_effect_summaries,omitempty"`
	ValueFactSummaries       []SemanticFunctionFactSummary         `json:"value_fact_summaries,omitempty"`
	Interpretations          []SemanticInterpretationSite          `json:"interpretations,omitempty"`
	SharedAccessFacts        []MIRSemanticFact                     `json:"shared_access_facts,omitempty"`
	PredicateVerdicts        []PredicateVerdict                    `json:"predicate_verdicts,omitempty"`
	AccessSummaries          []MIRAccessEntry                      `json:"access_summaries,omitempty"`
	ForeignContracts         []ForeignContractDecl                 `json:"foreign_contracts,omitempty"`
	NativeABI                *NativeABIReport                      `json:"native_abi,omitempty"`
	SemanticPayload          []byte                                `json:"semantic_payload"`
}

var semanticGobOnce sync.Once

func registerSemanticGobTypes() {
	semanticGobOnce.Do(func() {
		values := []any{
			&OperationRequirement{}, &PrerequisiteRequirement{}, &FieldRequirement{}, &CompilerAnalysisRequirement{}, &PredicateRequirement{},
			&IfStmt{}, &Block{}, &VarDecl{}, &YieldStmt{}, &PushMachineStmt{},
			&MachineCompleteStmt{}, &TransitionStmt{}, &TransitionMatchStmt{}, &OnStmt{}, &TransitionInferStmt{}, &TransitionDecideStmt{},
			&InstanceDecl{}, &AssignStmt{}, &ReturnStmt{}, &AssertStmt{}, &TryStmt{}, &ExprStmt{}, &AsmStmt{},
			&StaticAssertStmt{}, &MatchStmt{}, &WhileStmt{}, &ForeachStmt{},
			&AwaitExpr{}, &InferExpr{}, &DecideExpr{}, &CastExpr{}, &InterpretExpr{}, &NameExpr{}, &ComptimeValueExpr{}, &IntLiteral{}, &FloatLiteral{}, &StringLiteral{}, &BoolLiteral{},
			&FieldExpr{}, &CallExpr{}, &TemplateCallExpr{}, &BinaryExpr{}, &UnaryExpr{}, &MoveExpr{},
			&RefExpr{}, &BindExpr{}, &ConstructExpr{}, &StructConstructExpr{}, &CallableExpr{}, &WithExpr{},
			&ArrayLiteralExpr{}, &RepeatInitializer{}, &IndexExpr{}, &MatchExpr{}, &IfExpr{}, &FailureExpr{}, &ParenExpr{},
		}
		for _, value := range values {
			gob.Register(value)
		}
		// Gob assigns process-global wire type IDs on first encoding, not on
		// Register. This compiler is the sole owner of Gob in Stage-0. Reserve
		// the closed semantic type graph in declaration order before any AST
		// can choose that order. The discarded stream is never an artifact;
		// readers still consume ordinary self-describing v2 Gob payloads.
		seed := gob.NewEncoder(io.Discard)
		if err := seed.Encode(Module{}); err != nil {
			panic(fmt.Sprintf("MODULE_ARTIFACT_TYPE_REGISTRATION: %v", err))
		}
		for _, value := range values {
			if err := seed.Encode(value); err != nil {
				panic(fmt.Sprintf("MODULE_ARTIFACT_TYPE_REGISTRATION %T: %v", value, err))
			}
		}
	})
}

func encodeSemanticModule(module Module) ([]byte, error) {
	registerSemanticGobTypes()
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(module); err != nil {
		return nil, fmt.Errorf("MODULE_ARTIFACT_ENCODE: %w", err)
	}
	return buffer.Bytes(), nil
}

func decodeSemanticModule(payload []byte) (Module, error) {
	registerSemanticGobTypes()
	var module Module
	if err := gob.NewDecoder(bytes.NewReader(payload)).Decode(&module); err != nil {
		return Module{}, fmt.Errorf("MODULE_ARTIFACT_CORRUPT: semantic payload: %w", err)
	}
	return module, nil
}

func semanticArtifactHash(artifact SemanticModuleArtifact) (string, error) {
	artifact.ContentSHA256 = ""
	body, err := json.Marshal(artifact)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func LoadSemanticModuleArtifact(body []byte) (SemanticModuleArtifact, Module, error) {
	var artifact SemanticModuleArtifact
	if err := json.Unmarshal(body, &artifact); err != nil {
		return artifact, Module{}, fmt.Errorf("MODULE_ARTIFACT_CORRUPT: %w", err)
	}
	if artifact.SchemaVersion != SemanticModuleSchema {
		return artifact, Module{}, fmt.Errorf("MODULE_SCHEMA_UNSUPPORTED: expected %s, got %s", SemanticModuleSchema, artifact.SchemaVersion)
	}
	if artifact.CompilerIdentity != CompilerID {
		return artifact, Module{}, fmt.Errorf("MODULE_COMPILER_INCOMPATIBLE: expected %s, got %s", CompilerID, artifact.CompilerIdentity)
	}
	if artifact.GenericApplicationSchema != GenericApplicationSchema {
		return artifact, Module{}, fmt.Errorf("MODULE_GENERIC_SCHEMA_STALE: %s lacks %s structured generic identity; rebuild it", artifact.ModuleIdentity, GenericApplicationSchema)
	}
	if artifact.InnateIdentity != InnateIdentity() {
		return artifact, Module{}, fmt.Errorf("MODULE_INNATE_STALE: %s was checked under innate concepts %q; this compiler carries %s; rebuild it", artifact.ModuleIdentity, artifact.InnateIdentity, InnateIdentity())
	}
	if err := validateSemanticFunctionFactSummaries(artifact.ValueFactSummaries); err != nil {
		return artifact, Module{}, err
	}
	hash, err := semanticArtifactHash(artifact)
	if err != nil {
		return artifact, Module{}, err
	}
	if hash != artifact.ContentSHA256 {
		return artifact, Module{}, fmt.Errorf("MODULE_ARTIFACT_CORRUPT: content hash mismatch")
	}
	module, err := decodeSemanticModule(artifact.SemanticPayload)
	if err != nil {
		return artifact, Module{}, err
	}
	if module.Name != artifact.ModuleIdentity {
		return artifact, Module{}, fmt.Errorf("MODULE_IDENTITY_MISMATCH: payload declares %s, artifact declares %s", module.Name, artifact.ModuleIdentity)
	}
	if !reflect.DeepEqual(artifact.GenericApplications, semanticGenericApplications(module)) {
		return artifact, Module{}, fmt.Errorf("MODULE_GENERIC_APPLICATION_MISMATCH: inspectable applications differ from semantic payload")
	}
	if !reflect.DeepEqual(module.ForeignContracts, artifact.ForeignContracts) {
		return artifact, Module{}, fmt.Errorf("MODULE_FOREIGN_CONTRACT_MISMATCH: inspectable foreign declarations differ from semantic payload")
	}
	if artifact.NativeABI != nil {
		if err := validateNativeABIEvidenceForModule(*artifact.NativeABI, module, artifact.SourceSHA256); err != nil {
			return artifact, Module{}, err
		}
	}
	return artifact, module, nil
}

func CompileSemanticModule(path, source string, artifacts map[string][]byte) ([]byte, error) {
	return compileSemanticModule(path, source, artifacts, nil, nil)
}

// CompileSemanticModuleWithNativeABI validates every imported measurement
// against the current native boundary and carries a freshly measured local
// report when supplied. The report is the same object projected as abi.json.
func CompileSemanticModuleWithNativeABI(path, source string, artifacts map[string][]byte, identity NativeABIIdentity, report *NativeABIReport) ([]byte, error) {
	return compileSemanticModule(path, source, artifacts, &identity, report)
}

func compileSemanticModule(path, source string, artifacts map[string][]byte, identity *NativeABIIdentity, report *NativeABIReport) ([]byte, error) {
	local, err := parseSyntaxModule(path, source)
	if err != nil {
		return nil, err
	}
	if local.Name == "" {
		return nil, evt1Diagnostic("MODULE_DECLARATION_REQUIRED", "semantic module compilation requires `module Name;`", Span{Line: 1, Column: 1})
	}
	composed, loaded, err := composeSemanticModulesForNative(local, artifacts, identity)
	if err != nil {
		return nil, err
	}
	if err := evt1MaterializeGeneratedDeclarations(&composed); err != nil {
		return nil, err
	}
	if err := resolveNamespaceSymbols(&composed); err != nil {
		return nil, err
	}
	env, err := analyzeModule(composed)
	if err != nil {
		return nil, err
	}
	if err := evt1BuildReflectionResults(&composed, env); err != nil {
		return nil, err
	}
	if !evt1AccessSummaryDemanded(composed) {
		if err := evt1DeriveAccessSummaries(env, composed); err != nil {
			return nil, err
		}
	}
	portable := local
	for _, function := range composed.Functions {
		if function.Generated != nil && function.Generated.GenerationModule == local.Name {
			portable.Functions = append(portable.Functions, function)
		}
	}
	localWithGenerated := portable
	portable.Path = local.Name
	// Preserve concrete generic field structure referenced by exported
	// signatures. Consumers must be able to validate Result/Option payloads and
	// field fact summaries even when their own source never spells the generic
	// application independently.
	evt1MaterializeGenericInstances(&portable, env)
	payload, err := encodeSemanticModule(portable)
	if err != nil {
		return nil, err
	}
	artifact := SemanticModuleArtifact{
		SchemaVersion:            SemanticModuleSchema,
		GenericApplicationSchema: GenericApplicationSchema,
		GenericApplications:      semanticGenericApplications(portable),
		CompilerIdentity:         CompilerID,
		InnateIdentity:           InnateIdentity(),
		ModuleIdentity:           local.Name,
		SourceIdentity:           local.Name,
		SourceSHA256:             digest([]byte(source)),
		Exports:                  semanticModuleExports(localWithGenerated, env),
		OperationEffects:         summarizeModuleEffects(localWithGenerated, env),
		HardwareEffects:          summarizeModuleHardwareEffects(localWithGenerated, env),
		ValueFactSummaries:       semanticModuleFactSummaries(localWithGenerated, env),
		Interpretations:          semanticModuleInterpretations(localWithGenerated, env),
		SharedAccessFacts:        evt1LocalSharedAccessFacts(localWithGenerated, env),
		AccessSummaries:          evt1LocalAccessSummaries(localWithGenerated, env),
		ForeignContracts:         append([]ForeignContractDecl{}, local.ForeignContracts...),
		SemanticPayload:          payload,
	}
	if report != nil {
		if identity == nil || report.Identity != *identity {
			return nil, fmt.Errorf("NATIVE_ABI_EVIDENCE_STALE: local measurement identity differs from current native boundary")
		}
		if err := validateNativeABIEvidenceForModule(*report, local, digest([]byte(source))); err != nil {
			return nil, err
		}
		artifact.NativeABI = report
	}
	for _, dependency := range loaded {
		artifact.Dependencies = append(artifact.Dependencies, SemanticModuleDependency{ModuleIdentity: dependency.ModuleIdentity, ContentSHA256: dependency.ContentSHA256})
	}
	// Inspectable decisions are metadata only. Loading this envelope never
	// inserts them into semanticFacts; consumers evaluate transported bodies.
	verdicts := map[string]PredicateVerdict{}
	for _, graph := range env.proofGraphs {
		for _, node := range graph.Nodes {
			if node.Verdict != nil {
				encoded, err := json.Marshal(node.Verdict)
				if err != nil {
					return nil, err
				}
				verdicts[string(encoded)] = *node.Verdict
			}
		}
	}
	keys := make([]string, 0, len(verdicts))
	for key := range verdicts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		artifact.PredicateVerdicts = append(artifact.PredicateVerdicts, verdicts[key])
	}
	sort.Slice(artifact.Dependencies, func(i, j int) bool {
		return artifact.Dependencies[i].ModuleIdentity < artifact.Dependencies[j].ModuleIdentity
	})
	artifact.ContentSHA256, err = semanticArtifactHash(artifact)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(artifact, "", "  ")
}

func semanticModuleInterpretations(module Module, env *semanticEnv) []SemanticInterpretationSite {
	var sites []SemanticInterpretationSite
	for _, fn := range buildMIR(module, env).Functions {
		for _, op := range fn.Operations {
			if op.Kind == "interpret_scalar_semantics" {
				sites = append(sites, SemanticInterpretationSite{Function: fn.Name, Source: op.Type, Target: op.ReturnType, Detail: op.Detail, Origin: FactOriginExplicitInterpretation, Span: op.SourceSpan})
			}
		}
	}
	return sites
}

func ParseWithSemanticModules(path, source string, artifacts map[string][]byte) (Module, error) {
	return parseWithSemanticModules(path, source, artifacts, nil)
}

func ParseWithSemanticModulesForNative(path, source string, artifacts map[string][]byte, identity NativeABIIdentity) (Module, error) {
	return parseWithSemanticModules(path, source, artifacts, &identity)
}

func parseWithSemanticModules(path, source string, artifacts map[string][]byte, identity *NativeABIIdentity) (Module, error) {
	local, err := parseSyntaxModule(path, source)
	if err != nil {
		return Module{}, err
	}
	module, _, err := composeSemanticModulesForNative(local, artifacts, identity)
	if err != nil {
		return Module{}, err
	}
	if err := evt1MaterializeGeneratedDeclarations(&module); err != nil {
		return Module{}, err
	}
	if err := resolveNamespaceSymbols(&module); err != nil {
		return Module{}, err
	}
	env, err := analyzeModule(module)
	if err != nil {
		return Module{}, err
	}
	if err := evt1BuildReflectionResults(&module, env); err != nil {
		return Module{}, err
	}
	evt1MaterializeGenericInstances(&module, env)
	evt1MaterializeGenericProofSummaries(&module, env)
	evt1ApplyExactCallableTypes(&module, env)
	return module, nil
}

// SemanticModuleImports reads only the importing unit's syntax. It is used by
// the deterministic filesystem resolver; imported source is never opened.
func SemanticModuleImports(path, source string) ([]string, error) {
	module, err := parseSyntaxModule(path, source)
	if err != nil {
		return nil, err
	}
	imports := append([]string{}, module.Imports...)
	sort.Strings(imports)
	return imports, nil
}

// ResolveSemanticModuleArtifacts resolves semantic names by exact path mapping
// under explicitly supplied roots: A.B -> <root>/A/B.concept-module.json.
// Multiple matches are rejected instead of selecting by root order.
func ResolveSemanticModuleArtifacts(roots []string, imports []string) (map[string][]byte, error) {
	artifacts := map[string][]byte{}
	roots = evt1NormalizeModuleRoots(roots)
	queued := append([]string{}, imports...)
	sort.Strings(queued)
	for len(queued) != 0 {
		name := queued[0]
		queued = queued[1:]
		if _, ok := artifacts[name]; ok {
			continue
		}
		relative := filepath.FromSlash(strings.ReplaceAll(name, ".", "/") + ".concept-module.json")
		var matches []string
		for _, root := range roots {
			candidate := filepath.Join(root, relative)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				matches = append(matches, candidate)
			}
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("MODULE_IMPORT_MISSING: no semantic artifact for %s under configured roots", name)
		}
		if len(matches) > 1 {
			sort.Strings(matches)
			return nil, fmt.Errorf("MODULE_IDENTITY_DUPLICATE: %s resolves to %s", name, strings.Join(matches, ", "))
		}
		body, err := os.ReadFile(matches[0])
		if err != nil {
			return nil, err
		}
		artifact, _, err := LoadSemanticModuleArtifact(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.ToSlash(matches[0]), err)
		}
		if artifact.ModuleIdentity != name {
			return nil, fmt.Errorf("MODULE_IDENTITY_MISMATCH: import %s resolved artifact %s", name, artifact.ModuleIdentity)
		}
		artifactRoot := strings.TrimSuffix(matches[0], relative)
		sources := evt1ModuleSourceMatches([]string{artifactRoot}, name)
		if len(sources) > 1 {
			return nil, fmt.Errorf("MODULE_IDENTITY_DUPLICATE: %s resolves to %s", name, strings.Join(sources, ", "))
		}
		sourcePath := strings.TrimSuffix(matches[0], ".concept-module.json") + ".concept"
		if len(sources) == 1 {
			sourcePath = sources[0]
		}
		if source, err := os.ReadFile(sourcePath); err == nil && digest(source) != artifact.SourceSHA256 {
			return nil, fmt.Errorf("MODULE_ARTIFACT_STALE: %s changed; rebuild %s", filepath.ToSlash(sourcePath), filepath.ToSlash(matches[0]))
		}
		artifacts[name] = body
		for _, dependency := range artifact.Dependencies {
			queued = append(queued, dependency.ModuleIdentity)
		}
		sort.Strings(queued)
	}
	return artifacts, nil
}

func ParseWithSemanticModuleRoots(path, source string, roots []string) (Module, error) {
	imports, err := SemanticModuleImports(path, source)
	if err != nil {
		return Module{}, err
	}
	artifacts, err := ResolveSemanticModuleArtifacts(roots, imports)
	if err != nil {
		return Module{}, err
	}
	return ParseWithSemanticModules(path, source, artifacts)
}

func CompileSemanticModuleWithRoots(path, source string, roots []string) ([]byte, error) {
	imports, err := SemanticModuleImports(path, source)
	if err != nil {
		return nil, err
	}
	artifacts, err := ResolveSemanticModuleArtifacts(roots, imports)
	if err != nil {
		return nil, err
	}
	return CompileSemanticModule(path, source, artifacts)
}

// BuildSemanticModuleArtifactsFromSources compiles an exact, acyclic source
// graph to in-memory artifacts. It is the R6a test-build path: dependencies are
// built first, and the consuming test still imports artifacts rather than
// textually including or reparsing their source during its own sema pass.
func BuildSemanticModuleArtifactsFromSources(roots []string, imports []string) (map[string][]byte, error) {
	return buildSemanticModuleArtifactsFromSources(roots, imports, nil, nil)
}

// buildSemanticModuleArtifactsFromSources starts from `preset` artifacts
// (already built, e.g. a native companion) and compiles the rest against
// them, with `identity` when native ABI evidence is involved.
func buildSemanticModuleArtifactsFromSources(roots []string, imports []string, preset map[string][]byte, identity *NativeABIIdentity) (map[string][]byte, error) {
	roots = evt1NormalizeModuleRoots(roots)
	artifacts := map[string][]byte{}
	states := map[string]int{}
	for name, body := range preset {
		artifacts[name] = body
		states[name] = 2
	}
	var build func(string) error
	build = func(name string) error {
		if states[name] == 1 {
			return fmt.Errorf("MODULE_IMPORT_CYCLE: source dependency cycle reaches %s", name)
		}
		if states[name] == 2 {
			return nil
		}
		states[name] = 1
		matches := evt1ModuleSourceMatches(roots, name)
		if len(matches) == 0 {
			return fmt.Errorf("MODULE_IMPORT_MISSING: no module source for %s under test roots", name)
		}
		if len(matches) > 1 {
			sort.Strings(matches)
			return fmt.Errorf("MODULE_IDENTITY_DUPLICATE: %s resolves to %s", name, strings.Join(matches, ", "))
		}
		source, err := os.ReadFile(matches[0])
		if err != nil {
			return err
		}
		module, err := parseSyntaxModule(filepath.ToSlash(matches[0]), string(source))
		if err != nil {
			return err
		}
		if module.Name != name {
			return fmt.Errorf("MODULE_IDENTITY_MISMATCH: path for %s declares %s", name, module.Name)
		}
		dependencies := append([]string{}, module.Imports...)
		sort.Strings(dependencies)
		for _, dependency := range dependencies {
			if err := build(dependency); err != nil {
				return err
			}
		}
		body, err := compileSemanticModule(filepath.ToSlash(matches[0]), string(source), artifacts, identity, nil)
		if err != nil {
			return err
		}
		artifacts[name] = body
		states[name] = 2
		return nil
	}
	ordered := append([]string{}, imports...)
	sort.Strings(ordered)
	for _, name := range ordered {
		if err := build(name); err != nil {
			return nil, err
		}
	}
	return artifacts, nil
}

func ParseWithBuiltSemanticModuleRoots(path, source string, roots []string) (Module, error) {
	imports, err := SemanticModuleImports(path, source)
	if err != nil {
		return Module{}, err
	}
	artifacts, err := BuildSemanticModuleArtifactsFromSources(roots, imports)
	if err != nil {
		return Module{}, err
	}
	return ParseWithSemanticModules(path, source, artifacts)
}

func composeSemanticModules(local Module, artifacts map[string][]byte) (Module, []SemanticModuleArtifact, error) {
	return composeSemanticModulesForNative(local, artifacts, nil)
}

func composeSemanticModulesForNative(local Module, artifacts map[string][]byte, identity *NativeABIIdentity) (Module, []SemanticModuleArtifact, error) {
	var order []SemanticModuleArtifact
	modules := map[string]Module{}
	states := map[string]int{}
	// verifiedHashes records the content hash LoadSemanticModuleArtifact has
	// already verified for each fully loaded module, so dependency staleness
	// checks do not re-decode and re-hash the same artifact per import edge.
	verifiedHashes := map[string]string{}
	var load func(string) error
	load = func(name string) error {
		if name == local.Name && local.Name != "" {
			return fmt.Errorf("MODULE_IMPORT_CYCLE: %s imports itself", name)
		}
		switch states[name] {
		case 1:
			return fmt.Errorf("MODULE_IMPORT_CYCLE: dependency cycle reaches %s", name)
		case 2:
			return nil
		}
		body, ok := artifacts[name]
		if !ok {
			return fmt.Errorf("MODULE_IMPORT_MISSING: no semantic artifact for %s", name)
		}
		states[name] = 1
		artifact, module, err := LoadSemanticModuleArtifact(body)
		if err != nil {
			return err
		}
		if artifact.ModuleIdentity != name {
			return fmt.Errorf("MODULE_IDENTITY_MISMATCH: import %s resolved artifact %s", name, artifact.ModuleIdentity)
		}
		if artifact.NativeABI != nil {
			if identity == nil || artifact.NativeABI.Identity != *identity {
				current := "unavailable"
				if identity != nil {
					current = describeNativeABIIdentity(*identity)
				}
				return fmt.Errorf("NATIVE_ABI_EVIDENCE_STALE: %s measured with %s; current boundary %s; reprobe required", name, describeNativeABIIdentity(artifact.NativeABI.Identity), current)
			}
			if err := validateNativeABIEvidenceForModule(*artifact.NativeABI, module, artifact.SourceSHA256); err != nil {
				return err
			}
		}
		// The verified artifact identity, not an optional payload field, owns
		// the defining-module boundary. Older v1 payloads lack this field.
		for i := range module.Structs {
			// Materialized generic instances may originate in a dependency
			// of this artifact. Preserve that owner for ordinary deduplication.
			if module.Structs[i].Application == nil {
				module.Structs[i].Module = artifact.ModuleIdentity
			}
		}
		for i := range module.Enums {
			module.Enums[i].Module = artifact.ModuleIdentity
		}
		for i := range module.GenericTypes {
			module.GenericTypes[i].Module = artifact.ModuleIdentity
			module.GenericTypes[i].Struct.Module = artifact.ModuleIdentity
		}
		for i := range module.Concepts {
			module.Concepts[i].Module = artifact.ModuleIdentity
		}
		for i := range module.Templates {
			module.Templates[i].Module = artifact.ModuleIdentity
		}
		for i := range module.Automata {
			module.Automata[i].Module = artifact.ModuleIdentity
		}
		for i := range module.Functions {
			module.Functions[i].Module = artifact.ModuleIdentity
		}
		for i := range module.ComptimeFns {
			module.ComptimeFns[i].Module = artifact.ModuleIdentity
		}
		for _, dependency := range artifact.Dependencies {
			if err := load(dependency.ModuleIdentity); err != nil {
				return err
			}
			loadedHash := verifiedHashes[dependency.ModuleIdentity]
			if loadedHash != dependency.ContentSHA256 {
				return fmt.Errorf("MODULE_DEPENDENCY_STALE: %s expects %s at %s, got %s", artifact.ModuleIdentity, dependency.ModuleIdentity, dependency.ContentSHA256, loadedHash)
			}
		}
		states[name] = 2
		verifiedHashes[name] = artifact.ContentSHA256
		modules[name] = module
		order = append(order, artifact)
		return nil
	}
	imports := append([]string{}, local.Imports...)
	sort.Strings(imports)
	for index := 1; index < len(imports); index++ {
		if imports[index] == imports[index-1] {
			return Module{}, nil, fmt.Errorf("MODULE_IMPORT_DUPLICATE: %s", imports[index])
		}
	}
	for _, name := range imports {
		if err := load(name); err != nil {
			return Module{}, nil, err
		}
	}
	composed := Module{Path: local.Path, Name: local.Name, Profile: local.Profile}
	for _, artifact := range order {
		dependency := modules[artifact.ModuleIdentity]
		composed.ImportedModuleIdentities = append(composed.ImportedModuleIdentities, SemanticModuleDependency{ModuleIdentity: artifact.ModuleIdentity, ContentSHA256: artifact.ContentSHA256})
		appendSemanticDeclarations(&composed, dependency)
		for _, decl := range dependency.Structs {
			if evt1HasCRepr(decl.Attributes) {
				composed.ImportedABIRequired = append(composed.ImportedABIRequired, decl.Name)
			}
		}
		if artifact.NativeABI != nil {
			for _, evidence := range artifact.NativeABI.Evidence {
				if evidence.SourceSHA256 == artifact.SourceSHA256 {
					composed.ImportedABIEvidence = append(composed.ImportedABIEvidence, evidence)
				}
			}
		}
		for _, fn := range dependency.Functions {
			composed.ImportedFactAuthority = append(composed.ImportedFactAuthority, evt1FunctionProvenanceKey(fn))
		}
		for _, template := range dependency.Templates {
			composed.ImportedFactAuthority = append(composed.ImportedFactAuthority, "template:"+template.Name)
		}
		for _, summary := range artifact.OperationEffects {
			origin := string(FactOriginModuleSummaryEffect)
			if summary.Origin == string(FactOriginDeclaredForeign) {
				origin = summary.Origin
			}
			composed.OperationEffects = append(composed.OperationEffects, OperationEffectDecl{Effect: summary.Effect, Operation: summary.Operation, Resource: summary.Resource, Signature: summary.Signature, Origin: origin, Module: artifact.ModuleIdentity})
		}
		composed.ImportedHardwareEffects = append(composed.ImportedHardwareEffects, artifact.HardwareEffects...)
		for _, summary := range artifact.ValueFactSummaries {
			if summary.Origin != FactOriginDeclaredForeign {
				summary.Origin = FactOriginModuleFactSummary
			}
			composed.ImportedFactSummaries = append(composed.ImportedFactSummaries, summary)
		}
		for _, fact := range artifact.SharedAccessFacts {
			fact.Origin = FactOriginModuleFactSummary
			fact.Evidence.Authority = artifact.ModuleIdentity
			composed.SharedAccessFacts = append(composed.SharedAccessFacts, fact)
		}
		for _, access := range artifact.AccessSummaries {
			access.Origin = FactOriginModuleAccessSummary
			composed.AccessSummaries = append(composed.AccessSummaries, access)
		}
	}
	appendSemanticDeclarations(&composed, local)
	composed.OperationEffects = append(composed.OperationEffects, local.OperationEffects...)
	composed.ImportedFactSummaries = append(composed.ImportedFactSummaries, local.ImportedFactSummaries...)
	composed.ImportedFactAuthority = append(composed.ImportedFactAuthority, local.ImportedFactAuthority...)
	composed.ImportedABIRequired = append(composed.ImportedABIRequired, local.ImportedABIRequired...)
	composed.ImportedABIEvidence = append(composed.ImportedABIEvidence, local.ImportedABIEvidence...)
	composed.ImportedHardwareEffects = append(composed.ImportedHardwareEffects, local.ImportedHardwareEffects...)
	composed.SharedAccessFacts = append(composed.SharedAccessFacts, local.SharedAccessFacts...)
	composed.AccessSummaries = append(composed.AccessSummaries, local.AccessSummaries...)
	// Compile-time obligations belong only to the consuming unit. Imported
	// assertions are checked when their source module is built and are not
	// replayed, while local assertions must remain on the ordinary sema path.
	composed.Assertions = append(composed.Assertions, local.Assertions...)
	composed.StaticAsserts = append(composed.StaticAsserts, local.StaticAsserts...)
	composed.ReflectionRequests = append(composed.ReflectionRequests, local.ReflectionRequests...)
	composed.GenerationRequests = append(composed.GenerationRequests, local.GenerationRequests...)
	return composed, order, nil
}

func appendSemanticDeclarations(target *Module, source Module) {
	target.NamespaceSymbols = append(target.NamespaceSymbols, source.NamespaceSymbols...)
	target.TypeAliases = append(target.TypeAliases, source.TypeAliases...)
	for _, incoming := range source.Structs {
		duplicateInstance := false
		if incoming.Application != nil {
			for _, existing := range target.Structs {
				left, right := existing, incoming
				// Materialized instances are transported by each consumer artifact;
				// provenance of the transport does not change their semantic shape.
				left.Module, right.Module = "", ""
				if existing.Name == incoming.Name && reflect.DeepEqual(left, right) {
					duplicateInstance = true
					break
				}
			}
		}
		if !duplicateInstance {
			target.Structs = append(target.Structs, incoming)
		}
	}
	target.Layouts = append(target.Layouts, source.Layouts...)
	target.Streams = append(target.Streams, source.Streams...)
	target.Enums = append(target.Enums, source.Enums...)
	target.Automata = append(target.Automata, source.Automata...)
	target.Handles = append(target.Handles, source.Handles...)
	target.Concepts = append(target.Concepts, source.Concepts...)
	target.ComptimeDecls = append(target.ComptimeDecls, source.ComptimeDecls...)
	target.Templates = append(target.Templates, source.Templates...)
	target.GenericTypes = append(target.GenericTypes, source.GenericTypes...)
	target.Generators = append(target.Generators, source.Generators...)
	target.Functions = append(target.Functions, source.Functions...)
	target.ComptimeFns = append(target.ComptimeFns, source.ComptimeFns...)
	target.ForeignContracts = append(target.ForeignContracts, source.ForeignContracts...)
}

func semanticModuleExports(module Module, env *semanticEnv) SemanticModuleExports {
	var exports SemanticModuleExports
	for _, symbol := range module.NamespaceSymbols {
		exports.QualifiedSymbols = append(exports.QualifiedSymbols, symbol.Namespace+"."+symbol.Name)
	}
	sort.Strings(exports.QualifiedSymbols)
	for _, decl := range module.Structs {
		exports.Types = append(exports.Types, decl.Name)
		if evt1HasReflectPermission(decl.Attributes) {
			exports.ReflectableTypes = append(exports.ReflectableTypes, decl.Name)
		}
		t := Type{Name: decl.Name, Kind: TypeStruct}
		exports.TypeSummaries = append(exports.TypeSummaries, SemanticModuleTypeSummary{Name: decl.Name, Copyable: evt1TypeCopyable(env, t), Movable: evt1TypeMovable(env, t), HasDrop: evt1TypeHasDrop(env, t), Ref: decl.Ref, Table: decl.Table, Cardinality: decl.TableCardinality, Columnar: decl.Table})
	}
	for _, decl := range module.Enums {
		exports.Types = append(exports.Types, decl.Name)
		if evt1HasReflectPermission(decl.Attributes) {
			exports.ReflectableTypes = append(exports.ReflectableTypes, decl.Name)
		}
	}
	for _, decl := range module.Layouts {
		exports.Types = append(exports.Types, decl.Name)
	}
	for _, decl := range module.TypeAliases {
		exports.TypeAliases = append(exports.TypeAliases, decl.Name)
	}
	for _, decl := range module.GenericTypes {
		exports.GenericTypes = append(exports.GenericTypes, decl.Name)
		if evt1HasReflectPermission(decl.Struct.Attributes) {
			exports.ReflectableTypes = append(exports.ReflectableTypes, decl.Name)
		}
	}
	for _, decl := range module.Templates {
		exports.GenericFunctions = append(exports.GenericFunctions, decl.Name)
	}
	for _, decl := range module.Functions {
		exports.Functions = append(exports.Functions, decl.Name)
		exports.NormalizedSignatures = append(exports.NormalizedSignatures, evt1FunctionSignature(decl))
	}
	for _, decl := range module.Concepts {
		if decl.Interface {
			exports.Interfaces = append(exports.Interfaces, decl.Name)
		} else {
			exports.Concepts = append(exports.Concepts, decl.Name)
		}
	}
	sort.Strings(exports.Types)
	sort.Strings(exports.ReflectableTypes)
	sort.Strings(exports.Functions)
	sort.Strings(exports.Concepts)
	sort.Strings(exports.Interfaces)
	sort.Strings(exports.GenericTypes)
	sort.Strings(exports.GenericFunctions)
	sort.Strings(exports.TypeAliases)
	sort.Strings(exports.NormalizedSignatures)
	sort.Slice(exports.TypeSummaries, func(i, j int) bool { return exports.TypeSummaries[i].Name < exports.TypeSummaries[j].Name })
	return exports
}

func summarizeModuleEffects(module Module, env *semanticEnv) []SemanticModuleEffectSummary {
	// Leaf rules decide an operation without looking at callees. Operations
	// with bodies are then solved together as a monotone fixpoint over
	// NoAllocation < Unknown < Allocates, so recursion (including mutual
	// recursion) resolves to the effect of its cycle instead of Unknown.
	leaf := func(fn FunctionDecl) (SemanticModuleEffectSummary, bool) {
		signature := evt1FunctionParamSignature(fn)
		if evt1KnownC11EffectFreePrimitive(fn) {
			return SemanticModuleEffectSummary{Operation: fn.Name, Signature: signature, Effect: "NoAllocation", Origin: string(FactOriginCompilerAnalysis)}, true
		}
		if _, machine, err := evt1MachineIntrinsic(fn); machine && err == nil {
			return SemanticModuleEffectSummary{Operation: fn.Name, Signature: signature, Effect: "NoAllocation", Origin: string(FactOriginCompilerAnalysis)}, true
		}
		if effect, ok := evt1OperationEffectForFunction(env, fn); ok && effect.Effect == "Allocates" {
			origin := FactOriginDeclaredEffect
			if effect.Origin == string(FactOriginDeclaredForeign) {
				origin = FactOriginDeclaredForeign
			} else if fn.ExternABI != "" {
				origin = FactOriginExternalContractEffect
			}
			return SemanticModuleEffectSummary{Operation: fn.Name, Signature: signature, Effect: "Allocates", Origin: string(origin)}, true
		}
		if fn.Body == nil {
			return SemanticModuleEffectSummary{Operation: fn.Name, Signature: signature, Effect: "Unknown", Origin: string(FactOriginCompilerAnalysis)}, true
		}
		return SemanticModuleEffectSummary{}, false
	}
	type node struct {
		fn      FunctionDecl
		callees []string
		unknown bool
	}
	nodes := map[string]*node{}
	results := map[string]SemanticModuleEffectSummary{}
	var order []string
	var discover func(FunctionDecl) string
	discover = func(fn FunctionDecl) string {
		key := evt1OperationEffectKey(fn.Name, evt1FunctionParamSignature(fn))
		if _, seen := results[key]; seen {
			return key
		}
		if _, seen := nodes[key]; seen {
			return key
		}
		if summary, ok := leaf(fn); ok {
			results[key] = summary
			return key
		}
		current := &node{fn: fn}
		nodes[key] = current
		order = append(order, key)
		for _, call := range evt1DirectCallTargets(*fn.Body) {
			if evt1AtomicIntrinsicName(call.Name) {
				continue // validated C11 atomics use no allocation
			}
			if evt1InlineStorageInspectionName(call.Name) && len(env.functions[call.Name]) == 0 && env.templates[call.Name].Name == "" {
				continue // metadata inspection or an existing storage view
			}
			candidates := evt1CallCandidates(env, call)
			if len(candidates) == 0 {
				current.unknown = true
				continue
			}
			for _, candidate := range candidates {
				current.callees = append(current.callees, discover(candidate))
			}
		}
		return key
	}
	for _, fn := range module.Functions {
		discover(fn)
	}
	rank := map[string]int{"NoAllocation": 0, "Unknown": 1, "Allocates": 2}
	for _, key := range order {
		results[key] = SemanticModuleEffectSummary{Operation: nodes[key].fn.Name, Signature: evt1FunctionParamSignature(nodes[key].fn), Effect: "NoAllocation", Origin: string(FactOriginCompilerAnalysis)}
	}
	for changed := true; changed; {
		changed = false
		for _, key := range order {
			current := nodes[key]
			effect, origin := "NoAllocation", string(FactOriginCompilerAnalysis)
			if current.unknown {
				effect = "Unknown"
			}
			for _, callee := range current.callees {
				child := results[callee].Effect
				if child == "Allocates" {
					effect, origin = "Allocates", string(FactOriginDerivedCallEffect)
					break
				}
				if child == "Unknown" && rank[effect] < rank["Unknown"] {
					effect = "Unknown"
				}
			}
			if results[key].Effect != effect || results[key].Origin != origin {
				summary := results[key]
				summary.Effect, summary.Origin = effect, origin
				results[key] = summary
				changed = true
			}
		}
	}
	summarize := func(fn FunctionDecl) SemanticModuleEffectSummary {
		return results[discover(fn)]
	}
	cache := results
	var summaries []SemanticModuleEffectSummary
	for _, fn := range module.Functions {
		summaries = append(summaries, summarize(fn))
	}
	for _, template := range module.Templates {
		if _, already := cache[evt1OperationEffectKey(template.Name, "template")]; already {
			continue
		}
		if effect, ok := env.operationEffects[evt1OperationEffectKey(template.Name, "template")]; ok {
			summaries = append(summaries, SemanticModuleEffectSummary{
				Operation: template.Name,
				Signature: "template",
				Effect:    effect.Effect,
				Origin:    string(FactOriginDeclaredEffect),
			})
		} else if effect, ok := env.operationEffects[template.Name]; ok {
			summaries = append(summaries, SemanticModuleEffectSummary{
				Operation: template.Name,
				Signature: "template",
				Effect:    effect.Effect,
				Origin:    string(FactOriginDeclaredEffect),
			})
		}
	}
	for _, declared := range module.OperationEffects {
		if declared.Effect != "InvalidatesBorrows" {
			continue
		}
		signature := declared.Signature
		if signature == "" {
			if env.templates[declared.Operation].Name != "" {
				signature = "template"
			} else if candidates := env.functions[declared.Operation]; len(candidates) == 1 {
				signature = evt1FunctionParamSignature(candidates[0])
			}
		}
		summaries = append(summaries, SemanticModuleEffectSummary{Operation: declared.Operation, Signature: signature, Effect: declared.Effect, Resource: declared.Resource, Origin: string(FactOriginDeclaredEffect)})
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Operation != summaries[j].Operation {
			return summaries[i].Operation < summaries[j].Operation
		}
		if summaries[i].Signature != summaries[j].Signature {
			return summaries[i].Signature < summaries[j].Signature
		}
		return summaries[i].Effect < summaries[j].Effect
	})
	return summaries
}
