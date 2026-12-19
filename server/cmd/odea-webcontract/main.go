// Command odea-webcontract writes the TypeScript types of the web screens from
// the Go response types of the HTTP API, or checks that the committed file is
// up to date (-check, run by CI).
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
	flag.Parse()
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
