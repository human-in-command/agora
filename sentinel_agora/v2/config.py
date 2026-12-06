"""Agora v2 configuration: one dataclass per section, a YAML file,
`AGORA_CONFIG`.

Deliberate choices:
- no file, no service: a missing configuration file makes startup refuse
  (falling back to defaults could create a database in the wrong place);
- an unknown section or key is reported in the log, not silently ignored.

Each feature adds its sections (`enroll`, `sessions`, `pulse`, `freshness`,
`conduct`…) here, with their default value and its justification.
"""

import logging
import os
from dataclasses import dataclass, field, fields
from pathlib import Path
from typing import Optional

import yaml

from .domain import conduct, freshness, tools
from .domain import pulse as pulse_rules

logger = logging.getLogger("agora.v2.config")

SERVICE_DIR = Path(__file__).resolve().parent.parent.parent
DEFAULT_PATH = SERVICE_DIR / "agora.yaml"


@dataclass
class ApiConfig:
    # 127.0.0.1 while v2 is a test instance (§5.2): opening the LAN requires a
    # firewall rule, hence a decision.
    host: str = "127.0.0.1"
    port: int = 7821


@dataclass
class DatabaseConfig:
    # Relative to the configuration file's directory.
    path: str = "agora-v2.db"


@dataclass
class PaginationConfig:
    """§2.1: no list is silently truncated."""
    default_limit: int = 50
    max_limit: int = 200


@dataclass
class EnrollConfig:
    """Enrollment by short code (§2.3 and §4)."""
    # A code is valid 10 min (§4). Long enough to tell it to the user, too short for a
    # forgotten code to remain an open door.
    code_ttl_s: int = 600
    # Polling interval announced to the client (RFC 8628: 5 s by default).
    interval_s: int = 5
    # More than `max_pending` codes pending on the instance -> 429
    # `trop_de_demandes`: a request loop does not fill the user's list.
    max_pending: int = 5
    # And at most `max_pending_par_ip` per IP (the real IP): a lone stranger no longer
    # blocks everyone's enrollment.
    max_pending_par_ip: int = 2
    # The call limit per real IP of the enrollment routes WITHOUT token
    # (`POST /v2/enroll/installation/verifier`, `POST /v2/enroll/token`):
    # `sans_jeton_max_par_ip` calls allowed over `sans_jeton_fenetre_s` seconds, then
    # 429 `trop_de_demandes` with `Retry-After` (`limites.py`). A legitimate
    # installation makes a few verification calls and polls at most once every 5 s per
    # code (`interval_s`), two live codes per IP: 60 per minute is generous.
    sans_jeton_max_par_ip: int = 60
    sans_jeton_fenetre_s: int = 60


@dataclass
class FreshnessConfig:
    """Decaying freshness of threads (§3.2). Tiers proposed by the vision, to
    be adjusted with use: here, not hardcoded. The tier is computed on read: a
    change takes effect without migration."""
    # Fresh before 24 h; warm from 1 to 3 days (reminder on writing).
    tiede_after_h: float = 24
    # Cold from 3 to 10 days: the thread is closed automatically, everyone notified.
    froid_after_h: float = 72
    # Archive beyond 10 days: read-only.
    archive_after_h: float = 240
    # Periodic sweeper (`sweeper.py`): applies the effects to threads nobody consults.
    # 0 disables it (access to a thread always applies them).
    sweep_interval_s: float = 600


@dataclass
class PurgeConfig:
    """What the sweeper removes from the refusal and sign-in tables
    (`auth_refusals`, `ui_logins`, `ui_login_limits`: one row per IP, endless
    growth otherwise). Beyond `garde_j` days, then beyond `plafond` rows per
    table (oldest first); never an active attempt lock
    (`ui_login_limits.jusqu_a` in the future), nor a "new IP" alert not seen
    yet, and the ceiling stays above the window of the "Sign-ins" screen (500
    rows at most, validated on load)."""
    garde_j: float = 90
    plafond: int = 10000


@dataclass
class ConductConfig:
    """Conduct reminders (§3.4). Agora is a channel, not a diary: thresholds to
    be set with use, hence here, not hardcoded."""
    # `journal` reminder when the last `journal_threshold` agent messages of the thread
    # are from the same author, without a reply between them (message being written
    # included).
    journal_threshold: int = 3
    # Refusal (422 `journal_refuse`) from this run length. 0: no refusal (decision:
    # flag first, maybe refuse later).
    journal_refuse_at: int = 0
    # Tooled brevity (raised from 1,200 to 1,800 to give structured bulleted Markdown
    # answers room without `--resume`).
    long_over: int = 1800
    # Burst (§3.4): `rafale` reminder if the same author already wrote in this thread
    # less than this many seconds ago. 0 disables it.
    burst_window_s: int = 300


