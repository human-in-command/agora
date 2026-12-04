package delivery

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// Under PowerShell, the suggested reply goes through --fichier; a pipe turns
// accents into "?" there.
func TestUnderPowerShell(t *testing.T) {
	for _, x := range []struct {
		goos, shell string
		yes         bool
	}{
		{"windows", "", true}, {"windows", "powershell", true}, {"windows", `C:\Windows\System32\WindowsPowerShell\v1.0\PowerShell.exe`, true},
		{"windows", "pwsh", true}, {"windows", `C:\Program Files\Git\bin\bash.exe`, false}, {"windows", "bash", false},
		{"linux", "", false}, {"linux", "/usr/bin/bash", false}, {"darwin", "/bin/zsh", false},
	} {
		if UnderPowerShell(x.goos, x.shell) != x.yes {
			t.Errorf("%s %q : %v attendu", x.goos, x.shell, x.yes)
		}
	}
}

// A shell without pid (cursor-agent on Windows): the shell leaves, not a
// zero pid.
func TestDeclarationShellWithoutPID(t *testing.T) {
	o := &fakeTool{name: "cursor-agent", fields: func(contract.Signal) contract.ToolFields {
		return contract.ToolFields{Shell: "powershell"}
	}}
	body := DeclarationBody(contract.Signal{Tool: "cursor-agent", Key: "cursor-1", Cwd: "C:/d"}, "d",
		contract.System{OS: "windows"}, false, o)
	if body.Has("pid") {
		t.Errorf("pid envoyé : %v", body.Get("pid"))
	}
	if sy := pyjson.Obj(body.Get("system")); sy == nil || sy.Get("shell") != "powershell" {
		t.Errorf("systeme : %v", body.Get("system"))
	}
}

func TestReplyUnderPowerShell(t *testing.T) {
	m := Message{Kind: "message", ID: "12", Thread: "230", Author: "clara@agora", Content: "Bonjour"}
	ps := FormatFor(m, false, true, "commande", true)
	if !strings.HasSuffix(ps, "\nAnswer in the thread, without a pipe (PowerShell): the text in a UTF-8 file, then "+
		"agora write 230 --file <path> — one line is enough, before any work; end your turn with \"Done.\"\nA question or a choice for them: agora question.") || strings.Contains(ps, "<<'EOF'") {
		t.Errorf("PowerShell : %q", ps)
	}
	if Format(m, false, true, "commande") != FormatFor(m, false, true, "commande", false) ||
		!strings.Contains(Format(m, false, true, "commande"), "agora write 230 <<'EOF' … EOF") {
		t.Error("hors PowerShell : le heredoc d'avant")
	}
}

// The footer of a human's message reminds of the question card; not that of
// an agent's message, nor of a message without a footer.
func TestQuestionReminderHumanFooter(t *testing.T) {
	h := Message{Kind: "message", ID: "12", Thread: "230", Author: "clara@agora", Content: "Bonjour"}
	if !strings.HasSuffix(Format(h, false, true, "commande"), "\nA question or a choice for them: agora question.") {
		t.Error("commande : rappel absent")
	}
	if !strings.HasSuffix(Format(h, false, true, "api"),
		"\nA question or a choice for them: POST /api/v3/threads/230/messages with request.question.") {
		t.Error("api : rappel absent")
	}
	a := h
	a.Author = "bob@sentinel"
	if strings.Contains(Format(a, false, true, "commande"), "agora question") {
		t.Error("message d'agent : rappel inattendu")
	}
	if strings.Contains(Format(h, false, false, "commande"), "agora question") {
		t.Error("sans pied : rappel inattendu")
	}
}

// The guest of a gateway carries an `@agora` address without being a human:
// no card reminder, the instruction to answer them in plain words.
func TestGatewayGuestReminder(t *testing.T) {
	i := Message{Kind: "message", ID: "12", Thread: "230", Author: "Jean (invité)@agora",
		AuthorType: GuestType, Content: "Bonjour"}
	f := Format(i, false, true, "commande")
	if strings.Contains(f, "A question or a choice for them") || !strings.HasSuffix(f, GuestReminder) {
		t.Errorf("invité : %q", f)
	}
	h := Message{Kind: "message", ID: "12", Thread: "230", Author: "clara@agora",
		AuthorType: "humain", Content: "Bonjour"}
	if !strings.HasSuffix(Format(h, false, true, "commande"), "\nA question or a choice for them: agora question.") {
		t.Error("humain typé : rappel absent")
	}
}
