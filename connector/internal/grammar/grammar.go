// Package grammar carries the grammar of the `agora` command: the table of
// commands (an embedded JSON datum), the parsing of arguments, the
// revalidation on the service side and the help.
//
// The table comes from `connector/grammaire.json`, embedded by the root package
// of the module (`poste.Grammar`) and also read by the server for the
// welcome sheet: a single file is authoritative.
package grammar

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"agora/connector"
)

var embeddedGrammar = poste.Grammaire

// Exit codes of the command.
const (
	OK          = 0
	REFUSAL     = 1
	USAGE       = 2
	UNREACHABLE = 3
)

// Argument and option types.
const (
	TypeString = "texte"
	TypeInt    = "entier"
	TypeChoice = "choix"
	TypeFlag   = "drapeau"
)

// Every command, argument, option and choice has a canonical English name, the
// one the binary dispatches on, puts on the local socket, and prints in the
// help and the usage messages. The French name it had before stays accepted,
// nothing more. In the JSON, `nom`, `drapeaux` and `choix` hold the French
// form; `en`, `en_drapeaux` and `en_choix` the English one, when it differs.
// Load swaps them into the fields below.

// Arg is a positional. `Rest`: it takes all remaining words, joined by
// spaces; `Multiple`: a list (the remaining positionals).
type Arg struct {
	French         string   `json:"-"`
	English        string   `json:"en"`
	FrenchChoices  []string `json:"-"`
	EnglishChoices []string `json:"en_choix"`
	Name           string   `json:"nom"`
	Type           string   `json:"type"`
	Choices        []string `json:"choix"`
	Help           string   `json:"aide"`
	Optional       bool     `json:"facultatif"`
	Multiple       bool     `json:"multiple"`
	Rest           bool     `json:"reste"`
	// Max: maximum length, in characters; 0: none.
	Max int `json:"max"`
}

// Opt is an option. Type `drapeau`: without a value; `Multiple`: repeatable.
type Opt struct {
	French         string   `json:"-"`
	English        string   `json:"en"`
	FrenchFlags    []string `json:"-"`
	EnglishFlags   []string `json:"en_drapeaux"`
	FrenchChoices  []string `json:"-"`
	EnglishChoices []string `json:"en_choix"`
	Name           string   `json:"nom"`
	Flags          []string `json:"drapeaux"`
	Type           string   `json:"type"`
	Choices        []string `json:"choix"`
	Value          string   `json:"valeur"`
	Help           string   `json:"aide"`
	Required       bool     `json:"requis"`
	Multiple       bool     `json:"multiple"`
	// Max, maximum length of each value (0: none); MaxCount, maximum number
	// of values of a repeatable option; Truncates, the value that is too long
	// is cut, with a warning, instead of being refused (the summary only,
	// the owner's decision).
	Max       int  `json:"max"`
	MaxCount  int  `json:"nombre_max"`
	Truncates bool `json:"tronquer"`
}

// Command is an entry of the table.
type Command struct {
	French   string            `json:"-"`
	English  string            `json:"en"`
	Name     string            `json:"nom"`
	Family   string            `json:"famille"`
	Summary  string            `json:"resume"`
	Args     []Arg             `json:"args"`
	Opts     []Opt             `json:"opts"`
	Text     string            `json:"texte"` // "" | "requis" | "facultatif"
	NameText string            `json:"texte_nom"`
	Writes   bool              `json:"ecrit"`
	Example  string            `json:"exemple"`
	Alias    map[string]string `json:"alias"`
	// Hidden: a command absent from the list of `agora aide`; its detailed
	// help remains.
	Hidden bool `json:"cachee"`
	// ReadOperations: for a writing command whose `geste` positional also
	// selects reads (travail, bloc), the operations that only read. Empty:
	// the whole command decides.
	ReadOperations []string `json:"gestes_lecture"`
	// MainCommand: nil, the command is not a main one; otherwise its rank at
	// the head of `agora help` ("Getting started:") and in the welcome
	// sheet, and the options kept in its short form.
	MainCommand *MainCommand `json:"principale"`
	// Who: who can use the command and within which limits, a line drawn
	// from the server's guard; `agora help <command>` shows it under the
	// summary. Empty: nothing more to say.
	Who string `json:"qui"`
	// See: a cross-reference line (`agora help rendering: …`), shown by `agora
	// help <command>` after standard input. Empty: no reference.
	See string `json:"voir"`
}

