// Command odea-webcontract writes the TypeScript types of the web screens from
// the Go response types of the HTTP API, or checks that the committed file is
// up to date (-check, run by CI). With -openapi it compares the hand-written
// OpenAPI file with the routes and response types of the code.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"odea/server/internal/webcontract"
)

func main() {
	pkgDir := flag.String("pkg", "internal/adapters/httpapi", "directory of the package that registers the routes")
	out := flag.String("out", "../tests/front/types/api.generated.d.ts", "generated TypeScript file")
	check := flag.Bool("check", false, "fail when the file differs from what the Go types produce, without writing")
	openapi := flag.String("openapi", "", "hand-written OpenAPI file: compare it with the Go routes and response types, against the frozen lists, instead of generating")
	differences := flag.String("differences", "api/openapi-differences", "folder of the frozen differences between the OpenAPI file and the code, one file per domain (with -openapi)")
	untypable := flag.String("untypable", "api/untypable-routes.txt", "frozen list of routes the program cannot type (with -openapi)")
	report := flag.Bool("report", false, "print the current lists instead of checking them (with -openapi)")
	flag.Parse()
	if *openapi != "" {
		if err := runOpenAPI(*pkgDir, *openapi, *differences, *untypable, *report); err != nil {
			fmt.Fprintln(os.Stderr, "odea-webcontract:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*pkgDir, *out, *check); err != nil {
		fmt.Fprintln(os.Stderr, "odea-webcontract:", err)
		os.Exit(1)
	}
}

func run(pkgDir, out string, check bool) error {
	pkg, err := webcontract.Load(pkgDir)
	if err != nil {
		return err
	}
	text, err := webcontract.Generate(pkg, "/api/v3")
	if err != nil {
		return err
	}
	if !check {
		return os.WriteFile(out, []byte(text), 0o644)
	}
	current, err := os.ReadFile(out)
	if err != nil {
		return fmt.Errorf("read %s: %w", out, err)
	}
	if !bytes.Equal(current, []byte(text)) {
		return fmt.Errorf("%s is out of date with the Go response types: run `cd server && go run ./cmd/odea-webcontract` and commit the result", out)
	}
	return nil
}
