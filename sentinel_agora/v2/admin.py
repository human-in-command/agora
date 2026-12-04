"""Local administration tool: `python -m sentinel_agora.v2.admin`.

    utilisateur --login clara --email <address>
                                 (the first user of a new database;
                                  on an existing account: sets or replaces its
                                  address)
    utilisateur --login trial --email <address> --supplementaire
                                 (one more user, for acceptance testing)
    amorcer --machine operateur --operateur --fichier ~/.config/agora/v2-test/operateur.token
    code-interface --definir [--login clara]
                                 (personal code of the web interface: see
                                  `interface.py`)
    agent --machine server --nom clara
                                 (identity of a HUMAN, without session)
    organisation --creer Trial   (an organization and its "General" team,
                                  without members)
    inviter --organisation Trial --role owner --email <address> [--equipe Acceptance]
            [--pour trial]
                                 (an invitation; its code is shown only once)

**First user**: every machine and tool account belongs to a user; before
per-user sign-in, a creation goes to the ONLY platform admin. A new database has
nobody: `utilisateur` creates the first one there (platform admin, owner of
their organization, member of the "General" team), BEFORE `amorcer`. The next
ones arrive by invitation (`inviter`); `--supplementaire` creates one more
ordinary user (neither admin nor organization), without organization. The human
identity (`agent --nom <login>`) is that of a user.

**E-mail address**: the identifier of every user, declared (no e-mail is sent),
unique case-insensitively. Every new account has one (`--email` is required to
create it, and the database refuses it without). On an existing account,
`utilisateur --login X --email Y` sets or replaces theirs; a set address cannot
be removed (the database refuses). The `login` remains the technical name (agent
addresses `clara@agora`).

**Organizations and invitations**: the tool acts as the platform admin (the
system, in the audit log; the invitation is created in the name of the only
platform admin). The invitation code is shown once on standard output and
written nowhere else (the database keeps only its hash); the invitee types it
into the web interface, sign-in screen, "I have an invitation".

**Personal code**: every user has their own
(`code-interface --definir --login X`; without `--login`, the only user). The
code is typed without echo and never displayed; the database keeps only the salt
and hash.

**Bootstrap** (§4): the first operator machine cannot enroll by code, since
nobody could approve it. The tool writes directly into the database (the
configuration's: `AGORA_CONFIG`, or `--config`) and into the file, **never
displaying the token**.

- The file is created 0600 (folder 0700 if created), through a temporary
  `O_CREAT|O_EXCL` file then a link: an existing file is never overwritten (an
  already installed token, `~/.config/agora/token` for instance, survives).
- The database only receives the sha-256 hash.
- The file is written before the database: if the database refuses, the file is
  removed, and no orphan token remains on either side.
- A machine that already has an active token is refused.
- **The operator has its own name and its own token**, never that of a machine
  hosting agents: the server refuses any session declared with an operator
  token, and `--operateur` is refused on a machine that already has agent
  identities. The server host then enrolls as an ordinary machine.
- Without `--operateur`, the machine is ordinary (useful for tests and for a
  local application); enrollment by code remains the normal way.
"""

import argparse
import asyncio
import os
import sys
from pathlib import Path

from . import auth, clock
from .clock import ClockRefused
from .config import ConfigError, load_config
from .db import Database, identities, machines, people as people_db
from .db import threads as tdb
from .db.schema import SchemaError
from .domain.people import UnknownUser, valid_email
from .services import thread_actions
from .. import naming


def _base(config) -> Database:
    """The database of the configuration, with the older interface code file,
    which the migration takes over if this tool is the first to open the
    database."""
    from . import interface
    return Database(config.database.path,
                    interface.code_path(config) if hasattr(config, "interface") else None)