// Topic: a help topic that is not a command (`agora help rendering`); the
// list of `agora help` announces it. `en` holds its English name when it
// differs from `nom`; the French one stays accepted.
type Topic struct {
	French  string   `json:"-"`
	English string   `json:"en"`
	Name    string   `json:"nom"`
	Summary string   `json:"resume"`
	Lines   []string `json:"lignes"`
}

// MainCommand: the rank (1, 2, …) and the options the short form keeps
// besides the required ones (`ShortSynopsis`).
type MainCommand struct {
	Rank int      `json:"rang"`
	Keep []string `json:"garder"`
}

// Limits taken from the local protocol.
type Limits struct {
	MaxText    int     `json:"texte_max"`
	MaxRequest int     `json:"requete_max"`
	MaxReply   int     `json:"reponse_max"`
	DelayS     float64 `json:"delai_s"`
}

// Texts of the general help (the three header lines).
type Texts struct {
	Heading       string `json:"titre"`
	StandardInput string `json:"entree_standard"`
	Common        string `json:"communes"`
}

// Grammar is the whole table.
type Grammar struct {
	Format   int            `json:"format"`
	Protocol int            `json:"protocole"`
	Limits   Limits         `json:"limites"`
	Codes    map[string]int `json:"codes"`
	Hints    []string       `json:"indices"`
	Texts    Texts          `json:"textes"`
	Topics   []Topic        `json:"sujets"`
	Global   []Opt          `json:"globales"`
	Commands []Command      `json:"commandes"`
	// Constants: `lire_defaut`, `lire_suite`.
	Constants map[string]int `json:"constantes"`

	byName   map[string]*Command
	byFrench map[string]*Command
	families []string
}

// KnownFormat is the version of the JSON format this binary can read.
const KnownFormat = 1

// Load reads a JSON grammar and checks it.
func Load(data []byte) (*Grammar, error) {
	var g Grammar
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, fmt.Errorf("unreadable grammar: %w", err)
	}
	if g.Format != KnownFormat {
		return nil, fmt.Errorf("grammar at format %d, this binary reads %d", g.Format, KnownFormat)
	}
	if len(g.Commands) == 0 {
		return nil, fmt.Errorf("grammar without a command")
	}
	g.byName = make(map[string]*Command, len(g.Commands))
	g.byFrench = make(map[string]*Command, len(g.Commands))
	views := map[string]bool{}
	for i := range g.Commands {
		c := &g.Commands[i]
		if c.Name == "" {
			return nil, fmt.Errorf("command #%d without a name", i)
		}
		c.canonicalize()
		if _, already := g.byName[c.Name]; already {
			return nil, fmt.Errorf("command %q twice", c.Name)
		}
		g.byName[c.Name] = c
		g.byFrench[c.French] = c
		if !views[c.Family] {
			views[c.Family] = true
			g.families = append(g.families, c.Family)
		}
		for _, o := range c.Opts {
			if len(o.Flags) == 0 {
				return nil, fmt.Errorf("option %q of %q without a flag", o.Name, c.Name)
			}
		}
	}
	for i := range g.Topics {
		su := &g.Topics[i]
		su.French = swap(&su.Name, su.English)
		if su.Name == "" || g.byName[su.Name] != nil || g.byName[su.French] != nil {
			return nil, fmt.Errorf("help topic %q without a name, or homonym of a command", su.Name)
		}
	}
	for i := range g.Global {
		g.Global[i].canonicalize()
		if o := g.Global[i]; len(o.Flags) == 0 {
			return nil, fmt.Errorf("common option %q without a flag", o.Name)
		}
	}
	return &g, nil
}

// swap puts the English value, when there is one, in place of the French one,
// and returns the French one.
func swap(value *string, english string) (french string) {
	french = *value
	if english != "" {
		*value = english
	}
	return french
}

func swapList(values *[]string, english []string) (french []string) {
	french = *values
	if len(english) > 0 {
		*values = english
	}
	return french
}

func (o *Opt) canonicalize() {
	o.French = swap(&o.Name, o.English)
	o.FrenchFlags = swapList(&o.Flags, o.EnglishFlags)
	o.FrenchChoices = swapList(&o.Choices, o.EnglishChoices)
}

