package internal_test

import (
	"go/ast"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// computeBaseline snapshots a synthetic tree the same way the shipped
// architecture_baseline.json was produced, so gate tests can grow the tree
// and assert that the ratchet fires.
func computeBaseline(root string) (baseline, error) {
	files, err := productionFiles(root)
	if err != nil {
		return baseline{}, err
	}
	base := baseline{
		LargeFiles:         make(map[string]int),
		MaxFunctionLines:   make(map[string]int),
		FrenchIdentifiers:  make(map[string]int),
		HTTPAPISQLCalls:    make(map[string]int),
		AppPortsAssertions: make(map[string]int),
		ForbiddenImports:   make(map[string]map[string]int),
	}
	for _, relative := range sortedFileNames(files) {
		src, fileSet, file, err := readAndParse(files[relative])
		if err != nil {
			return baseline{}, err
		}
		if lines := countLines(src); lines > maxNewFileLines {
			base.LargeFiles[relative] = lines
		}
		if _, _, fnLines := longestFunction(fileSet, file); fnLines > maxFunctionLines {
			base.MaxFunctionLines[relative] = fnLines
		}
		if frenchCount := countFrenchIdentifiers(file); frenchCount > 0 {
			base.FrenchIdentifiers[relative] = frenchCount
			base.FrenchIdentifiersTotal += frenchCount
		}
		if legacyParityName.MatchString(path.Base(relative)) {
			base.LegacyParityFiles = append(base.LegacyParityFiles, relative)
		}
		if strings.HasPrefix(relative, "server/internal/app/") {
			current := len(countPortsTypeAssertions(file))
			base.AppPortsAssertions[relative] = current
			base.AppPortsAssertionsTotal += current
		}
		if strings.HasPrefix(relative, "server/internal/adapters/httpapi/") {
			current := countDirectSQLCalls(file)
			base.HTTPAPISQLCalls[relative] = current
			base.HTTPAPISQLTotal += current
		}
		if forbidden := forbiddenImportsFor(relative); forbidden != nil {
			counts := make(map[string]int)
			for _, imported := range importPaths(file) {
				if isForbiddenImport(imported, forbidden) {
					counts[imported]++
				}
			}
			if len(counts) > 0 {
				base.ForbiddenImports[relative] = counts
			}
		}
	}
	return base, nil
}

func writeSource(t *testing.T, root, relative, content string) {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("create directory for %s: %v", relative, err)
	}
	if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", relative, err)
	}
}

func parseSnippet(t *testing.T, src string) *ast.File {
	t.Helper()
	_, file, err := parseGoFile("snippet.go", []byte(src))
	if err != nil {
		t.Fatalf("parse snippet: %v", err)
	}
	return file
}

func snapshotBaseline(t *testing.T, root string) baseline {
	t.Helper()
	base, err := computeBaseline(root)
	if err != nil {
		t.Fatalf("compute baseline: %v", err)
	}
	return base
}

func seedTree(t *testing.T) (string, baseline) {
	t.Helper()
	root := t.TempDir()
	writeSource(t, root, "server/internal/domain/value.go", "package domain\n")
	writeSource(t, root, "server/internal/ports/ports.go", "package ports\n")
	writeSource(t, root, "connector/seed.go", "package connector\n")
	return root, snapshotBaseline(t, root)
}

func expectPass(t *testing.T, failures []string) {
	t.Helper()
	if len(failures) != 0 {
		t.Fatalf("expected gate to pass, got failures:\n%s", strings.Join(failures, "\n"))
	}
}

func expectFailure(t *testing.T, failures []string, substr string) {
	t.Helper()
	for _, failure := range failures {
		if strings.Contains(failure, substr) {
			return
		}
	}
	t.Fatalf("expected a failure containing %q, got:\n%s", substr, strings.Join(failures, "\n"))
}

