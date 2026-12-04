"""Passkeys, in addition to the code: pure decisions.
`db/personnes/connexion.py` reads and writes, `services/passkeys.py` calls the
`webauthn` library (py_webauthn); this module knows neither database, request,
clock (the time is given to it) nor library.

The owner's decisions:
- **passkey OR code, as one likes**: nothing gets stricter, the code stays valid
  everywhere; no per-origin policy, no recovery codes (the code is the
  recovery);
- **adding or removing a passkey asks for the code again**, once, for that
  action only;
- never remove the last factor of an account;
- every addition and removal leaves an alert in "For You".

- **The domain** (RP ID): `interface.passkey_rp_id` (e.g.
  `agora.example.com`). A passkey is only offered on a page served over HTTPS
  under that name: on a LAN over HTTP the browser would refuse the ceremony;
  the button is not shown (`disponible`).
- **The challenge**: random (32 bytes), kept in memory `DUREE_DEFI_S` (2 min),
  single use (`Ceremonies.prendre` removes it, used or not). A restart cancels
  a ceremony in progress, nothing more. The number of open ceremonies is
  bounded (`Ceremonies.plafond`): the passkey sign-in route has no session, it
  must not allow filling memory.
- **User verification** (PIN, fingerprint, face) is required at registration and
  sign-in; attestation `none`; a signature counter that stays at 0 is accepted
  (synced passkeys).
"""

from __future__ import annotations

import base64
import secrets
from collections import OrderedDict
from dataclasses import dataclass, field
from typing import Optional

from .refus import RefusDomaine, champ_invalide, field as field_name

PASSKEY = "passkey"
CODE = "code"
CHALLENGE_DURATION_S = 120
LABEL_MAX = 60
CREDENTIAL_ID_MAX = 1400   # base64url of 1023 bytes (WebAuthn's bound)

# The ceremonies: `inscription` (add a passkey to one's account, after the code)
# and `connexion` (sign-in without identifier).
INSCRIPTION = "inscription"
CONNECTION = "connexion"


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def from_b64url(texte: str) -> bytes:
    """Raises ValueError on text that is not base64url."""
    s = (texte or "").strip()
    if not s or any(c not in "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
                                 "0123456789-_" for c in s):
        raise ValueError("base64url attendu")
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


def new_challenge() -> bytes:
    return secrets.token_bytes(32)


def user_handle(user_id: int) -> bytes:
    """The WebAuthn `user.id` of an account: stable (a second passkey of the
    same account on the same device replaces the first instead of adding to
    it), without personal data (neither login nor address)."""
    return f"agora-user-{int(user_id)}".encode("ascii")


def available(scheme: str, host: Optional[str], rp_id: str) -> bool:
    """Is a passkey offered on this page? HTTPS, and the host is the passkey
    domain (or one of its subdomains). The LAN over HTTP: no."""
    h = (host or "").split(":")[0].strip().lower().rstrip(".")
    r = (rp_id or "").strip().lower()
    return bool(r) and scheme == "https" and (h == r or h.endswith("." + r))


def libelle(raw: Optional[str], default: str) -> str:
    """The name of a passkey ("Chrome Windows"): trimmed, 1 to `LIBELLE_MAX`
    printable characters; empty, `defaut` (bounded too)."""
    s = "".join(c for c in (raw or "") if c.isprintable()).strip()
    return (s or (default or "Passkey").strip() or "Passkey")[:LABEL_MAX]


def label_or_refusal(raw: Optional[str]) -> str:
    """A new name typed in (rename): 422 if empty."""
    s = "".join(c for c in (raw or "") if c.isprintable()).strip()
    if not s:
        raise champ_invalide("Le nom de la passkey est vide.", "Saisir un nom, par exemple "
                             "« Chrome Windows ».", field_name("label", "absent"))
    return s[:LABEL_MAX]


def can_remove(factor_count: int) -> None:
    """Never the last factor: without it the account would be closed to its
    owner (the server command would be the only way back)."""
    if factor_count <= 1:
        raise RefusDomaine(409, "dernier_facteur",
                           why="This is your last sign-in method: removing it would lock you "
                               "out of your account.",
                           what_to_do="Add another sign-in method first.")


