// Package deploy embeds files the hub serves to users, such as the agent
// install script.
package deploy

import _ "embed"

// InstallScript is served at /install.sh.
//
//go:embed install.sh
var InstallScript []byte
