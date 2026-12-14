package main

import "os"

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func versionValue() string {
	return version
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