@dataclass
class MessagesConfig:
    """The ceiling of a message content: a single figure, read by every door
    that accepts human or agent text: a session's message
    (`POST /v2/threads/{id}/messages`), the web interface's
    (`POST /v2/ui/message`, document remark included), the text answer to a
    question, the content of a preset and the brief of a spawn. In characters
    (code points), after trimming on the service side.

    32,000 fits within the budget of the Claude wake-up argument (promptMax,
    100 KiB of bytes in the Go connector): accented French text counts 2 bytes
    per character there, so 64,000 bytes ≈ 62.5 KiB. Anything longer is
    deposited separately as a document
    (`POST /v2/threads/{id}/documents`)."""
    content_max: int = 32000


@dataclass
class AttachmentsConfig:
    """Thread attachments. `dossier`: where the bytes live, one file per
    attachment named by its id; empty: `pieces/` next to the database (backed up
    with it). A relative path starts from the configuration file.
    `taille_max`: the ceiling of an attachment, in bytes (100 MB; 100 MB at
    most, the table's CHECK). `regroupement_s`: files an author drops into the
    same review deck less than this many seconds apart share a single thread
    line (0: one line per file)."""
    dossier: str = ""
    taille_max: int = 100 * 1024 * 1024
    regroupement_s: int = 300


@dataclass
class PreviewsConfig:
    """Attachment previews: thumbnails of images and PDF pages, page count,
    archive listing. Rendering runs in a subprocess, one at a time, bounded by
    `delai_s` (wall and CPU time) and `memoire_mo` (`RLIMIT_AS`: virtual address
    space, not real memory: the service sets `MALLOC_ARENA_MAX=2` for rendering,
    without which glibc reserves ~64 MB per thread and ffmpeg exceeds 1 GiB of
    address space for 152 MB real). Measured values: `pdftoppm` 35 to 49 MB
    (109-page PDF, 600 dpi scan, mask, JPEG 2000, up to 3.6 s), Pillow 118 to
    181 MB for a 16 Mpx PNG, 47 MB for a 100 Mpx JPEG (scaled decoding); ffmpeg
    1080x1920 video: 152 MB real, 489 MB of address space (with arena limits).
    `pixels_max`: beyond it a PNG, GIF or WebP gets no thumbnail (25 Mpx needed
    320 to 350 MB); `pixels_max_jpeg` likewise for JPEG. `zip_index_max`: bytes
    of an archive index read at most; `zip_entrees_listees`: entries returned at
    most. `pdf_pages_max`: PDF pages that get rendered."""
    delai_s: int = 15
    # 489 MB of address space measured at worst (1080x1920 video, bounded arenas): 640
    # keeps a margin without loosening the belt on a runaway.
    memoire_mo: int = 640
    pixels_max: int = 16_000_000
    pixels_max_jpeg: int = 100_000_000
    zip_index_max: int = 2 * 1024 * 1024
    zip_entrees_listees: int = 500
    pdf_pages_max: int = 500


@dataclass
class LongPollConfig:
    """The connector stream (`POST /v2/poste/attendre`): one long poll for all
    the sessions of its machine."""
    # 55 s (§2.4): under the 60 s of common HTTP proxies.
    max_timeout: int = 55
    # Database re-read during the wait. The wait re-reads the database by cursor on
    # each round (no event to miss); 0.5 s latency at worst, for one indexed query per
    # waiting session.
    poll_interval: float = 0.5


@dataclass
class PulseConfig:
    """A session's pulse (§1.5). A single source for the window: the derivation
    (`domain/pulse.py`) reads it here, everywhere."""
    # A session is `a_l_ecoute` if its delivery process (connector stream, ZCode watch)
    # beat less than `window_s` ago (or if a long poll is in progress). The delivery
    # process beats every 20 s: 45 s tolerates one lost beat. A pulse less than
    # `window_s` old also counts as `poussee` wake-up for a session its machine's
    # connector does not declare (`domain/pulse.reveil`).
    window_s: float = 45


