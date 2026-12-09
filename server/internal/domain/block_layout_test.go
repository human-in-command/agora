package domain

import (
	"testing"
	"time"
)

func laidBlocks(t *testing.T, spec string) []Block {
	t.Helper()
	no, yes := false, true
	body, heading := "Body", "## Heading"
	var out []Block
	for i, c := range spec {
		b := Block{ID: int64(i + 1), Type: "text", Content: &body, Beside: &no}
		switch c {
		case 'o': // a block older than agent-made layouts
			b.Beside = nil
		case 'b': // below
		case 'r': // beside
			b.Beside = &yes
		case 's':
			b.Type, b.Content = "section", &heading
		case 'h':
			b.Content, b.Beside = &heading, nil
		case 'x': // archived
			now := time.Now()
			b.ArchivedAt, b.Beside = &now, nil
		default:
			t.Fatalf("unknown block %q", c)
		}
		out = append(out, b)
	}
	return out
}

func TestDeckLaidOut(t *testing.T) {
	for spec, want := range map[string]bool{
		"":     false,
		"s":    false,
		"oo":   false,
		"ob":   false, // a panel joins an older deck: its images stay arranged
		"or":   true,
		"b":    true,
		"sbrb": true,
		"hbxb": true, // neither a heading nor an archived block counts
	} {
		if got := DeckLaidOut(laidBlocks(t, spec)); got != want {
			t.Errorf("%q: laid out %v, want %v", spec, got, want)
		}
	}
}

func TestCheckBeside(t *testing.T) {
	for spec, ok := range map[string]bool{
		"":     false,
		"s":    false,
		"bs":   false,
		"bh":   false,
		"x":    false,
		"b":    true,
		"o":    true,
		"sb":   true,
		"bx":   true,
		"br":   true,
		"brr":  false,
		"brrb": true,
		"bxrr": false,
	} {
		ref := CheckBeside(laidBlocks(t, spec))
		if (ref == nil) != ok {
			t.Errorf("%q: accepted %v, want %v", spec, ref == nil, ok)
		}
	}
}

func TestHeadingOnly(t *testing.T) {
	placed := false
	for _, c := range []struct {
		name, content string
		beside        *bool
		choices       []DeckChoice
		want          bool
	}{
		{"older title with a short intro", "## Title\nintro", nil, nil, true},
		{"placed panel with a title", "## Title\n\nsome text", &placed, nil, false},
		{"placed title alone", "\n## Title\n", &placed, nil, true},
		{"title with choices", "## Title", &placed, DefaultDeckChoices(), false},
		{"plain text", "some text", &placed, nil, false},
	} {
		b := Block{Type: "text", Content: &c.content, Beside: c.beside, Choices: c.choices}
		if got := HeadingOnly(b); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBlocksBefore(t *testing.T) {
	blocks := laidBlocks(t, "bbb")
	id := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		after *int64
		want  int
	}{{nil, 3}, {id(0), 0}, {id(1), 1}, {id(3), 3}} {
		if got := len(BlocksBeforeInsertion(blocks, c.after)); got != c.want {
			t.Errorf("%d blocks before, want %d", got, c.want)
		}
	}
	if got := len(BlocksBefore(blocks, 2)); got != 1 {
		t.Errorf("before block 2: %d", got)
	}
}
