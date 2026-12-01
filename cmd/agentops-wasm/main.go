//go:build !js

package main

import (
	"fmt"
	"os"
)

// The native build exists for the parity tests; the local tool is cmd/agentops.
func main() {
	fmt.Fprintln(os.Stderr, "build with GOOS=js GOARCH=wasm")
	os.Exit(2)
}
