"""Self-description of the API, per audience.

Five audiences (`agents`, `clients`, `interface`, `operateur`, `machines`),
carried by each route as a native FastAPI tag (`tags=[...]` on the decorator):
they go into the OpenAPI (`paths[x][method].tags`) and selfdoc only reads them. A
positive declaration, no more hardcoded block list: each route carries exactly one
audience (the exhaustiveness test enforces it, a new untagged route fails the
suite).

Served by this module, under `/api/v3/` as well as under `/v2/`:
- `GET /v2/openapi.json?audience=`: the OpenAPI spec **of that audience**: only
  the operations carrying its tag, schemas pruned to those referenced by them.
  Default: agents. `clients` and `machines` are served without a token;
  `interface` and `operateur` stay behind the operator door
  (`require_operator`: interface cookie or operator machine token): the docstring
  leak closed earlier does not reopen. An unknown audience: 422
  `champ_invalide`, with the list of valid ones.
- `GET /v2/capabilities.md`: the **complete condensed spec** of the agents
  audience: each operation grouped by domain, full description, parameters and
  request body in compact form (one line per field). The welcome sheet embeds it
  as is. The two self-references (`openapi.json`, `capabilities.md`) are not in it:
  they are the container, not the content; the pointer lives in the sheet.

And, for the sheet of sessions that have the `agora` command: `commandes()`, the
list of commands, generated from their grammar (`connector/grammaire.json`, read by
`grammaire.py`), of which the sheet only carries the main ones,
`commandes_principales()`: the sheet no longer carries the spec; the spec remains
served by `openapi.json` and `capabilities.md`, for connectors and clients.

The only source of truth is the code: routes, docstrings, schemas. The rendering
writes nothing of its own to describe a route; what is not in the spec is not in
it (conduct that cannot be derived from routes, such as the watch delay, lives
only in the sheet, `routes/welcome.py`). FastAPI's default service is off
(`openapi_url=None` in `app.py`): the complete spec, sensitive route docstrings
included, is no longer served.

All computation is pure functions on the OpenAPI dict (`filtre`, `markdown`),
testable without a server; the routes only call it.
"""

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import JSONResponse, Response

from . import grammar as gram
from .auth import require_machine, require_operator
from .errors import AgoraError, champ_invalide, field

router = APIRouter()

# The five audiences: what an agent calls itself for agents (it is the spec of the
# welcome sheet); what only clients call (the hook shim of the agora client:
# declaration, sheet, session end) for clients; the front-end routes for the
# interface; admin doors and diagnostics for the operator; client enrollment and
# onboarding for machines.
AUDIENCES = ("agents", "clients", "interface", "operateur", "machines")
# These two specs are only served behind the operator door; agents, clients and
# machines are served without a token.
GATED = ("interface", "operateur")
# The container, not the content: the Markdown rendering does not describe itself,
# the pointer lives in the welcome sheet. They stay in openapi.json.
AUTO_REFERENCES = ("/v2/openapi.json", "/v2/capabilities.md",
                   "/api/v3/openapi.json", "/api/v3/capabilities.md")
MARKDOWN = "text/markdown; charset=utf-8"
# Display order of the methods of one path (the rendering is sorted).
METHODS = ("get", "post", "put", "patch", "delete")
TYPES = {"string": "string", "integer": "integer", "number": "number",
         "boolean": "boolean", "object": "object"}
# A nested object is described under its field; we do not go further down.
DEPTH_MAX = 2
# The domains, in the order of an agent's life. Classification of a path is
# mechanical (sub-paths and prefixes, `_domaine`), never knowledge of the route's
# behaviour; what classifies nowhere falls into "Others": a new route stays visible,
# nothing disappears from the rendering.
DOMAIN_ORDER = ("Threads", "Messages", "Documents", "Requests (questions)",
                "Sessions and wake-ups", "Breadcrumbs", "Others")


def _refs(noeud, acc: set) -> None:
    """Collects into `acc` the schema names referenced by a fragment."""
    if isinstance(noeud, dict):
        for key_value, valeur in noeud.items():
            if (key_value == "$ref" and isinstance(valeur, str)
                    and valeur.startswith("#/components/schemas/")):
                acc.add(valeur.rsplit("/", 1)[-1])
            else:
                _refs(valeur, acc)
    elif isinstance(noeud, list):
        for valeur in noeud:
            _refs(valeur, acc)


