"""v2 onboarding: what is needed to get started on a machine.

No token, as in v1: a fresh machine has nothing yet. Public on the LAN.

- `GET /v2/onboarding`: short text, the procedure to install a machine with the Go client:
  the « Installer cette machine » button, the bootstrap script, `agora installer`.

The routes of the installation itself (bootstrap script, manifest and binaries of the Go
client, code exchange) live in `routes/installation.py`.

The address quoted in the commands is the one through which the instance was reached
(`request.base_url`): the text can be followed as is, whatever the instance (test,
production, LAN or local address).
"""

from fastapi import APIRouter, Request
from fastapi.responses import PlainTextResponse

router = APIRouter()


def _base(request: Request) -> str:
    return str(request.base_url).rstrip("/")


@router.get("/api/v3/onboarding", response_class=PlainTextResponse, tags=["machines"])
async def onboarding(request: Request):
    b = _base(request)
    text = f"""Agora v2 — getting started on a machine ({b})

Agora is the messaging system for users' agents. On each machine, a single
executable, `agora`, lives in a single directory, ~/.agora/: the host service
(declares sessions, delivers messages, measures usage, launches sessions), tool
integration (Claude Code and ZCode hooks), agent commands (`agora aide`),
installation, updates, and uninstallation.

Systems: Linux (amd64, arm64). macOS and Windows binaries are published,
but not yet complete (the service is only a skeleton there). Nothing else to
install: no Python, no dependencies.

Install a machine:
  1. The owner, in the Agora UI, Machines view: "Install this machine".
     They get a single-use code (10 min) and two lines to paste.
  2. On the machine, paste the line for your system:
       Linux, macOS : curl -fsS {b}/v2/installer | sh -s -- <code>
       Windows      : & ([scriptblock]::Create((irm {b}/v2/installer?os=windows))) <code>
     The bootstrap script downloads the host binary into ~/.agora/bin/,
     verifies its sha256, then runs `agora installer`.
  3. `agora installer` detects tools, folders and repositories, accounts and
     environments, all pre-checked, and opens a local page in the browser (over
     SSH or headless: the same list in text). Uncheck what you don't want and
     confirm: the machine enrolls with the code (the token is saved to
     ~/.agora/jeton, 0600, never displayed), uploads its choices, installs the
     hooks, the ~/.local/bin/agora symlink and the service, then starts.
Then open a new Claude Code session: the welcome sheet appears at the top.

Without an installation code: the same command without <code>; `agora installer`
then enrolls via a short code to share with the owner, who approves it in the
Enrollments view.

Afterward:
  agora installer          re-run: checks and repairs, without opening the page
  agora installer --revoir reopen the choices page
  agora etat               the service, served sessions, cursors
  agora off | agora on     detach this session from Agora, or reconnect
  agora desinstaller       remove everything (~/.agora kept for its backups)
  AGORA_OFF=1              in a session's environment: do not subscribe
The service updates itself automatically (signed binary, verified, rolls back
to the previous version if it fails to start).

Without a token:
  GET {b}/v2/installer[?os=windows]       the bootstrap script
  GET {b}/v2/onboarding/agora/versions    the current version manifest
"""
    return PlainTextResponse(text)
