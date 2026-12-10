// Package version holds build information injected with -ldflags.
package version

// Version is the semantic version of this build. Overridden at build time.
var Version = "0.2.0-dev"

// ProtocolMajor is the agent protocol major version. Agents more than one
// major version apart from the hub are refused.
const ProtocolMajor = 1