def filter_spec(spec: dict, audience: str = "agents") -> dict:
    """The spec reduced to one audience: only the operations carrying its tag,
    schemas pruned to what they reference.

    Sorting is per operation (the tag lives on each method of a path); a path
    with no operation carrying the audience disappears. The kept schemas are
    exactly those referenced by the kept operations (recursive walk of
    `$ref`), no more, no less."""
    paths = {}
    for p, ops in spec.get("paths", {}).items():
        kept_ones = {m: op for m, op in ops.items()
                   if m in METHODS and audience in op.get("tags", [])}
        if kept_ones:
            # The non-method keys of a path (rare: shared parameters) follow the remaining
            # operations.
            paths[p] = {**{k: v for k, v in ops.items() if k not in METHODS},
                          **kept_ones}
    schemas = spec.get("components", {}).get("schemas", {})
    # Transitive closure: a $ref only carries the name, the targeted body lives in
    # components.schemas and may reference others (CreateBody -> MandateIn). We start
    # from the references of the paths, then empty the stack.
    references = set()
    _refs(paths, references)
    seen = set()
    wait = [n for n in references if n in schemas]
    while wait:
        nom = wait.pop()
        if nom in seen:
            continue
        seen.add(nom)
        new = set()
        _refs(schemas[nom], new)
        wait.extend(n for n in new if n not in seen and n in schemas)
    out = {k: v for k, v in spec.items() if k not in ("paths", "components")}
    out["paths"] = paths
    out["components"] = {
        **{k: v for k, v in spec.get("components", {}).items() if k != "schemas"},
        "schemas": {n: s for n, s in schemas.items() if n in seen},
    }
    return out


def _domain(chemin: str) -> str:
    """The display domain of a path, decided by sub-paths and prefixes only,
    never by the route's behaviour."""
    # Routes of the new contract are classed like the old ones.
    chemin = chemin.replace("/api/v3/connector/", "/v2/poste/").replace("/api/v3/", "/v2/")
    if "/documents" in chemin:
        return "Documents"
    if "/messages" in chemin:
        return "Messages"
    if chemin.startswith(("/v2/requests", "/v2/me/requests")) or "/requests" in chemin:
        return "Requests (questions)"
    if chemin.startswith("/v2/threads"):
        return "Threads"
    if chemin.startswith(("/v2/sessions", "/v2/pulse", "/v2/capacites", "/v2/postes",
                           "/v2/poste/", "/v2/activite",
                           "/v2/activity", "/v2/capabilities", "/v2/machines")):
        return "Sessions and wake-ups"
    if chemin.startswith(("/v2/ariane", "/v2/breadcrumbs")):
        return "Breadcrumbs"
    return "Others"


def _target(schema: dict, schemas: dict) -> dict:
    """Follows `$ref` and the first non-null variant of an `anyOf` (a nullable
    field keeps the type of its useful variant)."""
    for _ in range(10):
        if "$ref" in schema:
            nom = schema["$ref"].rsplit("/", 1)[-1]
            schema = schemas.get(nom, {})
        elif "anyOf" in schema:
            useful = [v for v in schema["anyOf"] if v.get("type") != "null"]
            if len(useful) != 1:
                break
            schema = useful[0]
        else:
            break
    return schema


def _type(schema: dict, schemas: dict) -> str:
    schema = _target(schema, schemas)
    if schema.get("type") == "array":
        item = _type(schema.get("items", {}), schemas)
        return f"list of {item}s" if item == "object" else f"list of {item}"
    return TYPES.get(schema.get("type"), "value")


