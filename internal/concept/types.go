package concept

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// CompilerID is the stable identity of the active Concept Stage 0 compiler.
const CompilerID = "concept-evt1-stage0-go"

type TypeKind string

const (
	TypeBuiltin       TypeKind = "builtin"
	TypeEnum          TypeKind = "enum"
	TypeStruct        TypeKind = "struct"
	TypePointer       TypeKind = "pointer"
	TypeArray         TypeKind = "array"
	TypeNDArray       TypeKind = "ndarray"
	TypeLayout        TypeKind = "layout"
	TypeStream        TypeKind = "stream"
	TypeSpan          TypeKind = "span"
	TypeRange         TypeKind = "range"
	TypeTensor        TypeKind = "tensor"
	TypeDyn           TypeKind = "dyn"
	TypeConceptParam  TypeKind = "concept_param"
	TypeApplied       TypeKind = "applied"
	TypeTemplateValue TypeKind = "template_value"
	TypeAsync         TypeKind = "async"
	TypeInferred      TypeKind = "inferred"
	TypeCallable      TypeKind = "callable"
	TypeCallback      TypeKind = "callback"
	TypeAddress       TypeKind = "address"
	TypeTypedStorage  TypeKind = "typed_storage"
	TypeHandle        TypeKind = "handle"
)

type StorageKind string

const (
	StorageArray   StorageKind = "array"
	StorageNDArray StorageKind = "ndarray"
	StorageRaw     StorageKind = "raw"
	StorageSparse  StorageKind = "sparse"
)

type StorageDimension struct {
	Extent       int    `json:"extent,omitempty"`
	Runtime      bool   `json:"runtime,omitempty"`
	Dependencies []Type `json:"dependencies,omitempty"`
	Expression   string `json:"expression"`
	Expr         Expr   `json:"-"`
}

type Type struct {
	Name                string              `json:"name"`
	Kind                TypeKind            `json:"kind"`
	FloatRepresentation FloatRepresentation `json:"float_representation,omitempty"`
	Ownership           string              `json:"ownership,omitempty"`
	Const               bool                `json:"const,omitempty"`
	Scoped              bool                `json:"scoped,omitempty"`
	Imported            bool                `json:"imported,omitempty"`
	Unsafe              bool                `json:"unsafe,omitempty"`
	PointerTo           *Type               `json:"pointer_to,omitempty"`
	TypeArgs            []Type              `json:"type_args,omitempty"`
	Application         *GenericApplication `json:"generic_application,omitempty"`
	TensorRank          int                 `json:"tensor_rank,omitempty"`
	TensorSpelling      string              `json:"-"`
	AsyncOrigin         string              `json:"async_origin,omitempty"`
	CallableParams      []Type              `json:"callable_params,omitempty"`
	CallableResult      *Type               `json:"callable_result,omitempty"`
	CallableID          string              `json:"callable_id,omitempty"`
	CallableMutable     bool                `json:"callable_mutable,omitempty"`
	CallableConsumes    bool                `json:"callable_consumes,omitempty"`
	CallableCopyable    bool                `json:"callable_copyable,omitempty"`
	CallableHasDrop     bool                `json:"callable_has_drop,omitempty"`
	CallableProvenance  string              `json:"callable_provenance,omitempty"`
	ArrayElem           *Type               `json:"array_elem,omitempty"`
	ArrayLength         int                 `json:"array_length,omitempty"`
	ArrayLengthExpr     Expr                `json:"-"`
	StorageKind         StorageKind         `json:"storage_kind,omitempty"`
	Shape               []StorageDimension  `json:"shape,omitempty"`
	Contiguous          bool                `json:"contiguous,omitempty"`
	Layout              string              `json:"layout,omitempty"`
	Column              bool                `json:"column,omitempty"`
	Quantity            *QuantityDimension  `json:"quantity,omitempty"`
	Span                Span                `json:"span"`
}

func (t Type) String() string {
	var parts []string
	if t.Unsafe {
		parts = append(parts, "unsafe")
	}
	if t.Imported {
		parts = append(parts, "imported")
	}
	if t.Scoped {
		parts = append(parts, "scoped")
	}
	if t.Ownership != "" {
		parts = append(parts, t.Ownership)
	}
	if t.Const {
		parts = append(parts, "const")
	}
	base := t.Name
	if t.Application != nil {
		base = t.Application.Type().String()
	}
	if t.Kind == TypeCallable || t.Kind == TypeCallback {
		var params []string
		for _, param := range t.CallableParams {
			params = append(params, param.String())
		}
		result := "void"
		if t.CallableResult != nil {
			result = t.CallableResult.String()
		}
		if t.Kind == TypeCallback {
			base = "callback<" + strings.Join(params, ", ") + " -> " + result + ">"
		} else {
			base = t.CallableID
		}
	}
	if t.Kind == TypeDyn {
		base = "dyn " + t.Name
	}
	if t.PointerTo != nil {
		base = t.PointerTo.String() + "*"
	} else if t.ArrayElem != nil {
		if t.StorageKind != "" {
			dimensions := make([]string, 0, len(t.Shape))
			for _, dimension := range t.Shape {
				dimensions = append(dimensions, dimension.String())
			}
			base = fmt.Sprintf("%s<%s>[%s]", t.ArrayElem.String(), t.StorageKind, strings.Join(dimensions, ", "))
		} else {
			base = fmt.Sprintf("%s[%s]", t.ArrayElem.String(), evt1ArrayLengthString(t))
		}
	} else if t.Kind == TypeTensor && len(t.TypeArgs) == 1 {
		base = fmt.Sprintf("tensor<%s, %d>", t.TypeArgs[0].String(), t.TensorRank)
	} else if t.Quantity != nil {
		base = base + "<" + t.Quantity.String() + ">"
	} else if len(t.TypeArgs) > 0 {
		var args []string
		for _, arg := range t.TypeArgs {
			args = append(args, arg.String())
		}
		base = base + "<" + strings.Join(args, ", ") + ">"
	}
	parts = append(parts, base)
	return strings.Join(parts, " ")
}

func (t Type) Equal(other Type) bool {
	leftFloat, leftIsFloat := evt1FloatRepresentationInfo(t)
	rightFloat, rightIsFloat := evt1FloatRepresentationInfo(other)
	if leftIsFloat != rightIsFloat || (leftIsFloat && leftFloat.Representation != rightFloat.Representation) {
		return false
	}
	if !evt1GenericApplicationsEqual(t.Application, other.Application) {
		return false
	}
	if (t.Application == nil && t.Name != other.Name) ||
		t.Kind != other.Kind ||
		t.Ownership != other.Ownership ||
		t.Const != other.Const ||
		t.Scoped != other.Scoped ||
		t.Imported != other.Imported ||
		t.Unsafe != other.Unsafe ||
		len(t.TypeArgs) != len(other.TypeArgs) ||
		len(t.CallableParams) != len(other.CallableParams) ||
		t.CallableID != other.CallableID ||
		t.CallableMutable != other.CallableMutable ||
		t.CallableConsumes != other.CallableConsumes ||
		t.CallableCopyable != other.CallableCopyable ||
		t.CallableHasDrop != other.CallableHasDrop ||
		t.CallableProvenance != other.CallableProvenance ||
		t.TensorRank != other.TensorRank ||
		(t.Quantity == nil) != (other.Quantity == nil) ||
		t.StorageKind != other.StorageKind ||
		t.Column != other.Column ||
		len(t.Shape) != len(other.Shape) {
		return false
	}
	if t.Quantity != nil && !t.Quantity.Equal(*other.Quantity) {
		return false
	}
	for i := range t.TypeArgs {
		if !t.TypeArgs[i].Equal(other.TypeArgs[i]) {
			return false
		}
	}
	for i := range t.CallableParams {
		if !t.CallableParams[i].Equal(other.CallableParams[i]) {
			return false
		}
	}
	if (t.CallableResult == nil) != (other.CallableResult == nil) {
		return false
	}
	if t.CallableResult != nil && !t.CallableResult.Equal(*other.CallableResult) {
		return false
	}
	for i := range t.Shape {
		if t.Shape[i].String() != other.Shape[i].String() || !slices.EqualFunc(t.Shape[i].Dependencies, other.Shape[i].Dependencies, func(a, b Type) bool { return a.Equal(b) }) {
			return false
		}
	}
	if len(t.Shape) == 0 && t.ArrayLength != other.ArrayLength {
		return false
	}
	if t.PointerTo == nil || other.PointerTo == nil {
		if t.PointerTo != nil || other.PointerTo != nil {
			return false
		}
	} else if !t.PointerTo.Equal(*other.PointerTo) {
		return false
	}
	if t.ArrayElem == nil || other.ArrayElem == nil {
		return t.ArrayElem == nil && other.ArrayElem == nil
	}
	return t.ArrayElem.Equal(*other.ArrayElem)
}

func (d StorageDimension) String() string {
	if d.Expression != "" {
		return d.Expression
	}
	if d.Expr != nil {
		return evt1ExprIdentity(d.Expr)
	}
	return fmt.Sprintf("%d", d.Extent)
}

func (t Type) SameValueType(other Type) bool {
	a := t.valueType()
	b := other.valueType()
	return a.Equal(b)
}

func (t Type) valueType() Type {
	out := t
	out.Ownership = ""
	out.Const = false
	out.Scoped = false
	out.Imported = false
	out.Unsafe = false
	if out.PointerTo != nil {
		base := out.PointerTo.valueType()
		out.PointerTo = &base
	}
	if out.ArrayElem != nil {
		elem := out.ArrayElem.valueType()
		out.ArrayElem = &elem
	}
	return out
}

func (t Type) isBorrow() bool {
	return t.Ownership == "borrow"
}

func (t Type) isReference() bool {
	return t.Ownership == "ref"
}

func (t Type) isOwned() bool {
	return t.Ownership == "owned"
}

func (t Type) isBorrowLike() bool {
	return t.isBorrow() || t.isReference() || t.PointerTo != nil || t.Kind == TypeDyn
}

func (t Type) borrowBase() Type {
	if t.PointerTo != nil {
		base := *t.PointerTo
		base.Const = base.Const || t.Const
		return base.valueType()
	}
	return t.valueType()
}

type Field struct {
	Type        Type        `json:"type"`
	Name        string      `json:"name"`
	Attributes  []Attribute `json:"attributes,omitempty"`
	Visibility  string      `json:"visibility,omitempty"`
	Span        Span        `json:"span"`
	Initializer Expr        `json:"initializer,omitempty"`
}

// LayoutDecl is a zero-allocation semantic description of fixed memory
// geometry. Region offsets and extents are derived during semantic analysis.
type LayoutDecl struct {
	Name      string         `json:"name"`
	Regions   []LayoutRegion `json:"regions"`
	Size      int            `json:"size"`
	Alignment int            `json:"alignment"`
	Span      Span           `json:"span"`
}

