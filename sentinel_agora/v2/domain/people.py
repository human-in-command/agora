"""People and their groups (`GLOSSARY.md` §1): pure decisions.
`db/personnes/` reads and writes; this module knows neither connection nor
transaction.

- **The default owner of a creation from before per-user sign-in** (machine,
  tool account, preset, repository colour): the ONLY active platform admin
  user. None or several: explicit refusal, never a silent choice. Sign-in
  replaces this rule with the signed-in user, or the owner of the calling
  machine.
- **The users a database migration derives from existing humans** (glossary
  §4): one user per human name, the oldest being platform admin. No first name
  hardcoded: the login is the name of the human identity, the display name
  derives from it.
- **Organizations, teams, invitations**: who does what, the invitation code,
  the state of an invitation, a member's departure (section at the end of the
  module).
- **The e-mail address, identifier of every user**: declared, never verified by
  e-mail (nothing is sent); unique case-insensitively, kept in lower case. The
  `login` remains the technical name (agent addresses `clara@agora`); the
  display name is separate.
"""

from __future__ import annotations

import hashlib
import re
import secrets
import unicodedata
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from typing import Mapping, Optional, Sequence

from .refus import RefusDomaine, champ_invalide, field

# Values of the CHECK constraints of `db/personnes/schema.py`.
ROLES_MEMBER = ("owner", "admin", "member", "guest")

# The team created by default with an organization (glossary: "General").
DEFAULT_TEAM = "Général"


class OwnerNotFound(RuntimeError):
    """No default owner: no active platform admin, or several."""


class UnknownUser(LookupError):
    """A human identity without a user of the same login: refused (the database
    forbids it too, CHECK of `agents`)."""


def default_owner(admin_ids: Sequence[int]) -> int:
    """The id of the only active platform admin among `admin_ids`; raises
    `ProprietaireIntrouvable` if there is none or several."""
    if len(admin_ids) == 1:
        return admin_ids[0]
    if not admin_ids:
        raise OwnerNotFound(
            "aucun admin de plateforme actif : la creation n'a pas de proprietaire "
            "(creer le premier utilisateur : `admin utilisateur`)")
    raise OwnerNotFound(
        f"{len(admin_ids)} admins de plateforme actifs : le proprietaire de la creation "
        "est ambigu, rien n'est choisi a sa place")


def display_name_of(login: str) -> str:
    """The display name derived from a login: its first letter capitalized."""
    return login[:1].upper() + login[1:]


def users_of_humans(human_ids: Sequence[Mapping]) -> list[dict]:
    """The users to create for existing human identities (`id`, `name`,
    `created_at`), in id order: one per name (two humans of the same name on
    two machines are the same person), dated from their first identity (the
    smallest id); the first is platform admin, and it alone."""
    out: list[dict] = []
    seen: set[str] = set()
    for h in sorted(human_ids, key=lambda h: h["id"]):
        if h["name"] in seen:
            continue
        seen.add(h["name"])
        out.append({"login": h["name"], "display_name": display_name_of(h["name"]),
                    "platform_admin": 0 if out else 1, "created_at": h["created_at"]})
    return out


# -- organizations, teams, invitations ---------------------------------
#
# The actions and who does them (glossary):
# - the platform admin creates organizations and can invite into any of which
#   they are NOT a member (that is how an organization gets its first owner);
#   they see its name and accounts, never its content (members, teams: rule 9).
#   As a member, they only have the rights of their role;
# - the organization admin (role `owner` or `admin`) invites, creates teams, adds
#   and removes members from them, removes a member; an `admin` neither invites
#   nor removes an `owner`;
# - every member can leave the organization, except its last owner.
# Outside the organization, it does not exist: 404 (rule 9, no enumeration).
#
# The invitation code: 16 characters of Crockford's alphabet (80 bits), shown in
# groups of 4; the database keeps only the sha-256 hash (a random 80-bit code
# cannot be guessed: no salt or scrypt needed).

MANAGER_ROLES = ("owner", "admin")
NAME_MAX = 100

CODE_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
CODE_LENGTH = 16
_READS = str.maketrans({"O": "0", "I": "1", "L": "1"})


def new_code() -> str:
    """A new invitation code, grouped by 4 (`XXXX-XXXX-XXXX-XXXX`)."""
    return format_code("".join(secrets.choice(CODE_ALPHABET) for _ in range(CODE_LENGTH)))


