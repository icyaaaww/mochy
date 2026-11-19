//go:build !(darwin || linux)

// Command desktop is the desktop form; its local machine executor runs
// only on darwin and linux.
package main

import (
	"fmt"
	"os"
	"runtime"
)

func main() {
	fmt.Fprintf(os.Stderr, "desktop: %s is not supported; the local machine executor runs on darwin and linux only\n", runtime.GOOS)
	os.Exit(1)
}
