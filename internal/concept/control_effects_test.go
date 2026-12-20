package concept

import (
	"strings"
	"testing"
)

const controlEffectPrelude = `profile Core;

extern "C" handle Doc;
extern "C" Doc DocOpen();
extern "C" int DocRead(Doc document);
extern "C" void DocWait(Doc document);
extern "C" void DocClose(Doc document);
extern "C" int Mystery(int value);
extern "C" void AllocThing();

foreign concept OpenContract on DocOpen { requires compiler.NoThrow(DocOpen); }
foreign concept ReadContract on DocRead { requires compiler.NoThrow(DocRead); }
foreign concept WaitContract on DocWait { requires compiler.Blocks(DocWait); }
foreign concept CloseContract on DocClose
{
    requires compiler.Releases(DocClose, document);
    requires compiler.NoThrow(DocClose);
}
foreign concept AllocContract on AllocThing { requires compiler.Allocates(AllocThing); }

void Sleep(int ticks)
{
    int remaining = ticks;
    while (remaining > 0) bounded(1000) { remaining -= 1; }
}
requires compiler.Blocks(Sleep);

int ReadAll(Doc doc)
{
    int total = 0;
    for (i in 0..4) { total += DocRead(doc); }
    return total;
}

int Spin(int n)
{
    int x = n;
    while (x > 0) { x -= 1; }
    return x;
}

int Fact(int n)
{
    if (n <= 1) { return 1; }
    return n * Fact(n - 1);
}

int Countdown(int n)
{
    if (n <= 0) { return 0; }
    return Countdown(n - 1);
}

int UsesMystery(int n) { return Mystery(n); }

int WaitsInMatch(Doc doc, int mode)
{
    match (mode)
    {
        1 => { DocWait(doc); }
        _ => { }
    }
    return 0;
}

int SleepsThenReads(Doc doc)
{
    Sleep(3);
    return DocRead(doc);
}

void AllocatesInLoop()
{
    for (i in 0..3) { AllocThing(); }
}

void AllocatesInMatch(int mode)
{
    match (mode)
    {
        1 => { AllocThing(); }
        _ => { }
    }
}

void Even(int n) { if (n > 0) { Odd(n - 1); } }
void Odd(int n)
{
    if (n == 7) { AllocThing(); }
    if (n > 0) { Even(n - 1); }
}
`

func controlEffectOutcome(t *testing.T, goal, subject string) string {
	t.Helper()
	source := controlEffectPrelude + "int Main() { Assert.Concept<" + goal + ">(" + subject + ", \"probe\"); return 0; }\n"
	_, err := Parse("control_effects.concept", source)
	if err == nil {
		return "PROVEN"
	}
	message := err.Error()
	for _, code := range []string{"CONCEPT_ASSERT_DISPROVEN", "CONCEPT_ASSERT_UNKNOWN"} {
		if strings.Contains(message, code) {
			return strings.TrimPrefix(code, "CONCEPT_ASSERT_")
		}
	}
	t.Fatalf("%s(%s): unexpected diagnostic %v", goal, subject, err)
	return ""
}

func TestControlEffectOutcomes(t *testing.T) {
	for _, tc := range []struct{ goal, subject, want string }{
		{"NoThrow", "ReadAll", "PROVEN"},
		{"NoThrow", "Fact", "PROVEN"},
		{"NoThrow", "UsesMystery", "UNKNOWN"},  // foreign callee without a contract
		{"NoThrow", "WaitsInMatch", "UNKNOWN"}, // contract does not declare NoThrow
		{"NoBlocking", "ReadAll", "PROVEN"},
		{"NoBlocking", "Spin", "PROVEN"},
		{"NoBlocking", "WaitsInMatch", "DISPROVEN"}, // blocking call inside a match arm
		{"NoBlocking", "SleepsThenReads", "DISPROVEN"},
		{"NoBlocking", "UsesMystery", "UNKNOWN"},
		{"Terminates", "ReadAll", "PROVEN"},
		{"Terminates", "Spin", "DISPROVEN"},      // while without bounded(N)
		{"Terminates", "Fact", "DISPROVEN"},      // recursion
		{"Terminates", "Countdown", "DISPROVEN"}, // recursion
		{"Terminates", "Sleep", "DISPROVEN"},     // declared Blocks
		{"Terminates", "UsesMystery", "UNKNOWN"},
		{"NoAllocation", "AllocatesInLoop", "DISPROVEN"},
		{"NoAllocation", "AllocatesInMatch", "DISPROVEN"},
		{"NoAllocation", "Even", "DISPROVEN"}, // mutual recursion reaches an allocator
		{"NoAllocation", "Countdown", "PROVEN"},
	} {
		if got := controlEffectOutcome(t, tc.goal, tc.subject); got != tc.want {
			t.Errorf("%s(%s) = %s, want %s", tc.goal, tc.subject, got, tc.want)
		}
	}
}