def format_code(raw: str) -> str:
    return "-".join(raw[i:i + 4] for i in range(0, len(raw), 4))


def normalize_code(typed: Optional[str]) -> Optional[str]:
    """The code typed in, without spaces or dashes, upper case, O read as 0 and
    I/L as 1; None if it does not have the shape of a code."""
    raw = "".join((typed or "").split()).replace("-", "").upper().translate(_READS)
    if len(raw) != CODE_LENGTH or any(c not in CODE_ALPHABET for c in raw):
        return None
    return raw


def code_fingerprint(raw: str) -> str:
    return hashlib.sha256(raw.encode()).hexdigest()


def valid_name(nom: Optional[str]) -> Optional[str]:
    """An organization, team or display name: 1 to 100 characters once outer
    blanks are removed; None otherwise."""
    n = (nom or "").strip()
    return n if 1 <= len(n) <= NAME_MAX else None


def key_name(nom: str) -> str:
    """The form under which two display names are "the same": case-insensitive,
    without accents, blanks collapsed."""
    without_accent = "".join(c for c in unicodedata.normalize("NFKD", nom)
                          if not unicodedata.combining(c))
    return " ".join(without_accent.casefold().split())


def free_display_name(nom: str, taken: Sequence[str]) -> None:
    """A display name is unique on the platform: it signs messages
    (`author_label`) and accompanies the "external" mark, so a namesake would
    impersonate someone. `pris`: the names already used."""
    if key_name(nom) in {key_name(p) for p in taken}:
        raise RefusDomaine(409, "nom_affiche_pris",
                           why=f"The display name \"{nom}\" is already taken.",
                           what_to_do="Choose another one.")


# -- the e-mail address ---------------------------------------------------------------

EMAIL_MAX = 254
# Deliberately simple: a local part, an @, a domain with a dot, no blank or second
# @. The address is not verified by e-mail; the shape is enough to rule out an
# obvious typo. The database CHECK (`db/personnes/schema.SQL_V92`) keeps the
# essentials.
RE_EMAIL = re.compile(r"^[^@\s]+@[^@\s.]+(?:\.[^@\s.]+)+$")


def normalize_email(typed: Optional[str]) -> str:
    """Trimmed, lower case: two entries of the same address give the same key
    (database uniqueness is case-insensitive)."""
    return (typed or "").strip().lower()


def valid_email(typed: Optional[str]) -> Optional[str]:
    """The normalized address if it has the shape of one, None otherwise."""
    e = normalize_email(typed)
    if not (3 <= len(e) <= EMAIL_MAX and e.isprintable() and RE_EMAIL.match(e)):
        return None
    return e


def email_or_refusal(typed: Optional[str], field_name: str = "email") -> str:
    """The normalized address, or 422 `champ_invalide`."""
    e = valid_email(typed)
    if e is None:
        raise champ_invalide("The e-mail address is missing or malformed.",
                             "Enter an address like name@domain.com.",
                             field(field_name, "format" if (typed or "").strip() else "absent"))
    return e


def address_taken_err(email: str) -> RefusDomaine:
    return RefusDomaine(409, "adresse_prise",
                        why=f"Address {email} already belongs to another account.",
                        what_to_do="One address per person: enter another one.")


_FORMAT = "%Y-%m-%dT%H:%M:%S.%fZ"   # that of `clock`, without importing it


def expiry(now: str, ttl_h: float) -> str:
    """The expiry time of an invitation created at `now` (`clock` format)."""
    t = datetime.strptime(now, _FORMAT).replace(tzinfo=timezone.utc)
    return (t + timedelta(hours=float(ttl_h))).strftime(_FORMAT)


@dataclass(frozen=True)
class Rights:
    """What the caller is with regard to an organization: platform admin or
    not, and their membership role (None: not a member)."""
    platform_admin: bool
    role: Optional[str]


def unknown_organization() -> RefusDomaine:
    return RefusDomaine(404, "organisation_inconnue", why="No organization with this ID.",
                        what_to_do="Reload the People screen.")


def _not_admin() -> RefusDomaine:
    return RefusDomaine(403, "pas_admin_organisation",
                        why="This action requires an organization admin.",
                        what_to_do="Ask an owner or admin of the organization.")


def _too_high() -> RefusDomaine:
    return RefusDomaine(403, "role_trop_eleve",
                        why="An admin cannot grant or remove the owner role.",
                        what_to_do="Ask an owner of the organization.")