func TestCountLines(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{name: "empty", src: "", want: 0},
		{name: "single line no newline", src: "package x", want: 1},
		{name: "single line trailing newline", src: "package x\n", want: 1},
		{name: "two lines no trailing newline", src: "a\nb", want: 2},
		{name: "two lines trailing newline", src: "a\nb\n", want: 2},
		{name: "trailing empty line", src: "a\n\n", want: 2},
		{name: "only newlines", src: "\n\n", want: 2},
		{name: "crlf lines", src: "a\r\nb\r\n", want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := countLines([]byte(tc.src)); got != tc.want {
				t.Fatalf("countLines(%q) = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

func TestCountDirectSQLCalls(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "query with context and sql",
			src:  "package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx, \"SELECT 1\") }\n",
			want: 1,
		},
		{
			name: "query row chained scan",
			src:  "package httpapi\nfunc f(db DB, ctx Ctx) { var id int; db.QueryRow(ctx, \"SELECT 1\").Scan(&id) }\n",
			want: 1,
		},
		{
			name: "exec with two args",
			src:  "package httpapi\nfunc f(tx Tx, ctx Ctx) { tx.Exec(ctx, \"DELETE FROM x\") }\n",
			want: 1,
		},
		{
			name: "begin tx with args",
			src:  "package httpapi\nfunc f(pool Pool, ctx Ctx) { pool.BeginTx(ctx, opts) }\n",
			want: 1,
		},
		{
			name: "begin with one arg",
			src:  "package httpapi\nfunc f(pool Pool, ctx Ctx) { pool.Begin(ctx) }\n",
			want: 1,
		},
		{
			name: "query on struct field receiver",
			src:  "package httpapi\nfunc f(s Svc, ctx Ctx) { s.pool.Query(ctx, \"SELECT 1\") }\n",
			want: 1,
		},
		{
			name: "query on call result receiver",
			src:  "package httpapi\nfunc f(ctx Ctx) { getDB().Query(ctx, \"SELECT 1\") }\n",
			want: 1,
		},
		{
			name: "url query zero args passes",
			src:  "package httpapi\nfunc f(r *Req) string { return r.URL.Query().Get(\"x\") }\n",
			want: 0,
		},
		{
			name: "query with one arg excluded",
			src:  "package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx) }\n",
			want: 0,
		},
		{
			name: "begin with zero args excluded",
			src:  "package httpapi\nfunc f(pool Pool) { pool.Begin() }\n",
			want: 0,
		},
		{
			name: "exec context is a different method name",
			src:  "package httpapi\nfunc f(db DB, ctx Ctx) { db.ExecContext(ctx, \"SELECT 1\") }\n",
			want: 0,
		},
		{
			name: "comment and string ignored",
			src:  "package httpapi\n// db.Query(ctx, \"SELECT 1\")\nfunc f() { _ = \"db.Exec(ctx, \\\"SELECT 1\\\")\" }\n",
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := countDirectSQLCalls(parseSnippet(t, tc.src)); got != tc.want {
				t.Fatalf("countDirectSQLCalls = %d, want %d (src %q)", got, tc.want, tc.src)
			}
		})
	}
}

func TestCountPortsTypeAssertions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "plain ports assertion",
			src:  "package app\nimport \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(ports.Repository) }\n",
			want: 1,
		},
		{
			name: "aliased ports assertion",
			src:  "package app\nimport p \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(p.Repository) }\n",
			want: 1,
		},
		{
			name: "other package assertion ignored",
			src:  "package app\nimport \"example.com/other\"\nfunc f(v any) { _, _ = v.(other.Repository) }\n",
			want: 0,
		},
		{
			name: "comment and string ignored, real assertion counted",
			src: "package app\nimport \"odea/server/internal/ports\"\n// v.(ports.Repository)\n" +
				"func f(v any) { _ = \"v.(ports.Repository)\"; _, _ = v.(ports.Other) }\n",
			want: 1,
		},
		{
			name: "assertion to local type ignored",
			src:  "package app\nimport \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(Repository) }\n",
			want: 0,
		},
		{
			name: "two assertions",
			src: "package app\nimport \"odea/server/internal/ports\"\n" +
				"func f(v any) { _, _ = v.(ports.A); _, _ = v.(ports.B) }\n",
			want: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := len(countPortsTypeAssertions(parseSnippet(t, tc.src))); got != tc.want {
				t.Fatalf("countPortsTypeAssertions = %d, want %d (src %q)", got, tc.want, tc.src)
			}
		})
	}
}

func TestCountTimeNowCalls(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "plain time.Now",
			src:  "package domain\nimport \"time\"\nfunc f() time.Time { return time.Now() }\n",
			want: 1,
		},
		{
			name: "aliased time import",
			src:  "package domain\nimport tm \"time\"\nfunc f() tm.Time { return tm.Now() }\n",
			want: 1,
		},
		{
			name: "comment string and Since ignored",
			src: "package domain\nimport \"time\"\n// time.Now()\n" +
				"func f(start time.Time) { _ = \"time.Now()\"; _ = time.Since(start) }\n",
			want: 0,
		},
		{
			name: "other package Now ignored",
			src:  "package domain\nimport \"example.com/clock\"\nfunc f() { clock.Now() }\n",
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := len(countTimeNowCalls(parseSnippet(t, tc.src))); got != tc.want {
				t.Fatalf("countTimeNowCalls = %d, want %d (src %q)", got, tc.want, tc.src)
			}
		})
	}
}

