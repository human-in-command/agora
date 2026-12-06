// `agora installer`: an idempotent pass.
//
//  1. machine already enrolled? (token ~/.agora/token or legacy ~/.agora/jeton, which passes GET /api/v3/connector/config);
//  2. already installed, without --revoir: repair pass, without a page (the choices are in Agora);
//  3. otherwise: detection, confirmation (local page, text, or --oui), then at validation: folder, enrollment, configuration, choices sent back to Agora, hooks, link, service, summary.
//
// Split by responsibility: this file carries the options, the installation
// type and the Install entry point. See confirmation.go (the confirmation
// page or text), steps.go (applying the choices) and report.go (the summary,
// and the repair).
package installation

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/config"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
	"agora/connector/internal/version"
)

// Options: the arguments of `agora installer`. `Computer`: the machine,
// injected at the assembly point (cmd/agora) — distinct from `Machine`, the
// name given by --machine.
type Options struct {
	// `Account`, the account the machine enrolled by short code will belong
	// to (otherwise that of the token present).
	URL, Code, Machine, Account string
	Text, Yes, Review           bool
	Input                       io.Reader
	Output                      io.Writer
	Computer                    contract.Machine
}

// Exit codes.
const (
	OK          = 0
	Refusal     = 1
	Usage       = 2
	Unreachable = 3
)

// ServiceWait: the wait for the service socket after it starts.
const ServiceWait = 15 * time.Second

// outils: the registered tool adapters (installation no longer names
// `claude`/`zcode` — it loops over the registry and the optional
// capabilities of each tool, `contrat.Hooks` first).
func theTools(m contract.Machine) []contract.Tool { return tools.All(m, pyjson.New(), nil) }

// installation: the state of a pass.
type installation struct {
	o              Options
	c              state.Paths
	url            string
	token          string // the valid token found ("": to be enrolled)
	name           string
	publicationKey string // Ed25519 public key received at enrollment (TOFU)
	choices        connector.Choices
	// legacy: the environment of the old installation.
	legacy *LegacyEnv
}

// legacyEnv: the real environment of the detection and cleanup of the old
// installation; revoking an old token goes through that token itself (POST
// /api/v3/connector/revoke).
func (in *installation) legacyEnv() *LegacyEnv {
	env := &LegacyEnv{Home: home(), CurrentToken: in.token, CurrentMachine: in.name,
		Process: linuxProcesses, CommandOf: linuxCommand, Kill: killProcess, Systemctl: userSystemctl,
		Identifier: func(token string) (string, TokenState) {
			cfg, err := Configuration(in.url, token)
			switch {
			case err == nil:
				return pyjson.Str(cfg.Get("machine")), TokenValid
			case TokenRefused(err):
				return "", TokenRejected
			}
			return "", TokenUnverifiable
		},
		Revoke: func(token string) error {
			_, err := api.New(in.url, token).Do("POST", "/api/v3/connector/revoke",
				map[string]any{"reason": "legacy installation removed by agora install"}, "")
			return err
		}}
	for _, o := range theTools(in.o.Computer) {
		if h, ok := o.(contract.OldHooksCleaner); ok {
			env.Hooks = append(env.Hooks, NamedHooks{Name: o.ShortName(), Hooks: h})
		}
	}
	env.Skills = toolSkills(theTools(in.o.Computer))
	claude, label := "", ""
	for _, s := range env.Skills {
		if s.Name == "claude" {
			claude, label = s.Folder, s.Label
		}
	}
	env.Skills = append(env.Skills, LegacySkills(env.Home, claude, label)...)
	return env
}

func (in *installation) say(format string, args ...any) {
	fmt.Fprintf(in.o.Output, format+"\n", args...)
}