type LayoutRegion struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name"`
	Type           Type   `json:"type"`
	RequestedAlign int    `json:"requested_alignment,omitempty"`
	ExplicitOffset *int   `json:"explicit_offset,omitempty"`
	Offset         int    `json:"offset,omitempty"`
	ByteExtent     int    `json:"byte_extent,omitempty"`
	Alignment      int    `json:"alignment,omitempty"`
	Span           Span   `json:"span"`
}

type StreamDecl struct {
	Name       string          `json:"name"`
	LayoutName string          `json:"layout_name"`
	Channels   []StreamChannel `json:"channels"`
	Span       Span            `json:"span"`
}

type StreamChannel struct {
	Name       string `json:"name"`
	RegionName string `json:"region_name"`
	RegionID   string `json:"region_id,omitempty"`
	Type       Type   `json:"type,omitempty"`
	Span       Span   `json:"span"`
}

type StructDecl struct {
	Name                       string              `json:"name"`
	Application                *GenericApplication `json:"generic_application,omitempty"`
	BitsRepresentation         string              `json:"bits_representation,omitempty"`
	BitFields                  []BitFieldDecl      `json:"bit_fields,omitempty"`
	Module                     string              `json:"module,omitempty"`
	Attributes                 []Attribute         `json:"attributes,omitempty"`
	Immovable                  bool                `json:"immovable"`
	Record                     bool                `json:"record"`
	Ref                        bool                `json:"ref,omitempty"`
	Class                      bool                `json:"class,omitempty"`
	Table                      bool                `json:"table,omitempty"`
	TableSized                 bool                `json:"table_sized,omitempty"`
	TableCardinalityExpression string              `json:"table_cardinality_expression,omitempty"`
	TableCardinality           int                 `json:"table_cardinality,omitempty"`
	Fields                     []Field             `json:"fields"`
	Methods                    []FunctionDecl      `json:"methods,omitempty"`
	Span                       Span                `json:"span"`
	RecordSpan                 Span                `json:"record_span,omitempty"`
}

// BitFieldDecl describes a value projection. End is inclusive; no C bitfield
// layout or implicit device access is involved.
type BitFieldDecl struct {
	Name  string `json:"name"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Span  Span   `json:"span"`
}

type VariantDecl struct {
	Name       string      `json:"name"`
	Attributes []Attribute `json:"attributes,omitempty"`
	Payload    []Field     `json:"payload,omitempty"`
	Tag        int         `json:"tag"`
	Span       Span        `json:"span"`
}

type EnumDecl struct {
	Name       string        `json:"name"`
	Module     string        `json:"module,omitempty"`
	Attributes []Attribute   `json:"attributes,omitempty"`
	Variants   []VariantDecl `json:"variants"`
	Span       Span          `json:"span"`
}

type Param struct {
	Type Type   `json:"type"`
	Name string `json:"name"`
	Span Span   `json:"span"`
}

type ConceptRequirement interface {
	evt1ConceptRequirement()
	requirementSpan() Span
}

type OperationRequirement struct {
	ReturnType    Type               `json:"return_type"`
	Name          string             `json:"name"`
	Params        []Param            `json:"params,omitempty"`
	GenericParams []GenericParameter `json:"generic_params,omitempty"`
	Span          Span               `json:"span"`
}

func (*OperationRequirement) evt1ConceptRequirement() {}
func (r *OperationRequirement) requirementSpan() Span { return r.Span }

type PrerequisiteRequirement struct {
	ConceptName string               `json:"concept_name"`
	TypeArg     Type                 `json:"type_arg"`
	TypeArgs    []Type               `json:"type_args,omitempty"`
	Arguments   []ConceptArgumentRef `json:"arguments,omitempty"`
	Span        Span                 `json:"span"`
}

func (*PrerequisiteRequirement) evt1ConceptRequirement() {}
func (r *PrerequisiteRequirement) requirementSpan() Span { return r.Span }

type CompilerAnalysisRequirement struct {
	Analysis    string               `json:"analysis"`
	TypeArgs    []Type               `json:"type_args,omitempty"`
	SubjectArgs []SemanticSubjectRef `json:"subject_args,omitempty"`
	Parameters  []int                `json:"parameters,omitempty"`
	Span        Span                 `json:"span"`
}

type FieldRequirement struct {
	Type     Type   `json:"type"`
	Name     string `json:"name"`
	Readonly bool   `json:"readonly,omitempty"`
	Span     Span   `json:"span"`
}

func (*FieldRequirement) evt1ConceptRequirement() {}
func (r *FieldRequirement) requirementSpan() Span { return r.Span }

type SemanticSubjectRef struct {
	Name string `json:"name"`
	Span Span   `json:"span"`
}

// PredicateRequirement is `requires Predicate(D);`: a comptime function from
// declaration subjects to Verdict decides the requirement.
type PredicateRequirement struct {
	Predicate string               `json:"predicate"`
	Subjects  []SemanticSubjectRef `json:"subjects"`
	Span      Span                 `json:"span"`
}

func (*PredicateRequirement) evt1ConceptRequirement() {}
func (r *PredicateRequirement) requirementSpan() Span { return r.Span }

func (*CompilerAnalysisRequirement) evt1ConceptRequirement() {}
func (r *CompilerAnalysisRequirement) requirementSpan() Span { return r.Span }

type ConceptDecl struct {
	Name         string               `json:"name"`
	Innate       bool                 `json:"innate,omitempty"`
	Attributes   []Attribute          `json:"attributes,omitempty"`
	Module       string               `json:"-"`
	TypeParam    string               `json:"type_param"`
	Parameters   []GenericParameter   `json:"parameters,omitempty"`
	Requirements []ConceptRequirement `json:"requirements,omitempty"`
	Interface    bool                 `json:"interface,omitempty"`
	Span         Span                 `json:"span"`
}

type ConceptAssertion struct {
	ConceptName  string               `json:"concept_name"`
	ConcreteType Type                 `json:"concrete_type"`
	TypeArgs     []Type               `json:"type_args,omitempty"`
	Arguments    []ConceptArgumentRef `json:"-"`
	Span         Span                 `json:"span"`
}

// ConceptArgumentRef retains the syntactic category until semantic binding.
// Declaration names resolve to bound DeclarationSubject identities, never Type.
type ConceptArgumentRef struct {
	Kind        string `json:"kind"`
	Type        Type   `json:"type,omitempty"`
	Declaration string `json:"declaration,omitempty"`
	Span        Span   `json:"span"`
}

type TemplateConstraint struct {
	ConceptName string `json:"concept_name"`
	TypeArg     Type   `json:"type_arg"`
	TypeArgs    []Type `json:"type_args,omitempty"`
	Span        Span   `json:"span"`
}

type TemplateDecl struct {
	Comptime       bool               `json:"comptime,omitempty"`
	RecursionBound int                `json:"recursion_bound,omitempty"`
	Async          bool               `json:"async,omitempty"`
	Module         string             `json:"-"`
	Name           string             `json:"name"`
	Parameters     []GenericParameter `json:"parameters,omitempty"`
	TypeParam      string             `json:"type_param"`
	TypeParamSpan  Span               `json:"type_param_span"`
	Constraint     TemplateConstraint `json:"constraint"`
	ReturnType     Type               `json:"return_type"`
	Params         []Param            `json:"params,omitempty"`
	Body           *Block             `json:"body,omitempty"`
	Span           Span               `json:"span"`
}

type GenericParameter struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// DeclarationKind narrows a declaration parameter to one kind, such as
	// FieldDeclaration; innate concepts apply to every declaration of it.
	DeclarationKind string `json:"declaration_kind,omitempty"`
	ValueType       Type   `json:"value_type,omitempty"`
	Span            Span   `json:"span"`
}

type GenericTypeDecl struct {
	Name       string
	Module     string
	Parameters []GenericParameter
	Constraint TemplateConstraint
	Struct     StructDecl
	Span       Span
}

type FunctionDecl struct {
	Comptime bool `json:"comptime,omitempty"`
	// RecursionBound is a comptime function's `bounded(N)`: the most
	// activations of it that may be live at once. Zero forbids recursion.
	RecursionBound int              `json:"recursion_bound,omitempty"`
	Async          bool             `json:"async,omitempty"`
	Attributes     []Attribute      `json:"attributes,omitempty"`
	Name           string           `json:"name"`
	ReturnType     Type             `json:"return_type"`
	Params         []Param          `json:"params,omitempty"`
	Body           *Block           `json:"body,omitempty"`
	MethodOf       string           `json:"method_of,omitempty"`
	Visibility     string           `json:"visibility,omitempty"`
	ExternABI      string           `json:"extern_abi,omitempty"`
	Module         string           `json:"module,omitempty"`
	Span           Span             `json:"span"`
	Generated      *GeneratedOrigin `json:"generated,omitempty"`
}

type OperationEffectDecl struct {
	Effect    string `json:"effect"`
	Operation string `json:"operation"`
	Resource  string `json:"resource,omitempty"`
	Signature string `json:"signature,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Module    string `json:"module,omitempty"`
	Span      Span   `json:"span"`
}

// ForeignContractDecl binds bounded semantic authority to one native ABI
// declaration. It is compile-time-only: no contract record is emitted into the
// generated program.
type ForeignContractDecl struct {
	Name           string `json:"name"`
	Module         string `json:"module"`
	Operation      string `json:"operation"`
	AddressSpace   Type   `json:"address_space"`
	ExtentParam    string `json:"extent_parameter"`
	AlignmentParam string `json:"alignment_parameter"`
	HostAccessible bool   `json:"host_accessible,omitempty"`
	Allocates      bool   `json:"allocates,omitempty"`
	NonNullResult  bool   `json:"non_null_result,omitempty"`
	NoThrow        bool   `json:"no_throw,omitempty"`
	Blocks         bool   `json:"blocks,omitempty"`
	ReleasesParam  string `json:"releases_parameter,omitempty"`
	SourcePath     string `json:"source_path,omitempty"`
	Span           Span   `json:"span"`
}

// Attribute is bounded tooling metadata attached to an ordinary function.
// EVT1 R6a deliberately does not expose a runtime annotation or reflection
// object; later compiler/tooling stages consume this source-ordered record.
type Attribute struct {
	Name string `json:"name"`
	Args []Expr `json:"args,omitempty"`
	Span Span   `json:"span"`
}

// AwaitExpr is retained as source-level semantic intent until the dedicated
// async state-machine lowering pass. Both lexical spellings normalize here.
type AwaitExpr struct {
	Value      Expr `json:"value"`
	ResultType Type `json:"result_type,omitempty"`
	Span       Span `json:"span"`
}

func (*AwaitExpr) evt1Expr()        {}
func (e *AwaitExpr) exprSpan() Span { return e.Span }

type ComptimeDecl struct {
	Type  Type   `json:"type"`
	Name  string `json:"name"`
	Value Expr   `json:"value"`
	Span  Span   `json:"span"`
}

type StaticAssert struct {
	Condition Expr `json:"condition"`
	Message   Expr `json:"message,omitempty"`
	Span      Span `json:"span"`
}

