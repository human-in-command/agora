package stale

// No live pattern. The patterns only survive in Agora's code in the places
// that detect or remove the old installation; a pattern that becomes live
// again (a route, a header, an environment variable served again) would get
// a guide that tells the truth reported as outdated: it must leave the list.
// The test walks `connector/` and `sentinel_agora/`, tests excluded, and reads
// the code and its strings, not the comments ("formerly `agora-hook`" tells
// history, not an instruction).

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// places: the files that carry the patterns in order to detect or remove the
// old installation, relative to the repository root.
var places = map[string]bool{
	"connector/internal/stale/patterns.go":           true, // the list itself
	"connector/internal/installation/legacy.go":      true,
	"connector/internal/installation/agora_skill.go": true,
	"connector/internal/hooks/old.go":                true,
	// The help of `agora installer` describes what the installation offers
	// to remove ("hooks d'agora-hook, relais agora-relay…").
	"connector/cmd/agora/installation.go": true,
}

// goCode: the tokens of a Go file, without its comments.
func goCode(src []byte) string {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	var b strings.Builder
	for {
		_, tok, reads := s.Scan()
		if tok == token.EOF {
			return b.String()
		}
		b.WriteString(reads)
		b.WriteString(" ")
	}
}

// pythonCode: the lines of a Python file, without comments or docstrings (a
// triple string that opens a line). An assigned triple string (`X = """…`)
// is code, kept.
func pythonCode(src []byte) string {
	var b strings.Builder
	doc := ""
	for _, l := range strings.Split(string(src), "\n") {
		t := strings.TrimSpace(l)
		if doc != "" {
			if strings.Contains(t, doc) {
				doc = ""
			}
			continue
		}
		if strings.HasPrefix(t, "#") {
			continue
		}
		for _, q := range []string{`"""`, `'''`} {
			for _, p := range []string{"", "r", "f", "rf"} {
				if strings.HasPrefix(t, p+q) {
					if !strings.Contains(t[len(p)+3:], q) {
						doc = q
					}
					t = ""
				}
			}
		}
		b.WriteString(t)
		b.WriteString("\n")
	}
	return b.String()
}

// webCode: the lines of an interface file, without line comments.
func webCode(src []byte) string {
	var b strings.Builder
	for _, l := range strings.Split(string(src), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
			continue
		}
		b.WriteString(t)
		b.WriteString("\n")
	}
	return b.String()
}

func TestNoLivePattern(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	seenSet := 0
	for _, d := range []string{"connector", "sentinel_agora"} {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := e.Name()
			if e.IsDir() {
				if name == "testdata" || name == "tests" || name == "node_modules" || name == "__pycache__" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if places[rel] || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "test_") {
				return nil
			}
			var code string
			switch filepath.Ext(name) {
			case ".go":
				src, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				code = goCode(src)
			case ".py":
				src, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				code = pythonCode(src)
			case ".js", ".html", ".css":
				src, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				code = webCode(src)
			case ".json", ".yaml", ".md":
				src, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				code = string(src)
			default:
				return nil
			}
			seenSet++
			if _, patterns := Find(code); len(patterns) > 0 {
				t.Errorf("%s : motif vivant %v — s'il est servi de nouveau, il sort de perimes.Motifs", rel, patterns)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seenSet < 100 {
		t.Fatalf("%d fichiers lus : le dépôt n'a pas été trouvé depuis %s", seenSet, root)
	}
}

// The test can see: a pattern in code is found, not in a comment or a
// docstring.
func TestNoLivePatternCanSee(t *testing.T) {
	if _, m := Find(goCode([]byte("package x\n// ex agora-hook\nvar s = \"agora-hook\"\n"))); len(m) != 1 {
		t.Error("Go : la chaîne est du code")
	}
	if _, m := Find(goCode([]byte("package x\n// ex agora-hook\n/* AGORA_AUTHOR */\n"))); len(m) != 0 {
		t.Error("Go : un commentaire n'est pas du code")
	}
	py := "def f():\n    \"\"\"Doc : ~/.config/agora/token\n    suite\"\"\"\n    # agora-watch\n    return \"ok\"\n"
	if _, m := Find(pythonCode([]byte(py))); len(m) != 0 {
		t.Errorf("Python : docstring et commentaire : %v", m)
	}
	if _, m := Find(pythonCode([]byte("H = \"X-Agora-Agent\"\n"))); len(m) != 1 {
		t.Error("Python : la chaîne est du code")
	}
}