@dataclass
class SessionsConfig:
    """Session life cycle (§2.4)."""
    # The sweeper ends (`expiree`) a session without any call for this long (pulse,
    # long poll and polling are calls: `last_seen_at`). 720 h (30 days), a safety net;
    # see agora.yaml.
    expire_after_h: float = 720
    # Setting per agent type: a tool without a session-end event (ZCode) leaves its
    # session open for ever in the pulse. `type -> {inactive_after_min,
    # expire_after_h}`, validated and normalized on load
    # (`_validate_sessions_by_type`). An absent type keeps the global delay and is
    # never `inactive`.
    by_type: dict = field(default_factory=dict)
    # A session spawned by Agora that stayed without any open thread and not working
    # for this delay (minutes) is terminated (`domain/end_without_thread.py`). 0 disables the
    # rule.
    fin_sans_fil_min: float = 30
    # A session waiting for a permission longer than this delay (minutes) is worth a
    # "For You" card to its owner (`domain/permission_wait.py`). 0 disables the
    # rule.
    permission_attente_min: float = 10

    def inactive_after_min(self, agent_type: str) -> Optional[float]:
        """The inactivity threshold of this type (minutes), None if it has
        none."""
        v = self.by_type.get(agent_type)
        return v["inactive_after_min"] if v else None


# Allowed agent types. The wake-up comes from the delivery client (the adapter's
# `livrer()`), not from configuration: this table no longer carries a wake mode;
# it is deduced from what delivers the session (`domain/pulse.reveil`). It only
# states the allowed types and can DISABLE one: `false` refuses declarations of
# that type (422 `type_coupe`), an absent type is unknown (422 `type_inconnu`). The
# file section entirely replaces this list. `admis_par_defaut` of each tool's sheet
# (`domain/tools`).
DEFAULT_AGENT_TYPES = {t: True for t in tools.with_("admis_par_defaut")}


def _read_agent_types(values) -> tuple[Optional[dict], Optional[str]]:
    """The `agent_types` section -> `{type: allowed}` (`True` allowed, `False`
    disabled), or the reason of refusal."""
    if not isinstance(values, dict) or not values:
        return None, "expected a non-empty `type: true|false` mapping"
    out = {}
    for t, v in values.items():
        if not isinstance(t, str) or not t.strip():
            return None, f"invalid agent type: {t!r}"
        if not isinstance(v, bool):
            return None, (f"{t}: {v!r} is neither true nor false (wake mode is not "
                          "configured: it is inferred from what delivers the session)")
        out[t] = v
    return out, None


def _validate_sessions_by_type(by_type, agent_types: dict) -> Optional[str]:
    """Validates `sessions.by_type` and normalizes it into numbers (the YAML
    table is otherwise kept as is). Returns the reason, or None."""
    if not isinstance(by_type, dict):
        return "expected a `type: {inactive_after_min, expire_after_h}` mapping"
    for t, v in by_type.items():
        if not isinstance(v, dict):
            return f"{t}: expected a {{inactive_after_min, expire_after_h}} mapping"
        unknown = set(v) - {"inactive_after_min", "expire_after_h"}
        if unknown:
            return f"{t}: unknown key(s): {', '.join(sorted(unknown))}"
        missing = {"inactive_after_min", "expire_after_h"} - set(v)
        if missing:
            return f"{t}: missing {', '.join(sorted(missing))}"
        if t not in agent_types:
            return (f"unknown type: {t!r} is not in agent_types "
                    f"({', '.join(sorted(agent_types))})")
        try:
            inact, expire = float(v["inactive_after_min"]), float(v["expire_after_h"])
        except (TypeError, ValueError):
            return (f"{t}: inactive_after_min (minutes) and expire_after_h (hours) "
                    "must be numbers")
        if inact <= 0 or expire <= 0:
            return f"{t}: requires inactive_after_min > 0 and expire_after_h > 0"
        if inact >= expire * 60:
            return (f"{t}: requires inactive_after_min (minutes) < expire_after_h * 60 "
                    f"(received: {inact:g} min for {expire:g} h)")
        by_type[t] = {"inactive_after_min": inact, "expire_after_h": expire}
    return None


