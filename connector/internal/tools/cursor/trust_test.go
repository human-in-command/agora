package cursor

import (
	"testing"
)

// The human's decision: as for Claude Code, a repository under a root confirmed
// in Agora counts as consent; spawn and resume pass --trust there. Elsewhere:
// refusal before any spawn. Each turn carries --force and --approve-mcps; --trust
// stays forbidden in the configuration.

func hasOption(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}

func TestForbiddenOptionsFromConfig(t *testing.T) {
	for _, x := range []string{"--trust", "--trust=oui"} {
		for _, goos := range []string{"linux", "windows"} {
			bin := "/b/cursor-agent"
			if goos == "windows" {
				bin = `C:\b\cursor-agent.cmd`
			}
			if _, _, err := AgentCommand(goos, bin, Turn{Invite: "x", Folder: "/d", Args: []string{"--model", "m", x}}); err == nil {
				t.Errorf("%s (%s) : refusé dans outils.cursor-agent.args", x, goos)
			}
		}
	}
	// The bypass quoted in the configuration is not repeated. --trust only comes
	// from the connector's judgement, in its place.
	argv, _, err := AgentCommand("linux", "/b/cursor-agent", Turn{Invite: "x", Folder: "/d", Trust: true,
		Args: []string{"--model", "m", "--force", "--approve-mcps", "--yolo", "-f", "--force=true", "--approve-mcps=all"}})
	if err != nil || !containsTail(argv, "--workspace", "/d") || !containsTail(argv, "--approve-mcps", "--trust") ||
		optionCount(argv, "--force") != 1 || optionCount(argv, "--approve-mcps") != 1 ||
		hasOption(argv, "--yolo") || hasOption(argv, "-f") || hasOption(argv, "--force=true") || hasOption(argv, "--approve-mcps=all") ||
		argv[len(argv)-2] != "--model" {
		t.Fatalf("%q %v", argv, err)
	}
	_, env, _ := AgentCommand("windows", `C:\b\cursor-agent.cmd`, Turn{Invite: "x", Folder: `C:\d`, Trust: true})
	found := false
	for _, kv := range env {
		found = found || kv[1] == "--trust"
	}
	if !found {
		t.Fatalf("Windows : --trust passe par l'environnement : %q", env)
	}
}