// TypeAliasDecl binds a source name to the exact static value type of an
// unevaluated expression. Exact callable typing deliberately keeps this surface module-scoped:
// it is a compile-time name, not a runtime reflection object.
type TypeAliasDecl struct {
	Name         string `json:"name"`
	Spelling     string `json:"spelling"`
	Query        Expr   `json:"query"`
	ResolvedType Type   `json:"resolved_type,omitempty"`
	Span         Span   `json:"span"`
}

type Module struct {
	// innateAuthority admits `innate concept`; only the compiler's embedded
	// innate module is compiled with it.
	innateAuthority bool

	Path               string              `json:"path"`
	Name               string              `json:"name,omitempty"`
	Profile            string              `json:"profile"`
	Imports            []string            `json:"imports,omitempty"`
	ReflectionRequests []ReflectionRequest `json:"reflection_requests,omitempty"`
	ReflectionResults  []TypeInfo          `json:"reflection_results,omitempty"`
	Generators         []GeneratorDecl     `json:"generators,omitempty"`
	GenerationRequests []GenerationRequest `json:"generation_requests,omitempty"`
	// NamespaceSymbols records source-level symbol organization independently
	// of module identity. Namespaces erase before lowering and never create
	// runtime metadata or an import edge.
	NamespaceSymbols []NamespaceSymbol     `json:"namespace_symbols,omitempty"`
	TypeAliases      []TypeAliasDecl       `json:"type_aliases,omitempty"`
	Structs          []StructDecl          `json:"structs,omitempty"`
	Layouts          []LayoutDecl          `json:"layouts,omitempty"`
	Streams          []StreamDecl          `json:"streams,omitempty"`
	Enums            []EnumDecl            `json:"enums,omitempty"`
	Automata         []AutomataDecl        `json:"automata,omitempty"`
	Concepts         []ConceptDecl         `json:"concepts,omitempty"`
	Assertions       []ConceptAssertion    `json:"assertions,omitempty"`
	ComptimeDecls    []ComptimeDecl        `json:"comptime_decls,omitempty"`
	StaticAsserts    []StaticAssert        `json:"static_asserts,omitempty"`
	Templates        []TemplateDecl        `json:"templates,omitempty"`
	GenericTypes     []GenericTypeDecl     `json:"generic_types,omitempty"`
	Functions        []FunctionDecl        `json:"functions,omitempty"`
	ComptimeFns      []FunctionDecl        `json:"comptime_functions,omitempty"`
	OperationEffects []OperationEffectDecl `json:"operation_effects,omitempty"`
	ForeignContracts []ForeignContractDecl `json:"foreign_contracts,omitempty"`
	Handles          []HandleDecl          `json:"handles,omitempty"`
	// ImportedFactSummaries are compiler-derived value-result contracts loaded
	// from concept-module.v1. They are not source syntax and are never lowered
	// into runtime storage.
	ImportedFactSummaries []SemanticFunctionFactSummary `json:"imported_fact_summaries,omitempty"`
	// SharedAccessFacts are compiler-owned synchronization contracts transported
	// from dependency artifacts. Subject order is semantic and must be preserved.
	SharedAccessFacts []MIRSemanticFact `json:"shared_access_facts,omitempty"`
	// AccessSummaries are compiler-derived descriptions of storage and channel
	// accesses. They are semantic artifact data only and never become runtime
	// registries or backend state.
	AccessSummaries []MIRAccessEntry `json:"access_summaries,omitempty"`
	// ImportedFactAuthority records artifact-owned operations even when an older
	// artifact has no value summary. Consumers must degrade those results to
	// Unknown instead of re-deriving a stronger contract from the payload body.
	ImportedFactAuthority    []string                              `json:"-"`
	ImportedABIRequired      []string                              `json:"-"`
	ImportedABIEvidence      []NativeABIEvidence                   `json:"-"`
	ImportedHardwareEffects  []SemanticModuleHardwareEffectSummary `json:"-"`
	ImportedModuleIdentities []SemanticModuleDependency            `json:"-"` // verified import provenance, not source syntax
}

