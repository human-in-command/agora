package grammar

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agora/connector/internal/pyjson"
)

// Request is the result of parsing the arguments.
type Request struct {
	Command string
	Args    map[string]any
	JSON    bool
	Session *string
	// Warnings: what the parsing changed (a cut summary), to be said
	// next to the response.
	Warnings []string
	// French: the French words typed in this call (command, flags, choices)
	// that have an English form.
	French []string
}

// value converts an argument or option value (`_valeur` in Python). `french`
// receives the French choice typed in place of the English one (nil: not
// counted).
func (g *Grammar) value(typ string, choices, frenchChoices []string, shows, raw string, cmd *Command, french *[]string) (any, error) {
	switch typ {
	case TypeInt:
		v, ok := pyInt(raw)
		if !ok {
			return nil, usage(cmd.Name, "%s: an integer is expected (got %s)", shows, pyRepr(raw))
		}
		if isNegative(v) {
			return nil, usage(cmd.Name, "%s: a positive number is expected", shows)
		}
		return v, nil
	case TypeChoice:
		typed := raw
		if a, ok := cmd.Alias[raw]; ok {
			raw = a
		}
		for i, x := range choices {
			if x == raw || frenchChoices[i] == raw {
				if typed != x && french != nil {
					*french = append(*french, typed)
				}
				return x, nil
			}
		}
		return nil, usage(cmd.Name, "%s: %s is not one of %s", shows, pyRepr(raw), strings.Join(choices, " | "))
	}
	return raw, nil
}

func (g *Grammar) argValue(a *Arg, raw string, cmd *Command, french *[]string) (any, error) {
	return g.value(a.Type, a.Choices, a.FrenchChoices, "<"+a.Name+">", raw, cmd, french)
}

func (g *Grammar) optValue(o *Opt, raw string, cmd *Command, french *[]string) (any, error) {
	return g.value(o.Type, o.Choices, o.FrenchChoices, o.last(), raw, cmd, french)
}

func splitEqual(t string) (key string, equal bool, val string) {
	if i := strings.IndexByte(t, '='); i >= 0 {
		return t[:i], true, t[i+1:]
	}
	return t, false, ""
}

// Parse: the command's arguments → a Request, or *UsageError.
//
// `--opt value`, `--opt=value`, `--` ends the options; the common options
// (`--json`, `-s <code>`) go anywhere, including before the command; a
// `reste` positional takes all remaining words.
func (g *Grammar) Parse(argv []string) (*Request, error) {
	argv = append([]string(nil), argv...)
	globals := map[string]*Opt{}
	for i := range g.Global {
		for _, f := range g.Global[i].Flags {
			globals[f] = &g.Global[i]
		}
	}
	var front []string
	for len(argv) > 0 {
		key, equal, _ := splitEqual(argv[0])
		o, ok := globals[key]
		if !ok {
			break
		}
		n := 1
		if o.Type != TypeFlag && !equal {
			n = 2
		}
		if n > len(argv) {
			n = len(argv)
		}
		front = append(front, argv[:n]...)
		argv = argv[n:]
	}
	if len(argv) == 0 || argv[0] == "-h" || argv[0] == "--help" {
		return &Request{Command: "help", Args: map[string]any{"command": nil}}, nil
	}
	var french []string
	if c := g.byFrench[argv[0]]; c != nil && g.byName[argv[0]] == nil {
		french = append(french, argv[0])
	}
	argv = append(append([]string{g.Resolve(argv[0])}, front...), argv[1:]...)
	name := argv[0]
	cmd := g.byName[name]
	if cmd == nil {
		var close []string
		start := pyPrefix(name, 3)
		// The English names, which the help lists; the French ones only when
		// none of them matches (the call was typed in French).
		for _, c := range g.Commands {
			if strings.HasPrefix(c.Name, start) && len(close) < 4 {
				close = append(close, c.Name)
			}
		}
		if len(close) == 0 {
			for _, c := range g.Commands {
				if c.French != c.Name && strings.HasPrefix(c.French, start) && len(close) < 4 {
					close = append(close, c.French)
				}
			}
		}
		reason := "unknown command \"" + name + "\""
		if len(close) > 0 {
			reason += " (did you mean: " + strings.Join(close, ", ") + "?)"
		}
		return nil, &UsageError{Reason: reason}
	}
	allOf := make([]*Opt, 0, len(cmd.Opts)+len(g.Global))
	for i := range cmd.Opts {
		allOf = append(allOf, &cmd.Opts[i])
	}
	for i := range g.Global {
		allOf = append(allOf, &g.Global[i])
	}
	// Register global flags first so command-specific options (e.g. deliver --json <payload>)
	// take precedence over global flags sharing the same name.
	opts := map[string]*Opt{}
	for i := range g.Global {
		o := &g.Global[i]
		for _, f := range o.Flags {
			opts[f] = o
		}
		for _, f := range o.FrenchFlags {
			opts[f] = o
		}
	}
	for i := range cmd.Opts {
		o := &cmd.Opts[i]
		for _, f := range o.Flags {
			opts[f] = o
		}
		for _, f := range o.FrenchFlags {
			opts[f] = o
		}
	}
	shown := cmd.Name
	values := map[string]any{}
	var positionals []string
	done := false
	for i := 1; i < len(argv); {
		t := argv[i]
		i++
		if done || t == "-" || !strings.HasPrefix(t, "-") || negative(t) {
			positionals = append(positionals, t)
			continue
		}
		if t == "--" {
			done = true
			continue
		}
		if t == "-h" || t == "--help" {
			return &Request{Command: "help", Args: map[string]any{"command": name}, French: french}, nil
		}
		key, equal, val := splitEqual(t)
		o := opts[key]
		if o == nil {
			seenSet := map[string]bool{}
			var knownOnes []string
			for _, x := range allOf {
				if d := x.last(); !seenSet[d] {
					seenSet[d] = true
					knownOnes = append(knownOnes, d)
				}
			}
			sort.Strings(knownOnes) // UTF-8 bytes: same order as code points
			return nil, usage(shown, "unknown option %s for \"%s\" (known: %s)", key, shown, strings.Join(knownOnes, " "))
		}
		if !contains(o.Flags, key) {
			french = append(french, key)
		}
		if o.Type == TypeFlag {
			if equal {
				return nil, usage(shown, "%s takes no value", key)
			}
			values[o.Name] = true
			continue
		}
		if !equal {
			if i >= len(argv) {
				return nil, usage(shown, "%s expects a value (%s)", key, o.valueOrName())
			}
			val = argv[i]
			i++
		}
		v, err := g.optValue(o, val, cmd, &french)
		if err != nil {
			return nil, err
		}
		if o.Multiple {
			l, _ := values[o.Name].([]any)
			values[o.Name] = append(l, v)
		} else if _, already := values[o.Name]; already {
			return nil, usage(shown, "%s given twice", key)
		} else {
			values[o.Name] = v
		}
	}
	args, err := g.positionals(cmd, positionals, &french)
	if err != nil {
		return nil, err
	}
	for i := range cmd.Opts {
		o := &cmd.Opts[i]
		v, present := values[o.Name]
		if o.Required && !present {
			return nil, usage(shown, "%s <%s> is required", o.last(), o.valueOrName())
		}
		switch {
		case present:
			args[o.Name] = v
		case o.Multiple:
			args[o.Name] = []any{}
		case o.Type == TypeFlag:
			args[o.Name] = false
		default:
			args[o.Name] = nil
		}
	}
	// the help is asked about a command under any of its names.
	if topic, ok := args["command"].(string); ok && name == "help" {
		args["command"] = g.Resolve(topic)
	}
	warn, err := clamp(cmd, args)
	if err != nil {
		return nil, err
	}
	r := &Request{Command: name, Args: args, Warnings: warn, French: french}
	if b, ok := values["json"].(bool); ok && b {
		r.JSON = true
	}
	if s, ok := values["session"].(string); ok {
		r.Session = &s
	}
	return r, nil
}

