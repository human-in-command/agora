package domain

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const maxExtractedRefsPerKind = 200

// TextRefIDs holds the deduplicated, sorted candidate Agora object IDs extracted
// from rendered texts (messages, cards, documents, remarks) for batched server-side
// title resolution.
type TextRefIDs struct {
	ThreadIDs   []int64
	MessageIDs  []int64
	DocumentIDs []int64
}

// Empty reports whether no candidate reference IDs were found.
func (r TextRefIDs) Empty() bool {
	return len(r.ThreadIDs) == 0 && len(r.MessageIDs) == 0 && len(r.DocumentIDs) == 0
}

var (
	// Explicit forms: [[thread:T]], [[msg:T/M]], [[msg:M]], [[doc:T/D]], [[doc:D]],
	// [[card:T/M]], [[card:M]], with optional |label.
	explicitRefRe = regexp.MustCompile(`(?i)\[\[(thread|msg|doc|card):(\d{1,12})(?:/(\d{1,12}))?(?:\|[^\]\[\n]{1,80})?\]\]`)

	// Plain forms matching refs-pure.js: msg N, message #N, fil N, thread #N,
	// thread NNN (3+ digits), doc #N.
	plainRefRe = regexp.MustCompile(`(?i)(?:^|[^0-9A-Za-z_#/@.\-])(?:(msg|message|fil|thread)(?:\s+(#?)|(#))|(doc)\s?(#))(\d{1,12})`)
)

// ExtractTextRefs scans one or more texts and returns deduplicated candidate IDs
// for threads, messages (including cards), and documents. For thread-scoped explicit
// forms like [[msg:T/M]] or [[doc:T/D]], only the item ID (M or D) is collected:
// resolving the item checks visibility on the item's real thread and returns its
// thread_id so the client can verify that it matches T.
func ExtractTextRefs(texts ...string) TextRefIDs {
	threads := make(map[int64]struct{})
	messages := make(map[int64]struct{})
	documents := make(map[int64]struct{})

	add := func(dst map[int64]struct{}, raw string) {
		if len(dst) >= maxExtractedRefsPerKind {
			return
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return
		}
		dst[id] = struct{}{}
	}

	for _, text := range texts {
		if text == "" {
			continue
		}
		for _, m := range explicitRefRe.FindAllStringSubmatch(text, -1) {
			kind := strings.ToLower(m[1])
			first, second := m[2], m[3]
			switch kind {
			case "thread":
				if second == "" {
					add(threads, first)
				}
			case "msg", "card":
				if second != "" {
					add(messages, second)
				} else {
					add(messages, first)
				}
			case "doc":
				if second != "" {
					add(documents, second)
				} else {
					add(documents, first)
				}
			}
		}
		for _, m := range plainRefRe.FindAllStringSubmatch(text, -1) {
			word := strings.ToLower(m[1])
			if word == "" {
				word = strings.ToLower(m[4])
			}
			hasHash := m[2] != "" || m[3] != "" || m[5] != ""
			digits := m[6]
			if !hasHash && (word == "message" || (word == "thread" && len(digits) < 3)) {
				continue
			}
			switch word {
			case "msg", "message":
				add(messages, digits)
			case "fil", "thread":
				add(threads, digits)
			case "doc":
				add(documents, digits)
			}
		}
	}

	return TextRefIDs{
		ThreadIDs:   sortedKeys(threads),
		MessageIDs:  sortedKeys(messages),
		DocumentIDs: sortedKeys(documents),
	}
}

func sortedKeys(m map[int64]struct{}) []int64 {
	if len(m) == 0 {
		return nil
	}
	out := make([]int64, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