type NamespaceSymbol struct {
	Namespace string `json:"namespace"`
	Module    string `json:"module"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Span      Span   `json:"span"`
}

type Block struct {
	Statements []Statement `json:"statements,omitempty"`
	Span       Span        `json:"span"`
}

type IfStmt struct {
	Comptime  bool   `json:"comptime,omitempty"`
	Condition Expr   `json:"condition"`
	Then      Block  `json:"then"`
	Else      *Block `json:"else,omitempty"`
	Span      Span   `json:"span"`
}

func (*IfStmt) evt1Statement()        {}
func (s *IfStmt) statementSpan() Span { return s.Span }

func (*Block) evt1Statement()        {}
func (s *Block) statementSpan() Span { return s.Span }

type Statement interface {
	evt1Statement()
	statementSpan() Span
}

type VarDecl struct {
	Comptime     bool              `json:"comptime,omitempty"`
	Const        bool              `json:"const,omitempty"`
	Type         Type              `json:"type"`
	Name         string            `json:"name"`
	Value        Expr              `json:"value"`
	InlineTensor *InlineTensorDecl `json:"inline_tensor,omitempty"`
	Span         Span              `json:"span"`
	ConstSpan    Span              `json:"const_span,omitempty"`
}

// InlineTensorDecl retains the source identity of shaped tensor declaration
// sugar while semantic analysis derives its ordinary fixed ndarray backing.
type InlineTensorDecl struct {
	Spelling        string             `json:"spelling"`
	Shape           []StorageDimension `json:"shape"`
	BackingType     Type               `json:"backing_type"`
	BackingID       string             `json:"backing_id"`
	InitializerKind string             `json:"initializer_kind"`
	Facts           *TensorViewFacts   `json:"facts,omitempty"`
}

func (*VarDecl) evt1Statement()        {}
func (s *VarDecl) statementSpan() Span { return s.Span }

type InstanceDecl struct {
	AutomataName string `json:"automata_name"`
	Name         string `json:"name"`
	StateArgs    []Expr `json:"state_args,omitempty"`
	Span         Span   `json:"span"`
}

type TransitionStmt struct {
	Target string `json:"target"`
	Span   Span   `json:"span"`
}

// YieldStmt ends the current explicit machine Step while preserving the
// machine's current state tag. It never denotes a value or continuation.
type YieldStmt struct {
	Span Span `json:"span"`
}

func (*YieldStmt) evt1Statement()        {}
func (s *YieldStmt) statementSpan() Span { return s.Span }

// PushMachineStmt replaces the active Step with an explicit child-frame push.
// ResumeState is the caller state restored by the eventual semantic pop.
type PushMachineStmt struct {
	Machine     string `json:"machine"`
	ResumeState string `json:"resume_state"`
	Span        Span   `json:"span"`
}

func (*PushMachineStmt) evt1Statement()        {}
func (s *PushMachineStmt) statementSpan() Span { return s.Span }

type MachineCompleteStmt struct {
	Kind      string `json:"kind"` // neutral, success, or failure
	Operation string `json:"operation"`
	Value     Expr   `json:"value,omitempty"`
	Span      Span   `json:"span"`
}

func (*MachineCompleteStmt) evt1Statement()        {}
func (s *MachineCompleteStmt) statementSpan() Span { return s.Span }

func (*TransitionStmt) evt1Statement()        {}
func (s *TransitionStmt) statementSpan() Span { return s.Span }

// TransitionMatchStmt retains ordinary enum-pattern structure while making
// every selected arm a Step-ending state transition.
type TransitionMatchStmt struct {
	Subject Expr                 `json:"subject"`
	Arms    []TransitionMatchArm `json:"arms"`
	Span    Span                 `json:"span"`
}

// TransitionMatchArm is one arm of a transition match. Arms are tried in
// declaration order: a guarded arm is taken only when its pattern matches and
// its guard is true, so every variant needs a final unguarded arm.
type TransitionMatchArm struct {
	Pattern Pattern `json:"pattern"`
	Guard   Expr    `json:"guard,omitempty"`
	Target  string  `json:"target"`
	Span    Span    `json:"span"`
}

// OnStmt is one input reaction in a state of an automata declared `with
// input`. The reactions of a state form an unordered set: for the incoming
// variant every non-fallback guard is evaluated; exactly one true guard is
// taken, more than one is Ambiguous, and none falls back to the variant's
// `on P otherwise`, then the state's `otherwise`, then Unhandled.
type OnStmt struct {
	Pattern   Pattern `json:"pattern"`
	Guard     Expr    `json:"guard,omitempty"`
	Otherwise bool    `json:"otherwise,omitempty"`
	// CatchAll marks the state-level `otherwise => ...` reaction.
	CatchAll bool  `json:"catch_all,omitempty"`
	Body     Block `json:"body"`
	// Target is set for the `=> State;` short form, whose Body is the
	// equivalent `transition State;`.
	Target string `json:"target,omitempty"`
	Span   Span   `json:"span"`
}

func (*OnStmt) evt1Statement()        {}
func (s *OnStmt) statementSpan() Span { return s.Span }

func (*TransitionMatchStmt) evt1Statement()        {}
func (s *TransitionMatchStmt) statementSpan() Span { return s.Span }

// TransitionDecideStmt is a declaration-ordered hardmax over guarded,
// statically-known candidates. ScoreType is filled by semantic validation.
type TransitionDecideStmt struct {
	Candidates []ScoredCandidate `json:"candidates"`
	ScoreType  Type              `json:"score_type"`
	Span       Span              `json:"span"`
}

// ScoredCandidate is shared by decide and infer; the enclosing operation
// determines whether Identity names a state target or an enum candidate.
type ScoredCandidate struct {
	Identity         string `json:"identity"`
	Guard            Expr   `json:"guard,omitempty"`
	Score            Expr   `json:"score"`
	DeclarationOrder int    `json:"declaration_order"`
	Span             Span   `json:"span"`
}

type InferExpr struct {
	Candidates    []ScoredCandidate `json:"candidates"`
	CandidateType Type              `json:"candidate_type,omitempty"`
	Span          Span              `json:"span"`
}

// DecideExpr selects one payload-free enum candidate by the greatest enabled
// score. Equal scores retain the first candidate in source order.
type DecideExpr struct {
	Candidates    []ScoredCandidate `json:"candidates"`
	CandidateType Type              `json:"candidate_type,omitempty"`
	ScoreType     Type              `json:"score_type,omitempty"`
	Span          Span              `json:"span"`
}

func (*DecideExpr) evt1Expr()        {}
func (e *DecideExpr) exprSpan() Span { return e.Span }

func (*InferExpr) evt1Expr()        {}
func (e *InferExpr) exprSpan() Span { return e.Span }

type TransitionInferStmt struct {
	Candidates []ScoredCandidate `json:"candidates"`
	Policy     string            `json:"policy"`
	Span       Span              `json:"span"`
}

func (*TransitionInferStmt) evt1Statement()        {}
func (s *TransitionInferStmt) statementSpan() Span { return s.Span }

func (*TransitionDecideStmt) evt1Statement()        {}
func (s *TransitionDecideStmt) statementSpan() Span { return s.Span }

func (*InstanceDecl) evt1Statement()        {}
func (s *InstanceDecl) statementSpan() Span { return s.Span }

type AssignStmt struct {
	Target     Expr            `json:"target"`
	Value      Expr            `json:"value"`
	CompoundOp string          `json:"compound_op,omitempty"`
	Tensor     *TensorSemantic `json:"tensor,omitempty"`
	Span       Span            `json:"span"`
}

func (*AssignStmt) evt1Statement()        {}
func (s *AssignStmt) statementSpan() Span { return s.Span }

type ReturnStmt struct {
	Value Expr `json:"value,omitempty"`
	Span  Span `json:"span"`
}

func (*ReturnStmt) evt1Statement()        {}
func (s *ReturnStmt) statementSpan() Span { return s.Span }

type ExprStmt struct {
	Value   Expr `json:"value"`
	Discard bool `json:"discard,omitempty"`
	Span    Span `json:"span"`
}

// AsmStmt is an explicitly unsafe, architecture-bound machine escape hatch.
// Operands are ordered, typed register values; control remains local.
type AsmStmt struct {
	Architecture string       `json:"architecture"`
	Template     string       `json:"template"`
	Operands     []AsmOperand `json:"operands"`
	Clobbers     []string     `json:"clobbers,omitempty"`
	MemoryEffect string       `json:"memory_effect"`
	Span         Span         `json:"span"`
}

type AsmOperand struct {
	Mode     string `json:"mode"`
	Name     string `json:"name"`
	Type     Type   `json:"type"`
	Register string `json:"register"` // empty means backend-selected
}

func (*AsmStmt) evt1Statement()        {}
func (s *AsmStmt) statementSpan() Span { return s.Span }

// AssertStmt is runtime assertion sugar. It lowers to the same terminal panic
// primitive used by explicit failure escalation; it is not a testing API.
type AssertStmt struct {
	Condition Expr `json:"condition"`
	Reason    Expr `json:"reason,omitempty"`
	Span      Span `json:"span"`
}

func (*AssertStmt) evt1Statement()        {}
func (s *AssertStmt) statementSpan() Span { return s.Span }

// TryStmt is a lexical propagation boundary. Except arms are selected by the
// statically known Result error type of each ? expression in Body.
type TryStmt struct {
	Body   Block       `json:"body"`
	Except []ExceptArm `json:"except"`
	Span   Span        `json:"span"`
}

func (*TryStmt) evt1Statement()        {}
func (s *TryStmt) statementSpan() Span { return s.Span }

type ExceptArm struct {
	ErrorType Type   `json:"error_type"`
	Binding   string `json:"binding"`
	Body      Block  `json:"body"`
	Span      Span   `json:"span"`
}

func (*ExprStmt) evt1Statement()        {}
func (s *ExprStmt) statementSpan() Span { return s.Span }

type StaticAssertStmt struct {
	Condition Expr `json:"condition"`
	Message   Expr `json:"message,omitempty"`
	Span      Span `json:"span"`
}

func (*StaticAssertStmt) evt1Statement()        {}
func (s *StaticAssertStmt) statementSpan() Span { return s.Span }

type MatchStmt struct {
	Subject Expr           `json:"subject"`
	Arms    []StatementArm `json:"arms"`
	Span    Span           `json:"span"`
}

func (*MatchStmt) evt1Statement()        {}
func (s *MatchStmt) statementSpan() Span { return s.Span }

type StatementArm struct {
	Pattern Pattern `json:"pattern"`
	Block   Block   `json:"block"`
	Span    Span    `json:"span"`
}

type WhileStmt struct {
	Condition Expr   `json:"condition"`
	Bound     Expr   `json:"bound,omitempty"`
	Body      Block  `json:"body"`
	Else      *Block `json:"else,omitempty"`
	Span      Span   `json:"span"`
}

func (*WhileStmt) evt1Statement()        {}
func (s *WhileStmt) statementSpan() Span { return s.Span }

// ForeachStmt retains the explicit iterator contract selected by validation.
// IteratorType is empty only before semantic analysis.
type ForeachStmt struct {
	Comptime     bool   `json:"comptime,omitempty"`
	ItemType     Type   `json:"item_type"`
	ItemName     string `json:"item_name"`
	Source       Expr   `json:"source"`
	Body         Block  `json:"body"`
	SourceType   Type   `json:"source_type,omitempty"`
	IteratorType Type   `json:"iterator_type,omitempty"`
	ElementType  Type   `json:"element_type,omitempty"`
	SourceKind   string `json:"source_kind,omitempty"`
	Span         Span   `json:"span"`
}

func (*ForeachStmt) evt1Statement()        {}
func (s *ForeachStmt) statementSpan() Span { return s.Span }

type Pattern struct {
	EnumName    string      `json:"enum_name"`
	VariantName string      `json:"variant_name"`
	Bindings    []string    `json:"bindings,omitempty"`
	Literal     *IntLiteral `json:"literal,omitempty"`
	Wildcard    bool        `json:"wildcard,omitempty"`
	Span        Span        `json:"span"`
}

type Expr interface {
	evt1Expr()
	exprSpan() Span
}

// CastExpr is the sole semantic node for both `value as T` and
// `static_cast<T>(value)`; the surface spelling is intentionally discarded.
type CastExpr struct {
	Value      Expr   `json:"value"`
	Target     Type   `json:"target"`
	SourceType Type   `json:"source_type,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Span       Span   `json:"span"`
}

func (*CastExpr) evt1Expr()        {}
func (e *CastExpr) exprSpan() Span { return e.Span }

// InterpretExpr attaches an externally supplied quantity meaning to an
// identical scalar representation. It is separate from numeric CastExpr.
type InterpretExpr struct {
	Value      Expr `json:"value"`
	Target     Type `json:"target"`
	SourceType Type `json:"source_type,omitempty"`
	Span       Span `json:"span"`
}

func (*InterpretExpr) evt1Expr()        {}
func (e *InterpretExpr) exprSpan() Span { return e.Span }

type NameExpr struct {
	Name string `json:"name"`
	Span Span   `json:"span"`
}

func (*NameExpr) evt1Expr()        {}
func (e *NameExpr) exprSpan() Span { return e.Span }

// ComptimeValueExpr is an evaluator-produced binding initializer. It has no
// source syntax and preserves opaque reflected subjects without reparsing text.
type ComptimeValueExpr struct {
	Value Value `json:"value"`
	Span  Span  `json:"span"`
}

func (*ComptimeValueExpr) evt1Expr()        {}
func (e *ComptimeValueExpr) exprSpan() Span { return e.Span }

type IntLiteral struct {
	// Magnitude is the exact non-negative source magnitude. Negative is kept
	// separately so target typing can admit INT32_MIN without first overflowing
	// a signed parser representation.
	Magnitude    uint64 `json:"magnitude"`
	Negative     bool   `json:"negative,omitempty"`
	Unsigned     bool   `json:"unsigned,omitempty"`
	Lexeme       string `json:"lexeme,omitempty"`
	ResolvedType Type   `json:"resolved_type,omitempty"`
	Span         Span   `json:"span"`
}

func (*IntLiteral) evt1Expr()        {}
func (e *IntLiteral) exprSpan() Span { return e.Span }

type FloatLiteral struct {
	Value        float64 `json:"value"`
	ResolvedType Type    `json:"resolved_type,omitempty"`
	Span         Span    `json:"span"`
}

func (*FloatLiteral) evt1Expr()        {}
func (e *FloatLiteral) exprSpan() Span { return e.Span }

type StringLiteral struct {
	Value string `json:"value"`
	Span  Span   `json:"span"`
}

func (*StringLiteral) evt1Expr()        {}
func (e *StringLiteral) exprSpan() Span { return e.Span }

type BoolLiteral struct {
	Value bool `json:"value"`
	Span  Span `json:"span"`
}

func (*BoolLiteral) evt1Expr()        {}
func (e *BoolLiteral) exprSpan() Span { return e.Span }

type FieldExpr struct {
	Receiver        Expr   `json:"receiver"`
	Field           string `json:"field"`
	RegionID        string `json:"region_id,omitempty"`
	LayoutName      string `json:"layout_name,omitempty"`
	RegionOffset    int    `json:"region_offset,omitempty"`
	RegionExtent    int    `json:"region_extent,omitempty"`
	RegionAlignment int    `json:"region_alignment,omitempty"`
	DynInterface    string `json:"dyn_interface,omitempty"`
	DynReadonly     bool   `json:"dyn_readonly,omitempty"`
	AutomataStorage string `json:"automata_storage,omitempty"`
	Span            Span   `json:"span"`
}

func (*FieldExpr) evt1Expr()        {}
func (e *FieldExpr) exprSpan() Span { return e.Span }

type CallExpr struct {
	Callee string `json:"callee"`
	// Re-derived by ordinary validation; never trusted from an artifact.
	resolvedSignature    string           `json:"-"`
	MustUseResult        bool             `json:"must_use_result,omitempty"`
	InferredTemplateArgs []Type           `json:"inferred_template_args,omitempty"`
	Receiver             Expr             `json:"receiver,omitempty"`
	Member               bool             `json:"member,omitempty"`
	DynDispatch          bool             `json:"dyn_dispatch,omitempty"`
	DynInterface         string           `json:"dyn_interface,omitempty"`
	WitnessID            string           `json:"witness_id,omitempty"`
	Args                 []Expr           `json:"args,omitempty"`
	ConceptGoal          string           `json:"concept_goal,omitempty"`
	ConceptParameters    []int            `json:"concept_parameters,omitempty"`
	Intrinsic            string           `json:"intrinsic,omitempty"`
	SpanElementType      *Type            `json:"span_element_type,omitempty"`
	RegionID             string           `json:"region_id,omitempty"`
	BackingByteOffset    int              `json:"backing_byte_offset,omitempty"`
	BaseOffsetExpression string           `json:"base_offset_expression,omitempty"`
	LengthExpression     string           `json:"length_expression,omitempty"`
	ByteExtentExpression string           `json:"byte_extent_expression,omitempty"`
	Alignment            int              `json:"alignment,omitempty"`
	Mutability           string           `json:"mutability,omitempty"`
	ProvenanceKind       string           `json:"provenance_kind,omitempty"`
	ProvenanceScoped     bool             `json:"provenance_scoped,omitempty"`
	RuntimeBounds        bool             `json:"runtime_bounds,omitempty"`
	TensorFacts          *TensorViewFacts `json:"tensor_facts,omitempty"`
	CallableInvoke       bool             `json:"callable_invoke,omitempty"`
	CallableType         *Type            `json:"callable_type,omitempty"`
	Span                 Span             `json:"span"`
}

func (*CallExpr) evt1Expr()        {}
func (e *CallExpr) exprSpan() Span { return e.Span }

type TemplateCallExpr struct {
	Callee        string `json:"callee"`
	MustUseResult bool   `json:"must_use_result,omitempty"`
	TypeArg       Type   `json:"type_arg"` // first argument, retained for artifact compatibility
	TypeArgs      []Type `json:"type_args,omitempty"`
	Args          []Expr `json:"args,omitempty"`
	ResolvedType  Type   `json:"resolved_type,omitempty"`
	Span          Span   `json:"span"`
}

func (*TemplateCallExpr) evt1Expr()        {}
func (e *TemplateCallExpr) exprSpan() Span { return e.Span }

type BinaryExpr struct {
	IntegerRange         *LocalIntegerProof `json:"-"`
	OperationID          string             `json:"-"`
	Op                   string             `json:"op"`
	Left                 Expr               `json:"left"`
	Right                Expr               `json:"right"`
	UnitScaleNumerator   int                `json:"unit_scale_numerator,omitempty"`
	UnitScaleDenominator int                `json:"unit_scale_denominator,omitempty"`
	Tensor               *TensorSemantic    `json:"tensor,omitempty"`
	ResolvedType         Type               `json:"resolved_type,omitempty"`
	Span                 Span               `json:"span"`
}

func (*BinaryExpr) evt1Expr()        {}
func (e *BinaryExpr) exprSpan() Span { return e.Span }

type UnaryExpr struct {
	Op    string `json:"op"`
	Value Expr   `json:"value"`
	Span  Span   `json:"span"`
}

func (*UnaryExpr) evt1Expr()        {}
func (e *UnaryExpr) exprSpan() Span { return e.Span }

type MoveExpr struct {
	Value Expr `json:"value"`
	Span  Span `json:"span"`
}

func (*MoveExpr) evt1Expr()        {}
func (e *MoveExpr) exprSpan() Span { return e.Span }

type RefExpr struct {
	checkedBorrow       *checkedBorrowOrigin
	Value               Expr   `json:"value"`
	Const               bool   `json:"const,omitempty"`
	DynInterface        string `json:"dyn_interface,omitempty"`
	DynConcrete         Type   `json:"dyn_concrete,omitempty"`
	DynProvenance       string `json:"dyn_provenance,omitempty"`
	DynScoped           bool   `json:"dyn_scoped,omitempty"`
	WitnessID           string `json:"witness_id,omitempty"`
	CallbackErase       bool   `json:"callback_erase,omitempty"`
	CallbackCallable    string `json:"callback_callable,omitempty"`
	CallbackEnvironment string `json:"callback_environment,omitempty"`
	CallbackType        *Type  `json:"callback_type,omitempty"`
	Span                Span   `json:"span"`
}

func (*RefExpr) evt1Expr()        {}
func (e *RefExpr) exprSpan() Span { return e.Span }

type BindExpr struct {
	Source           Expr   `json:"source"`
	BindKind         string `json:"bind_kind,omitempty"`
	LayoutName       string `json:"layout_name,omitempty"`
	TargetType       Type   `json:"target_type,omitempty"`
	SourceType       Type   `json:"source_type,omitempty"`
	RuntimeCheck     bool   `json:"runtime_check,omitempty"`
	ProvenanceKind   string `json:"provenance_kind,omitempty"`
	ProvenanceScoped bool   `json:"provenance_scoped,omitempty"`
	Span             Span   `json:"span"`
}

func (*BindExpr) evt1Expr()        {}
func (e *BindExpr) exprSpan() Span { return e.Span }

type ConstructExpr struct {
	EnumName     string `json:"enum_name"`
	VariantName  string `json:"variant_name"`
	Args         []Expr `json:"args,omitempty"`
	ResolvedType Type   `json:"resolved_type,omitempty"`
	Span         Span   `json:"span"`
}

func (*ConstructExpr) evt1Expr()        {}
func (e *ConstructExpr) exprSpan() Span { return e.Span }

type StructConstructExpr struct {
	StructName string `json:"struct_name"`
	// StructType retains the applied type algebra for generic construction.
	// StructName is the resolved nominal lookup/lowering identity.
	StructType      Type         `json:"struct_type,omitempty"`
	Args            []Expr       `json:"args,omitempty"`
	ArgNames        []string     `json:"arg_names,omitempty"`
	GeneratedFields *ForeachStmt `json:"generated_fields,omitempty"`
	Span            Span         `json:"span"`
}

func (*StructConstructExpr) evt1Expr()        {}
func (e *StructConstructExpr) exprSpan() Span { return e.Span }

type FieldUpdate struct {
	Name     string `json:"name"`
	NameSpan Span   `json:"name_span"`
	Value    Expr   `json:"value"`
}

type WithExpr struct {
	Base    Expr          `json:"base"`
	Updates []FieldUpdate `json:"updates"`
	Span    Span          `json:"span"`
}

type CaptureKind string

const (
	CaptureCopy     CaptureKind = "Copy"
	CaptureMove     CaptureKind = "Move"
	CaptureRef      CaptureKind = "Ref"
	CaptureRefConst CaptureKind = "RefConst"
)

type CaptureBinding struct {
	Name       string      `json:"name"`
	Kind       CaptureKind `json:"kind"`
	Source     Expr        `json:"source_expr,omitempty"`
	Type       Type        `json:"type,omitempty"`
	Provenance string      `json:"provenance,omitempty"`
	Mutable    bool        `json:"mutable"`
	Ordinal    int         `json:"ordinal"`
	Span       Span        `json:"span"`
}

type CallableExpr struct {
	Params          []Param          `json:"params,omitempty"`
	Captures        []CaptureBinding `json:"captures,omitempty"`
	Body            Block            `json:"body"`
	Identity        string           `json:"identity,omitempty"`
	EnvironmentID   string           `json:"environment_id,omitempty"`
	ResultType      Type             `json:"result_type,omitempty"`
	RequiresMutable bool             `json:"requires_mutable,omitempty"`
	Consumes        bool             `json:"consumes,omitempty"`
	Ordinal         int              `json:"ordinal"`
	Span            Span             `json:"span"`
}

func (*CallableExpr) evt1Expr()        {}
func (e *CallableExpr) exprSpan() Span { return e.Span }

func (*WithExpr) evt1Expr()        {}
func (e *WithExpr) exprSpan() Span { return e.Span }

type ArrayLiteralExpr struct {
	Elements []Expr `json:"elements,omitempty"`
	Span     Span   `json:"span"`
}

func (*ArrayLiteralExpr) evt1Expr()        {}
func (e *ArrayLiteralExpr) exprSpan() Span { return e.Span }

// RepeatInitializer is initializer grammar, not an expression operator.
// ResolvedCount is filled by semantic validation while Value and Count retain
// compact source semantics for MIR, artifacts, and loop-based C11 lowering.
type RepeatInitializer struct {
	Value         Expr `json:"value"`
	Count         Expr `json:"count,omitempty"`
	ResolvedCount int  `json:"resolved_count,omitempty"`
	FillRemainder bool `json:"fill_remainder,omitempty"`
	Span          Span `json:"span"`
}

func (*RepeatInitializer) evt1Expr()        {}
func (e *RepeatInitializer) exprSpan() Span { return e.Span }

type IndexExpr struct {
	LocalBounds       *LocalBoundsProof `json:"-"`
	BoundsOperationID string            `json:"-"`
	// Recomputed by validation; never accepted as artifact-owned authority.
	BoundsProven     bool     `json:"-"`
	Base             Expr     `json:"base"`
	Index            Expr     `json:"index"` // first index retained for the legacy rank-1 evaluator
	Indices          []Expr   `json:"indices,omitempty"`
	SpanIndex        bool     `json:"span_index,omitempty"`
	SpanElementType  *Type    `json:"span_element_type,omitempty"`
	RegionID         string   `json:"region_id,omitempty"`
	LengthExpression string   `json:"length_expression,omitempty"`
	SpanMutability   string   `json:"span_mutability,omitempty"`
	SpanAlignment    int      `json:"span_alignment,omitempty"`
	ProvenanceKind   string   `json:"provenance_kind,omitempty"`
	ProvenanceScoped bool     `json:"provenance_scoped,omitempty"`
	TensorIndex      bool     `json:"tensor_index,omitempty"`
	InferenceIndex   bool     `json:"inference_index,omitempty"`
	CandidateTag     int      `json:"candidate_tag,omitempty"`
	SymbolicIndices  []string `json:"symbolic_indices,omitempty"`
	Span             Span     `json:"span"`
}

func (*IndexExpr) evt1Expr()        {}
func (e *IndexExpr) exprSpan() Span { return e.Span }

type MatchExpr struct {
	Subject      Expr      `json:"subject"`
	Arms         []ExprArm `json:"arms"`
	ExpectedType Type      `json:"expected_type,omitempty"`
	Span         Span      `json:"span"`
}

func (*MatchExpr) evt1Expr()        {}
func (e *MatchExpr) exprSpan() Span { return e.Span }

type ExprArm struct {
	Pattern Pattern `json:"pattern"`
	Value   Expr    `json:"value"`
	Span    Span    `json:"span"`
}

type IfExpr struct {
	Condition Expr `json:"condition"`
	Then      Expr `json:"then"`
	Else      Expr `json:"else"`
	Span      Span `json:"span"`
}

func (*IfExpr) evt1Expr()        {}
func (e *IfExpr) exprSpan() Span { return e.Span }

type ParenExpr struct {
	Value Expr `json:"value"`
	Span  Span `json:"span"`
}

type FailureExpr struct {
	Op           string `json:"op"` // ? propagates; ! escalates.
	Value        Expr   `json:"value"`
	Else         Expr   `json:"else,omitempty"`
	ResolvedType Type   `json:"resolved_type,omitempty"`
	Span         Span   `json:"span"`
}

func (*FailureExpr) evt1Expr()        {}
func (e *FailureExpr) exprSpan() Span { return e.Span }

func (*ParenExpr) evt1Expr()        {}
func (e *ParenExpr) exprSpan() Span { return e.Span }

type MIR struct {
	Schema            string                `json:"schema"`
	Module            string                `json:"module"`
	Profile           string                `json:"profile"`
	TypeAliases       []MIRTypeAlias        `json:"type_aliases,omitempty"`
	Structs           []MIRStruct           `json:"structs,omitempty"`
	Enums             []MIREnum             `json:"enums,omitempty"`
	Automata          []MIRAutomata         `json:"automata,omitempty"`
	Concepts          []MIRConcept          `json:"concepts,omitempty"`
	Assertions        []MIRAssertion        `json:"assertions,omitempty"`
	ComptimeDecls     []MIRComptimeDecl     `json:"comptime_decls,omitempty"`
	StaticAsserts     []MIRStaticAssert     `json:"static_asserts,omitempty"`
	Templates         []MIRTemplate         `json:"templates,omitempty"`
	Instances         []MIRInstance         `json:"instances,omitempty"`
	Functions         []MIRFunction         `json:"functions"`
	ComptimeFns       []MIRFunction         `json:"comptime_functions,omitempty"`
	SemanticProofs    []MIRSemanticProof    `json:"semantic_proofs,omitempty"`
	ProofGraphs       []ProofGraph          `json:"proof_graphs,omitempty"`
	SemanticFacts     []MIRSemanticFact     `json:"semantic_facts,omitempty"`
	AccessSummaries   []MIRAccessEntry      `json:"access_summaries,omitempty"`
	StorageTypes      []MIRStorageType      `json:"storage_types,omitempty"`
	Layouts           []MIRLayout           `json:"layouts,omitempty"`
	Streams           []MIRStream           `json:"streams,omitempty"`
	Witnesses         []MIRInterfaceWitness `json:"interface_witnesses,omitempty"`
	CallbackWitnesses []MIRCallbackWitness  `json:"callback_witnesses,omitempty"`
	Tests             []MIRTestDeclaration  `json:"test_declarations,omitempty"`
}

type MIRTestDeclaration struct {
	Function         string          `json:"function"`
	Kind             string          `json:"kind"`
	SourceSpan       Span            `json:"source_span"`
	Artifacts        []string        `json:"artifacts,omitempty"`
	TheoryParameters []TestParameter `json:"theory_parameters,omitempty"`
	Async            bool            `json:"async"`
	Foretold         bool            `json:"foretold"`
}

type MIRTypeAlias struct {
	Name                 string `json:"name"`
	ExactType            Type   `json:"exact_type"`
	Query                string `json:"query"`
	Unevaluated          bool   `json:"unevaluated"`
	CallableIdentity     string `json:"callable_identity"`
	EnvironmentIdentity  string `json:"environment_identity"`
	EnvironmentSize      int    `json:"environment_size"`
	EnvironmentAlignment int    `json:"environment_alignment"`
	Storage              string `json:"storage"`
	Dispatch             string `json:"dispatch"`
	NoAllocation         bool   `json:"no_allocation"`
	SourceSpan           Span   `json:"source_span"`
}

type MIRCallbackWitness struct {
	ID               string `json:"id"`
	ConcreteCallable string `json:"concrete_callable"`
	Signature        Type   `json:"signature"`
	Adapter          string `json:"adapter"`
	Environment      string `json:"environment"`
	NoAllocation     bool   `json:"no_allocation"`
}

type MIRInterfaceWitness struct {
	ID            string                  `json:"id"`
	Interface     string                  `json:"interface"`
	ConcreteType  string                  `json:"concrete_type"`
	Methods       []string                `json:"methods,omitempty"`
	AsyncMethods  []MIRAsyncWitnessMethod `json:"async_methods,omitempty"`
	FieldGetters  []string                `json:"field_getters,omitempty"`
	FieldSetters  []string                `json:"field_setters,omitempty"`
	Prerequisites []string                `json:"prerequisites,omitempty"`
	NoAllocation  bool                    `json:"no_allocation"`
}

// MIRAsyncWitnessMethod makes the ordinary callable normalization of an async
// interface entry inspectable. Runtime dispatch still uses the same witness
// table and returns the same concrete Async<T> value as a direct call.
type MIRAsyncWitnessMethod struct {
	Name            string `json:"name"`
	Signature       string `json:"signature"`
	ReturnType      Type   `json:"return_type"`
	EventualType    Type   `json:"eventual_type"`
	MachineIdentity string `json:"machine_identity"`
}

type MIRLayout struct {
	Name       string            `json:"name"`
	Size       int               `json:"size"`
	Alignment  int               `json:"alignment"`
	Regions    []MIRLayoutRegion `json:"regions"`
	SourceSpan Span              `json:"source_span"`
}

type MIRLayoutRegion struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Type         Type               `json:"type"`
	Offset       int                `json:"offset"`
	ByteExtent   int                `json:"byte_extent"`
	Alignment    int                `json:"alignment"`
	Shape        []StorageDimension `json:"shape,omitempty"`
	DisjointWith []string           `json:"disjoint_with,omitempty"`
}

type MIRStream struct {
	Name        string             `json:"name"`
	LayoutName  string             `json:"layout_name"`
	Channels    []MIRStreamChannel `json:"channels"`
	ZeroStorage bool               `json:"zero_storage"`
	SourceSpan  Span               `json:"source_span"`
}

type MIRStreamChannel struct {
	Name     string `json:"name"`
	RegionID string `json:"region_id"`
	Type     Type   `json:"type"`
}

type MIRStorageType struct {
	Type        Type               `json:"type"`
	ElementType Type               `json:"element_type"`
	StorageKind StorageKind        `json:"storage_kind"`
	Rank        int                `json:"rank"`
	Shape       []StorageDimension `json:"shape"`
	Contiguous  bool               `json:"contiguous"`
	Layout      string             `json:"layout"`
	Ownership   string             `json:"ownership"`
}

type MIRStruct struct {
	Name               string         `json:"name"`
	BitsRepresentation string         `json:"bits_representation,omitempty"`
	BitFields          []BitFieldDecl `json:"bit_fields,omitempty"`
	CName              string         `json:"c_name"`
	Immovable          bool           `json:"immovable"`
	Record             bool           `json:"record,omitempty"`
	Ref                bool           `json:"ref,omitempty"`
	Class              bool           `json:"class,omitempty"`
	Table              bool           `json:"table,omitempty"`
	TableSized         bool           `json:"table_sized,omitempty"`
	Cardinality        int            `json:"cardinality,omitempty"`
	Columnar           bool           `json:"columnar,omitempty"`
	Copyable           bool           `json:"copyable"`
	Movable            bool           `json:"movable"`
	HasDrop            bool           `json:"has_drop"`
	Fields             []MIRName      `json:"fields,omitempty"`
	SourceSpan         Span           `json:"source_span"`
}

type MIREnum struct {
	Name       string       `json:"name"`
	CName      string       `json:"c_name"`
	SourceSpan Span         `json:"source_span"`
	Variants   []MIRVariant `json:"variants"`
}

type MIRVariant struct {
	Name       string    `json:"name"`
	TagName    string    `json:"tag_name"`
	Payload    []MIRName `json:"payload,omitempty"`
	Tag        int       `json:"tag"`
	SourceSpan Span      `json:"source_span"`
}

type MIRName struct {
	Name       string `json:"name"`
	Type       Type   `json:"type"`
	Visibility string `json:"visibility,omitempty"`
}

type MIRConcept struct {
	Name         string                  `json:"name"`
	TypeParam    string                  `json:"type_param"`
	Parameters   []GenericParameter      `json:"parameters,omitempty"`
	Interface    bool                    `json:"interface,omitempty"`
	Requirements []MIRConceptRequirement `json:"requirements,omitempty"`
	SourceSpan   Span                    `json:"source_span"`
}

type MIRConceptRequirement struct {
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	ReturnType *Type     `json:"return_type,omitempty"`
	Params     []MIRName `json:"params,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	SourceSpan Span      `json:"source_span"`
}

type MIRAssertion struct {
	ConceptName  string `json:"concept_name"`
	ConcreteType Type   `json:"concrete_type"`
	Arguments    []Type `json:"arguments,omitempty"`
	Satisfied    bool   `json:"satisfied"`
	SourceSpan   Span   `json:"source_span"`
}

type MIRComptimeDecl struct {
	Name       string `json:"name"`
	Type       Type   `json:"type"`
	Value      string `json:"value"`
	SourceSpan Span   `json:"source_span"`
}

type MIRStaticAssert struct {
	Condition  string `json:"condition"`
	Message    string `json:"message,omitempty"`
	Satisfied  bool   `json:"satisfied"`
	SourceSpan Span   `json:"source_span"`
}

type MIRTemplateConstraint struct {
	ConceptName string `json:"concept_name"`
	TypeParam   string `json:"type_param"`
	Arguments   []Type `json:"arguments,omitempty"`
	SourceSpan  Span   `json:"source_span"`
}

type MIRClosureEntry struct {
	ConceptName string   `json:"concept_name"`
	Arguments   []Type   `json:"arguments,omitempty"`
	Path        []string `json:"path,omitempty"`
}

type MIRRequirementBinding struct {
	RequirementID string   `json:"requirement_id"`
	ConceptName   string   `json:"concept_name"`
	Name          string   `json:"name"`
	Signature     string   `json:"signature"`
	Path          []string `json:"path,omitempty"`
	Origin        string   `json:"origin,omitempty"`
	Effect        string   `json:"effect,omitempty"`
}

type MIRTemplate struct {
	Async        bool                    `json:"async,omitempty"`
	Name         string                  `json:"name"`
	TypeParam    string                  `json:"type_param"`
	Parameters   []GenericParameter      `json:"parameters,omitempty"`
	Constraint   MIRTemplateConstraint   `json:"constraint"`
	Closure      []MIRClosureEntry       `json:"closure,omitempty"`
	Requirements []MIRRequirementBinding `json:"requirements,omitempty"`
	ReturnType   Type                    `json:"return_type"`
	Params       []MIRName               `json:"params,omitempty"`
	Operations   []MIROperation          `json:"operations,omitempty"`
	SourceSpan   Span                    `json:"source_span"`
}

type MIRInstance struct {
	ParameterLengthMinima map[string]int64        `json:"parameter_length_minima,omitempty"`
	ID                    string                  `json:"id"`
	TemplateName          string                  `json:"template_name"`
	ConcreteType          Type                    `json:"concrete_type"`
	Arguments             []Type                  `json:"arguments,omitempty"`
	GeneratedSymbol       string                  `json:"generated_symbol"`
	ConstraintConcept     string                  `json:"constraint_concept"`
	Closure               []MIRClosureEntry       `json:"closure,omitempty"`
	RequirementBindings   []MIRRequirementBinding `json:"requirement_bindings,omitempty"`
	ReturnType            Type                    `json:"return_type"`
	Async                 *MIRAsyncFunction       `json:"async,omitempty"`
	Params                []MIRName               `json:"params,omitempty"`
	Operations            []MIROperation          `json:"operations,omitempty"`
	InvocationSpans       []Span                  `json:"invocation_spans,omitempty"`
	SourceSpan            Span                    `json:"source_span"`
}

type MIRFunction struct {
	Name string `json:"name"`
	// SemanticBody is the validated, typed control/dataflow input to EVT2.
	// The legacy MIR JSON is an inspectable summary, not a round-trippable IR.
	SemanticBody           *Block                       `json:"-"`
	DeclarationIdentity    string                       `json:"-"`
	MethodOf               string                       `json:"method_of,omitempty"`
	Visibility             string                       `json:"visibility,omitempty"`
	Async                  *MIRAsyncFunction            `json:"async,omitempty"`
	ReturnType             Type                         `json:"return_type"`
	Params                 []MIRName                    `json:"params,omitempty"`
	ResultProvenance       *MIRResultProvenanceSummary  `json:"result_provenance,omitempty"`
	ResultFacts            *SemanticFunctionFactSummary `json:"result_facts,omitempty"`
	Operations             []MIROperation               `json:"operations"`
	TensorOperations       []MIRTensorOperation         `json:"tensor_operations,omitempty"`
	Inferences             []MIRInference               `json:"inferences,omitempty"`
	Foreaches              []MIRForeach                 `json:"foreach,omitempty"`
	Cleanups               []MIRCleanup                 `json:"cleanups,omitempty"`
	Callables              []MIRCallable                `json:"callables,omitempty"`
	SourceSpan             Span                         `json:"source_span"`
	MayAllocate            bool                         `json:"may_allocate,omitempty"`
	AllocationEffectOrigin string                       `json:"allocation_effect_origin,omitempty"`
}

type MIRCallable struct {
	Identity        string                `json:"identity"`
	Environment     MIRCaptureEnvironment `json:"environment"`
	Params          []MIRName             `json:"params,omitempty"`
	ResultType      Type                  `json:"result_type"`
	RequiresMutable bool                  `json:"requires_mutable"`
	Consumes        bool                  `json:"consumes"`
	Dispatch        string                `json:"dispatch"`
	NoAllocation    bool                  `json:"no_allocation"`
	SourceSpan      Span                  `json:"source_span"`
}

type MIRCaptureEnvironment struct {
	Identity  string              `json:"identity"`
	Fields    []MIRCaptureBinding `json:"fields,omitempty"`
	Size      int                 `json:"size"`
	Alignment int                 `json:"alignment"`
	Layout    string              `json:"layout"`
}

type MIRCaptureBinding struct {
	Source          string      `json:"source"`
	Kind            CaptureKind `json:"kind"`
	Type            Type        `json:"type"`
	Provenance      string      `json:"provenance"`
	Mutability      string      `json:"mutability"`
	OwnershipEffect string      `json:"ownership_effect"`
	FieldIdentity   string      `json:"field_identity"`
	RegionIdentity  string      `json:"region_identity"`
	CleanupTracked  bool        `json:"cleanup_tracked,omitempty"`
	NoAllocation    bool        `json:"no_allocation"`
	EvaluationOrder int         `json:"evaluation_order"`
}

type MIRAsyncFunction struct {
	Identity             string          `json:"identity"`
	MachineIdentity      string          `json:"machine_identity"`
	StateIdentity        string          `json:"state_identity"`
	OperationType        Type            `json:"operation_type"`
	EventualType         Type            `json:"eventual_type"`
	AwaitPoints          []MIRAwaitPoint `json:"await_points,omitempty"`
	GeneratedStates      []string        `json:"generated_states"`
	PersistentFields     []MIRName       `json:"persistent_fields,omitempty"`
	FrameStorage         string          `json:"frame_storage"`
	ContinuationStrategy string          `json:"continuation_strategy"`
	ChildInvocation      string          `json:"child_invocation"`
	Scheduler            string          `json:"scheduler"`
	SavedPC              string          `json:"saved_pc"`
	ControlFlowStrategy  string          `json:"control_flow_strategy,omitempty"`
	States               []MIRAsyncState `json:"states,omitempty"`
	Edges                []MIRAsyncEdge  `json:"edges,omitempty"`
	BranchCount          int             `json:"branch_count,omitempty"`
	JoinCount            int             `json:"join_count,omitempty"`
	LoopCount            int             `json:"loop_count,omitempty"`
}

type MIRAsyncState struct {
	Identity     string   `json:"identity"`
	Kind         string   `json:"kind"`
	ActiveFields []string `json:"active_fields,omitempty"`
}

type MIRAsyncEdge struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Kind       string `json:"kind"`
	AwaitIndex int    `json:"await_index"`
	Source     string `json:"source,omitempty"`
}

