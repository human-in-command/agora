"""The two errors shared by several files of this package: an invalid field
(structured question, recipients) and a request not found (reading, actions).
See `services/demandes/__init__.py` for the overview of the package.
"""

from ...errors import AgoraError, champ_invalide, field


def invalid(name: str, problem: str, why: str, what: str) -> AgoraError:
    return champ_invalide(why=why, what_to_do=what, fields=field(name, problem))


def unknown_one(message_id: int, what: str = "List your requests: GET /v2/me/requests."
             ) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"No request {message_id}.",
                      what_to_do=what, resource="request", id=message_id)