func TestForeignReleaseTracking(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"use_after_release", `Doc doc = DocOpen(); DocClose(doc); return DocRead(doc);`, "FOREIGN_HANDLE_RELEASED"},
		{"double_release", `Doc doc = DocOpen(); DocClose(doc); DocClose(doc); return 0;`, "FOREIGN_HANDLE_RELEASED"},
		{"branch_release", `Doc doc = DocOpen(); if (DocRead(doc) > 0) { DocClose(doc); } return DocRead(doc);`, "released on some control-flow paths"},
		{"loop_release", `Doc doc = DocOpen(); for (i in 0..3) { DocClose(doc); } return 0;`, "FOREIGN_HANDLE_RELEASED"},
		{"while_release", `Doc doc = DocOpen(); int n = 0; while (n < 3) { DocClose(doc); n += 1; } return 0;`, "FOREIGN_HANDLE_RELEASED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.name+".concept", controlEffectPrelude+"int Main() { "+tc.body+" }\n")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ name, body string }{
		{"release_once", `Doc doc = DocOpen(); int value = DocRead(doc); DocClose(doc); return value;`},
		{"reassign_after_release", `Doc doc = DocOpen(); DocClose(doc); doc = DocOpen(); int value = DocRead(doc); DocClose(doc); return value;`},
		{"reopen_in_loop", `Doc doc = DocOpen(); for (i in 0..3) { DocClose(doc); doc = DocOpen(); } DocClose(doc); return 0;`},
		{"behavior_contract_result_is_plain_value", `Doc doc = DocOpen(); return DocRead(doc);`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.name+".concept", controlEffectPrelude+"int Main() { "+tc.body+" }\n"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestForeignBehaviorContractValidation(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{`profile Core; extern "C" void Free(int value); foreign concept F on Free { requires compiler.Releases(Free, value); }`, "FOREIGN_CONTRACT_ABI_MISMATCH"},
		{`profile Core; extern "C" void Free(byte* value); foreign concept F on Free { requires compiler.Releases(Free, missing); }`, "FOREIGN_CONTRACT_PARAMETER_INVALID"},
		{`profile Core; extern "C" void Free(byte* value); foreign concept F on Free { requires compiler.NoThrow(Other); }`, "FOREIGN_CONTRACT_TARGET_MISMATCH"},
		{`profile Core; extern "C" void Free(byte* value); foreign concept F on Free { requires compiler.NoThrow(Free); requires compiler.NoThrow(Free); }`, "FOREIGN_CONTRACT_FACT_DUPLICATE"},
		{`profile Core; extern "C" void Free(byte* value); foreign concept F on Free { requires compiler.Retains(Free, value); }`, "FOREIGN_CONTRACT_FACT_INVALID"},
		{`profile Core; void Work() { } requires compiler.NoBlocking(Work);`, "OPERATION_EFFECT_INVALID"},
	} {
		_, err := Parse("contract.concept", tc.source)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %s", tc.source, err, tc.want)
		}
	}
}

// A move or release inside a loop body reaches the next iteration, and a
// foreach body's moves join with the state after the loop.
func TestLoopCarriedOwnershipState(t *testing.T) {
	prelude := `profile Core; struct Handle { int id; } void Take(owned Handle h) { }
`
	for _, tc := range []struct{ name, body, want string }{
		{"move_in_for", `owned Handle h = Handle{1}; for (i in 0..3) { Take(move h); } return 0;`, "CV4503"},
		{"move_in_while", `owned Handle h = Handle{1}; int n = 0; while (n < 3) { Take(move h); n += 1; } return 0;`, "CV4503"},
		{"move_after_for", `owned Handle h = Handle{1}; for (i in 0..n) { if (i == 2) { Take(move h); } } Take(move h); return 0;`, "CV4503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.name+".concept", prelude+"int Main(int n) { "+tc.body+" }\n")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
	valid := prelude + `int Main(int n) { owned Handle h = Handle{1}; for (i in 0..n) { int unused = i; } Take(move h); return 0; }
`
	if _, err := Parse("untouched_after_loop.concept", valid); err != nil {
		t.Fatal(err)
	}
}

// Recursive operations get a closed module effect summary instead of Unknown.
func TestRecursiveModuleEffectSummary(t *testing.T) {
	provider := `module Library.Walk; profile Core;
extern "C" void AllocThing();
foreign concept AllocContract on AllocThing { requires compiler.Allocates(AllocThing); }
int Countdown(int n) { if (n <= 0) { return 0; } return Countdown(n - 1); }
void Even(int n) { if (n > 0) { Odd(n - 1); } }
void Odd(int n) { for (i in 0..1) { if (n == 7) { AllocThing(); } } if (n > 0) { Even(n - 1); } }
`
	artifact, _, err := LoadSemanticModuleArtifact(buildSemanticArtifact(t, "Library/Walk.concept", provider, nil))
	if err != nil {
		t.Fatal(err)
	}
	effects := map[string]string{}
	for _, summary := range artifact.OperationEffects {
		effects[summary.Operation] = summary.Effect
	}
	for operation, want := range map[string]string{"Countdown": "NoAllocation", "Even": "Allocates", "Odd": "Allocates", "AllocThing": "Allocates"} {
		if effects[operation] != want {
			t.Errorf("%s summary = %q, want %s (all: %v)", operation, effects[operation], want, effects)
		}
	}
}