func TestPortsImportViolation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		importPath string
		want       bool
	}{
		{importPath: "context", want: false},
		{importPath: "time", want: false},
		{importPath: "net/http", want: false},
		{importPath: "odea/server/internal/domain", want: false},
		{importPath: "odea/server/internal/domain/sub", want: false},
		{importPath: "github.com/jackc/pgx/v5", want: true},
		{importPath: "golang.org/x/crypto", want: true},
		{importPath: "odea/server/internal/app", want: true},
		{importPath: "odea/server/internal/ports", want: true},
		{importPath: "odea/shared", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.importPath, func(t *testing.T) {
			t.Parallel()
			if got := portsImportViolation(tc.importPath); got != tc.want {
				t.Fatalf("portsImportViolation(%q) = %v, want %v", tc.importPath, got, tc.want)
			}
		})
	}
}

func TestLoadBaselineErrors(t *testing.T) {
	t.Parallel()
	if _, err := loadBaseline(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("loadBaseline on missing file: expected error, got nil")
	}
	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write bad baseline: %v", err)
	}
	if _, err := loadBaseline(badPath); err == nil {
		t.Fatal("loadBaseline on malformed JSON: expected error, got nil")
	}
}

func TestGateDomainRules(t *testing.T) {
	t.Parallel()
	t.Run("domain file receiving time as argument passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/domain/ok.go",
			"package domain\nimport \"time\"\nfunc Normalize(now time.Time) time.Time { return now }\n")
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("domain forbidden import fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/domain/bad.go",
			"package domain\nimport \"context\"\nvar _ context.CancelFunc\n")
		expectFailure(t, checkArchitecture(root, base), "forbidden import \"context\"")
	})
	t.Run("domain time.Now fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/domain/clock.go",
			"package domain\nimport \"time\"\nfunc Now() time.Time { return time.Now() }\n")
		expectFailure(t, checkArchitecture(root, base), "time.Now() is forbidden in domain")
	})
	t.Run("domain aliased time.Now fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/domain/clock.go",
			"package domain\nimport tm \"time\"\nfunc Now() tm.Time { return tm.Now() }\n")
		expectFailure(t, checkArchitecture(root, base), "time.Now() is forbidden in domain")
	})
}

func TestGatePortsLayerRules(t *testing.T) {
	t.Parallel()
	t.Run("ports importing domain and stdlib passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/ports/repo.go",
			"package ports\nimport (\n\"context\"\n\"odea/server/internal/domain\"\n)\nvar _ domain.Thread\nvar _ context.Context\n")
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("ports importing third party fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/ports/bad.go",
			"package ports\nimport \"github.com/jackc/pgx/v5\"\nvar _ pgx.Tx\n")
		expectFailure(t, checkArchitecture(root, base), "forbidden in ports")
	})
	t.Run("ports importing app fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/ports/bad.go",
			"package ports\nimport \"odea/server/internal/app\"\nvar _ app.Service\n")
		expectFailure(t, checkArchitecture(root, base), "forbidden in ports")
	})
}

func TestGateForbiddenImportRatchet(t *testing.T) {
	t.Parallel()
	t.Run("unchanged legacy app net/http import passes", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "server/internal/app/auth_service.go",
			"package app\nimport \"net/http\"\nvar _ http.Request\n")
		expectPass(t, checkArchitecture(root, snapshotBaseline(t, root)))
	})
	t.Run("second app net/http import exceeds baseline", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "server/internal/app/auth_service.go",
			"package app\nimport \"net/http\"\nvar _ http.Request\n")
		base := snapshotBaseline(t, root)
		writeSource(t, root, "server/internal/app/auth_service.go",
			"package app\nimport \"net/http\"\nimport legacyhttp \"net/http\"\nvar _ http.Request\nvar _ legacyhttp.Request\n")
		expectFailure(t, checkArchitecture(root, base), "baseline allows 1")
	})
	t.Run("new app net/http import fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/app/new.go",
			"package app\nimport \"net/http\"\nvar _ http.Request\n")
		expectFailure(t, checkArchitecture(root, base), "forbidden import \"net/http\"")
	})
	t.Run("new httpapi pgx import fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/adapters/httpapi/new.go",
			"package httpapi\nimport \"github.com/jackc/pgx/v5\"\nvar _ pgx.Tx\n")
		expectFailure(t, checkArchitecture(root, base), "forbidden import \"github.com/jackc/pgx/v5\"")
	})
}