type MIRAwaitPoint struct {
	Index          int      `json:"index"`
	Continuation   string   `json:"continuation"`
	Operand        string   `json:"operand"`
	OperandType    Type     `json:"operand_type"`
	ResultType     Type     `json:"result_type"`
	LiveAcross     []string `json:"live_across,omitempty"`
	Evaluation     string   `json:"evaluation"`
	ChildPush      string   `json:"child_push"`
	OutcomeConsume string   `json:"outcome_consume"`
	SourceSpan     Span     `json:"source_span"`
}

type MIRYield struct {
	MachineIdentity           string `json:"machine_identity"`
	StateIdentity             string `json:"state_identity"`
	CleanupEdge               string `json:"cleanup_edge"`
	PreserveCurrentState      bool   `json:"preserve_current_state"`
	PreservePersistentStorage bool   `json:"preserve_persistent_storage"`
	WriteResult               bool   `json:"write_result"`
	MarkComplete              bool   `json:"mark_complete"`
	SourceSpan                Span   `json:"source_span"`
}

type MIRForeach struct {
	Source              string `json:"source"`
	SourceKind          string `json:"source_kind"`
	SourceType          Type   `json:"source_type"`
	IteratorType        Type   `json:"iterator_type"`
	ElementType         Type   `json:"element_type"`
	ItemType            Type   `json:"item_type"`
	ItemName            string `json:"item_name"`
	IterationMode       string `json:"iteration_mode"`
	IteratorStrategy    string `json:"iterator_strategy"`
	SourceEvaluation    string `json:"source_evaluation"`
	IteratorCleanup     string `json:"iterator_cleanup"`
	ItemCleanup         string `json:"item_cleanup"`
	NoAllocation        bool   `json:"no_allocation"`
	NoOwnershipTransfer bool   `json:"no_ownership_transfer"`
	SourceSpan          Span   `json:"source_span"`
}

