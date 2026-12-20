package concept

// These exact C11 floating signatures have compiler-known, allocation-free effects.
// Other extern declarations remain unknown to the effect system.
func evt1KnownC11MathPrimitive(fn FunctionDecl) bool {
	if fn.ExternABI != "C" || (fn.ReturnType.Name != "float" && fn.ReturnType.Name != "double") || fn.Body != nil || fn.ReturnType.Ownership != "" || fn.ReturnType.Quantity != nil {
		return false
	}
	arities := map[string]int{
		"fabsf": 1, "sqrtf": 1, "expf": 1, "logf": 1, "log2f": 1,
		"log10f": 1, "floorf": 1, "ceilf": 1, "roundf": 1, "truncf": 1,
		"sinf": 1, "cosf": 1, "tanf": 1, "asinf": 1, "acosf": 1,
		"atanf": 1, "powf": 2, "atan2f": 2,
	}
	name := fn.Name
	if fn.ReturnType.Name == "double" {
		name += "f"
	}
	count, ok := arities[name]
	if !ok || len(fn.Params) != count {
		return false
	}
	for _, param := range fn.Params {
		if param.Type.Name != fn.ReturnType.Name || param.Type.Ownership != "" || param.Type.Quantity != nil {
			return false
		}
	}
	return true
}

func evt1ModuleUsesC11Math(module Module) bool {
	for _, fn := range module.Functions {
		if evt1KnownC11MathPrimitive(fn) {
			return true
		}
	}
	return false
}

// evt1KnownC11StringPrimitive recognizes the exact C11 declaration
// `extern "C" usize strlen(string text)`. strlen reads a NUL-terminated
// string, never allocates, blocks, or throws, and terminates on the
// NUL-terminated strings Concept passes to it.
func evt1KnownC11StringPrimitive(fn FunctionDecl) bool {
	return fn.ExternABI == "C" && fn.Body == nil && fn.Name == "strlen" &&
		fn.ReturnType.Name == "usize" && fn.ReturnType.Ownership == "" &&
		len(fn.Params) == 1 && fn.Params[0].Type.Name == "string" && fn.Params[0].Type.Ownership == ""
}

// evt1KnownC11EffectFreePrimitive covers every C11 declaration whose effects
// are compiler-known: no allocation, blocking, exceptions, or nontermination.
func evt1KnownC11EffectFreePrimitive(fn FunctionDecl) bool {
	return evt1KnownC11MathPrimitive(fn) || evt1KnownC11StringPrimitive(fn)
}