def sees_organization(d: Rights) -> bool:
    return d.platform_admin or d.role is not None


def can_create_organization(platform_admin: bool) -> None:
    if not platform_admin:
        raise RefusDomaine(403, "pas_admin_plateforme",
                           why="Only the platform admin can create an organization.",
                           what_to_do="Ask them to create it.")


def can_invite(d: Rights, role: str) -> None:
    if not sees_organization(d):
        raise unknown_organization()
    if role not in ROLES_MEMBER:
        raise champ_invalide(f"Unknown role: {role!r}.",
                             f"Choose from: {', '.join(ROLES_MEMBER)}.",
                             field("role", "out of list"))
    # A member's role in the organization decides ALONE: a platform admin who is a
    # mere member cannot invite there. The platform right only applies outside the
    # organization (its first owner).
    if d.role == "owner" or (d.role is None and d.platform_admin):
        return
    if d.role == "admin":
        if role == "owner":
            raise _too_high()
        return
    raise _not_admin()


def can_manage(d: Rights) -> None:
    """Teams, team members, pending invitations: an organization admin (the
    platform admin who is not a member sees it, without managing it)."""
    if not sees_organization(d):
        raise unknown_organization()
    if d.role not in MANAGER_ROLES:
        raise _not_admin()


def teams_on_arrival(role: str, default_team: Optional[int],
                        invitation_team: Optional[int]) -> list[int]:
    """The teams a newcomer joins. The default team ("General", the whole
    organization) for every role except `guest`: a guest only sees the threads
    they take part in, and adding them by default would open all of "General"
    to them if their scope changed. Then the invitation's team, if it names one
    (a `guest` joins it too: that is where they are invited thread by
    thread)."""
    out: list[int] = []
    if role != "guest" and default_team is not None:
        out.append(default_team)
    if invitation_team is not None and invitation_team not in out:
        out.append(invitation_team)
    return out


def can_revoke(d: Rights, auteur: bool) -> None:
    """Withdraw a pending invitation: an organization admin, or the platform
    admin who created it (they invited the first owner without being a member).
    The CURRENT role decides: a demoted creator no longer withdraws their
    invitation."""
    if not sees_organization(d):
        raise unknown_organization()
    if not (auteur and d.platform_admin):
        can_manage(d)


def can_remove(d: Rights, actor_id: int, target_id: int, target_role: str,
                 owner_count: int) -> None:
    """A member's departure: themselves (leave), or an admin removing them.
    Never the last owner (the organization would have nobody to manage it)."""
    if d.role is None:
        raise unknown_organization()
    if actor_id != target_id:
        if d.role not in MANAGER_ROLES:
            raise _not_admin()
        if target_role == "owner" and d.role != "owner":
            raise _too_high()
    if target_role == "owner" and owner_count <= 1:
        raise RefusDomaine(409, "dernier_proprietaire",
                           why="This is the last owner of the organization.",
                           what_to_do="Invite another owner first.")


def invitation_state(inv, now: str) -> str:
    """`en_attente`, `utilisee`, `revoquee` or `expiree` (times in the `clock`
    format: string order is time order)."""
    if inv["revoked_at"] is not None:
        return "revoquee"
    if inv["used_at"] is not None:
        return "utilisee"
    if inv["expires_at"] <= now:
        return "expiree"
    return "en_attente"


_INVITATION_REFUSAL = {
    "utilisee": "This invitation has already been used.",
    "expiree": "This invitation has expired.",
    "revoquee": "This invitation has been revoked.",
}


def usable_invitation(inv, now: str) -> None:
    """Refuses an unknown invitation (404) or one no longer usable (410)."""
    if inv is None:
        raise RefusDomaine(404, "invitation_inconnue", why="This code does not match any "
                           "invitation.", what_to_do="Check the code you received.")
    etat = invitation_state(inv, now)
    if etat != "en_attente":
        raise RefusDomaine(410, f"invitation_{etat}", why=_INVITATION_REFUSAL[etat],
                           what_to_do="Ask the sender for a new invitation.")


# -- the account of a newcomer, derived from their address ----------------------------
#
# Owner decision: the e-mail address is the identifier; the display name is
# separate. Joining no longer asks for a login: it stays in the database (the
# human row carries the login as name, address `login@agora`), derived from the
# local part of the address.