type MIRInference struct {
	CandidateType   Type                    `json:"candidate_type"`
	Candidates      []MIRInferenceCandidate `json:"candidates"`
	ScoreType       string                  `json:"score_type"`
	Normalization   string                  `json:"normalization"`
	Temperature     float64                 `json:"temperature"`
	NoEnabledPolicy string                  `json:"no_enabled_policy"`
	NaNPolicy       string                  `json:"nan_policy"`
	InfinityPolicy  string                  `json:"infinity_policy"`
	SourceSpan      Span                    `json:"source_span"`
}

type MIRInferenceCandidate struct {
	Identity         string `json:"identity"`
	Guard            string `json:"guard,omitempty"`
	Score            string `json:"score"`
	DeclarationOrder int    `json:"declaration_order"`
	SourceSpan       Span   `json:"source_span"`
}

type MIRSemanticProof struct {
	Verdicts        []PredicateVerdict    `json:"verdicts,omitempty"`
	ID              string                `json:"id,omitempty"`
	Concept         string                `json:"concept"`
	Analysis        string                `json:"analysis"`
	ConcreteType    string                `json:"concrete_type"`
	Subjects        []MIRSemanticSubject  `json:"subjects,omitempty"`
	Satisfied       bool                  `json:"satisfied"`
	Outcome         string                `json:"outcome,omitempty"`
	FactKind        SemanticFactKind      `json:"fact_kind,omitempty"`
	Parameters      []int                 `json:"parameters,omitempty"`
	Origin          SemanticFactOrigin    `json:"origin,omitempty"`
	RegionIDs       []string              `json:"supporting_region_ids,omitempty"`
	Evidence        *SemanticFactEvidence `json:"evidence,omitempty"`
	ProvenanceFacts []string              `json:"provenance_facts,omitempty"`
	SourceSpan      Span                  `json:"source_span"`
}