// clamp applies the length limits of the grammar before sending: a value
// that is too long is refused — nothing is sent only to be refused wholesale
// by Agora —, unless the option can be cut (the summary): it is then cut,
// and the warning says so. The lengths are those of the text as sent, never
// shorter than those Agora measures after trimming: the check is never wider
// than its own.
func clamp(cmd *Command, args map[string]any) ([]string, error) {
	excess := func(shows string, max, n int) error {
		return usage(cmd.Name, "%s: %d characters at most (got %d)", shows, max, n)
	}
	for i := range cmd.Args {
		a := &cmd.Args[i]
		if v, ok := args[a.Name].(string); ok && a.Max > 0 && pyLen(v) > a.Max {
			return nil, excess("<"+a.Name+">", a.Max, pyLen(v))
		}
	}
	var warn []string
	for i := range cmd.Opts {
		o := &cmd.Opts[i]
		if l, ok := args[o.Name].([]any); ok {
			if o.MaxCount > 0 && len(l) > o.MaxCount {
				return nil, usage(cmd.Name, "%s: %d at most (got %d)", o.last(), o.MaxCount, len(l))
			}
			for k, x := range l {
				if v, ok := x.(string); ok && o.Max > 0 && pyLen(v) > o.Max {
					return nil, excess(fmt.Sprintf("%s #%d", o.last(), k+1), o.Max, pyLen(v))
				}
			}
			continue
		}
		v, ok := args[o.Name].(string)
		if !ok || o.Max == 0 || pyLen(v) <= o.Max {
			continue
		}
		if !o.Truncates {
			return nil, excess(o.last(), o.Max, pyLen(v))
		}
		args[o.Name] = string([]rune(v)[:o.Max-1]) + "…"
		warn = append(warn, fmt.Sprintf("%s cut to %d characters (got %d); the detail stays in the text",
			o.last(), o.Max, pyLen(v)))
	}
	return warn, nil
}