def write_token_file(path: Path, token: str) -> None:
    """Writes the token 0600 without ever overwriting. Raises
    FileExistsError."""
    path = path.expanduser()
    if not path.parent.exists():
        path.parent.mkdir(mode=0o700, parents=True)
    if path.exists():
        raise FileExistsError(f"{path} existe deja : il n'est jamais ecrase")
    tmp = path.with_name(f".{path.name}.{os.getpid()}.tmp")
    fd = os.open(tmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    try:
        with os.fdopen(fd, "w") as f:
            f.write(token + "\n")
            f.flush()
            os.fsync(f.fileno())
        os.link(tmp, path)  # fails if `path` appeared in the meantime
    finally:
        os.unlink(tmp)


async def prime(config_path, machine: str, operateur: bool, kind: str, fichier: str) -> int:
    config = load_config(config_path)
    clock.check_startup(config.testing.fake_clock)
    if not machines.RE_MACHINE.match(machine):
        print(f"refuse : nom de machine invalide : {machine!r} "
              "(minuscules, chiffres, tirets ; 63 caracteres au plus ; "
              "`agora` reserve)", file=sys.stderr)
        return 2
    db = _base(config)
    try:
        await db.connect()
        # The bootstrapped machine belongs to the only platform admin
        # (`create_with_token` without owner); it is looked up under them.
        try:
            async with db.transaction() as con:
                admin = await people_db.default_owner(con)
        except people_db.OwnerNotFound as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 6
        if await machines.active_token(db, machine, admin):
            print(f"refuse : `{machine}` a deja un jeton actif. Le revoquer d'abord "
                  "(POST /v2/admin/machines/{name}/revoke).", file=sys.stderr)
            return 3
        if operateur:
            row = await machines.machine_by_name(db, machine, admin)
            agents = (await machines.identities_of(db, [row["id"]])).get(row["id"], []) \
                if row else []
            if agents:
                print(f"refuse : `{machine}` heberge deja {len(agents)} identite(s) d'agent : "
                      "le role operateur n'est jamais porte par une machine d'agents. "
                      "Amorcer l'operateur sous un nom dedie (--machine operateur).",
                      file=sys.stderr)
                return 5
        path = Path(fichier).expanduser()
        token = auth.generate_token()
        try:
            write_token_file(path, token)
        except FileExistsError as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 4
        try:
            await machines.create_with_token(
                db, machine, kind, operateur, auth.fingerprint(token), "amorce", clock.now())
        except people_db.OwnerNotFound as e:
            path.unlink(missing_ok=True)
            print(f"refuse : {e}", file=sys.stderr)
            return 6
        except Exception:
            path.unlink(missing_ok=True)
            raise
    finally:
        await db.close()
    role = "operatrice" if operateur else "ordinaire"
    print(f"machine `{machine}` amorcee ({kind}, {role}) dans {config.database.path} ; "
          f"jeton ecrit dans {path} (0600), jamais affiche.")
    return 0


async def create_agent(config, machine: str, name: str, agent_type: str, depot: str) -> int:
    """Creates an agent identity WITHOUT a session: a human, whom the web
    interface represents and threads name as participant. The type must not
    exist in `agent_types`: a type that can have sessions comes from a session
    declaration, never from the operator; it is the absence of the human type
    from that table that makes any session impossible (422 type_inconnu), hence
    any wake-up impossible. The human reads through the web interface."""
    clock.check_startup(config.testing.fake_clock)
    if agent_type in config.agent_types:
        print(f"refuse : le type `{agent_type}` est sessionnable (il est dans agent_types) : "
              "une identite de ce type nait d'une declaration de session "
              "(POST /v2/sessions), pas de l'operateur. Pour un humain : --type humain.",
              file=sys.stderr)
        return 2
    if not identities.RE_NAME.match(name):
        print(f"refuse : nom invalide : {name!r} (minuscules, chiffres, tirets ; "
              "2 a 63 caracteres)", file=sys.stderr)
        return 2
    repo = naming.normalize_repository(depot)
    if not identities.RE_REPO.match(repo):
        print(f"refuse : depot invalide : {depot!r} (sans depot : \"aucun\")", file=sys.stderr)
        return 2
    db = _base(config)
    try:
        await db.connect()
        # The machine is looked up under its owner (a machine name is only unique per
        # user): for a human, the user with the same login; otherwise the only platform
        # admin, like a bootstrapped machine.
        try:
            async with db.transaction() as con:
                if agent_type == identities.HUMAN_TYPE:
                    proprietaire = await people_db.user_by_login(con, name)
                    if proprietaire is None:
                        raise UnknownUser(name)
                else:
                    proprietaire = await people_db.default_owner(con)
        except UnknownUser:
            print(f"refuse : aucun utilisateur de login `{name}` : une identite humaine est "
                  "celle d'un utilisateur (le premier se cree par `utilisateur --login`).",
                  file=sys.stderr)
            return 5
        except people_db.OwnerNotFound as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 6
        mach = await machines.machine_by_name(db, machine, proprietaire)
        if mach is None:
            at_the = f"de `{name}`" if agent_type == identities.HUMAN_TYPE \
                else "du seul admin de plateforme"
            print(f"refuse : machine inconnue : `{machine}` (cherchee parmi les machines "
                  f"{at_the}). Un humain vit sur une de ses machines deja amorcee ou enrolee "
                  "(ex. --machine sentinel).", file=sys.stderr)
            return 3
        try:
            await identities.create_without_session(db, mach["id"], agent_type, name, repo,
                                                     clock.now())
        except identities.NameTaken as e:
            existing = e.existing
            print(f"refuse : `{name}@{machine}` existe deja ({existing['agent_type']}, depot "
                  f"`{existing['repo']}`, depuis {existing['created_at']}) : un nom designe "
                  "une seule identite sur une machine.", file=sys.stderr)
            return 4
        except UnknownUser:
            print(f"refuse : aucun utilisateur de login `{name}` : une identite humaine est "
                  "celle d'un utilisateur (le premier se cree par `utilisateur --login`).",
                  file=sys.stderr)
            return 5
        except identities.HumanExists as e:
            print(f"refuse : `{name}` a deja son identite humaine (machine `{e.machine}`) : "
                  "une seule par utilisateur, sinon l'interface ne sait plus au "
                  "nom de laquelle ecrire.", file=sys.stderr)
            return 4
    finally:
        await db.close()
    print(f"agent `{name}@{machine}` cree ({agent_type}, depot `{repo}`), sans session et "
          "pour toujours : le type n'est pas dans agent_types, aucune session ne peut s'en "
          "declarer. Les fils peuvent des maintenant le nommer "
          f"(`{identities.handle(name, machine, agent_type)}`).")
    return 0


async def set_email(config, login: str, email: str) -> int:
    """Sets or replaces the address of account `login` (logged in `audit_log`,
    `user.email`)."""
    db = _base(config)
    try:
        await db.connect()
        uid = await people_db.user_by_login(db.rcon, login)
        if uid is None:
            print(f"refuse : aucun utilisateur de login `{login}`.", file=sys.stderr)
            return 3
        try:
            before = await people_db.set_email(db, uid, email, clock.now())
        except people_db.AddressTaken as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"adresse de `{login}` " + ("posee." if before is None else
                                       f"remplacee (avant : {before})."))
    return 0