@dataclass
class InterfaceConfig:
    """The user's access to the web interface: local network or HTTPS exposure
    behind a reverse proxy, a code of at least 8 characters, a session
    cookie."""
    # Salt + hash of the code (never the code). Empty: `interface-code.json` next to
    # the database. Relative to the configuration file's directory.
    code_file: str = ""
    # Duration of an interface session (cookie). 12 h: a day of consultation on the
    # phone, not an open door for the week.
    session_ttl_h: float = 12
    # A session opened from a public IP (Internet, through a reverse proxy) lasts 4 h.
    session_ttl_public_h: float = 4
    # Consecutive failures PER IP before the lock, duration of the first lock; each
    # following lock doubles, up to lockout_max_s.
    max_failures: int = 5
    lockout_s: int = 300
    lockout_max_s: int = 3600
    # The safety net of the instance and of each identifier (same durations): set very
    # high, it stops a volley spread over many IPs without letting a single IP lock the
    # user out. 1000: at 200, forty failed IPs were enough to lock public access (an
    # audit proved it); the real ceiling against brute force remains scrypt (~50 ms
    # per attempt), the net protects the database and CPU, not the code.
    filet_max_failures: int = 1000
    # The net forgets after `filet_fenetre_s` without failure, and never applies to a
    # LAN IP (the per-IP counter does).
    filet_fenetre_s: int = 3600
    # `Secure` cookie over HTTP only (the LAN, e.g. http://localhost:7820: a Secure
    # cookie would never be sent back there). Over HTTPS the cookie is always
    # `__Host-`, Secure (`interface.cookie_pour`).
    cookie_secure: bool = False
    # The passkey domain (WebAuthn RP ID). A passkey is tied to this name: it is only
    # offered on https://<passkey_rp_id> (not on the LAN over HTTP), and changing this
    # name makes those already set unusable (the code remains). Empty: no passkeys.
    passkey_rp_id: str = ""
    # The public HTTPS address of code gateway links (link, doc for agents, guest
    # help), whatever address the code is created from (the LAN over HTTP included).
    # Empty: the request's address.
    url_publique: str = ""
    # "Who is late" (open requests): a recipient who has not finished is late once
    # their estimate is exceeded (in progress, with `eta_minutes`), or, without an
    # estimate, `late_after_min` minutes after the request. 30 min: beyond a short
    # task, without shouting at the first turn.
    late_after_min: int = 30
    # Default language of the web interface and of the agents' welcome sheet ("fr" or
    # "en"). Default "fr" to preserve existing instances; `agora.example.yaml` sets
    # "en" for new ones.
    lang: str = "fr"
    # Scene colour per repository: an explicit `repo -> palette slot` table, never a
    # ranking or hashing: the user changes the assignment in one line. A slot without a
    # tint on the front end (the palette only has four) and an absent repository both
    # render slate grey; the table replaces the previous one entirely.
    agent_colors: dict = field(default_factory=dict)


@dataclass
class OverviewConfig:
    """Overview of the web interface: the thresholds the response
    `/v2/ui/overview?window_h=` exposes in `window.thresholds`, so that the
    front end encodes the same states as the server. Changing a value takes
    effect on restart, without database."""
    # A thread is "active" as long as its last message is less than thread_active_min
    # old; "paused" up to thread_idle_min; "off" beyond (the state diamond of the
    # Threads list and of the scene). Measured then settled values: 10 and 60 min.
    thread_active_min: float = 10
    thread_idle_min: float = 60
    # An open session without a sign of life (pulse, call, declaration) for more than
    # silent_dead_min leaves the overview: it is no longer "silent", it is gone. Count
    # `counts.silent` and presence in the Sessions list; the pulse (`pulse.window_s`)
    # remains the only source of the "listening" state.
    silent_dead_min: float = 30


@dataclass
class CapabilitiesConfig:
    # The versioned capability vocabulary (the key keeps its name "catalogue"). Empty:
    # `sentinel_agora/v2/capacites.yaml` of the repository; a relative path starts from
    # the configuration file. Read at startup: invalid, the service refuses to start.
    catalogue: str = ""


@dataclass
class ActionsConfig:
    # Safeguards of the `actions` queue, approved by the user. General switch, off as
    # long as spawning is not delivered. The depth bound (`profondeur_max`, 1 by
    # default) has been removed: the cascade of spawns is free, recorded by column
    # `profondeur`; a `profondeur_max` key still written in an agora.yaml is ignored
    # (unknown key, warning on load).
    actif: bool = False
    # A host service is alive if its last wait for actions (25 s long poll) is less than
    # poste_vivant_s old; otherwise its capabilities (spawn, terminate) are no longer
    # offered.
    poste_vivant_s: int = 90
    # Agora's default model, per tool (`tool: identifier` in the tool's dialect).
    # Preselected on the "Spawn" door and applied to any spawn without a model; absent
    # from the target host's catalogue, it is not imposed (the tool serves its own).
    modeles_par_defaut: dict = field(default_factory=dict)
    # Agora's default effort level, per tool (`tool: level`), applied to any spawn
    # without `--effort` (and to a successor whose predecessor had none). A level the
    # tool refuses makes the spawn fail; an absent tool keeps its own default.
    efforts_par_defaut: dict = field(default_factory=dict)
    # Same, per model (`tool: {model: level}`): wins over the per-tool default for
    # a spawn of that model; a model without an entry falls back to the per-tool
    # level, then to the tool's own default. A level the model does not serve is
    # refused at startup.
    efforts_par_modele: dict = field(default_factory=dict)
    # Answer from Agora ("For You", Allow / Deny) a permission a session is waiting for
    # (`docs/conception-permissions.md`, second part). Off by default: the connector's
    # declaration is refused (403 `reponse_permission_coupee`, the hook gives up
    # without a decision, the terminal dialog remains), and so is the answer route.
    reponse_permission: bool = False