type MIRSemanticSubject struct {
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Function       string `json:"function,omitempty"`
	ParameterIndex *int   `json:"parameter_index,omitempty"`
	Type           string `json:"type,omitempty"`
}

type MIRResultProvenanceSummary struct {
	Kind             string `json:"kind"`
	ParameterIndices []int  `json:"parameter_indices,omitempty"`
}

type MIRCleanup struct {
	Owner        string `json:"owner"`
	SourceName   string `json:"source_name,omitempty"`
	Type         string `json:"type"`
	DropFunction string `json:"drop_function"`
	State        string `json:"state"`
	Order        int    `json:"order"`
}

type MIROperation struct {
	IntegerRange         *LocalIntegerProof  `json:"integer_range,omitempty"`
	LocalBounds          *LocalBoundsProof   `json:"local_bounds,omitempty"`
	ID                   string              `json:"id"`
	Kind                 string              `json:"kind"`
	Type                 string              `json:"type,omitempty"`
	Detail               string              `json:"detail,omitempty"`
	ReturnType           string              `json:"return_type,omitempty"`
	AsyncConstructor     bool                `json:"async_constructor,omitempty"`
	Evaluation           string              `json:"evaluation,omitempty"`
	OutcomeTransfer      string              `json:"outcome_transfer,omitempty"`
	SourceStorageKind    StorageKind         `json:"source_storage_kind,omitempty"`
	TargetStorageKind    StorageKind         `json:"target_storage_kind,omitempty"`
	TargetRank           int                 `json:"target_rank,omitempty"`
	TargetShape          []StorageDimension  `json:"target_shape,omitempty"`
	CountCheck           string              `json:"count_check,omitempty"`
	Mutability           string              `json:"mutability,omitempty"`
	Provenance           string              `json:"provenance,omitempty"`
	NoCopy               bool                `json:"no_copy,omitempty"`
	NoAllocation         bool                `json:"no_allocation,omitempty"`
	MayAllocate          bool                `json:"may_allocate,omitempty"`
	EffectOrigin         string              `json:"effect_origin,omitempty"`
	NoOwnershipTransfer  bool                `json:"no_ownership_transfer,omitempty"`
	LayoutName           string              `json:"layout_name,omitempty"`
	RegionID             string              `json:"region_id,omitempty"`
	Offset               int                 `json:"offset,omitempty"`
	ByteExtent           int                 `json:"byte_extent,omitempty"`
	Alignment            int                 `json:"alignment,omitempty"`
	SameBackingRegion    bool                `json:"same_backing_region,omitempty"`
	ElementType          *Type               `json:"element_type,omitempty"`
	BaseOffset           string              `json:"base_offset,omitempty"`
	Length               string              `json:"length,omitempty"`
	ByteExtentExpression string              `json:"byte_extent_expression,omitempty"`
	TensorBackingKind    TensorBackingKind   `json:"tensor_backing_kind,omitempty"`
	Contiguous           bool                `json:"contiguous,omitempty"`
	BoundsCheck          string              `json:"bounds_check,omitempty"`
	Synchronization      string              `json:"synchronization,omitempty"`
	MachineOrdering      string              `json:"machine_ordering,omitempty"`
	Privileged           bool                `json:"privileged,omitempty"`
	MachineAssembly      *MIRMachineAssembly `json:"machine_assembly,omitempty"`
	SourceSpan           Span                `json:"source_span"`
}

type MIRMachineAssembly struct {
	Architecture string          `json:"architecture"`
	Template     string          `json:"template"`
	Operands     []MIRAsmOperand `json:"operands"`
	Clobbers     []string        `json:"clobbers,omitempty"`
	MemoryEffect string          `json:"memory_effect"`
	ControlFlow  string          `json:"control_flow"`
}