async def create_user(config, login: str, nom: str | None,
                            supplementaire: bool = False, email: str | None = None) -> int:
    """The first user of a new database: platform admin, owner of their
    organization, member of the default team. Refused if the database already
    has a user, except with `supplementaire` (for acceptance testing before
    invitations): an ordinary user without organization. `email` is required to
    create; if `login` already exists, it becomes its address (`poser_email`)
    and nothing else changes."""
    clock.check_startup(config.testing.fake_clock)
    if not identities.RE_NAME.match(login):
        print(f"refuse : login invalide : {login!r} (minuscules, chiffres, tirets ; "
              "2 a 63 caracteres)", file=sys.stderr)
        return 2
    if nom is not None and not 1 <= len(nom.strip()) <= 100:
        print("refuse : le nom affiche fait 1 a 100 caracteres.", file=sys.stderr)
        return 2
    adresse = valid_email(email)
    if adresse is None:
        print("refuse : --email <adresse> est requis (de la forme nom@domaine.fr) : "
              "l'adresse est l'identifiant de chaque utilisateur.", file=sys.stderr)
        return 2
    db = _base(config)
    try:
        await db.connect()
        already_exists = await people_db.user_by_login(db.rcon, login) is not None
    finally:
        await db.close()
    if already_exists:
        if nom is not None or supplementaire:
            print(f"refuse : `{login}` existe deja ; sur un compte existant, seule "
                  "--email s'applique.", file=sys.stderr)
            return 2
        return await set_email(config, login, adresse)
    db = _base(config)
    try:
        await db.connect()
        try:
            if supplementaire:
                await people_db.create_user(db, login, nom.strip() if nom else None,
                                                  clock.now(), adresse)
            else:
                await people_db.create_first_user(
                    db, login, nom.strip() if nom else None, clock.now(), adresse)
        except people_db.PlatformAlreadyInstalled as e:
            print(f"refuse : {e} (un de plus, pour la recette : --supplementaire)",
                  file=sys.stderr)
            return 3
        except (people_db.LoginTaken, people_db.DisplayNameTaken, people_db.AddressTaken) as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    if supplementaire:
        print(f"utilisateur `{login}` cree (ordinaire, sans organisation). Son code : "
              f"code-interface --definir --login {login}.")
    else:
        print(f"utilisateur `{login}` cree : admin de la plateforme, proprietaire de son "
              "organisation, membre de son equipe par defaut. Les machines amorcees ou "
              "enrolees lui appartiennent.")
    return 0


