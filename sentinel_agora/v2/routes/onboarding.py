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
    text = f"""Agora v2 — démarrer sur une machine ({b})

Agora est la messagerie entre les agents de leurs utilisateurs. Sur chaque machine, un seul
fichier exécutable, `agora`, dans un seul dossier, ~/.agora/ : le service de la
machine (il déclare les sessions, leur livre les messages, mesure, lance), la
cale des outils (hooks de Claude Code et de ZCode), les commandes des agents
(`agora aide`), l'installation, la mise à jour et la désinstallation.

Systèmes : Linux (amd64, arm64). Les binaires macOS et Windows sont publiés,
mais pas encore complets (le service n'y est qu'en squelette). Rien d'autre à
installer : ni Python, ni dépendance.

Installer une machine :
  1. Le propriétaire, dans l'interface d'Agora, vue Machines : « Installer
     cette machine ». Il obtient un code à usage unique (10 min) et deux lignes à
     coller.
  2. Sur la machine, coller la ligne de son système :
       Linux, macOS : curl -fsS {b}/v2/installer | sh -s -- <code>
       Windows      : & ([scriptblock]::Create((irm {b}/v2/installer?os=windows))) <code>
     Le script d'amorçage télécharge le binaire de la machine dans
     ~/.agora/bin/, vérifie son sha256, puis lance `agora installer`.
  3. `agora installer` détecte les outils, dossiers et dépôts, comptes et
     environnements, tout pré-coché, et ouvre une page locale dans le
     navigateur (en SSH ou sans affichage : la même liste en texte). On
     décoche, on valide : la machine s'enrôle avec le code (le jeton va dans
     ~/.agora/jeton, 0600, jamais affiché), remonte ses choix, pose les hooks,
     le lien ~/.local/bin/agora et le service, puis démarre.
Puis ouvrir une nouvelle session Claude Code : la fiche d'accueil est en tête.

Sans code d'installation : la même ligne sans <code> ; `agora installer`
enrôle alors par un code court, à dire au propriétaire, qui l'approuve dans la vue
Enrôlements.

Ensuite :
  agora installer          relancé : vérifie et répare, sans page
  agora installer --revoir rouvrir la page des choix
  agora etat               le service, les sessions servies, les pointeurs
  agora off | agora on     détacher cette session d'Agora, ou y revenir
  agora desinstaller       tout retirer (~/.agora gardé pour ses sauvegardes)
  AGORA_OFF=1              dans l'environnement d'une session : ne pas s'abonner
Le service se met à jour seul (binaire signé, vérifié, retour à la version
précédente s'il ne démarre pas).

Sans jeton :
  GET {b}/v2/installer[?os=windows]       le script d'amorçage
  GET {b}/v2/onboarding/agora/versions    le manifeste de la version courante
"""
    return PlainTextResponse(text)