// Install: the full pass; returns the exit code.
func Install(o Options) int {
	if o.Output == nil {
		o.Output = os.Stdout
	}
	if o.Input == nil {
		o.Input = os.Stdin
	}
	c, err := state.Here()
	if err != nil {
		fmt.Fprintf(o.Output, "agora install: home directory not found (%v)\n", err)
		return Refusal
	}
	if err := c.CheckSocket(o.Computer.Name()); err != nil {
		fmt.Fprintf(o.Output, "agora install: %v (%s): machine not supported under this directory\n", err, c.Socket)
		return Refusal
	}
	if o.Code != "" {
		// The pasted code, cleaned (a trailing `~` of a paste); what remains
		// malformed is said, without a call to Agora.
		code, err := CleanCode(o.Code)
		if err != nil {
			fmt.Fprintf(o.Output, "agora install: %v\n", err)
			return Usage
		}
		o.Code = code
	}
	in := &installation{o: o, c: c}
	in.url = in.address()
	if in.url == "" {
		in.say("agora install: missing Agora URL (--url https://agora.example.com, AGORA_URL, or ~/.agora/config.json)")
		return Usage
	}
	in.say("Agora — installing this machine (%s, %s)", version.Text(), in.url)

	token, cfg, err := in.findToken()
	if err != nil {
		in.say("agora install: %v", err)
		return Unreachable
	}
	in.token = token
	if cfg != nil {
		in.name = pyjson.Str(cfg.Get("machine"))
		in.choices = connector.ReadChoices(cfg)
		if key, _ := cfg.Get("publication_key").(string); strings.TrimSpace(key) != "" {
			in.publicationKey = strings.TrimSpace(key)
		}
	}

	if in.token != "" && !o.Review && machine.IsRegularFile(c.Config) {
		return in.repair()
	}
	if in.name == "" {
		in.name = o.Machine
		if in.name == "" {
			in.name = DefaultName()
		}
	}
	if in.token == "" && !ValidMachineName(in.name) {
		in.say("agora install: invalid machine name %q (%s; use --machine to specify)", in.name, NameRule)
		return Usage
	}
	in.say("Detecting…")
	in.legacy = in.legacyEnv()
	d := Detect(Context{Conf: in.localConf(), MachineName: in.name, Enrolled: in.token != "", Choices: in.choices,
		LegacyInstall: in.legacy}, o.Computer)
	if in.token == "" && o.Code != "" {
		d.verify = func(name string) *NameCheck { return CheckName(in.url, in.o.Code, name) }
		d.Verification = d.verify(in.name)
	}

	av := &Progress{Output: o.Output}
	switch {
	case o.Yes:
		in.say("%s", List(d, DefaultDecisions(d)))
		in.apply(d, DefaultDecisions(d), av)
	case o.Text || !Display(o.Computer):
		k, ok := keyboard(o.Input)
		if !ok {
			return in.refuseOutsideTerminal(d, DefaultDecisions(d), func() {
				// what destroys nothing is still said: the check of an
				// already enrolled machine, the v1 instructions of the
				// repositories.
				dc := DefaultDecisions(d)
				if in.token != "" {
					in.verify(dc.RetainedTools(d), av)
				}
				in.reportInstructions(dc.RetainedTools(d), func(r string) bool { return retainedRoot(d, dc, r) }, av)
			})
		}
		dc, ok := in.text(d, k)
		if !ok {
			in.say("Nothing was changed.")
			return Refusal
		}
		in.apply(d, dc, av)
	default:
		return in.page(d, av)
	}
	return av.View().Code
}

// silent: the log of a detection connector (read only, no service) —
// never any output.
func silent(string) {}

// address: --url, otherwise config.json, otherwise AGORA_URL.
func (in *installation) address() string {
	if in.o.URL != "" {
		return strings.TrimRight(in.o.URL, "/")
	}
	if conf, err := readConf(in.c.Config); err == nil {
		if u := pyjson.Str(conf.Get("url")); conf.Get("url") != nil && u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	if u := config.Read().URL; u != "" {
		return strings.TrimRight(u, "/")
	}
	return DefaultURL
}

// account: the account the machine enrolled by short code will belong to:
// --compte, otherwise that of the token present ("": none, the short code
// then refuses, `ErrNoAccount`).
func (in *installation) account() string {
	if in.o.Account != "" {
		return in.o.Account
	}
	return TokenAccount(in.url, ReadToken(in.c.ExistingToken()))
}

// findToken: the token of ~/.agora/token (or legacy ~/.agora/jeton) if it is valid, and the
// configuration Agora serves with it.
func (in *installation) findToken() (string, *pyjson.Object, error) {
	tokPath := in.c.ExistingToken()
	j := ReadToken(tokPath)
	if j == "" {
		return "", nil, nil
	}
	cfg, err := Configuration(in.url, j)
	if err == nil {
		return j, cfg, nil
	}
	if TokenRefused(err) {
		in.say("  token from %s refused by Agora: ignored", tokPath)
		return "", nil, nil
	}
	var inj *api.Unreachable
	if errors.As(err, &inj) {
		return "", nil, fmt.Errorf("Agora unreachable at %s (%v)", in.url, err)
	}
	return "", nil, err
}

// localConf: config.json, otherwise empty.
func (in *installation) localConf() *pyjson.Object {
	if machine.IsRegularFile(in.c.Config) {
		if conf, err := readConf(in.c.Config); err == nil {
			return conf
		}
	}
	return pyjson.New()
}
