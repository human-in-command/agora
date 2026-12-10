// Package models ships the level of each model, one JSON file per tool. The files are
// read by domain.ParseModelFile, which says what a line may hold.
package models

import "embed"

// FS holds the shipped files.
//
//go:embed *.json
var FS embed.FS
