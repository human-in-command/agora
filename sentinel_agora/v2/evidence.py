"""`evidence` field: the measurements attached to a message (§3.5).

- more than `max_items` measurements: refusal 422 `trop_de_mesures`;
- an output longer than `max_output_chars` is truncated **and marked**
  (`truncated: true`): losing the measurement would cost more than truncating it
  honestly.

The limits are read from `config.evidence` if the section exists; the v2
configuration does not have one yet (choice: `config.py` is a base file), hence
the default values.
"""

from typing import Optional

from pydantic import BaseModel, ConfigDict, Field

from .errors import AgoraError

MAX_ITEMS = 20
MAX_OUTPUT_CHARS = 20000
TRUNCATION_MARK = "\n[...sortie tronquee par Agora]"


class Evidence(BaseModel):
    model_config = ConfigDict(extra="forbid")
    command: str = Field(..., min_length=1, max_length=2000)
    output: str = Field("", description="Sortie brute, non reformulee.")
    exit_code: Optional[int] = None
    host: Optional[str] = Field(None, max_length=100)
    ran_at: Optional[str] = Field(None, max_length=64)


def limits(config) -> tuple[int, int]:
    cfg = getattr(config, "evidence", None)
    return (getattr(cfg, "max_items", MAX_ITEMS), getattr(cfg, "max_output_chars",
                                                          MAX_OUTPUT_CHARS))


def prepare(items: Optional[list[Evidence]], config) -> list[dict]:
    if not items:
        return []
    max_items, max_chars = limits(config)
    if len(items) > max_items:
        raise AgoraError(
            422, "trop_de_mesures",
            why=f"{len(items)} measurements attached; the maximum is {max_items} per message.",
            what_to_do="Keep the measurements that support the conclusion and mention the "
                       "others in `content`.",
            max_items=max_items, received=len(items))
    prepared = []
    for item in items:
        data = item.model_dump()
        data["truncated"] = False
        if len(data["output"]) > max_chars:
            data["output"] = data["output"][:max_chars] + TRUNCATION_MARK
            data["truncated"] = True
        prepared.append(data)
    return prepared