func (g *Grammar) positionals(cmd *Command, words []string, french *[]string) (map[string]any, error) {
	out := map[string]any{}
	i := 0
	for k := range cmd.Args {
		a := &cmd.Args[k]
		if a.Multiple {
			rest := words[i:]
			if len(rest) == 0 && !a.Optional {
				return nil, usage(cmd.Name, "<%s> is missing (at least one)", a.Name)
			}
			l := make([]any, 0, len(rest))
			for _, m := range rest {
				v, err := g.argValue(a, m, cmd, french)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			out[a.Name] = l
			i = len(words)
			continue
		}
		if a.Rest {
			text := stripPy(strings.Join(words[i:], " "))
			if text == "" && !a.Optional {
				return nil, usage(cmd.Name, "<%s> is missing", a.Name)
			}
			if text == "" {
				out[a.Name] = nil
			} else {
				v, err := g.argValue(a, text, cmd, french)
				if err != nil {
					return nil, err
				}
				out[a.Name] = v
			}
			i = len(words)
			continue
		}
		if i >= len(words) {
			if a.Optional {
				out[a.Name] = nil
				continue
			}
			return nil, usage(cmd.Name, "<%s> is missing", a.Name)
		}
		v, err := g.argValue(a, words[i], cmd, french)
		if err != nil {
			return nil, err
		}
		out[a.Name] = v
		i++
	}
	if i < len(words) {
		return nil, usage(cmd.Name, "too many arguments: %s (a text with spaces goes between quotes)",
			pyRepr(strings.Join(words[i:], " ")))
	}
	return out, nil
}

// Validate: on the service side, do the arguments that came through the
// socket respect the grammar? Returns the normalized arguments (known keys
// only). Does not trust the command that parsed them. `args` comes from a
// JSON decoding with UseNumber.
func (g *Grammar) Validate(name string, args any) (map[string]any, error) {
	cmd := g.byName[name]
	if cmd == nil {
		return nil, &UsageError{Reason: "unknown command \"" + name + "\""}
	}
	shown := cmd.Name
	m, ok := args.(map[string]any)
	if !ok {
		return nil, usage(shown, "unreadable arguments (an object is expected)")
	}
	out := map[string]any{}
	for k := range cmd.Args {
		a := &cmd.Args[k]
		v := m[a.Name]
		shows := "<" + a.Name + ">"
		switch {
		case a.Multiple:
			l, ok := v.([]any)
			if !ok || (len(l) == 0 && !a.Optional) {
				return nil, usage(shown, "<%s>: a list is expected", a.Name)
			}
			r := make([]any, 0, len(l))
			for _, x := range l {
				y, err := g.typeOn(a.Type, a.Choices, a.FrenchChoices, shows, x, cmd)
				if err != nil {
					return nil, err
				}
				r = append(r, y)
			}
			out[a.Name] = r
		case v == nil:
			if !a.Optional {
				return nil, usage(shown, "<%s> is missing", a.Name)
			}
			out[a.Name] = nil
		default:
			y, err := g.typeOn(a.Type, a.Choices, a.FrenchChoices, shows, v, cmd)
			if err != nil {
				return nil, err
			}
			out[a.Name] = y
		}
	}
	for k := range cmd.Opts {
		o := &cmd.Opts[k]
		v := m[o.Name]
		switch {
		case o.Type == TypeFlag:
			out[o.Name] = pyjson.Truthy(v)
		case o.Multiple:
			if v == nil {
				v = []any{}
			}
			l, ok := v.([]any)
			if !ok {
				return nil, usage(shown, "%s: a list is expected", o.last())
			}
			r := make([]any, 0, len(l))
			for _, x := range l {
				y, err := g.typeOn(o.Type, o.Choices, o.FrenchChoices, o.last(), x, cmd)
				if err != nil {
					return nil, err
				}
				r = append(r, y)
			}
			out[o.Name] = r
		case v == nil:
			if o.Required {
				return nil, usage(shown, "%s is required", o.last())
			}
			out[o.Name] = nil
		default:
			y, err := g.typeOn(o.Type, o.Choices, o.FrenchChoices, o.last(), v, cmd)
			if err != nil {
				return nil, err
			}
			out[o.Name] = y
		}
	}
	return out, nil
}

func (g *Grammar) typeOn(typ string, choices, frenchChoices []string, shows string, v any, cmd *Command) (any, error) {
	if typ == TypeInt {
		var n any
		switch x := v.(type) {
		case json.Number:
			if e, ok := jsonInt(string(x)); ok {
				n = e
			}
		case int64:
			n = x
		case int:
			n = int64(x)
		}
		if n == nil || isNegative(n) {
			return nil, usage(cmd.Name, "%s: a positive integer is expected", shows)
		}
		return n, nil
	}
	s, ok := v.(string)
	if !ok || stripPy(s) == "" || pyLen(s) > 10_000 {
		return nil, usage(cmd.Name, "%s: a text is expected", shows)
	}
	if typ == TypeChoice {
		return g.value(typ, choices, frenchChoices, shows, s, cmd, nil)
	}
	return s, nil
}

// jsonInt: is a JSON number an integer (Python: `int`, not `float`)?
func jsonInt(s string) (any, bool) {
	if strings.ContainsAny(s, ".eE") {
		return nil, false
	}
	return pyInt(s)
}

func contains(list []string, word string) bool {
	for _, x := range list {
		if x == word {
			return true
		}
	}
	return false
}
