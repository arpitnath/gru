package box

import "testing"

func TestDynamicVariablesComeFromBrunosTable(t *testing.T) {
	e, err := Start(benchContext(), Parts{Dynamic: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, name := range []string{"guid", "timestamp", "randomInt"} {
		if value, known := e.Dynamic(name); !known || value == "" {
			v, err := e.vm.Eval(`(function(){ try { return JSON.stringify(Bruno.dynamic("`+name+`")) } catch (x) { return "threw: " + x } })()`, 0)
			t.Errorf("{{$%s}}: known=%v value=%q; raw: %v %v", name, known, value, v, err)
		}
	}
	if _, known := e.Dynamic("noSuchThing"); known {
		t.Error("an unknown name was reported as known")
	}
}
