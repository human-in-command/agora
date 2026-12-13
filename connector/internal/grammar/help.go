package grammar

import "strings"

func argSynopsis(a *Arg) string {
	name := a.Name
	if a.Type == TypeChoice {
		name = strings.Join(a.Choices, "|")
	}
	s := "<" + name + ">"
	if a.Multiple || a.Rest {
		s += "…"
	}
	if a.Optional {
		return "[" + s + "]"
	}
	return s
}

func optSynopsis(o *Opt) string {
	s := o.last()
	if o.Type != TypeFlag {
		s += " <" + o.valueOrName() + ">"
	}
	if o.Multiple {
		s += "…"
	}
	if o.Required {
		return s
	}
	return "[" + s + "]"
}

// Synopsis: `agora write <thread> [--reply <m>] [--summary <line>] + text`.
func (c *Command) Synopsis() string {
	parts := []string{"agora", c.Name}
	for i := range c.Args {
		parts = append(parts, argSynopsis(&c.Args[i]))
	}
	for i := range c.Opts {
		if c.Opts[i].Name != "secret_ok" {
			parts = append(parts, optSynopsis(&c.Opts[i]))
		}
	}
	switch c.Text {
	case "":
	case "requis":
		parts = append(parts, "+ "+c.NameText)
	default:
		parts = append(parts, "[+ "+c.NameText+"]")
	}
	return strings.Join(parts, " ")
}

// ShortSynopsis: the short form (welcome sheet, "Getting started:"), its
// arguments, its required options and those of its `MainCommand`; like
// `grammaire.synopsis_court`. `agora ask <thread> [--to <address>…] + text`.
func (c *Command) ShortSynopsis() string {
	keep := map[string]bool{}
	if c.MainCommand != nil {
		for _, n := range c.MainCommand.Keep {
			keep[n] = true
		}
	}
	parts := []string{"agora", c.Name}
	for i := range c.Args {
		parts = append(parts, argSynopsis(&c.Args[i]))
	}
	for i := range c.Opts {
		if c.Opts[i].Required || keep[c.Opts[i].Name] {
			parts = append(parts, optSynopsis(&c.Opts[i]))
		}
	}
	switch c.Text {
	case "":
	case "requis":
		parts = append(parts, "+ "+c.NameText)
	default:
		parts = append(parts, "[+ "+c.NameText+"]")
	}
	return strings.Join(parts, " ")
}

// WhoLabel opens the `qui` line of `agora help <command>`.
const WhoLabel = "Who can use it: "

// GettingStarted and TopicsLabel head the two lists of the general help.
const (
	GettingStarted = "Getting started:"
	TopicsLabel    = "Topics:"
)

// Help: the list of commands (empty name), or the detail of a command. The
// text ends with a line break, like `agora_commandes.aide()`.
func (g *Grammar) Help(name string) (string, error) {
	if su := g.topic(name); su != nil {
		lines := []string{"agora help " + su.Name + " — " + su.Summary + "."}
		for _, l := range su.Lines {
			lines = append(lines, "  "+l)
		}
		return strings.Join(lines, "\n") + "\n", nil
	}
	if name != "" {
		cmd := g.Command(name)
		if cmd == nil {
			return "", &UsageError{Reason: "unknown command \"" + name + "\""}
		}
		lines := []string{cmd.Synopsis(), "  " + cmd.Summary + "."}
		// Who can use it, right under the summary (in an onboarding trial,
		// agents were guessing it).
		if cmd.Who != "" {
			lines = append(lines, "  "+WhoLabel+cmd.Who+".")
		}
		for i := range cmd.Args {
			a := &cmd.Args[i]
			if a.Help != "" || a.Type == TypeChoice {
				d := a.Help
				if d == "" {
					d = strings.Join(a.Choices, " | ")
				}
				lines = append(lines, "  <"+a.Name+">: "+d)
			}
		}
		cmdFlags := map[string]bool{}
		for i := range cmd.Opts {
			for _, f := range cmd.Opts[i].Flags {
				cmdFlags[f] = true
			}
		}
		opts := append([]Opt(nil), cmd.Opts...)
		for i := range g.Global {
			overridden := false
			for _, f := range g.Global[i].Flags {
				if cmdFlags[f] {
					overridden = true
					break
				}
			}
			if !overridden {
				opts = append(opts, g.Global[i])
			}
		}
		for i := range opts {
			o := &opts[i]
			detail := o.Help
			if detail == "" && o.Required {
				detail = "required"
			}
			l := "  " + o.last()
			if o.Type != TypeFlag {
				l += " <" + o.valueOrName() + ">"
			}
			if detail != "" {
				l += ": " + detail
			}
			lines = append(lines, l)
		}
		if cmd.Text != "" {
			what := "optional"
			if cmd.Text == "requis" {
				what = "required"
			}
			lines = append(lines, "  "+cmd.NameText+" on standard input ("+what+").")
		}
		if cmd.See != "" {
			lines = append(lines, "  See: "+cmd.See+".")
		}
		if cmd.Example != "" {
			lines = append(lines, "  e.g. "+strings.ReplaceAll(cmd.Example, "\n", "\n      "))
		}
		return strings.Join(lines, "\n") + "\n", nil
	}
	// The list opens with the main commands, in short form, like the welcome
	// sheet; each appears again, complete, in its family.
	lines := []string{GettingStarted}
	for _, c := range g.MainCommands() {
		lines = append(lines, "  "+c.ShortSynopsis()+" — "+c.Summary)
	}
	// The help topics, under the main commands (findable without reading the
	// whole list).
	if len(g.Topics) > 0 {
		lines = append(lines, TopicsLabel)
		for _, su := range g.Topics {
			lines = append(lines, "  agora help "+su.Name+" — "+su.Summary)
		}
	}
	lines = append(lines, g.Texts.Heading, g.Texts.StandardInput, g.Texts.Common)
	for _, f := range g.families {
		lines = append(lines, f+":")
		for i := range g.Commands {
			c := &g.Commands[i]
			if c.Family == f && !c.Hidden {
				lines = append(lines, "  "+c.Synopsis()+" — "+c.Summary)
			}
		}
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// topic: the help topic of this name, under its English or its French name,
// otherwise nil.
func (g *Grammar) topic(name string) *Topic {
	for i := range g.Topics {
		if name != "" && (g.Topics[i].Name == name || g.Topics[i].French == name) {
			return &g.Topics[i]
		}
	}
	return nil
}
