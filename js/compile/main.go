// Command compile turns a JavaScript file into QuickJS bytecode for the Box to load.
package main

import (
	"fmt"
	"log"
	"os"

	"modernc.org/quickjs"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: compile <in.js> <out.bc>")
	}
	source, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	vm, err := quickjs.NewVM()
	if err != nil {
		log.Fatal(err)
	}
	defer vm.Close()
	bytecode, err := vm.Compile(string(source), quickjs.EvalGlobal)
	if err != nil {
		log.Fatalf("%s: %v", os.Args[1], err)
	}
	if err := os.WriteFile(os.Args[2], bytecode, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d bytes of JavaScript, %d bytes of bytecode\n", os.Args[2], len(source), len(bytecode))
}