type MIRAsmOperand struct {
	Mode     string `json:"mode"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Register string `json:"register,omitempty"`
}

type semanticEnv struct {
	collectingMIR           bool
	localSpanInputs         map[string][]int64
	options                 evt1AnalysisOptions
	innateAuthority         bool
	handles                 map[string]HandleDecl
	sourcePath              string
	moduleName              string
	profile                 *ProfileDefinition
	enums                   map[string]EnumDecl
	structs                 map[string]StructDecl
	typeAliases             map[string]Type
	layouts                 map[string]LayoutDecl
	streams                 map[string]StreamDecl
	automata                map[string]AutomataDecl
	automataInfo            map[string]*evt1AutomataInfo
	functions               map[string][]FunctionDecl
	comptimeFunctions       map[string]FunctionDecl
	templates               map[string]TemplateDecl
	concepts                map[string]ConceptDecl
	declarationSubjects     []DeclarationSubject
	observationFunction     *FunctionDecl
	ifLadders               []IfLadderObservation
	ifLadderContinuations   map[string]bool
	controlFlowReady        map[string]bool
	comptimeDecls           map[string]ComptimeDecl
	comptimeValues          map[string]Value
	fieldSets               map[string]map[string]Type
	escapedArmBinding       map[string]Span
	copyableCache           map[string]bool
	templateInfos           map[string]*evt1TemplateInfo
	templateInstances       map[string]*evt1TemplateInstance
	templateInstantiating   map[string]bool
	templateDepth           int
	semanticProofs          []MIRSemanticProof
	proofGraphs             []ProofGraph
	innateEvaluations       []evt1InnateEvaluation
	resultProvenance        map[string]evt1ResultProvenanceSummary
	resultFactSummaries     map[string]SemanticValueFactSummary
	templateFactSummaries   map[string]SemanticValueFactSummary
	importedFactSummaries   map[string]SemanticFunctionFactSummary
	importedFactAuthority   map[string]bool
	transportedFacts        []MIRSemanticFact
	transportedFactIDs      map[string]bool
	sharedAccessFacts       []MIRSemanticFact
	accessSummaries         []MIRAccessEntry
	importedABIRequired     map[string]bool
	importedABIEvidence     map[string]NativeABIEvidence
	dynWitnesses            map[string]*evt1InterfaceWitness
	validatingMethod        string
	validatingFunction      string
	validatingModule        string
	operationEffects        map[string]OperationEffectDecl
	importedHardwareEffects map[string]SemanticModuleHardwareEffectSummary
	foreignContracts        map[string]ForeignContractDecl
	foreignByOperation      map[string]ForeignContractDecl
	genericTypes            map[string]GenericTypeDecl
	genericTypeInstances    map[string]StructDecl
	genericTypeKeys         map[string]string
	genericTypeApplications map[string]Type
	genericInstantiating    map[string]bool
}

func newSemanticEnv(profile *ProfileDefinition) *semanticEnv {
	enums := map[string]EnumDecl{}
	fieldSets := map[string]map[string]Type{}
	for _, enumDecl := range profile.BuiltinEnums {
		enums[enumDecl.Name] = enumDecl
	}
	for name, builtin := range profile.BuiltinTypes {
		if len(builtin.Fields) != 0 {
			fieldSets[name] = builtin.Fields
		}
	}
	return &semanticEnv{
		profile:                 profile,
		enums:                   enums,
		structs:                 map[string]StructDecl{},
		typeAliases:             map[string]Type{},
		layouts:                 map[string]LayoutDecl{},
		streams:                 map[string]StreamDecl{},
		automata:                map[string]AutomataDecl{},
		handles:                 map[string]HandleDecl{},
		automataInfo:            map[string]*evt1AutomataInfo{},
		functions:               map[string][]FunctionDecl{},
		comptimeFunctions:       map[string]FunctionDecl{},
		templates:               map[string]TemplateDecl{},
		concepts:                map[string]ConceptDecl{},
		comptimeDecls:           map[string]ComptimeDecl{},
		comptimeValues:          map[string]Value{},
		fieldSets:               fieldSets,
		escapedArmBinding:       map[string]Span{},
		copyableCache:           map[string]bool{},
		templateInfos:           map[string]*evt1TemplateInfo{},
		templateInstances:       map[string]*evt1TemplateInstance{},
		templateInstantiating:   map[string]bool{},
		semanticProofs:          nil,
		resultProvenance:        map[string]evt1ResultProvenanceSummary{},
		resultFactSummaries:     map[string]SemanticValueFactSummary{},
		templateFactSummaries:   map[string]SemanticValueFactSummary{},
		importedFactSummaries:   map[string]SemanticFunctionFactSummary{},
		importedFactAuthority:   map[string]bool{},
		transportedFactIDs:      map[string]bool{},
		dynWitnesses:            map[string]*evt1InterfaceWitness{},
		operationEffects:        map[string]OperationEffectDecl{},
		importedHardwareEffects: map[string]SemanticModuleHardwareEffectSummary{},
		foreignContracts:        map[string]ForeignContractDecl{},
		foreignByOperation:      map[string]ForeignContractDecl{},
		genericTypes:            map[string]GenericTypeDecl{},
		genericTypeInstances:    map[string]StructDecl{},
		genericTypeKeys:         map[string]string{},
		genericTypeApplications: map[string]Type{},
		genericInstantiating:    map[string]bool{},
	}
}

type evt1TemplateRequirement struct {
	ID          string
	Path        []string
	Concept     string
	Operation   OperationRequirement
	MayAllocate bool
}

type evt1TemplateClosureEntry struct {
	Concept   string
	Name      string
	Arguments []Type
	Path      []string
}

type evt1TemplateCallBinding struct {
	CallSpan    Span
	Requirement evt1TemplateRequirement
}

type evt1TemplateInfo struct {
	Decl         TemplateDecl
	Closure      []evt1TemplateClosureEntry
	Requirements []evt1TemplateRequirement
	CallBindings map[string]evt1TemplateCallBinding
}

type evt1InstanceRequirementBinding struct {
	Requirement evt1TemplateRequirement
	Function    FunctionDecl
}

type evt1TemplateInstance struct {
	Key                 string
	TemplateName        string
	ConcreteType        Type
	ConcreteArgs        []Type
	TypeIdentity        string
	GeneratedSymbol     string
	ConstraintConcept   string
	Closure             []evt1TemplateClosureEntry
	RequirementBindings []evt1InstanceRequirementBinding
	Function            FunctionDecl
	InvocationSpans     []Span
	SourceSpan          Span
}

type ValueKind string

const (
	ValueInt    ValueKind = "int"
	ValueFloat  ValueKind = "float"
	ValueBool   ValueKind = "bool"
	ValueString ValueKind = "string"
	ValueStruct ValueKind = "struct"
	ValueEnum   ValueKind = "enum"
	ValueArray  ValueKind = "array"
)

type Value struct {
	Kind        ValueKind
	Type        Type
	IntValue    int
	UintValue   uint64
	WideUint    bool
	FloatValue  float64
	BoolValue   bool
	StringValue string
	StructName  string
	Fields      map[string]Value
	EnumName    string
	Variant     string
	Payload     []Value
	Elements    []Value
	// Declaration and Typename are compile-time subjects (ValueDeclaration,
	// ValueTypename); see comptime_subjects.go.
	Declaration *evt1DeclarationRef
	Typename    *Type
}

func (v Value) Render() string {
	switch v.Kind {
	case ValueInt:
		if v.WideUint {
			return fmt.Sprintf("%d", v.UintValue)
		}
		return fmt.Sprintf("%d", v.IntValue)
	case ValueFloat:
		return evt1RenderFloatLiteral(&FloatLiteral{Value: v.FloatValue}, v.Type)
	case ValueBool:
		if v.BoolValue {
			return "true"
		}
		return "false"
	case ValueString:
		return fmt.Sprintf("%q", v.StringValue)
	case ValueStruct:
		structDeclName := v.StructName
		if structDeclName == "" {
			structDeclName = v.Type.Name
		}
		var parts []string
		for _, field := range sortedValueKeys(v.Fields) {
			parts = append(parts, fmt.Sprintf("%s=%s", field, v.Fields[field].Render()))
		}
		return structDeclName + "{" + strings.Join(parts, ", ") + "}"
	case ValueEnum:
		if len(v.Payload) == 0 {
			return v.EnumName + "::" + v.Variant
		}
		var parts []string
		for _, entry := range v.Payload {
			parts = append(parts, entry.Render())
		}
		return v.EnumName + "::" + v.Variant + "(" + strings.Join(parts, ", ") + ")"
	case ValueArray:
		var parts []string
		for _, entry := range v.Elements {
			parts = append(parts, entry.Render())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case ValueDeclaration:
		if v.Declaration != nil {
			return "declaration " + v.Declaration.qualifiedName()
		}
		return "declaration <invalid>"
	case ValueTypename:
		if v.Typename != nil {
			return "typename " + v.Typename.String()
		}
		return "typename <invalid>"
	default:
		return "<invalid>"
	}
}

func evt1ArrayLengthString(t Type) string {
	if t.ArrayElem == nil {
		return ""
	}
	if t.ArrayLengthExpr != nil {
		return "?"
	}
	return fmt.Sprintf("%d", t.ArrayLength)
}

func sortedValueKeys(m map[string]Value) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func evt1Diagnostic(code, message string, span Span) error {
	return Diagnostic{Code: code, Message: message, Span: span}
}

func evt1MissingVariants(enumDecl EnumDecl, seen map[string]bool) []string {
	var missing []string
	for _, variant := range enumDecl.Variants {
		key := enumDecl.Name + "::" + variant.Name
		if !seen[key] {
			missing = append(missing, key)
		}
	}
	return missing
}

func evt1LookupVariant(enumDecl EnumDecl, name string) (VariantDecl, bool) {
	for _, variant := range enumDecl.Variants {
		if variant.Name == name {
			return variant, true
		}
	}
	return VariantDecl{}, false
}

func evt1CName(name string) string {
	var out []byte
	lastLower := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		isUpper := c >= 'A' && c <= 'Z'
		isLower := c >= 'a' && c <= 'z'
		if i > 0 && isUpper && lastLower {
			out = append(out, '_')
		}
		if !isUpper && !isLower && !(c >= '0' && c <= '9') {
			out = append(out, '_')
		} else if isUpper {
			out = append(out, c+'a'-'A')
		} else {
			out = append(out, c)
		}
		lastLower = isLower
	}
	return "concept_" + string(out)
}

func evt1TagName(enumName, variantName string) string {
	return strings.ToUpper(evt1CName(enumName) + "_" + evt1CName(variantName)[len("concept_"):])
}

func evt1PayloadFieldName(variantName string) string {
	return evt1CName(variantName)[len("concept_"):]
}

func evt1Require(cond bool, code, message string, span Span) error {
	if cond {
		return nil
	}
	return evt1Diagnostic(code, message, span)
}

func evt1TypeNameOrDie(t Type) string {
	return t.String()
}

func evt1Unexpected(expr Expr) string {
	return fmt.Sprintf("%T", expr)
}
