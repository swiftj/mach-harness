package joined

import (
	"reflect"
	"slices"
	"testing"

	"mach/internal/cli"
)

// Every function a part needs from another is supplied in the joined program: none is left nil, so no command of the
// real program refuses not-joined. The few left nil on purpose are named here, each with why.
func TestNoNeedIsLeftNil(t *testing.T) {
	t.Parallel()
	tickets := Tickets()
	f := JoinFactory(tickets, Options{Version: "dev", Tree: func() *cli.Command { return &cli.Command{Name: "mach"} }})
	observe, evals := Observe(tickets)
	// Left nil on purpose: the part's default is the real thing. The verify station's System is this computer's (a test
	// gives its own); decide's GH is gh on PATH.
	byDesign := []string{"verify.System.Which", "verify.System.Launch", "verify.System.Self", "decide.GH"}
	for name, needs := range map[string]any{
		"intent": Intent(tickets), "build": Build(), "verify": Verify(), "review": Review(), "merge": Merge(tickets),
		"observe": observe, "evals": evals, "studio": Studio(tickets), "setup": Setup(Options{Version: "dev"}),
		"belt": f.beltNeeds(), "intake": *f.Intake, "baseline": *f.Baseline, "supervise": f.Supervise, "decide": f.Decide,
		"doctor": f.Doctor, "doctor.apps": f.Doctor.Apps, "doctor.qualify": f.Doctor.Qualify,
	} {
		for _, field := range nilFuncs(reflect.ValueOf(needs), name) {
			if !slices.Contains(byDesign, field) {
				t.Errorf("%s is nil in the joined program", field)
			}
		}
	}
}

// nilFuncs is the function fields of a struct (and of the structs it holds by value) that are nil.
func nilFuncs(v reflect.Value, path string) []string {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for i := range v.NumField() {
		field, ft := v.Field(i), v.Type().Field(i)
		if !ft.IsExported() {
			continue
		}
		switch field.Kind() {
		case reflect.Func:
			if field.IsNil() {
				out = append(out, path+"."+ft.Name)
			}
		case reflect.Struct:
			out = append(out, nilFuncs(field, path+"."+ft.Name)...)
		}
	}
	return out
}
