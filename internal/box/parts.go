package box

import (
	_ "embed"
	"strings"
)

// The parts are built from Bruno's open-source code by js/build.sh, at the commit named in
// parts/BRUNO_COMMIT. Bytecode does not load across QuickJS releases: rebuild after upgrading the engine.
var (
	//go:embed parts/bruno.bc
	brunoPart []byte
	//go:embed parts/libs.bc
	libsPart []byte
	//go:embed parts/dynamic.bc
	dynamicPart []byte
)

// Parts says which optional parts a request needs. Bruno's script classes are always loaded.
type Parts struct {
	// Libs are the libraries Bruno offers scripts through require: dates, schema checks, hashing.
	Libs bool
	// Dynamic is the library behind {{$dynamic}} variables.
	Dynamic bool
}

// missingFrom is the bytecode of the parts p asks for that loaded does not have yet.
func (p Parts) missingFrom(loaded Parts) [][]byte {
	var parts [][]byte
	if p.Libs && !loaded.Libs {
		parts = append(parts, libsPart)
	}
	if p.Dynamic && !loaded.Dynamic {
		parts = append(parts, dynamicPart)
	}
	return parts
}

var libraryWords = []string{"require(", "moment", "CryptoJS", "Ajv", "tv4", "btoa", "atob", "addFormats"}

// UsesLibraries reports whether any of the scripts mentions a library from the libs part.
func UsesLibraries(scripts ...string) bool {
	for _, code := range scripts {
		for _, word := range libraryWords {
			if strings.Contains(code, word) {
				return true
			}
		}
	}
	return false
}