def _constraints(schema: dict, schemas: dict) -> str:
    schema = _target(schema, schemas)
    chunks = []
    if "enum" in schema:
        chunks.append("one of (" + ", ".join(str(v) for v in schema["enum"]) + ")")
    if "minLength" in schema or "maxLength" in schema:
        lo, hi = schema.get("minLength"), schema.get("maxLength")
        if lo is not None and hi is not None:
            chunks.append(f"{lo} to {hi} characters")
        elif hi is not None:
            chunks.append(f"at most {hi} characters")
        else:
            chunks.append(f"at least {lo} characters")
    bounds = {"minimum": "≥", "maximum": "≤", "exclusiveMinimum": ">",
              "exclusiveMaximum": "<"}
    for key_value, signal in bounds.items():
        if key_value in schema:
            valeur = schema[key_value]
            valeur = int(valeur) if float(valeur).is_integer() else valeur
            chunks.append(f"{signal} {valeur}")
    if "maxItems" in schema:
        chunks.append(f"at most {schema['maxItems']}")
    if "default" in schema and schema["default"] not in (None, ""):
        chunks.append(f"default \"{schema['default']}\"")
    return ", ".join(chunks)


def _fields(schema: dict, schemas: dict, profondeur: int) -> list:
    """One line per field: name, type, required, constraints; the fields of a
    nested object follow, indented one more level."""
    lignes = []
    requis = set(schema.get("required", []))
    for nom, field_name in schema.get("properties", {}).items():
        chunks = [f"`{nom}`: {_type(field_name, schemas)}",
                  "required" if nom in requis else "optional"]
        contraintes = _constraints(field_name, schemas)
        if contraintes:
            chunks.append(contraintes)
        lignes.append("  " * profondeur + "- " + ", ".join(chunks))
        cible = _target(field_name, schemas)
        if profondeur < DEPTH_MAX and cible.get("properties"):
            lignes.extend(_fields(cible, schemas, profondeur + 1))
    return lignes


def _model_name(ref: str) -> str:
    """The last segment of a schema name: FastAPI prefixes models without an
    explicit name with their whole module path
    (`sentinel_agora__v2__routes__x__RetraitBody`): "RetraitBody" says the same
    thing in less space."""
    nom = ref.rsplit("/", 1)[-1]
    return nom.rsplit("__", 1)[-1] if "__" in nom else nom


def _params(op: dict, schemas: dict) -> list:
    """The query parameters in compact form, one line per parameter; path
    parameters are not repeated (the command line already carries them)."""
    lignes = []
    for p in op.get("parameters", []):
        if p.get("in") != "query":
            continue
        schema = p.get("schema", {})
        chunks = [f"- `{p['name']}`: {_type(schema, schemas)}"]
        if p.get("required"):
            chunks.append("required")
        contraintes = _constraints(schema, schemas)
        if contraintes:
            chunks.append(contraintes)
        lignes.append(", ".join(chunks))
    return ["Params:"] + lignes if lignes else []


def _body(op: dict, schemas: dict) -> list:
    """The request body in compact form: a header, one line per field."""
    contenu = (op.get("requestBody") or {}).get("content") or {}
    json_ = contenu.get("application/json")
    if json_ is None:
        return []
    texte = contenu.get("text/plain", {}).get("schema", {})
    schema = _target(json_["schema"], schemas)
    lignes = []
    if schema.get("properties"):
        ref = json_["schema"].get("$ref")
        titre = f" (`{_model_name(ref)}`)" if ref else ""
        header = "Plain text body accepted, or JSON" if texte else "Body"
        lignes.append(f"{header}{titre}:")
        lignes.extend(_fields(schema, schemas, 0))
    elif schema.get("description"):
        # An object described by hand, without pydantic: the raw text description says what
        # the body is, the JSON one its fields.
        if texte.get("description"):
            lignes.append(f"Body: {texte['description']}")
            lignes.append(f"In JSON: {schema['description']}")
        else:
            lignes.append(f"Body: {schema['description']}")
    return lignes