func TestGateHTTPAPISQLRatchet(t *testing.T) {
	t.Parallel()
	t.Run("url query in new httpapi file passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/adapters/httpapi/new.go",
			"package httpapi\nfunc f(r *Req) string { return r.URL.Query().Get(\"x\") }\n")
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("db query in new httpapi file fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/adapters/httpapi/new.go",
			"package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx, \"SELECT 1\") }\n")
		expectFailure(t, checkArchitecture(root, base), "new httpapi file contains 1 direct SQL/Tx calls")
	})
	t.Run("existing httpapi file cannot grow sql calls", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "server/internal/adapters/httpapi/legacy.go",
			"package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx, \"SELECT 1\") }\n")
		base := snapshotBaseline(t, root)
		writeSource(t, root, "server/internal/adapters/httpapi/legacy.go",
			"package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx, \"SELECT 1\"); db.Exec(ctx, \"DELETE FROM x\") }\n")
		expectFailure(t, checkArchitecture(root, base), "exceeds baseline 1")
	})
	t.Run("commented sql call in new httpapi file passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/adapters/httpapi/new.go",
			"package httpapi\n// db.Query(ctx, \"SELECT 1\")\nfunc f() {}\n")
		expectPass(t, checkArchitecture(root, base))
	})
}

func TestGateAppPortsAssertionsRatchet(t *testing.T) {
	t.Parallel()
	t.Run("new app file with ports assertion fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/app/new.go",
			"package app\nimport \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(ports.Repository) }\n")
		expectFailure(t, checkArchitecture(root, base), "new app file contains 1 ports type assertions")
	})
	t.Run("new app file without assertions passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "server/internal/app/new.go",
			"package app\nimport \"odea/server/internal/ports\"\nfunc f(repo ports.Repository) ports.Repository { return repo }\n")
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("existing app file cannot grow assertions", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "server/internal/app/service.go",
			"package app\nimport \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(ports.A) }\n")
		base := snapshotBaseline(t, root)
		writeSource(t, root, "server/internal/app/service.go",
			"package app\nimport \"odea/server/internal/ports\"\nfunc f(v any) { _, _ = v.(ports.A); _, _ = v.(ports.B) }\n")
		expectFailure(t, checkArchitecture(root, base), "exceeds baseline 1")
	})
}

func TestGateFileSizeAndParityNames(t *testing.T) {
	t.Parallel()
	padded := func(lines int) string {
		return "package connector\n" + strings.Repeat("// filler\n", lines-1)
	}
	t.Run("new file at 600 lines passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/new.go", padded(600))
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("new file over 600 lines fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/new.go", padded(601))
		expectFailure(t, checkArchitecture(root, base), "maximum 600")
	})
	t.Run("legacy large file is frozen", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "connector/legacy.go", padded(601))
		base := snapshotBaseline(t, root)
		expectPass(t, checkArchitecture(root, base))
		writeSource(t, root, "connector/legacy.go", padded(602))
		expectFailure(t, checkArchitecture(root, base), "frozen baseline")
	})
	t.Run("new parity filename fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/legacy_parity.go", "package connector\n")
		expectFailure(t, checkArchitecture(root, base), "legacy parity pattern")
	})
	t.Run("baselined parity filename passes unchanged", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "server/internal/adapters/httpapi/ui_parity.go", "package httpapi\n")
		expectPass(t, checkArchitecture(root, snapshotBaseline(t, root)))
	})
}

func TestGateIgnoresTestFiles(t *testing.T) {
	t.Parallel()
	root, base := seedTree(t)
	writeSource(t, root, "server/internal/domain/huge_test.go",
		"package domain\nimport \"context\"\n"+strings.Repeat("// filler\n", 700))
	writeSource(t, root, "server/internal/adapters/httpapi/new_test.go",
		"package httpapi\nfunc f(db DB, ctx Ctx) { db.Query(ctx, \"SELECT 1\") }\n")
	expectPass(t, checkArchitecture(root, base))
}
