"""What a session knows about itself (`agora contexte`), without database.

A session must be able to read its consumption, its account's quota and its
effort level, in addition to its model and context (already served by
`mesures`).

- `consommation`: the token counters its connector sends
  (`agora/session.tokens.read`), as is;
- `compte_de`: the tool account that serves it: the one for which a host
  declares the session's tool on its machine;
- `quota`: that account's windows, last real measure (nothing estimated);
- `effort`: the served level (measured by the connector: ZCode), otherwise that
  of the spawn, otherwise None (the tool's default, unknown to Agora).
"""

from __future__ import annotations

from typing import Iterable, Mapping, Optional

from .activity import TOKEN_FIELDS


def usage(row: Mapping) -> Optional[dict]:
    """The session's tokens since its start (`tokens_*`), or None if its
    connector never sent any. Pure."""
    if not row.get("tokens_le"):
        return None
    return {**{k: row.get(f"tokens_{k}") for k in TOKEN_FIELDS}, "le": row.get("tokens_le")}


def account_of(account_rows: Iterable[Mapping], machine: Optional[str],
              tool: Optional[str]) -> Optional[Mapping]:
    """The account for which a host declares `outil` on `machine`
    (`capacites.postes[machine].outils`), the first one; None otherwise.
    Pure."""
    if not machine or not tool:
        return None
    for c in account_rows:
        hosts = (c.get("capacites") or {}).get("postes")
        p = hosts.get(machine) if isinstance(hosts, Mapping) else None
        if isinstance(p, Mapping) and tool in (p.get("outils") or ()):
            return c
    return None


def quota(account: Optional[Mapping], quotas: Iterable[Mapping]) -> Optional[dict]:
    """The account label and its windows (`utilisation` in %; a balance, as an
    amount). None without account. Pure."""
    if account is None:
        return None
    return {"compte": account.get("libelle"), "provider": account.get("provider"),
            "fenetres": [{"fenetre": q["fenetre"], "utilisation": q.get("utilisation"),
                          "unite": "montant" if q["fenetre"].startswith("solde") else "pourcent",
                          "remise_le": q.get("remise_le"), "mesure_le": q.get("mesure_le")}
                         for q in quotas if q.get("compte_id") == account.get("id")]}


def effort(metric: Optional[str], parameters: Optional[Mapping]) -> Optional[dict]:
    """`{niveau, source}`: `mesure` (the connector reads it), otherwise
    `lancement` (requested at spawn); None: the tool's default. Pure."""
    if metric:
        return {"niveau": metric, "source": "mesure"}
    request = (parameters or {}).get("raisonnement")
    if isinstance(request, str) and request.strip():
        return {"niveau": request.strip(), "source": "lancement"}
    return None