func (c *Command) canonicalize() {
	c.French = swap(&c.Name, c.English)
	for i := range c.Args {
		a := &c.Args[i]
		a.French = swap(&a.Name, a.English)
		a.FrenchChoices = swapList(&a.Choices, a.EnglishChoices)
		for k, read := range c.ReadOperations {
			for j, french := range a.FrenchChoices {
				if french == read {
					c.ReadOperations[k] = a.Choices[j]
				}
			}
		}
	}
	for i := range c.Opts {
		c.Opts[i].canonicalize()
	}
	if c.MainCommand != nil {
		for k, kept := range c.MainCommand.Keep {
			for _, o := range c.Opts {
				if o.French == kept {
					c.MainCommand.Keep[k] = o.Name
				}
			}
		}
	}
}

var (
	one      sync.Once
	fallback *Grammar
	errDeft  error
)

// Embedded returns the grammar embedded in the binary.
func Embedded() (*Grammar, error) {
	one.Do(func() { fallback, errDeft = Load(embeddedGrammar) })
	return fallback, errDeft
}

// Constant: a constant of the grammar, otherwise its default value
// (`lire_defaut` = 10, `lire_suite` = 50).
func (g *Grammar) Constant(name string) int {
	if v, ok := g.Constants[name]; ok {
		return v
	}
	return map[string]int{"lire_defaut": 10, "lire_suite": 50}[name]
}

// MainCommands returns the main commands, by rank.
func (g *Grammar) MainCommands() []*Command {
	var ps []*Command
	for i := range g.Commands {
		if g.Commands[i].MainCommand != nil {
			ps = append(ps, &g.Commands[i])
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].MainCommand.Rank < ps[j].MainCommand.Rank })
	return ps
}

// Command returns the definition of a command (canonical name, French name or
// synonym), or nil.
func (g *Grammar) Command(name string) *Command { return g.byName[g.Resolve(name)] }

// Resolve returns the canonical name of a command (or `name` as is): its French
// name, an English synonym or a former name leads there too.
func (g *Grammar) Resolve(name string) string {
	if g.byName[name] != nil {
		return name
	}
	if c := g.byFrench[name]; c != nil {
		return c.Name
	}
	if canon, ok := EnglishAliases[name]; ok && g.byName[canon] != nil {
		return canon
	}
	if canon, ok := FormerNames[name]; ok && g.byName[canon] != nil {
		return canon
	}
	return name
}

// Writing says whether the call `argv` (the words after `agora`, command
// `nom` included) writes to Agora: the command is marked `ecrit`, unless its
// operation, read through the full parsing of the arguments (never from the
// first word found), is one of its `gestes_lecture`. An unreadable call is
// judged like the command (fail closed).
func (g *Grammar) Writing(name string, argv []string) bool {
	canon := g.Resolve(name)
	c := g.byName[canon]
	if c == nil || !c.Writes {
		return false
	}
	if canon == "doc" || canon == "file" {
		r, err := g.Parse(argv)
		if err != nil || r.Command != canon {
			return true
		}
		target, _ := r.Args["target"].(string)
		if v, ok := pyInt(target); ok && !isNegative(v) {
			return false
		}
		return true
	}
	if len(c.ReadOperations) == 0 {
		return true
	}
	r, err := g.Parse(argv)
	if err != nil || r.Command != canon {
		return true
	}
	operation, _ := r.Args["operation"].(string)
	for _, l := range c.ReadOperations {
		if operation == l {
			return false
		}
	}
	return true
}

// Method is the name of the operation's method (`withdraw-request` →
// `withdraw_request`).
func (c *Command) Method() string {
	b := []byte(c.Name)
	for i, x := range b {
		if x == '-' {
			b[i] = '_'
		}
	}
	return string(b)
}

// last is the flag printed by the help and the usage messages: the English
// one.
func (o *Opt) last() string { return o.Flags[len(o.Flags)-1] }

func (o *Opt) valueOrName() string {
	if o.Value != "" {
		return o.Value
	}
	return o.Name
}

// UsageError is a usage error: one line, and what to do.
type UsageError struct {
	Reason  string
	Command string // "": general help
}

func (e *UsageError) Error() string { return e.Reason }

// Line is the printed line: `usage: <reason> → agora help [<command>]`.
func (e *UsageError) Line() string {
	tail := "agora help"
	if e.Command != "" {
		tail = "agora help " + e.Command
	}
	return "usage: " + e.Reason + " → " + tail
}

func usage(cmd, format string, a ...any) *UsageError {
	return &UsageError{Reason: fmt.Sprintf(format, a...), Command: cmd}
}