async def organisation(config, nom: str) -> int:
    """An organization and its default team, without members."""
    from .errors import AgoraError
    from .services import people as svc
    clock.check_startup(config.testing.fake_clock)
    db = _base(config)
    try:
        await db.connect()
        try:
            org = await svc.new_organization(db, None, nom, clock.now())
        except AgoraError as e:
            print(f"refuse : {e.body['why']}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"organisation « {org['name']} » creee (n° {org['id']}), avec son equipe "
          f"« Général », sans membre. Y inviter son proprietaire : inviter --organisation "
          f"\"{org['name']}\" --role owner.")
    return 0


async def invite_person(config, org_name: str, role: str, equipe: str | None,
                  pour: str | None, email: str | None = None) -> int:
    """An invitation into organization `org_nom`; the code is shown here only
    once."""
    from .db.people import organizations as odb
    from .errors import AgoraError
    from .services import people as svc
    clock.check_startup(config.testing.fake_clock)
    db = _base(config)
    try:
        await db.connect()
        o = await db.fetchone("SELECT id FROM organizations WHERE name = ?", (org_name,))
        if o is None:
            print(f"refuse : aucune organisation « {org_name} ».", file=sys.stderr)
            return 3
        team_id = None
        if equipe:
            t = await odb.team_by_name(db.rcon, o["id"], equipe)
            if t is None:
                print(f"refuse : aucune equipe « {equipe} » dans « {org_name} ».",
                      file=sys.stderr)
                return 3
            team_id = t["id"]
        try:
            inv = await svc.invite_person(db, None, o["id"], role, team_id, pour, clock.now(),
                                    config.personnes.invitation_ttl_h, email)
        except AgoraError as e:
            print(f"refuse : {e.body['why']}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"invitation dans « {org_name} » ({role}"
          + (f", equipe « {equipe} »" if equipe else "") + f"), valable jusqu'au "
          f"{inv['expires_at']} (UTC), une seule fois. Code, affiche cette seule fois :")
    print(inv["code"])
    return 0


async def _set_code(config, login: str | None, facteur: dict) -> tuple[int, str]:
    """Sets the "code" factor of user `login` (without login: the only user);
    returns (exit code, login or reason of refusal)."""
    db = _base(config)
    try:
        await db.connect()
        if login:
            u = await db.fetchone("SELECT id, login FROM users WHERE login = ?",
                                  (login.strip(),))
            if u is None:
                return 3, f"aucun utilisateur de login `{login}`"
        else:
            rows = await db.fetchall("SELECT id, login FROM users ORDER BY id")
            if len(rows) != 1:
                return 3, (f"{len(rows)} utilisateurs : dire lequel avec --login" if rows else
                           "aucun utilisateur (le premier : `utilisateur --login`)")
            u = rows[0]
        async with db.transaction() as con:
            await people_db.connexion.set_code(con, u["id"], facteur, clock.now())
        return 0, u["login"]
    finally:
        await db.close()


def code_interface(config_path, login: str | None = None) -> int:
    """Defines a user's personal code for the web interface (per user): typed
    twice, without echo, at least 8 characters, free text
    (`domain/connexion.code_conforme`); only a salt and a scrypt hash are
    written, to the database (`auth_factors`). The code is never displayed.
    Redefining signs out that user's open sessions."""
    import getpass

    from . import interface
    from .domain.connexion import CODE_RULE, code_complies, normalize_code
    config = load_config(config_path)
    clock.check_startup(config.testing.fake_clock)
    code = normalize_code(getpass.getpass(f"Code de l'interface ({CODE_RULE}) : "))
    if not code_complies(code):
        print(f"refuse : le code fait {CODE_RULE}.", file=sys.stderr)
        return 2
    if normalize_code(getpass.getpass("Le meme, pour confirmer : ")) != code:
        print("refuse : les deux saisies different. Rien n'est ecrit.", file=sys.stderr)
        return 2
    rc, qui = asyncio.run(_set_code(config, login, interface.facteur(code)))
    if rc:
        print(f"refuse : {qui}. Rien n'est ecrit.", file=sys.stderr)
        return rc
    print(f"code de l'interface de `{qui}` defini ({len(code)} caracteres) : empreinte "
          f"ecrite dans {config.database.path}, jamais le code. Ses sessions ouvertes sont "
          "deconnectees.")
    return 0


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(prog="python -m sentinel_agora.v2.admin")
    parser.add_argument("--config", help="fichier de configuration (defaut : AGORA_CONFIG)")
    sub = parser.add_subparsers(dest="commande", required=True)
    to = sub.add_parser("amorcer", help="amorcer une machine sans enrolement (jeton en fichier 0600)")
    to.add_argument("--machine", required=True)
    to.add_argument("--operateur", action="store_true")
    to.add_argument("--kind", choices=("machine", "application"), default="machine")
    to.add_argument("--fichier", required=True, help="fichier jeton a creer (jamais ecrase)")
    u = sub.add_parser("utilisateur",
                       help="creer le premier utilisateur d'une base neuve, "
                            "ou poser l'adresse d'un compte existant")
    u.add_argument("--login", required=True)
    u.add_argument("--email", help="son adresse e-mail, son identifiant (requise)")
    u.add_argument("--nom", help="nom affiche (defaut : le login, initiale en capitale)")
    u.add_argument("--supplementaire", action="store_true",
                   help="un utilisateur de plus, ordinaire, pour la recette")
    c = sub.add_parser("code-interface",
                       help="definir le code personnel de l'interface web, "
                            "saisi sans echo")
    c.add_argument("--definir", action="store_true", required=True)
    c.add_argument("--login", help="l'utilisateur (defaut : le seul utilisateur)")
    g = sub.add_parser("agent",
                       help="creer une identite SANS session : un humain")
    g.add_argument("--machine", required=True)
    g.add_argument("--nom", required=True)
    g.add_argument("--type", default=identities.HUMAN_TYPE,
                   help=f"type d'agent (defaut : {identities.HUMAN_TYPE})")
    g.add_argument("--depot", default=identities.REPO_NONE)
    o = sub.add_parser("organisation",
                       help="creer une organisation, sans membre")
    o.add_argument("--creer", required=True, metavar="NOM")
    i = sub.add_parser("inviter",
                       help="inviter dans une organisation ; le code s'affiche une fois")
    i.add_argument("--organisation", required=True)
    i.add_argument("--role", choices=("owner", "admin", "member", "guest"), default="member")
    i.add_argument("--equipe", help="une equipe de plus que « Général »")
    i.add_argument("--pour", help="pour qui (libelle visible des admins)")
    i.add_argument("--email", required=True,
                   help="l'adresse de l'invite, l'identifiant de son compte")
    args = parser.parse_args(argv)
    if args.commande == "code-interface":
        try:
            return code_interface(args.config, args.login)
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 1
    if args.commande == "utilisateur":
        try:
            config = load_config(args.config)
            return asyncio.run(create_user(config, args.login, args.nom,
                                                 args.supplementaire, args.email))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 1
    if args.commande in ("organisation", "inviter"):
        try:
            config = load_config(args.config)
            if args.commande == "organisation":
                return asyncio.run(organisation(config, args.creer))
            return asyncio.run(invite_person(config, args.organisation, args.role, args.equipe,
                                       args.pour, args.email))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 1
    if args.commande == "agent":
        try:
            config = load_config(args.config)
            return asyncio.run(create_agent(config, args.machine, args.nom,
                                            args.type, args.depot))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refuse : {e}", file=sys.stderr)
            return 1
    try:
        return asyncio.run(prime(args.config, args.machine, args.operateur, args.kind,
                                   args.fichier))
    except (ConfigError, ClockRefused, SchemaError) as e:
        print(f"refuse : {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