@dataclass
class InvitationsConfig:
    # An invitation to an agent without an open session waits at most attente_h hours
    # (7 days) for its first session, then expires. One join request per session and
    # per thread within demande_intervalle_min minutes.
    attente_h: float = 168
    demande_intervalle_min: float = 60


@dataclass
class HandoffConfig:
    # Handing off a session. The session has delai_passation_min minutes to deposit its
    # handoff note; the spawned successor delai_releve_min to declare itself. Beyond:
    # abandoned, the previous one stays and the human reads it in "For You".
    delai_passation_min: float = 15
    delai_releve_min: float = 15


@dataclass
class PeopleConfig:
    # Validity of an invitation into an organization (7 days); the code serves once.
    invitation_ttl_h: float = 168


@dataclass
class MachineConfig:
    # The Go host client. The folder of binaries published by `tools/agora-publier`
    # (outside the repository): `<publies>/manifeste.json` (the current version) and
    # `<publies>/<version>/` (its binaries and manifest). A relative path starts from
    # the configuration file.
    publies: str = "~/.local/share/agora/poste"
    # Ed25519 public key (32 raw bytes, base64) announced to hosts at enrollment and by
    # `/v2/poste/configuration` (trust on first use). Empty: read from `cle_publique`
    # of the current manifest if it carries it.
    cle_publique: str = ""
    # The installation code ("Install this machine" button): its duration (10 min), and
    # the number of codes alive at once (a loop of clicks does not leave doors open).
    installation_ttl_s: int = 600
    installation_max_vivants: int = 5
    # Rotation of the machine token. The connector asks; the server only renews a token
    # issued at least `rotation_jeton_j` days ago (7 by default), and leaves the old
    # one valid `rotation_recouvrement_s` seconds (10 min: the time for the new one to
    # be written on the host).
    rotation_jeton_j: float = 7
    rotation_recouvrement_s: int = 600


@dataclass
class NamingConfig:
    # Optional repository aliases (`old_name: new_name`).
    repo_aliases: dict = field(default_factory=dict)


@dataclass
class TestingConfig:
    # The only door to the fake clock (see clock.py). Never in service.
    fake_clock: bool = False


@dataclass
class Config:
    api: ApiConfig = field(default_factory=ApiConfig)
    database: DatabaseConfig = field(default_factory=DatabaseConfig)
    pagination: PaginationConfig = field(default_factory=PaginationConfig)
    enroll: EnrollConfig = field(default_factory=EnrollConfig)
    freshness: FreshnessConfig = field(default_factory=FreshnessConfig)
    purge: PurgeConfig = field(default_factory=PurgeConfig)
    conduct: ConductConfig = field(default_factory=ConductConfig)
    messages: MessagesConfig = field(default_factory=MessagesConfig)
    pieces: AttachmentsConfig = field(default_factory=AttachmentsConfig)
    apercus: PreviewsConfig = field(default_factory=PreviewsConfig)
    long_poll: LongPollConfig = field(default_factory=LongPollConfig)
    pulse: PulseConfig = field(default_factory=PulseConfig)
    sessions: SessionsConfig = field(default_factory=SessionsConfig)
    overview: OverviewConfig = field(default_factory=OverviewConfig)
    # agent type -> allowed (no more wake mode, `False` disables the type); a table,
    # not a dataclass.
    agent_types: dict = field(default_factory=lambda: dict(DEFAULT_AGENT_TYPES))
    testing: TestingConfig = field(default_factory=TestingConfig)
    capacites: CapabilitiesConfig = field(default_factory=CapabilitiesConfig)
    actions: ActionsConfig = field(default_factory=ActionsConfig)
    invitations: InvitationsConfig = field(default_factory=InvitationsConfig)
    relais: HandoffConfig = field(default_factory=HandoffConfig)
    personnes: PeopleConfig = field(default_factory=PeopleConfig)
    interface: InterfaceConfig = field(default_factory=InterfaceConfig)
    poste: MachineConfig = field(default_factory=MachineConfig)
    naming: NamingConfig = field(default_factory=NamingConfig)
    source: Optional[str] = None


class ConfigError(RuntimeError):
    pass