_RE_LOGIN = re.compile(r"^[a-z0-9][a-z0-9-]{1,62}$")   # that of `domain/declaration.RE_NAME`
_LOGIN_BASE_MAX = 56   # room for a "-NNNNNN" suffix


def _without_accents(texte: str) -> str:
    return "".join(c for c in unicodedata.normalize("NFKD", texte) if not unicodedata.combining(c))


def login_from_email(email: str, taken) -> str:
    """The login of a new account: the local part of `email`, without accents,
    lower case, any character other than a letter or digit read as a dash
    (collapsed, stripped from the ends); too short, completed with `-compte`.
    Taken (`pris`: existing logins, case-insensitive), suffixed `-2`,
    `-3`…"""
    local = normalize_email(email).split("@", 1)[0]
    base = re.sub(r"[^a-z0-9]+", "-", _without_accents(local).lower()).strip("-")[:_LOGIN_BASE_MAX]
    base = base.strip("-")
    if len(base) < 2:
        base = f"{base}-compte" if base else "compte"
    already = {p.lower() for p in taken}
    login, n = base, 1
    while login in already:
        n += 1
        login = f"{base}-{n}"
    assert _RE_LOGIN.match(login), login
    return login


def name_from_email(email: str) -> str:
    """The display name proposed on arrival: the local part of the address, cut
    at dots, dashes, underscores and `+`, each word capitalized
    ("membre.essai@…" -> "Membre Essai")."""
    local = normalize_email(email).split("@", 1)[0]
    words = [m for m in re.split(r"[._+\-\s]+", local) if m]
    nom = " ".join(m[:1].upper() + m[1:] for m in words) or local or "Nouveau venu"
    return nom[:NAME_MAX].strip()


def free_name(nom: str, taken: Sequence[str]) -> str:
    """`nom`, or the first `nom 2`, `nom 3`… nobody uses (same key as
    `nom_affiche_libre`): the PROPOSED name of a newcomer who chose none does
    not block their arrival."""
    keys = {key_name(p) for p in taken}
    out, n = nom, 1
    while key_name(out) in keys:
        n += 1
        suffix = f" {n}"
        out = nom[:NAME_MAX - len(suffix)].rstrip() + suffix
    return out


# -- deactivating an account -------------------------------------------------------


def can_rename(d: Rights) -> None:
    """Rename the organization: an organization admin."""
    can_manage(d)


@dataclass(frozen=True)
class TargetAccount:
    """The account an admin wants to deactivate or reactivate, seen from their
    organization: `role` in the organization (None: removed), `lie` (member, or
    arrived through an invitation of the organization),
    `autres_organisations` (how many OTHER organizations count it among their
    members)."""
    id: int
    login: str
    platform_admin: bool
    role: Optional[str]
    lie: bool
    autres_organisations: int


def can_disable(d: Rights, actor_id: int, cible: TargetAccount,
                    active_managers_excluding_target: int) -> None:
    """An organization admin deactivates (or reactivates) an account of their
    organization: a member, or a removed member who arrived through one of its
    invitations. Never themselves, never the platform admin, never an account
    another organization still counts (it is not this one's to close it), never
    the last active admin; an `admin` does not touch an `owner`. Outside the
    organization: 404 (rule 9)."""
    if d.role is None:
        raise unknown_organization()
    if d.role not in MANAGER_ROLES:
        raise _not_admin()
    if not cible.lie:
        raise RefusDomaine(404, "compte_inconnu",
                           why=f"`{cible.login}` is not an account of this organization.",
                           what_to_do="Reload the People screen.")
    if cible.id == actor_id:
        raise RefusDomaine(409, "soi_meme", why="You cannot disable your own account.",
                           what_to_do="Ask another organization admin.")
    if cible.platform_admin:
        raise RefusDomaine(403, "admin_plateforme",
                           why="This is the platform admin's account.",
                           what_to_do="Nothing to do from here.")
    if cible.role == "owner" and d.role != "owner":
        raise _too_high()
    if cible.autres_organisations:
        raise RefusDomaine(409, "autre_organisation",
                           why=f"`{cible.login}` is a member of another organization: "
                               "their account does not belong to this one alone.",
                           what_to_do="Removing them from the organization is enough; to close the "
                                      "account, contact the platform admin.")
    if cible.role in MANAGER_ROLES and active_managers_excluding_target < 1:
        raise RefusDomaine(409, "dernier_admin",
                           why="This is the last active admin of the organization.",
                           what_to_do="Appoint another admin first.")
