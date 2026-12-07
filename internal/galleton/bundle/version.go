// Package bundle identifies the exact upstream engine used by both the SDK and daemon.
package bundle

import _ "embed"

//go:embed LICENSE
var License []byte

// Module, Version and the checksums pin the daemon a source build compiles on
// first use. Release builds embed the compiled binary instead (source.go).
const Module = "github.com/Microck/galleton"
const Version = "v0.1.2"
const Sum = "h1:aNYFfX341qTMn+VgwqeYPBc6oOuon/NM+0Rf/F4gKdw="
const ModSum = "h1:hp07LS66wDIysy70Z7P0Q7WOZEFP63hYsVC7gx4B+yk="

// EngineVersion is what the pinned daemon reports from /v1/health.
const EngineVersion = "0.1.1"