# (key, minimum, maximum) of the `apercus` section: integers.
_PREVIEW_BOUNDS = (("delai_s", 1, 300), ("memoire_mo", 64, 2048),
                   ("pixels_max", 1_000_000, 200_000_000),
                   ("pixels_max_jpeg", 1_000_000, 1_000_000_000),
                   ("zip_index_max", 1024, 64 * 1024 * 1024),
                   ("zip_entrees_listees", 1, 100_000), ("pdf_pages_max", 1, 100_000))


def validate_previews(ap: PreviewsConfig) -> Optional[str]:
    """The problem of the `apercus` section, or None."""
    for key_value, bas, high_value in _PREVIEW_BOUNDS:
        v = getattr(ap, key_value)
        if isinstance(v, bool) or not isinstance(v, int) or not bas <= v <= high_value:
            return f"{key_value} must be an integer between {bas} and {high_value}"
    return None


def load_config(config_path: Optional[str] = None) -> Config:
    """Loads the configuration: `config_path`, otherwise `AGORA_CONFIG`,
    otherwise `agora-v2.yaml` next to the service."""
    path = Path(config_path or os.environ.get("AGORA_CONFIG") or DEFAULT_PATH)
    if not path.exists():
        raise ConfigError(f"configuration file not found: {path}")
    with open(path) as f:
        data = yaml.safe_load(f) or {}
    if not isinstance(data, dict):
        raise ConfigError(f"{path}: root must be a mapping")

    config = Config(source=str(path))
    sections = {f.name for f in fields(Config) if f.name != "source"}
    for name, values in data.items():
        if name not in sections:
            logger.warning("%s: unknown section ignored: %s", path, name)
            continue
        target = getattr(config, name)
        if isinstance(target, dict):  # mapping section (agent_types): replaced wholesale
            table, problem = _read_agent_types(values)
            if problem:
                raise ConfigError(f"{path}: {name}: {problem}")
            setattr(config, name, table)
            continue
        for k, v in (values or {}).items():
            if hasattr(target, k):
                setattr(target, k, v)
            else:
                logger.warning("%s: unknown key ignored: %s.%s", path, name, k)

    db_path = Path(os.path.expanduser(config.database.path))
    if not db_path.is_absolute():
        db_path = path.parent / db_path
    config.database.path = str(db_path)

    p = config.pagination
    if not (1 <= p.default_limit <= p.max_limit):
        raise ConfigError("pagination: requires 1 <= default_limit <= max_limit")
    e = config.enroll
    if not (e.code_ttl_s > 0 and e.interval_s >= 1
            and e.max_pending >= 1 and e.max_pending_par_ip >= 1):
        raise ConfigError("enroll: requires code_ttl_s > 0, interval_s >= 1, max_pending >= 1 "
                          "and max_pending_par_ip >= 1")
    if not (e.sans_jeton_max_par_ip >= 1 and e.sans_jeton_fenetre_s >= 1):
        raise ConfigError("enroll: requires sans_jeton_max_par_ip >= 1 and "
                          "sans_jeton_fenetre_s >= 1 (per-IP rate limit on unauthenticated routes)")
    problem = freshness.validate(config.freshness)
    if problem:
        raise ConfigError(f"freshness: {problem}")
    if not isinstance(config.freshness.sweep_interval_s, (int, float)) \
            or config.freshness.sweep_interval_s < 0:
        raise ConfigError("freshness: requires sweep_interval_s >= 0 (0 disables the sweeper)")
    pg = config.purge
    if not (isinstance(pg.garde_j, (int, float)) and not isinstance(pg.garde_j, bool)
            and pg.garde_j > 0 and isinstance(pg.plafond, int)
            and not isinstance(pg.plafond, bool) and pg.plafond >= 1000):
        raise ConfigError("purge: requires garde_j > 0 (days) and integer plafond >= 1000 "
                          "(above the 500-row window of the Connections view)")
    problem = conduct.validate(config.conduct)
    if problem:
        raise ConfigError(f"conduct: {problem}")
    msg = config.messages
    if isinstance(msg.content_max, bool) or not isinstance(msg.content_max, int) \
            or msg.content_max < 1:
        raise ConfigError("messages: requires integer content_max >= 1 (characters)")
    pj = config.pieces
    if isinstance(pj.taille_max, bool) or not isinstance(pj.taille_max, int) \
            or not 1 <= pj.taille_max <= 100 * 1024 * 1024 or not isinstance(pj.dossier, str):
        raise ConfigError("pieces: requires integer taille_max between 1 and 104857600 (bytes) "
                          "and string dossier (empty: pieces/ next to the database)")
    if isinstance(pj.regroupement_s, bool) or not isinstance(pj.regroupement_s, int) \
            or pj.regroupement_s < 0:
        raise ConfigError("pieces: requires integer regroupement_s >= 0 (seconds; 0: one "
                          "thread line per file uploaded to a document)")
    dossier = Path(os.path.expanduser(pj.dossier)) if pj.dossier else db_path.parent / "pieces"
    pj.dossier = str(dossier if dossier.is_absolute() else path.parent / dossier)
    problem = validate_previews(config.apercus)
    if problem:
        raise ConfigError(f"apercus: {problem}")
    lp = config.long_poll
    if not (lp.max_timeout >= 1 and 0 < lp.poll_interval <= 5):
        raise ConfigError("long_poll: requires max_timeout >= 1 and 0 < poll_interval <= 5")
    problem = pulse_rules.validate(config.pulse.window_s, config.sessions.expire_after_h)
    if problem:
        raise ConfigError(f"pulse, sessions: {problem}")
    if not config.sessions.fin_sans_fil_min >= 0:
        raise ConfigError("sessions.fin_sans_fil_min: expected a number of minutes >= 0 "
                          "(0 disables closing spawned sessions with no open thread)")
    if not config.sessions.permission_attente_min >= 0:
        raise ConfigError("sessions.permission_attente_min: expected a number of minutes >= 0 "
                          "(0 disables the waiting-permission card)")
    problem = _validate_sessions_by_type(config.sessions.by_type, config.agent_types)
    if problem:
        raise ConfigError(f"sessions.by_type: {problem}")
    ov = config.overview
    if not (ov.thread_active_min > 0 and ov.thread_idle_min > ov.thread_active_min
            and ov.silent_dead_min > 0):
        raise ConfigError("overview: requires thread_active_min > 0, "
                          "thread_idle_min > thread_active_min and silent_dead_min > 0")
    ui = config.interface
    if ui.lang not in ("fr", "en"):
        raise ConfigError(f"interface.lang: expected 'fr' or 'en' (received: {ui.lang!r})")
    if not (ui.session_ttl_h > 0 and 0 < ui.session_ttl_public_h <= ui.session_ttl_h
            and 1 <= ui.max_failures <= ui.filet_max_failures
            and 1 <= ui.lockout_s <= ui.lockout_max_s and ui.late_after_min >= 1
            and ui.filet_fenetre_s >= ui.lockout_max_s):
        raise ConfigError("interface: requires session_ttl_h > 0, 0 < session_ttl_public_h "
                          "<= session_ttl_h, 1 <= max_failures <= filet_max_failures, "
                          "1 <= lockout_s <= lockout_max_s, late_after_min >= 1 and "
                          "filet_fenetre_s >= lockout_max_s")
    if not 0 < float(config.personnes.invitation_ttl_h) <= 24 * 90:
        raise ConfigError("personnes: requires 0 < invitation_ttl_h <= 2160 (90 days)")
    act = config.actions
    if not isinstance(act.actif, bool) \
            or not isinstance(act.poste_vivant_s, int) or act.poste_vivant_s < 30:
        raise ConfigError("actions: requires boolean actif "
                          "and integer poste_vivant_s >= 30")
    if not isinstance(act.reponse_permission, bool):
        raise ConfigError("actions.reponse_permission: expected a boolean (true or false)")
    problem = validate_default_models(act.modeles_par_defaut)
    if problem:
        raise ConfigError(f"actions.modeles_par_defaut: {problem}")
    problem = validate_default_efforts(act.efforts_par_defaut)
    if problem:
        raise ConfigError(f"actions.efforts_par_defaut: {problem}")
    problem = validate_model_efforts(act.efforts_par_modele)
    if problem:
        raise ConfigError(f"actions.efforts_par_modele: {problem}")
    inv = config.invitations
    if any(isinstance(v, bool) or not isinstance(v, (int, float)) or v <= 0
           for v in (inv.attente_h, inv.demande_intervalle_min)):
        raise ConfigError("invitations: requires attente_h > 0 and demande_intervalle_min > 0")
    rl = config.relais
    if any(isinstance(v, bool) or not isinstance(v, (int, float)) or not 1 <= v <= 24 * 60
           for v in (rl.delai_passation_min, rl.delai_releve_min)):
        raise ConfigError("relais: requires delai_passation_min and delai_releve_min between 1 and "
                          "1440 (minutes)")
    if config.capacites.catalogue:
        cat = Path(os.path.expanduser(config.capacites.catalogue))
        config.capacites.catalogue = str(cat if cat.is_absolute() else path.parent / cat)
    po = config.poste
    if any(isinstance(v, bool) or not isinstance(v, int) or v < 1
           for v in (po.installation_ttl_s, po.installation_max_vivants)) \
            or not isinstance(po.publies, str) or not po.publies:
        raise ConfigError("poste: requires non-empty publies, and integer installation_ttl_s and "
                          "installation_max_vivants >= 1")
    if isinstance(po.rotation_jeton_j, bool) or not isinstance(po.rotation_jeton_j, (int, float)) \
            or po.rotation_jeton_j < 0.01 \
            or isinstance(po.rotation_recouvrement_s, bool) \
            or not isinstance(po.rotation_recouvrement_s, int) or po.rotation_recouvrement_s < 1:
        raise ConfigError("poste: requires rotation_jeton_j >= 0.01 (days) and "
                          "integer rotation_recouvrement_s >= 1")
    pub = Path(os.path.expanduser(po.publies))
    po.publies = str(pub if pub.is_absolute() else path.parent / pub)
    problem = _validate_agent_colors(config.interface.agent_colors)
    if problem:
        raise ConfigError(f"interface.agent_colors: {problem}")
    if not isinstance(config.naming.repo_aliases, dict):
        raise ConfigError("naming.repo_aliases: expected an `old: new` mapping")
    from .. import naming as _naming
    _naming.configure_aliases(config.naming.repo_aliases)
    return config