def ceremony_unknown() -> RefusDomaine:
    return RefusDomaine(410, "ceremonie_expiree",
                        why="This passkey request has expired (2 minutes), was already used, "
                            "or Agora restarted in the meantime.",
                        what_to_do="Try again.")


def passkey_rejected(status: int = 401) -> RefusDomaine:
    """401 at sign-in (lock screen); 422 at registration, from an open session
    (a 401 there would lock the interface again)."""
    return RefusDomaine(status, "passkey_refusee",
                        why="The passkey was not recognized.",
                        what_to_do="Retry, or sign in with the code.")


def unavailable(rp_id: Optional[str] = None) -> RefusDomaine:
    domain = (rp_id or "").strip()
    if domain:
        return RefusDomaine(409, "passkey_indisponible",
                            why=f"Passkeys only work on the HTTPS site "
                                f"({domain}), not over HTTP on the local network.",
                            what_to_do=f"Open https://{domain}, or sign in with the code.")
    return RefusDomaine(409, "passkey_indisponible",
                        why="Passkeys only work over HTTPS on the configured domain "
                            "(interface.passkey_rp_id).",
                        what_to_do="Configure interface.passkey_rp_id over HTTPS, or sign in "
                                   "with the code.")


# -- ceremonies in progress -------------------------------------------------------------------


@dataclass
class Ceremony:
    genre: str
    defi: bytes
    expire: float
    user_id: Optional[int] = None   # inscription : le compte ; connexion : None
    libelle: Optional[str] = None


@dataclass
class Ceremonies:
    """The challenges in progress, in memory, by opaque number. `prendre`
    removes the ceremony: a challenge serves only once, successful or not."""
    duree_s: float = CHALLENGE_DURATION_S
    plafond: int = 256
    _en_cours: "OrderedDict[str, Ceremonie]" = field(default_factory=OrderedDict)

    def open_new(self, genre: str, now_value: float, *, user_id: Optional[int] = None,
               label_: Optional[str] = None, defi: Optional[bytes] = None) -> tuple[str, bytes]:
        self.forget(now_value)
        while len(self._en_cours) >= self.plafond:
            self._en_cours.popitem(last=False)
        key_value = secrets.token_urlsafe(18)
        d = defi if defi is not None else new_challenge()
        self._en_cours[key_value] = Ceremony(genre, d, now_value + self.duree_s, user_id, label_)
        return key_value, d

    def take(self, key_value: Optional[str], genre: str, now_value: float) -> Ceremony:
        """The ceremony `cle` of this kind, still valid; it leaves in every case.
        Raises `ceremonie_inconnue` otherwise."""
        c = self._en_cours.pop(key_value or "", None)
        if c is None or c.genre != genre or c.expire <= now_value:
            raise ceremony_unknown()
        return c

    def forget(self, now_value: float) -> None:
        for k in [k for k, c in self._en_cours.items() if c.expire <= now_value]:
            del self._en_cours[k]

    def __len__(self) -> int:
        return len(self._en_cours)


# -- the "passkey" factor in the database -----------------------------------------------------------


def passkey_data(public_key: bytes, sign_count: int, aaguid: str, backed_up: bool,
                    transports: Optional[list] = None) -> dict:
    """The JSON of `auth_factors.data` of a passkey: the public key (COSE,
    base64url), the signature counter, the AAGUID (authenticator model), backed
    up or not (synced), the announced transports. Never anything secret: a
    public key."""
    return {"public_key": b64url(public_key), "sign_count": int(sign_count),
            "aaguid": str(aaguid or ""), "backed_up": bool(backed_up),
            "transports": [str(t)[:20] for t in (transports or [])][:8]}


def factor_view(f: dict) -> dict:
    """A factor, for "My sign-in methods": nothing of the key."""
    out = {"id": f["id"], "kind": f["kind"], "created_at": f["created_at"],
           "last_used_at": f.get("last_used_at")}
    if f["kind"] == PASSKEY:
        out["label"] = f.get("label") or "Passkey"
        data = f.get("data") or {}
        out["synchronisee"] = bool(data.get("backed_up"))
    return out


ACTION_TEXT = {"ajout": "Passkey ajoutée", "retrait": "Passkey retirée"}


def alert_text(action: str, label: Optional[str]) -> str:
    return f"{ACTION_TEXT.get(action, action)} : « {label or 'Passkey'} »"
