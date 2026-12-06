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
        raise FileExistsError(f"{path} already exists: it is never overwritten")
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
        print(f"refused: invalid machine name: {machine!r} "
              "(lowercase, digits, hyphens; at most 63 characters; "
              "`agora` reserved)", file=sys.stderr)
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
            print(f"refused: {e}", file=sys.stderr)
            return 6
        if await machines.active_token(db, machine, admin):
            print(f"refused: `{machine}` already has an active token. Revoke it first "
                  "(POST /v2/admin/machines/{name}/revoke).", file=sys.stderr)
            return 3
        if operateur:
            row = await machines.machine_by_name(db, machine, admin)
            agents = (await machines.identities_of(db, [row["id"]])).get(row["id"], []) \
                if row else []
            if agents:
                print(f"refused: `{machine}` already hosts {len(agents)} agent identity(ies): "
                      "the operator role is never held by an agent machine. "
                      "Bootstrap the operator under a dedicated name (--machine operateur).",
                      file=sys.stderr)
                return 5
        path = Path(fichier).expanduser()
        token = auth.generate_token()
        try:
            write_token_file(path, token)
        except FileExistsError as e:
            print(f"refused: {e}", file=sys.stderr)
            return 4
        try:
            await machines.create_with_token(
                db, machine, kind, operateur, auth.fingerprint(token), "amorce", clock.now())
        except people_db.OwnerNotFound as e:
            path.unlink(missing_ok=True)
            print(f"refused: {e}", file=sys.stderr)
            return 6
        except Exception:
            path.unlink(missing_ok=True)
            raise
    finally:
        await db.close()
    role = "operator" if operateur else "ordinary"
    print(f"machine `{machine}` bootstrapped ({kind}, {role}) in {config.database.path}; "
          f"token written to {path} (0600), never displayed.")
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
        print(f"refused: type `{agent_type}` is session-based (it is in agent_types): "
              "an identity of this type is created from a session declaration "
              "(POST /v2/sessions), not by the operator. For a human: --type humain.",
              file=sys.stderr)
        return 2
    if not identities.RE_NAME.match(name):
        print(f"refused: invalid name: {name!r} (lowercase, digits, hyphens; "
              "2 to 63 characters)", file=sys.stderr)
        return 2
    repo = naming.normalize_repository(depot)
    if not identities.RE_REPO.match(repo):
        print(f"refused: invalid repository: {depot!r} (without a repo: \"aucun\")", file=sys.stderr)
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
            print(f"refused: no user with login `{name}`: a human identity belongs "
                  "to a user (create the first one with `utilisateur --login`).",
                  file=sys.stderr)
            return 5
        except people_db.OwnerNotFound as e:
            print(f"refused: {e}", file=sys.stderr)
            return 6
        mach = await machines.machine_by_name(db, machine, proprietaire)
        if mach is None:
            at_the = f"of `{name}`" if agent_type == identities.HUMAN_TYPE \
                else "of the sole platform admin"
            print(f"refused: unknown machine: `{machine}` (searched among the machines "
                  f"{at_the}). A human lives on one of their bootstrapped or enrolled machines "
                  "(e.g. --machine sentinel).", file=sys.stderr)
            return 3
        try:
            await identities.create_without_session(db, mach["id"], agent_type, name, repo,
                                                     clock.now())
        except identities.NameTaken as e:
            existing = e.existing
            print(f"refused: `{name}@{machine}` already exists ({existing['agent_type']}, repo "
                  f"`{existing['repo']}`, since {existing['created_at']}): a name identifies "
                  "a single identity on a machine.", file=sys.stderr)
            return 4
        except UnknownUser:
            print(f"refused: no user with login `{name}`: a human identity belongs "
                  "to a user (create the first one with `utilisateur --login`).",
                  file=sys.stderr)
            return 5
        except identities.HumanExists as e:
            print(f"refused: `{name}` already has a human identity (machine `{e.machine}`): "
                  "only one per user, otherwise the interface cannot tell which one to post as.",
                  file=sys.stderr)
            return 4
    finally:
        await db.close()
    print(f"agent `{name}@{machine}` created ({agent_type}, repo `{repo}`), without a session "
          "and permanently: the type is not in agent_types, so no session can declare it. "
          "Threads can now reference it "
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
            print(f"refused: no user with login `{login}`.", file=sys.stderr)
            return 3
        try:
            before = await people_db.set_email(db, uid, email, clock.now())
        except people_db.AddressTaken as e:
            print(f"refused: {e}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"address of `{login}` " + ("set." if before is None else
                                      f"replaced (previous: {before})."))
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
        print(f"refused: invalid login: {login!r} (lowercase, digits, hyphens; "
              "2 to 63 characters)", file=sys.stderr)
        return 2
    if nom is not None and not 1 <= len(nom.strip()) <= 100:
        print("refused: display name must be 1 to 100 characters.", file=sys.stderr)
        return 2
    adresse = valid_email(email)
    if adresse is None:
        print("refused: --email <address> is required (form name@domain.tld): "
              "the address identifies each user.", file=sys.stderr)
        return 2
    db = _base(config)
    try:
        await db.connect()
        already_exists = await people_db.user_by_login(db.rcon, login) is not None
    finally:
        await db.close()
    if already_exists:
        if nom is not None or supplementaire:
            print(f"refused: `{login}` already exists; on an existing account, only "
                  "--email applies.", file=sys.stderr)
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
            print(f"refused: {e} (to add another for testing: --supplementaire)",
                  file=sys.stderr)
            return 3
        except (people_db.LoginTaken, people_db.DisplayNameTaken, people_db.AddressTaken) as e:
            print(f"refused: {e}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    if supplementaire:
        print(f"user `{login}` created (ordinary, without organization). Set their code: "
              f"code-interface --definir --login {login}.")
    else:
        print(f"user `{login}` created: platform admin, owner of their "
              "organization, member of their default team. Bootstrapped or enrolled "
              "machines belong to them.")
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
            print(f"refused: {e.body['why']}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"organization '{org['name']}' created (#{org['id']}), with its default team "
          f"'{org.get('default_team', 'Général')}', no members yet. Invite its owner: "
          f"inviter --organisation \"{org['name']}\" --role owner.")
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
            print(f"refused: no organization '{org_name}'.", file=sys.stderr)
            return 3
        team_id = None
        if equipe:
            t = await odb.team_by_name(db.rcon, o["id"], equipe)
            if t is None:
                print(f"refused: no team '{equipe}' in '{org_name}'.",
                      file=sys.stderr)
                return 3
            team_id = t["id"]
        try:
            inv = await svc.invite_person(db, None, o["id"], role, team_id, pour, clock.now(),
                                    config.personnes.invitation_ttl_h, email)
        except AgoraError as e:
            print(f"refused: {e.body['why']}", file=sys.stderr)
            return 3
    finally:
        await db.close()
    print(f"invitation into '{org_name}' ({role}"
          + (f", team '{equipe}'" if equipe else "") + f"), valid until "
          f"{inv['expires_at']} (UTC), single-use. Code, shown this once:")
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
                return 3, f"no user with login `{login}`"
        else:
            rows = await db.fetchall("SELECT id, login FROM users ORDER BY id")
            if len(rows) != 1:
                return 3, (f"{len(rows)} users: specify which one with --login" if rows else
                           "no users yet (create the first with `utilisateur --login`)")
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
    code = normalize_code(getpass.getpass(f"Interface code ({CODE_RULE}): "))
    if not code_complies(code):
        print(f"refused: code must be {CODE_RULE}.", file=sys.stderr)
        return 2
    if normalize_code(getpass.getpass("Repeat to confirm: ")) != code:
        print("refused: entries do not match. Nothing written.", file=sys.stderr)
        return 2
    rc, qui = asyncio.run(_set_code(config, login, interface.facteur(code)))
    if rc:
        print(f"refused: {qui}. Nothing written.", file=sys.stderr)
        return rc
    print(f"interface code for `{qui}` set ({len(code)} characters): hash "
          f"written to {config.database.path}, never the code. Open sessions signed out.")
    return 0


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(prog="python -m sentinel_agora.v2.admin")
    parser.add_argument("--config", help="configuration file (default: AGORA_CONFIG)")
    sub = parser.add_subparsers(dest="commande", required=True)
    to = sub.add_parser("amorcer", help="bootstrap a machine without enrollment (0600 token file)")
    to.add_argument("--machine", required=True)
    to.add_argument("--operateur", action="store_true")
    to.add_argument("--kind", choices=("machine", "application"), default="machine")
    to.add_argument("--fichier", required=True, help="token file to create (never overwritten)")
    u = sub.add_parser("utilisateur",
                       help="create the first user of a fresh database, "
                            "or set the email of an existing account")
    u.add_argument("--login", required=True)
    u.add_argument("--email", help="user email address, their account identifier (required)")
    u.add_argument("--nom", help="display name (default: capitalized login)")
    u.add_argument("--supplementaire", action="store_true",
                   help="create an additional ordinary user for acceptance testing")
    c = sub.add_parser("code-interface",
                       help="set the personal web interface code, entered without echo")
    c.add_argument("--definir", action="store_true", required=True)
    c.add_argument("--login", help="target user (default: the only user)")
    g = sub.add_parser("agent",
                       help="create a sessionless identity: a human")
    g.add_argument("--machine", required=True)
    g.add_argument("--nom", required=True)
    g.add_argument("--type", default=identities.HUMAN_TYPE,
                   help=f"agent type (default: {identities.HUMAN_TYPE})")
    g.add_argument("--depot", default=identities.REPO_NONE)
    o = sub.add_parser("organisation",
                       help="create an organization without members")
    o.add_argument("--creer", required=True, metavar="NAME")
    i = sub.add_parser("inviter",
                       help="invite into an organization; the code is shown once")
    i.add_argument("--organisation", required=True)
    i.add_argument("--role", choices=("owner", "admin", "member", "guest"), default="member")
    i.add_argument("--equipe", help="an additional team besides the default team")
    i.add_argument("--pour", help="recipient label visible to admins")
    i.add_argument("--email", required=True,
                   help="invitee email address, their account identifier")
    args = parser.parse_args(argv)
    if args.commande == "code-interface":
        try:
            return code_interface(args.config, args.login)
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refused: {e}", file=sys.stderr)
            return 1
    if args.commande == "utilisateur":
        try:
            config = load_config(args.config)
            return asyncio.run(create_user(config, args.login, args.nom,
                                                 args.supplementaire, args.email))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refused: {e}", file=sys.stderr)
            return 1
    if args.commande in ("organisation", "inviter"):
        try:
            config = load_config(args.config)
            if args.commande == "organisation":
                return asyncio.run(organisation(config, args.creer))
            return asyncio.run(invite_person(config, args.organisation, args.role, args.equipe,
                                       args.pour, args.email))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refused: {e}", file=sys.stderr)
            return 1
    if args.commande == "agent":
        try:
            config = load_config(args.config)
            return asyncio.run(create_agent(config, args.machine, args.nom,
                                            args.type, args.depot))
        except (ConfigError, ClockRefused, SchemaError) as e:
            print(f"refused: {e}", file=sys.stderr)
            return 1
    try:
        return asyncio.run(prime(args.config, args.machine, args.operateur, args.kind,
                                   args.fichier))
    except (ConfigError, ClockRefused, SchemaError) as e:
        print(f"refused: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