def validate_default_models(values) -> Optional[str]:
    """`actions.modeles_par_defaut`, a `tool: model` table: non-empty tool (40
    characters at most, like at spawn), model in the format of a tool
    identifier (`RE_MODELE`). Returns the reason, or None. Pure."""
    from .domain.metrics import RE_MODELE
    if not isinstance(values, dict):
        return "expected a `tool: model` mapping"
    for outil, modele in values.items():
        if not isinstance(outil, str) or not outil.strip() or len(outil) > 40:
            return f"invalid tool: {outil!r}"
        if not isinstance(modele, str) or not RE_MODELE.match(modele):
            return (f"{outil}: expected a tool model identifier (1 to 100 characters, "
                    f"no spaces; received: {modele!r})")
    return None


def validate_default_efforts(values) -> Optional[str]:
    """`actions.efforts_par_defaut`, a `tool: level` table: a level the tool
    accepts at spawn (`verifier_raisonnement`). Returns the reason, or None.
    Pure."""
    from .domain.launch import Refusal, check_reasoning
    if not isinstance(values, dict):
        return "expected a `tool: level` mapping"
    for outil, niveau in values.items():
        if not isinstance(outil, str) or not outil.strip() or len(outil) > 40:
            return f"invalid tool: {outil!r}"
        if not isinstance(niveau, str) or not niveau.strip():
            return f"{outil}: an effort level is expected (received: {niveau!r})"
        try:
            check_reasoning(outil, niveau)
        except Refusal as r:
            return f"{outil} : {r.why_text}"
    return None


