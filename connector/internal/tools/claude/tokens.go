// The tokens of a session: the sum of the `message.usage` of the transcript,
// read moving forward — only what has been added since the previous read. Only
// the counters are read, never the text.
package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"os"

	"agora/connector/internal/contract"
)

// tokensBlock: what one read pass reads at most at once.
const tokensBlock = 1 << 20

// tokenCount: where the reading of a transcript stands. Pret: the file has
// been read to the end at least once — before that, the total would be partial.
type tokenCount struct {
	pos     int64
	seenSet map[string]struct{}
	tokens  contract.Tokens
	ready   bool
}

// usageLine: the only fields read from a transcript line.
type usageLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input         int64 `json:"input_tokens"`
			Output        int64 `json:"output_tokens"`
			CacheRead     int64 `json:"cache_read_input_tokens"`
			CacheCreation int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

var (
	usageMark     = []byte(`"usage"`)
	assistantMark = []byte(`"assistant"`)
)

// AddTokens adds to `t` the usage of the complete lines of `b`: the
// assistant messages of the main conversation (not of a subagent), counted once
// per message identifier — Claude Code writes a message on several lines that
// carry the same usage. Returns the number of bytes read, up to the last newline:
// a cut line will be re-read whole.
func AddTokens(b []byte, seenSet map[string]struct{}, t *contract.Tokens) int {
	read := 0
	for {
		i := bytes.IndexByte(b[read:], '\n')
		if i < 0 {
			return read
		}
		line := b[read : read+i]
		read += i + 1
		if !bytes.Contains(line, usageMark) || !bytes.Contains(line, assistantMark) {
			continue
		}
		var l usageLine
		if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.IsSidechain {
			continue
		}
		u, id := l.Message.Usage, l.Message.ID
		if u == nil || id == "" || (l.Message.Model != "" && l.Message.Model[0] == '<') {
			continue
		}
		if _, ok := seenSet[id]; ok {
			continue
		}
		seenSet[id] = struct{}{}
		t.Input += u.Input
		t.Output += u.Output
		t.CacheRead += u.CacheRead
		t.CacheWrite += u.CacheCreation
		t.Requests++
	}
}

// advance reads what was added to the transcript since `c.pos`. A file shorter
// than before has been rewritten: the count starts again from zero.
func (c *tokenCount) advance(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() < c.pos || c.seenSet == nil {
		*c = tokenCount{seenSet: map[string]struct{}{}}
	}
	if _, err := f.Seek(c.pos, io.SeekStart); err != nil {
		return err
	}
	buf := make([]byte, 0, tokensBlock)
	for {
		n, err := io.ReadFull(f, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		read := AddTokens(buf, c.seenSet, &c.tokens)
		c.pos += int64(read)
		rest := copy(buf, buf[read:])
		buf = buf[:rest]
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			c.ready = true
			return nil
		}
		if err != nil {
			return err
		}
		if rest == cap(buf) {
			// A line longer than the block: the block grows.
			more := make([]byte, rest, 2*cap(buf))
			copy(more, buf)
			buf = more
		}
	}
}

// ReadTokens: contract.ReadsTokens — the sum of the transcript usages. nil as long
// as the transcript has not been read to the end once.
func (c *Claude) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.transcript(s)
	if path == "" {
		return nil, nil
	}
	l := c.reading(s)
	if l.account == nil {
		l.account = &tokenCount{}
	}
	if err := l.account.advance(path); err != nil || !l.account.ready {
		return nil, nil
	}
	t := l.account.tokens
	t.WithRequests = true
	return &t, nil
}

func (c *Claude) ReadTokensCondition(s *contract.LocalSession) string {
	return c.transcriptCondition(s)
}
