"""The ceiling of a message content: a single figure, the configuration key
`messages.content_max`, read at validation time, never frozen at import (a change
to agora.yaml takes effect on restart, routes and interface together).

Who applies it:

- the Pydantic models of routes that accept long text: an agent's message
  (`PostBody`), the interface's (`UiMessageBody`, document remark included), the
  text answer to a question (`ReponseBody`), the content of a preset
  (`PresetBody`), the brief of a spawn (`UiLancerBody`, `LancerIn`), through a
  `field_validator` calling `au_plafond`;
- the services that trim again (trimming can shorten a text that passed the
  shape): `poster_humain`, `presets.contenu`, and the spawn safeguards
  (`verifier_lancement`, which receives it as an argument: the domain stays
  pure).

The raised value is a `ValueError`: pydantic brings it to its usual 422 channel
(`champ_invalide` with `fields`), like any shape constraint.
"""

from . import context


def at_cap(v: str, nom: str) -> str:
    """Refuses a text longer than the current ceiling. `nom`: the validated
    field, for the message returned to the caller."""
    mx = context.current().messages.content_max
    if len(v) > mx:
        raise ValueError(f"{nom}: at most {mx} characters (received: {len(v)})")
    return v
