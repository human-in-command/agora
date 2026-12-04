package operations

import (
	"agora/connector/internal/v3fake"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// `agora piece <fil> <n> [--vers <chemin>]`. Neither server nor socket: the
// download is an injected function; the file is written in a test folder.

func TestSafeName(t *testing.T) {
	for _, c := range []struct{ name, typ, expected string }{
		{"capture.png", "image/png", "capture.png"},
		{"capture écran.png", "image/png", "capture écran.png"},
		{"../../etc/passwd", "image/png", "passwd"},
		{"C:\\Users\\x\\cap.png", "image/png", "cap.png"},
		{"..", "application/pdf", "piece-12.pdf"},
		{"", "image/webp", "piece-12.webp"},
		{"a\x00b\nc.png", "image/png", "abc.png"},
		{".cache", "image/png", "cache"},
		{"", "application/zip", "piece-12.zip"},
		{"rapport.docx", "application/zip", "rapport.docx"},
	} {
		if got := SafeName(c.name, "12", c.typ); got != c.expected {
			t.Errorf("NomSur(%q) = %q, attendu %q", c.name, got, c.expected)
		}
	}
	if got := SafeName(strings.Repeat("x", 300)+".png", "1", "image/png"); len(got) > 120 || !strings.HasSuffix(got, ".png") {
		t.Errorf("borne : %q", got)
	}
}

func TestAbsolutePath(t *testing.T) {
	base := filepath.FromSlash("/home/x/depot")
	sep := string(filepath.Separator)
	for _, c := range []struct{ toPath, expected string }{
		{"", ""},
		{"capture.png", filepath.Join(base, "capture.png")},
		{"pieces" + sep, filepath.Join(base, "pieces") + sep},
		{filepath.FromSlash("/tmp/a.png"), filepath.FromSlash("/tmp/a.png")},
	} {
		if got := AbsolutePath(c.toPath, base); got != c.expected {
			t.Errorf("CheminAbsolu(%q) = %q, attendu %q", c.toPath, got, c.expected)
		}
	}
}

func fakeFilePath(name, typ string, bytesList string) func(string) (*api.File, error) {
	return func(path string) (*api.File, error) {
		if path != "/v2/threads/88/pieces/12" {
			return nil, errors.New("chemin inattendu : " + path)
		}
		return &api.File{Bytes: []byte(bytesList), Type: typ, Name: name}, nil
	}
}

func attachmentOperation(t *testing.T, such func(string) (*api.File, error), args A) (Output, error) {
	t.Helper()
	g := &Operations{download: v3fake.Download(t, such)}
	return g.attachment(args, nil)
}

func TestAttachmentInTempDir(t *testing.T) {
	tmp := t.TempDir()
	s, err := attachmentOperation(t, fakeFilePath("capture.png", "image/png", "\x89PNG-octets"),
		A{"thread": int64(88), "n": int64(12), "_tmp": tmp})
	if err != nil {
		t.Fatal(err)
	}
	raw := pyjson.Obj(s.Raw)
	path := pyjson.Str(raw.Get("chemin"))
	if filepath.Dir(filepath.Dir(path)) != tmp || filepath.Base(path) != "capture.png" ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(path)), "agora-piece-") {
		t.Errorf("chemin : %s", path)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "\x89PNG-octets" {
		t.Errorf("contenu : %q %v", b, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("droits : %v", fi.Mode())
	}
	firstOne := strings.SplitN(s.Text, "\n", 2)[0]
	if firstOne != "ok attachment #12 · capture.png · 11 B · image/png → "+path {
		t.Errorf("sortie : %q", s.Text)
	}
	if !strings.Contains(s.Text, "reading tool") || !strings.Contains(s.Text, "without vision") {
		t.Errorf("conseil absent : %q", s.Text)
	}
}

// A ZIP archive is written as is; the advice says Agora does not open it,
// without talking about an image.
func TestArchivedAttachment(t *testing.T) {
	d := t.TempDir()
	s, err := attachmentOperation(t, fakeFilePath("sources.zip", "application/zip", "PK\x03\x04-octets"),
		A{"thread": int64(88), "n": int64(12), "to": d})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d, "sources.zip")
	if b, _ := os.ReadFile(path); string(b) != "PK\x03\x04-octets" {
		t.Fatalf("octets : %q", b)
	}
	if !strings.Contains(s.Text, "ZIP archive") || strings.Contains(s.Text, "image") {
		t.Errorf("conseil archive : %q", s.Text)
	}
}

func TestAttachmentToFileOrFolder(t *testing.T) {
	d := t.TempDir()
	// An existing folder: the attachment's name is added to it.
	s, err := attachmentOperation(t, fakeFilePath("rapport.pdf", "application/pdf", "%PDF-1.4"),
		A{"thread": int64(88), "n": int64(12), "to": d})
	if err != nil || pyjson.Str(pyjson.Obj(s.Raw).Get("chemin")) != filepath.Join(d, "rapport.pdf") {
		t.Fatalf("%v %v", s, err)
	}
	if !strings.Contains(s.Text, "PDF") {
		t.Errorf("conseil PDF : %q", s.Text)
	}
	// A file path: written as is.
	f := filepath.Join(d, "copie.pdf")
	if _, err := attachmentOperation(t, fakeFilePath("rapport.pdf", "application/pdf", "%PDF-1.4"),
		A{"thread": int64(88), "n": int64(12), "to": f}); err != nil {
		t.Fatal(err)
	}
	// Never overwrite.
	_, err = attachmentOperation(t, fakeFilePath("rapport.pdf", "application/pdf", "%PDF-1.4"),
		A{"thread": int64(88), "n": int64(12), "to": f})
	var rl *local.LocalRefusal
	if !errors.As(err, &rl) || rl.Code != "existe" || rl.WhatToDo == "" {
		t.Errorf("écrasement : %v", err)
	}
	// A relative path never gets here (the command makes it absolute):
	// refused.
	_, err = attachmentOperation(t, fakeFilePath("rapport.pdf", "application/pdf", "%PDF-1.4"),
		A{"thread": int64(88), "n": int64(12), "to": "relatif.pdf"})
	if !errors.As(err, &rl) || rl.Code != "usage" {
		t.Errorf("relatif : %v", err)
	}
}

func TestAttachmentAgoraRefusal(t *testing.T) {
	refusal := api.NewRefusal(404, map[string]any{"error": "inconnu", "why": "Aucune piece 12 dans le fil 88."})
	_, err := attachmentOperation(t, func(string) (*api.File, error) { return nil, refusal },
		A{"thread": int64(88), "n": int64(12), "_tmp": t.TempDir()})
	var r *api.Refusal
	if !errors.As(err, &r) || r.ErrorName != "not_found" {
		t.Errorf("%v", err)
	}
}
