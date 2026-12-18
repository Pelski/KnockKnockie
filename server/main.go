package main

import (
	"os"
)

func main() {
	st, _ := os.Stdout.Stat()
	tty := st != nil && st.Mode()&os.ModeCharDevice != 0
	os.Exit(runCLI(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, tty))
}
