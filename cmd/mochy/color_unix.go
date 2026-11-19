//go:build unix

package main

import "os"

// enableANSI reports whether terminal f takes ANSI escapes; Unix terminals do.
func enableANSI(*os.File) bool { return true }