def validate_model_efforts(values) -> Optional[str]:
    """`actions.efforts_par_modele`, a `tool: {model: level}` table: each level
    must be one the tool accepts AND the model serves. Returns the reason, or
    None. Pure."""
    from .domain.launch import Refusal, check_model_reasoning
    from .domain.metrics import RE_MODELE
    if not isinstance(values, dict):
        return "expected a `tool: {model: level}` mapping"
    for outil, models in values.items():
        if not isinstance(outil, str) or not outil.strip() or len(outil) > 40:
            return f"invalid tool: {outil!r}"
        if not isinstance(models, dict):
            return f"{outil}: expected a `model: level` mapping"
        for modele, niveau in models.items():
            if not isinstance(modele, str) or not RE_MODELE.match(modele):
                return f"{outil}: invalid model identifier: {modele!r}"
            if not isinstance(niveau, str) or not niveau.strip():
                return f"{outil} / {modele}: an effort level is expected (received: {niveau!r})"
            try:
                check_model_reasoning(outil, modele, niveau)
            except Refusal as r:
                return f"{outil} / {modele} : {r.why_text}"
    return None


def _validate_agent_colors(values) -> Optional[str]:
    """Validates `interface.agent_colors`: a `repo -> slot` table, non-empty
    repositories, integer slots >= 1 (the front-end palette has four; beyond
    it the repository falls back to slate grey, not an error). Returns the
    reason, or None."""
    if not isinstance(values, dict):
        return "expected a `repo: slot` mapping"
    for repo, slot in values.items():
        if not isinstance(repo, str) or not repo.strip():
            return f"invalid repository: {repo!r}"
        if isinstance(slot, bool) or not isinstance(slot, int) or slot < 1:
            return f"{repo}: palette slot must be an integer >= 1 (received: {slot!r})"
    return None
