// Package poste is the root of the module of Odea's machine client. It
// embeds a single piece of data: the grammar of the `odea` command,
// `grammaire.json`, the same one the server reads for the list of commands
// in the welcome sheet. One file is authoritative for both.
package poste

import _ "embed"

// Grammaire: the content of `grammaire.json`, embedded in the binary.
//
//go:embed grammaire.json
var Grammaire []byte