def markdown(spec: dict, openapi_path: str = "/v2/openapi.json") -> str:
    """The Markdown rendering of the complete condensed spec of the agents
    audience: operations grouped by domain in the order of an agent's life, each
    with its full description, parameters and request body in compact form.
    Deterministic (paths and methods sorted); nothing handwritten describing a
    route. The self-references are not in it: the container does not
    describe itself, the pointer lives in the welcome sheet; `openapi_path` is
    the schema pointer of the footer."""
    thin = filter_spec(spec, "agents")
    thin["paths"] = {p: ops for p, ops in thin["paths"].items()
                       if p not in AUTO_REFERENCES}
    schemas = thin["components"]["schemas"]
    by_domain = {}
    for chemin in sorted(thin["paths"]):
        ops = thin["paths"][chemin]
        for methode in METHODS:
            if methode in ops:
                by_domain.setdefault(_domain(chemin), []).append(
                    (chemin, methode, ops[methode]))
    lignes = ["Authentication: `X-Agora-Token` (machine token) and "
              "`X-Agora-Session` (session number or code) headers."]
    order = list(DOMAIN_ORDER) + sorted(set(by_domain) - set(DOMAIN_ORDER))
    for domain in order:
        ops = by_domain.get(domain)
        if not ops:
            continue
        lignes.append("")
        lignes.append(f"## {domain}")
        for chemin, methode, op in ops:
            lignes.append("")
            lignes.append(f"**{methode.upper()} {chemin}**")
            lignes.extend((op.get("description") or "").strip().splitlines())
            lignes.extend(_params(op, schemas))
            lignes.extend(_body(op, schemas))
    lignes.extend(["", "---", "", f"Machine schemas: `GET {openapi_path}`."])
    return "\n".join(lignes).rstrip("\n") + "\n"


# -- the `agora` commands ---------------
#
# The commands the welcome sheet lists: the everyday actions, in short form
# (arguments, required options, and kept ones: without them the action goes badly);
# the rest through `agora aide`. The grammar marks them (`principale`: rank and
# kept options) in `connector/grammaire.json`, read by `grammaire.py`. Writing, asking
# the human a question and naming oneself have their own block in the sheet, ready
# to copy: they are not among them.

def main_commands() -> str:
    """The main commands of the grammar (`grammaire.principales`), one line
    each, by rank: the short form (`grammaire.synopsis_court`) and summary; all
    options: `agora aide <command>`."""
    return "\n".join(f"  {gram.synopsis_court(c, c.principale.garder)} — {c.resume}"
                      for c in gram.primary_ones()) + "\n"


async def audience_gate(request: Request,
                         audience: str = Query(
                             "agents", description="Spec audience; "
                             "interface and operateur require the "
                             "operator gate.")) -> str:
    """The guard of the `?audience=` parameter of openapi.json: an unknown
    audience is refused with the list of valid ones; interface and operator only
    go through the repository's operator door (`require_operator`: interface
    cookie with its header, or token of an operator machine); agents, clients and
    machines are served without a token."""
    if audience not in AUDIENCES:
        validated = ", ".join(AUDIENCES)
        raise champ_invalide(
            why=f"audience: {audience!r} is not a valid audience; "
                f"valid: {validated}.",
            what_to_do=f"Retry with ?audience= among: {validated} "
                       "(interface and operateur require the operator gate).",
            fields=field("audience", f"unknown audience ({audience})"))
    if audience in GATED:
        await require_operator(await require_machine(request))
    return audience


@router.get("/api/v3/openapi.json", tags=["agents"])
@router.get("/v2/openapi.json", tags=["agents"])
async def filtered_openapi(request: Request, audience: str = Depends(audience_gate)):
    """The OpenAPI spec of an audience (`?audience=`, agents by default): the
    operations carrying its tag, schemas pruned to those they reference.
    `clients`: the session routes called by the machine's client (declaration,
    sheet, session end). `interface` and `operateur` require the operator
    door."""
    return JSONResponse(content=filter_spec(request.app.openapi(), audience))


@router.get("/api/v3/capabilities.md", tags=["agents"])
@router.get("/v2/capabilities.md", tags=["agents"])
async def capabilities(request: Request):
    """The condensed specification of the agents audience (without a token):
    each operation, its full description, parameters and request body, generated
    from the code. The welcome sheet embeds it as is."""
    prefix = "/api/v3" if request.url.path.startswith("/api/v3/") else "/v2"
    return Response(content=markdown(request.app.openapi(), prefix + "/openapi.json"),
                    media_type=MARKDOWN)
