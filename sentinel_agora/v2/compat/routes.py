"""The adapted routes: one rule per old route that a lot has moved to the new
contract.

A rule is declared once and used both ways. The old dialect goes through the
adapter (`request`, `query` towards the new route, `response` and
`refusal_context` back). The new route handlers use the same shapes to serve the
contract while the services behind them still speak the stored vocabulary:
`stored_request` turns a validated body into what a service reads, `contract`
turns what a service returns into the response of the new route. Both
translations disappear when the services speak the contract themselves.
"""

from __future__ import annotations

from types import SimpleNamespace
from typing import Any, Mapping, Optional

from .adapter import (Code, DIALECT_KEY, DIALECT_V2, NEW_PREFIX, OPAQUE, ListOf, MapOf, Obj, Registry,
                      Rewritten, RouteRule, Value, compile_template, obj, refusal_to_new)


class PathPrefix(Rewritten):
    """A URL the server builds: its path prefix follows the dialect."""

    def __init__(self, old: str, new: str):
        self.old, self.new = old, new

    def to_new(self, value):
        return value.replace(self.old, self.new, 1) if isinstance(value, str) else value

    def to_old(self, value):
        return value.replace(self.new, self.old, 1) if isinstance(value, str) else value


class OpenValue(Rewritten):
    """A field that holds either a value of a domain or free data (the name of a
    tool, the key of a choice): listed values are translated, the rest pass."""

    def __init__(self, domain: str):
        self.domain = domain

    def to_new(self, value):
        return Value(self.domain).to_new(value)

    def to_old(self, value):
        return Value(self.domain).to_old(value)


def _keys(*names: str) -> dict:
    """Keys that are part of the contract but keep their name."""
    return {name: (name, OPAQUE) for name in names}


def _obj(unchanged: str = "", **renamed) -> Obj:
    """`obj(...)` plus a space separated list of unchanged keys."""
    return Obj({**_keys(*unchanged.split()), **obj(**renamed).fields})


def _value(new: str, domain: str):
    return (new, Value(domain))


# -- shared shapes -------------------------------------------------------------

_STEP = Value("reconnect.step")
_PERMISSION_STATE = Value("permission.state")
_DECISION = Value("permission.decision")

_RECONNECT = _obj(
    "id machine url message", outil="tool", outil_nom="tool_name", carte="card",
    etape=("step", _STEP), fini="done", code_utilisateur="user_code", attend_code="awaiting_code",
    expire_le="expires_on")

# What the connector receives: the flow to run, or none.
_CONNECTOR_RECONNECT = obj(flux=("flow", _obj("id code", outil="tool", etape=("step", _STEP))))

_RECONNECT_REFUSAL = _obj(
    "id", resource=("resource", Value("reconnect.resource")), etape=("step", _STEP))

_PERMISSION_CARD = _obj(
    "id session_id handle agent_type session_code session_role machine description",
    type=_value("type", "permission.card_type"), source=_value("source", "permission.card_source"),
    depuis="since", expire_le="expires_on", outil="tool", commande="command",
    commande_coupee="command_truncated", entree="input", entree_coupee="input_truncated",
    entree_sha256="input_sha256", options=("options", ListOf(_DECISION)), consigne="instruction",
    demande_le="requested_on", vue="seen")

_PERMISSION_REFUSAL = _obj(
    "id resource decision", etat=("state", _PERMISSION_STATE))

_TOKEN = _obj(
    "token machine kind replaced token_file", cle_publication="publication_key")

_MANIFEST = _obj(
    "format version machines", publie_le="published_at", cle="key_id", cle_publique="public_key",
    cibles=("targets", MapOf(_obj(
        "sha256 signature", url=("url", PathPrefix("/v2/onboarding/", "/api/v3/onboarding/")),
        taille="size"))))

_CODE_REFUSAL = _obj("machine interval", defaut="default")


def _rule(method: str, old: str, new: str, **shapes) -> RouteRule:
    return RouteRule(method, "/v2" + old, "/api/v3" + new, **shapes)


RULES: tuple[RouteRule, ...] = (
    # -- enrollment and installation
    _rule("POST", "/enroll", "/enroll",
          request=_obj("machine kind", compte="account"),
          response=_obj("device_code user_code machine kind expires_in interval verification",
                        compte="account"),
          refusal_context=_obj("max_pending compte", max_pending_par_ip="max_pending_per_ip",
                               plafond="limit_reached")),
    _rule("POST", "/enroll/token", "/enroll/token",
          request=_obj("device_code"), response=_TOKEN, refusal_context=_obj("interval")),
    _rule("POST", "/ui/installations", "/ui/installations",
          request=_obj("machine"),
          response=_obj("code machine expires_in", expire_le="expires_on",
                        commandes=("commands", _obj("unix windows")))),
    _rule("POST", "/enroll/installation", "/enroll/installation",
          request=_obj("code machine"), response=_TOKEN, refusal_context=_CODE_REFUSAL),
    _rule("POST", "/enroll/installation/verifier", "/enroll/installation/verify",
          request=_obj("code machine"),
          response=_obj("machine", etat=_value("state", "installation.code_state"),
                        liee="linked"),
          refusal_context=_CODE_REFUSAL),
    _rule("GET", "/onboarding", "/onboarding"),
    _rule("GET", "/onboarding/agora/versions", "/onboarding/agora/versions", response=_MANIFEST),
    _rule("GET", "/onboarding/agora/{version}/{target}", "/onboarding/agora/{version}/{target}",
          refusal_context=_obj(cibles="targets")),
    _rule("GET", "/installer", "/installer"),
    # -- permissions
    _rule("PUT", "/poste/permissions", "/connector/permissions",
          request=_obj("session_id type options", demande_id="request_id", outil="tool",
                       entree="input", entree_coupee="input_truncated",
                       entree_sha256="input_sha256", depuis="since", expire_le="expires_on",
                       type=_value("type", "permission.type"),
                       options=("options", ListOf(_DECISION))),
          response=_obj("id", demande_id="request_id", creee="created",
                        etat=("state", _PERMISSION_STATE), expire_le="expires_on"),
          refusal_context=_obj("session_id")),
    _rule("GET", "/poste/permissions/{request_id}/reponse",
          "/connector/permissions/{request_id}/answer",
          query={"attendre": ("wait", OPAQUE)},
          response=_obj("decision", demande_id="request_id",
                        etat=("state", _PERMISSION_STATE), entree_sha256="input_sha256",
                        expire_le="expires_on", motif="reason",
                        decision=("decision", _DECISION)),
          refusal_context=_PERMISSION_REFUSAL),
    _rule("DELETE", "/poste/permissions/{request_id}", "/connector/permissions/{request_id}",
          query={"raison": ("reason", _PERMISSION_STATE)},
          response=_obj(demande_id="request_id", etat=("state", _PERMISSION_STATE)),
          refusal_context=_PERMISSION_REFUSAL),
    _rule("GET", "/ui/threads/{thread_id}/permissions", "/ui/threads/{thread_id}/permissions",
          response=_obj("thread_id", items=("items", ListOf(_PERMISSION_CARD)))),
    _rule("POST", "/ui/permissions/{action_id}/reponse", "/ui/permissions/{action_id}/answer",
          request=_obj(decision=("decision", _DECISION), motif="reason",
                       entree_sha256="input_sha256"),
          response=_obj("id", etat=("state", _PERMISSION_STATE),
                        decision=("decision", _DECISION)),
          refusal_context=_PERMISSION_REFUSAL),
    # -- reconnecting a signed out tool
    _rule("POST", "/ui/reconnexions", "/ui/reconnects",
          request=_obj(carte="card"), response=_RECONNECT, refusal_context=_RECONNECT_REFUSAL),
    _rule("GET", "/ui/reconnexions/{stream_id}", "/ui/reconnects/{stream_id}",
          response=_RECONNECT, refusal_context=_RECONNECT_REFUSAL),
    _rule("POST", "/ui/reconnexions/{stream_id}/code", "/ui/reconnects/{stream_id}/code",
          request=_obj("code"), response=_RECONNECT, refusal_context=_RECONNECT_REFUSAL),
    _rule("POST", "/ui/reconnexions/{stream_id}/annuler", "/ui/reconnects/{stream_id}/cancel",
          response=_RECONNECT, refusal_context=_RECONNECT_REFUSAL),
    _rule("GET", "/poste/reconnexion", "/connector/reconnect",
          query={"attendre": ("wait", OPAQUE), "connu": ("known", OPAQUE)},
          response=_CONNECTOR_RECONNECT, refusal_context=_RECONNECT_REFUSAL),
    _rule("POST", "/poste/reconnexion/{stream_id}", "/connector/reconnect/{stream_id}",
          request=_obj("url message", etape=("step", _STEP), code_utilisateur="user_code",
                       attend_code="awaiting_code"),
          response=_obj("id", etape=("step", _STEP)), refusal_context=_RECONNECT_REFUSAL),
    # -- delivery (the long poll serves messages and moves with them)
    _rule("POST", "/poste/sessions/{session_id}/livreur",
          "/connector/sessions/{session_id}/delivery",
          request=obj(livreur=_value("deliverer", "sessions.livreur")),
          response=_obj("session_id code agent_type push_paused",
                        livreur=_value("deliverer", "sessions.livreur"),
                        livreur_le="deliverer_at",
                        wake_mode=_value("wake_mode", "sessions.wake_mode")),
          refusal_context=_obj("session_id successor")),
    _rule("POST", "/poste/accuses", "/connector/acks",
          request=obj(accuses=("acks", ListOf(_obj("session_id", jusqua="up_to")))),
          response=obj(accuses=("acks", ListOf(_obj(
              "session_id", pris="taken", curseur="cursor", raison="cause",
              code=_value("code", "delivery.refusal")))))),
    _rule("POST", "/poste/sessions/{session_id}/attente",
          "/connector/sessions/{session_id}/pending",
          request=_obj("message_ids", depuis="since"), response=obj(ligne="line_id"),
          refusal_context=_obj("session_id successor")),
    _rule("POST", "/poste/sessions/{session_id}/attente/{line_id}/remise",
          "/connector/sessions/{session_id}/pending/{line_id}/delivered",
          response=obj(ligne="line_id", pose="set"), refusal_context=_obj("session_id")),
)

# -- sessions, capabilities, identities, activity: shared shapes -----------------
_RELIABILITY = Value("quotas.fiabilite")
_PRESENCE = Value("sessions.presence")
_LISTENING = Value("recipients.state")
_WAKE_MODE = Value("sessions.wake_mode")
_END_REASON = Value("sessions.end_reason")
_INVENTORY_STATE = Value("inventory.state")
_LEVEL = Value("capabilities.level")

_SESSION_IDENTITY = _obj("handle name machine agent_type repo session_id session_code session_role")

_WAKEUP = _obj("mode via precision", mode=("mode", _WAKE_MODE),
               source=("source", Value("sessions.wake_source")), oui="yes", raison="reason",
               fiabilite=("reliability", _RELIABILITY))

_METRICS = _obj(
    "age_s", contexte_utilise="context_used", contexte_max="context_max",
    contexte_max_fiabilite=("context_max_reliability", _RELIABILITY),
    contexte_max_note="context_max_note",
    contexte_max_source=("context_max_source", Value("sessions.context_source")),
    en_tour="in_turn", en_tour_mesure="in_turn_measured",
    etat=("state", Value("sessions.mesure_etat")), mesure_du="measured_for",
    mesure_le="measured_at", modele="model", nature=("nature", Value("sessions.nature")),
    perimee="stale", valeur_perimee="value_stale", pourcentage="percent", raison="reason",
    raisonnement="reasoning")

# What a connector says it can do, keyed by capability identifier.
_CAPABILITY_ENTRY = _obj("via precision modes", fiabilite=("reliability", _RELIABILITY))
# The effective answer for one capability.
_CAPABILITY_ANSWER = _obj(
    "via precision modes", etat=("state", Value("capabilities.answer")), raison="reason",
    niveau=("level", _LEVEL), fiabilite=("reliability", _RELIABILITY))
_CAPABILITIES = MapOf(_CAPABILITY_ANSWER)

_DECLARED_MODEL = _obj("id", libelle="label", defaut="default", fenetre="window")

_DECLARATION = _obj(
    "version plan permission", contrat="contract", declare_le="declared_at", outil="tool",
    presentes=("present", MapOf(_CAPABILITY_ENTRY)), absentes="missing", depots="repositories",
    depots_detail=("repository_details", ListOf(_obj(
        nom="name", chemin="path", a_approuver="to_approve",
        source=("source", Value("inventory.repository_source"))))),
    ecarts=("gaps", ListOf(_obj(consigne="instruction", lecture="reading",
                                quand=("when", Value("capabilities.gap_when"))))),
    etat=("state", _INVENTORY_STATE), modeles=("models", ListOf(_DECLARED_MODEL)),
    perimes=("stale", ListOf(_obj(
        genre=("kind", Value("capabilities.stale_kind")), chemin="path", depot="repository",
        lignes="lines", motifs="reasons"))),
    provider_libelle="provider_label", principale="main")

_TOKEN_COUNTS = dict(entree="input", sortie="output", cache_lu="cache_read",
                     cache_ecrit="cache_write", requetes="requests")
_TOKENS = _obj(le="at", **_TOKEN_COUNTS)

_QUOTA_WINDOW = dict(
    scope=("scope", OPAQUE), fenetre=("window", OpenValue("quotas.window")),
    utilisation="utilization", unite=("unit", Value("quotas.unit")),
    remise_le="resets_at", mesure_le="measured_at")

_TOOL_VIEW = _obj("version", outil="tool", contrat="contract", declare_le="declared_at")

# What a session's capabilities say: the machines screen and the session's own sheet.
_SESSION_CAPABILITIES = dict(
    attente="waiting", vocabulaire_version="vocabulary_version",
    agent_type=("agent_type", OpenValue("agents.agent_type")),
    wake_mode=("wake_mode", _WAKE_MODE), reveil=("wakeup", _WAKEUP),
    declaration=("declaration", _TOOL_VIEW),
    source=("source", Value("sessions.livreur")), capacites=("capabilities", _CAPABILITIES),
    mesures=("metrics", _METRICS))

_LAUNCHED = _obj("action_id session_id code role", fil=("thread", _obj("id", sujet="subject")),
                 depuis="since", declaree="declared", derniere_activite="last_activity")

_EFFORT = _obj(niveau="level", source=("source", Value("sessions.effort_source")))

_SESSION_SHEET = _obj(
    "session_id code handle", lancees=("launched", ListOf(_LAUNCHED)),
    consommation=("usage", _TOKENS),
    quota=("quota", _obj("provider", compte="tool_account",
                         fenetres=("windows", ListOf(_obj(**_QUOTA_WINDOW))))),
    effort=("effort", _EFFORT),
    **_SESSION_CAPABILITIES)

_PRESENCE_KEYS = dict(presence=("presence", _PRESENCE))

_HOST_SESSION = _obj(
    "session_id code handle role repo adapter color_slot color_hex name machine presence_note "
    "presence_at started_at push_paused_at last_seen_at shell",
    state=("state", _LISTENING), compte_id="tool_account_id",
    **_SESSION_CAPABILITIES, **_PRESENCE_KEYS)

_SYSTEM = _obj("os version arch wsl python shell", noyau="kernel", mesure_le="measured_at",
               source=("source", Value("sessions.context_source")))

_TOOL_ENTRY = _obj("version source_version", outil="tool", etat=("state", _INVENTORY_STATE),
                   installe="installed", famille="family", niveau="level",
                   deprecie="deprecated")

_INVENTORY = _obj(
    outils=("tools", ListOf(_TOOL_ENTRY)),
    racines=("roots", ListOf(_obj(chemin="path", etat=("state", _INVENTORY_STATE),
                                  confiance_nouveaux="trust_new"))),
    comptes=("tool_accounts", ListOf(_obj(
        fournisseur="provider", libelle="label", etat=("state", _INVENTORY_STATE),
        identifiant_stable="stable_identifier"))))

_HOST_REPOSITORY = _obj(
    "zdr_required",
    cle="key", chemin="path", nom="name", outils="tools", etat=("state", _INVENTORY_STATE),
    coche="checked", par_racine="under_root", declare="declared", ignore="ignored",
    manquant="missing")

_INSTALLATION = _obj(
    "id version", outil="tool", etat=("state", _INVENTORY_STATE), compte_id="tool_account_id",
    mesure_le="measured_at", capacites=("capabilities", _CAPABILITIES),
    declaration=("declaration", _DECLARATION), modele_agora="agora_model",
    descriptions_modeles=("model_descriptions", MapOf(_obj(
        "description media", cout="cost", rang="rank", repere="benchmark"))),
    famille="family", niveau="level", deprecie="deprecated")

_MACHINE_CARD = _obj(
    "machine kind", systeme=("system", _SYSTEM),
    connecteur=("connector", _obj(
        "version", empreinte="fingerprint", contrat="contract", vivant="alive",
        vu_le="seen_at", declare_le="declared_at")),
    capacites=("capabilities", _CAPABILITIES), racines="roots",
    inventaire=("inventory", _INVENTORY),
    installations=("installations", ListOf(_INSTALLATION)),
    sessions=("sessions", ListOf(_HOST_SESSION)), comptes="tool_accounts",
    depots=("repositories", ListOf(_HOST_REPOSITORY)),
    depots_a_cocher="repositories_to_check", depots_manquants="missing_repositories",
    a_confirmer="to_confirm")

_TOOL_ACCOUNT = _obj(
    "id provider plan", provider_libelle="provider_label", libelle="label",
    type=("type", Value("comptes.type")), cree_le="created_at",
    manuel_seulement="manual_only",
    identifiant_stable="stable_identifier", local_a="local_to", principale="main",
    quota_lisible=("quota_readable", _obj(etat=("state", Value("capabilities.answer")),
                                          raison="reason")),
    postes=("machines", ListOf(_obj(
        "machine", outils="tools", vu_le="seen_at", erreur="error",
        etat=("state", _INVENTORY_STATE), rattache="attached"))),
    rattaches=("attached", ListOf(_obj("machine", pose_le="set_at", pose_par="set_by"))),
    quotas=("quotas", ListOf(_obj(
        "machine source", fiabilite=("reliability", _RELIABILITY), officiel="official",
        **_QUOTA_WINDOW))),
    declaration=("declaration", _DECLARATION))

_CATALOG = _obj(
    "version", contrat="contract",
    capacites=("capabilities", ListOf(_obj(
        "id", libelle="label", niveau=("level", _LEVEL),
        portee=("scope", Value("capabilities.scope")), methode="method"))),
    modeles=("models", ListOf(_obj("id source", fenetre="window",
                                   fiabilite=("reliability", _RELIABILITY)))))

_MACHINES_VIEW = _obj(
    "now", vocabulaire_version="vocabulary_version",
    postes=("machines", ListOf(_MACHINE_CARD)), comptes=("tool_accounts", ListOf(_TOOL_ACCOUNT)))

_SESSION_VIEW = _obj(
    "session_id code role session_key adapter started_at last_seen_at ended_at relaunch_of "
    "push_paused push_paused_at presence_note presence_at identity role_cleared reason",
    wake_mode=("wake_mode", _WAKE_MODE), reveil=("wakeup", _WAKEUP),
    end_reason=("end_reason", _END_REASON),
    relaunch_state=("relaunch_state", Value("sessions.relaunch_state")),
    livreur=("deliverer", Value("sessions.livreur")), **_PRESENCE_KEYS)

_DECLARED = _obj(
    "session_id code identity role relaunch_of relaunch_of_code push_paused push_paused_at "
    "adapter", outcome=("outcome", Value("sessions.declare_outcome")),
    wake_mode=("wake_mode", _WAKE_MODE), reveil=("wakeup", _WAKEUP), reveil_note="wakeup_note",
    relaunch_state=("relaunch_state", Value("sessions.relaunch_state")),
    livreur=("deliverer", Value("sessions.livreur")),
    ignored=("ignored", ListOf(_obj("announced applied why",
                                    field=("field", OpenValue("declaration.ignored_field"))))))

_DISCONNECTION = _obj("machine", texte="body", depuis="since", outil="tool")

_PULSE_SESSION = _obj(
    "session_id code role adapter session_key started_at last_seen_at last_pulse_at "
    "waiting_until push_paused push_paused_at last_read_at threads_listened relaunch_of "
    "relaunch_of_code pid cwd presence_note presence_at",
    state=("state", _LISTENING), wake_mode=("wake_mode", _WAKE_MODE),
    effective_mode=("effective_mode", _WAKE_MODE), reveil=("wakeup", _WAKEUP),
    pulse_state=("pulse_state", Value("sessions.pulse_state")),
    livreur=("deliverer", Value("sessions.livreur")),
    relaunch_state=("relaunch_state", Value("sessions.relaunch_state")),
    mesures=("metrics", _METRICS),
    fin=("end", _obj("action", etat=("state", Value("actions.etat")), le="at", raison="reason")),
    deconnexion=("disconnection", _DISCONNECTION),
    livraison_bloquee=("delivery_blocked", _obj(raison="reason", depuis="since")),
    **_PRESENCE_KEYS)

_PULSE = _obj(
    "window_s expire_after_h sessions_by_type total has_more next_cursor",
    machines=("machines", ListOf(_obj("machine kind agents listening"))),
    items=("items", ListOf(_obj(
        "handle name machine repo created_at last_seen_at threads_listened sessions_ended",
        agent_type=("agent_type", OpenValue("agents.agent_type")), state=("state", _LISTENING),
        sessions=("sessions", ListOf(_PULSE_SESSION))))))

_CANDIDATES = _obj(
    "total has_more next_cursor",
    items=("items", ListOf(_obj(
        "session_id code role started_at last_seen_at last_pulse_at adapter identity messages",
        wake_mode=("wake_mode", _WAKE_MODE), state=("state", _LISTENING)))))

_ACTIVITY_REPORT = obj(sessions=("sessions", ListOf(_obj(
    "session_id",
    activite=("activity", _obj(
        "detail", etat=("state", Value("sessions.activite_etat")), depuis="since",
        permission=("permission", _obj("description", outil="tool")))),
    tokens=("tokens", _obj(**_TOKEN_COUNTS))))))

_ACTIVITY_RECEIPT = _obj(
    "machine", recu_le="received_on",
    sessions=("sessions", ListOf(_obj(
        "session_id", pris="taken", base="rebased",
        code=("code", Value("sessions.report_code")), raison="reason"))))

_ACTIVITY_SESSION = dict(
    outil="tool", en_tour="in_turn", dernier_message_le="last_message_at",
    pourquoi_pas="why_not",
    activite=("activity", _obj(
        "age_s detail", etat=("state", Value("sessions.activite_etat")), depuis="since",
        perimee="stale", fiabilite=("reliability", _RELIABILITY))),
    tokens=("tokens", _TOKENS),
    derniere_heure=("last_hour", _obj(travail_s="working_seconds", **_TOKEN_COUNTS)))

_ACTIVITY_NOW = _obj(
    "now", postes=("machines", ListOf(_obj(
        "machine", sessions=("sessions", ListOf(_obj(
            "id code role agent repo", **_ACTIVITY_SESSION)))))))

_ACTIVITY_HISTORY = _obj(
    "now", debut="start", pas_min="step_min",
    sessions=("sessions", ListOf(_obj(
        "id code role agent machine", outil="tool", terminee="ended",
        tranches=("slices", ListOf(_obj(debut="start", travail_s="working_seconds",
                                        **_TOKEN_COUNTS)))))))

_DECLARE_BODY = _obj(
    "agent_type name repo session_key adapter role push_paused pid cwd remote repo_root machine action",
    systeme=("system", _obj("os version arch wsl python shell", noyau="kernel")))

_SESSION_REFUSAL = _obj(
    "session_id successor ended_at target claimed_machine token_machine machine known missing "
    "agent_type availability_id unknown id", end_reason=("end_reason", _END_REASON))

_AVAILABILITY_CHANGE = _obj(
    "availability",
    launch="launch")

_AVAILABILITY_ACTIVITY = _obj(
    "availability_id team",
    items=("items", ListOf(_obj(
        "state at author taker thread_id subject message_id", extrait="excerpt",
        role=("role", Value("availability.role"))))))

# -- threads and messages: shapes other domains return too ----------------------

_TIER = Value("threads.tier")
_REQUEST_STATE = Value("requests.state")
_RECIPIENT_STATE = Value("recipients.state")
_THREAD_STATE = Value("threads.state")
_ACCESS = Value("threads.acces")
_MESSAGE_KIND = Value("messages.kind")
_EVENT = Value("messages.event")

_IDENT = _obj("handle name machine agent_type repo session_id session_code session_role")

_IDENT_ADDED = _obj("handle name machine agent_type repo session_id session_code "
                    "session_role reads_from added_by")

_THREAD_REF = _obj("id subject", type=("type", Value("threads.type")),
                   state=("state", _THREAD_STATE))

_SCOPE = "scope team team_visibility"

_MANDATE = _obj("since", mode=("mode", Value("threads.mandate_mode")), holder=("holder", _IDENT))

# Capability reports, measurements, spawns and handoffs are described by the
# lots that own them: their content is passed through.
_PARTICIPANT_CARD = _obj(
    "handle name machine agent_type repo session_id session_code session_role "
    "presence_note presence_at joined_at reads_from session_ended_at added_by "
    "push_paused_at is_mine", presence=("presence", Value("sessions.presence")),
    role=("role", Value("thread_participants.role")),
    # The card summarizes capabilities: the list of those present, and why each
    # other one is missing, keyed by capability.
    capacites=("capabilities", _obj(oui="yes", non=("no", OPAQUE))),
    mesures=("metrics", _METRICS), modele="model",
    effort=("effort", _EFFORT),
    lancement=("launch", OPAQUE), releve_de=("takeover_of", OPAQUE),
    avertissement="warning")

_THREAD_SUMMARY = _obj(
    "handle name machine agent_type repo session_id session_code session_role presence_note "
    "presence_at messages", presence=("presence", Value("sessions.presence")),
    role=("role", Value("thread_participants.role")))

_DECISION_ENTRY = _obj(
    "id text said_by_human session_id message_id created_at author",
    kind=("kind", Value("decisions.kind")), said_by=("said_by", _IDENT))

_GUEST_PRESENCE = _obj(etat=("state", Value("guest_presence.state")), depuis_s="since_s",
                       rythme_s="pace_s", lu_jusqu="read_up_to")

_GUEST = _obj(nom="name", presence=("presence", _GUEST_PRESENCE), etat=("state", OPAQUE),
              expire_le="expires_on", active_le="activated_at", vu_le="seen_at",
              historique="history")

# The mark a person sets on a thread, and the next scheduled wake-up of a thread.
_PIN_KIND = Value("thread_pins.kind")
_MARK = _obj("note", kind=("kind", _PIN_KIND), depuis="since")
_NEXT_WAKEUP = _obj(a="at", texte="body")

_TINTS = _obj(cases=("slots", OPAQUE), couleurs=("colors", OPAQUE), releves=("takeovers", OPAQUE))

# A scheduled wake-up of a thread, as listed and inside the thread view.
_SCHEDULED_WAKEUP = _obj(
    "thread_id cadence", numero="number", texte="body",
    etat=("state", Value("reveils.etat")), premier_a="first_at_time",
    intervalle_s="interval_seconds", fin_a="ends_at", prochain_a="next_at", fois="times",
    fois_max="max_times", jours="days", dernier_a="last_at_time",
    dernier_livre_a="last_delivered_at", pose_par="set_by", pose_par_session="set_by_session",
    pose_le="set_on", fin_raison="end_reason", fini_le="finished_at", fin="end_label",
    fini="finished_label", prochain="next_label")

_THREAD_REMINDER = _obj("line rule")

# The thread sheet, returned by almost every gesture on a thread.
_THREAD_VIEW = _obj(
    "id subject created_at last_message_id last_activity_at closed_at conclusion reopened_at "
    "archived_at refers_to human_quote human_name goal goal_stale goal_date visible_to "
    "me_participant created_by_me decisions_total changed system_message_id " + _SCOPE,
    type=("type", Value("threads.type")), state=("state", _THREAD_STATE),
    closed_reason=("closed_reason", Value("threads.closed_reason")),
    closed_by=("closed_by", _IDENT), closed_by_creator="closed_by_creator",
    created_by=("created_by", _IDENT), acces=("access", _ACCESS),
    acces_modifiable="access_editable", acces_motif="access_reason",
    palier=("tier", _TIER), teintes=("tints", _TINTS),
    invites=("guests", ListOf(_GUEST)), mandate=("mandate", _MANDATE),
    participants=("participants", ListOf(_PARTICIPANT_CARD)),
    decisions=("decisions", ListOf(_DECISION_ENTRY)),
    invitations_en_attente=("pending_invitations", OPAQUE),
    reveils=("wakeups", ListOf(_SCHEDULED_WAKEUP)),
    reveils_termines=("ended_wakeups", ListOf(_SCHEDULED_WAKEUP)),
    me=("me", _obj("participant reads_from", role=("role", Value("thread_participants.role")))),
    reminders=("reminders", ListOf(_THREAD_REMINDER)))

_THREAD_ITEM = _obj(
    "id subject refers_to me_participant created_at last_message_id last_visible_message_id "
    "last_activity_at participants_count messages_count participant open_requests goal "
    "goal_stale goal_date last_message_author " + _SCOPE,
    type=("type", Value("threads.type")), state=("state", _THREAD_STATE),
    attenue="dimmed", palier=("tier", _TIER), acces=("access", _ACCESS),
    created_by=("created_by", _IDENT),
    last_message_kind=("last_message_kind", _MESSAGE_KIND),
    last_message_muet="last_message_silent",
    participants=("participants", ListOf(_THREAD_SUMMARY)), mandate=("mandate", _MANDATE),
    prochain_reveil=("next_wakeup", _NEXT_WAKEUP), marque=("mark", _MARK), epingle="pinned",
    dernier_depart=("last_departure", OPAQUE), entree=("entry", Value("threads.entry")))

_THREAD_LIST = _obj(
    "total has_more next_cursor", items=("items", ListOf(_THREAD_ITEM)),
    thresholds=("thresholds", _obj("thread_active_min thread_idle_min")))

_EVIDENCE = ListOf(_obj("command output exit_code host ran_at truncated"))

_RECIPIENT_STATUS = _obj(
    "received_at received_session started_at eta_minutes done_at result line",
    agent=("agent", _IDENT), state=("state", _REQUEST_STATE),
    received_mode=("received_mode", Value("request_statuses.received_mode")))

_REQUEST_BLOCK = _obj(
    "open for_me text", recipients=("recipients", ListOf(_RECIPIENT_STATUS)),
    announcement=("announcement", OPAQUE))

_WITHDRAWAL = _obj(raison="reason", retire_a="removed_at", retire_par=("removed_by", _IDENT))

_ANSWER = _obj("options", texte="body", repondu_a="answered_at",
               repondu_par=("answered_by", _IDENT))

_PIECE = _obj("id type", nom="name", taille="size", archive="archived")

_REACTIONS = ListOf(_obj(
    "emoji count mine", libelle="label",
    who=("who", ListOf(_obj(nom="name", moi="me")))))

_MESSAGE_KEYS = dict(
    kind=("kind", _MESSAGE_KIND), author=("author", _IDENT),
    evidence=("evidence", _EVIDENCE), recommandee="recommended", masque="hidden",
    masque_le="hidden_at", masque_par="hidden_by", event=("event", _EVENT),
    # The data of a system line is stored as written; it belongs to its event.
    event_data=("event_data", OPAQUE), retire_a="removed_at", retire_raison="removal_reason",
    repondu_a="answered_at", regarde_doc="viewed_doc", regarde_doc_titre="viewed_doc_title",
    piece=("attachment", _PIECE), affichage=("display", Value("messages.affichage")),
    secret=("secret", OPAQUE), pour=("for", OPAQUE), external=("external", OPAQUE),
    request=("request", _REQUEST_BLOCK), delivery=("delivery", OPAQUE),
    reactions=("reactions", _REACTIONS), sans_depot="no_repository",
    reveil=("wakeup", OPAQUE), reponse=("answer", _ANSWER), retrait=("removal", _WITHDRAWAL))

_MESSAGE = _obj(
    "id thread_id content summary reply_to reply_to_defaulted secret_like options created_at "
    "deleted deleted_at deleted_by deleted_reason", **_MESSAGE_KEYS)

# -- documents, attachments, decks and secrets: shared shapes ------------------

_AUDIENCE = Value("documents_travail.destinataire")
_DISPLAY = Value("agents.affichage")
_NATURE = Value("documents_travail.nature")
_BLOCK_TYPE = Value("blocs.type")
_BLOCK_STATUS = OpenValue("blocs.statut")
_VIEW = Value("inbox.view")
_PROPOSAL_STATE = Value("blocs_propositions.etat")

_IDENTITY = _obj("handle name machine repo session_id session_code session_role",
                 agent_type=("agent_type", OpenValue("agents.agent_type")))

_HUMAN_STATE = _obj(
    humain="human", etat=("state", Value("deck_reads.state")),
    comment=("comment", Value("deck_reads.comment")), ouvert_le="opened_at", range_le="filed_at")

_LINE = _obj("id", regroupee="grouped")

_DOCUMENT = _obj(
    "id thread_id title content secret_like created_at version", author=("author", _IDENTITY),
    archive_le="archived_at", archive_par="archived_by", epingle="pinned", epingle_le="pinned_at",
    epingle_par="pinned_by", travail_id="deck_id", destinataire=("audience", _AUDIENCE),
    destinataire_raison=("audience_reason", Value("decks.audience_reason")),
    destinataire_humain="audience_human", etat_humain=("human_state", _HUMAN_STATE),
    affichage=("display", _DISPLAY), inchange="unchanged", ligne=("line", _LINE),
    remarques="remarks")

_DOCUMENT_ERASED = _obj("id thread_id title deleted")


def _page(item) -> Obj:
    return _obj("total has_more next_cursor", items=("items", ListOf(item)))


_MESSAGE_DEPOSITED = _obj(
    message=("message", _MESSAGE),
    piece=("attachment", _obj("id type", nom="name", taille="size", archive="archived")))

_ATTACHMENT = _obj(
    "id thread_id message_id type created_at", author=("author", _IDENTITY), nom="name",
    taille="size", archive_le="archived_at", archive_par="archived_by")

_ATTACHMENT_ARCHIVED = _obj(
    "id thread_id", nom="name", archive_le="archived_at", archive_par="archived_by", deja="already")

_ATTACHMENT_ERASED = _obj("id thread_id deleted", nom="name", fichier_retire="file_removed")

_PREVIEW = _obj(
    "id type", etat=("state", Value("previews.state")), raison=("cause", Value("previews.reason")),
    image=("image", _obj(largeur="width", hauteur="height", animee="animated")),
    pdf=("pdf", _obj("pages format_pt")),
    video=("video", _obj(largeur="width", hauteur="height", duree_s="duration_s")),
    zip=("zip", _obj(
        "office", entrees="entries", taille_decompressee="uncompressed_size", tronquee="truncated",
        liste=("list", ListOf(_obj(nom="name", taille="size", dossier="directory",
                                   chiffre="encrypted", chemin_suspect="suspect_path"))))))

_ANCHOR = _obj(citation="quote", avant="before", apres="after")

_ANCHOR_STATE = Value("anchors.state")

# A remark read with its block.
_BLOCK_REMARK = _obj(
    "id secret_like", bloc_id="block_id", texte="body", le="at", par=("by", _IDENTITY),
    ancre=("anchor", _ANCHOR), ancre_version="anchor_version",
    ancre_etat=("anchor_state", _ANCHOR_STATE), resolue_le="resolved_at", resolue_par="resolved_by")

# A remark read from its thread or document.
_REMARK = _obj(
    "id created_at secret_like", bloc="block", bloc_id="block_id", texte="body",
    auteur=("author", _IDENTITY), ancre=("anchor", _ANCHOR), ancre_version="anchor_version",
    ancre_etat=("anchor_state", _ANCHOR_STATE), resolue_le="resolved_at", resolue_par="resolved_by")

_PROPOSAL = _obj(
    "id document_id thread_id secret_like diff", bloc="block", geste=("operation",
    Value("blocs_propositions.geste")), motif="reason", version_base="base_version",
    version_bloc="block_version", perimee="stale", etat=("state", _PROPOSAL_STATE),
    le="at", auteur=("author", _IDENTITY), decide_par=("decided_by", _IDENTITY),
    decide_le="decided_at", raison="decision_reason", version_resultat="result_version",
    contenu="content", legende="caption")

_BLOCK = _obj(
    "id document_id thread_id position version section description secret_like",
    type=("type", _BLOCK_TYPE), contenu="content", titre="heading",
    piece=("attachment", _obj("id type", nom="name", taille="size", supprimee="deleted")),
    legende="caption", statut=("status", _BLOCK_STATUS), cree_le="created_at",
    modifie_le="modified_at", archive="archived", archive_le="archived_at",
    remarques=("remarks", ListOf(_BLOCK_REMARK)),
    propositions_ouvertes=("open_proposals", ListOf(_PROPOSAL)),
    auteur=("author", _IDENTITY), proprietaire=("owner", _IDENTITY),
    modifie_par=("modified_by", _IDENTITY), rang="rank")

_CHOICE = _obj(cle="key", libelle="label", reprise="resume")

_DECK_FIELDS = dict(
    nb_blocs="block_count", modifie_le="modified_at", archive="archived", archive_le="archived_at",
    archive_par="archived_by", epingle="pinned", epingle_le="pinned_at", epingle_par="pinned_by",
    nature=("nature", _NATURE), destinataire=("audience", _AUDIENCE), a_voir="to_review",
    remarques_globales=("global_remarks", ListOf(_BLOCK_REMARK)), choix=("choices", ListOf(_CHOICE)),
    proprietaire=("owner", _IDENTITY), affichage=("display", _DISPLAY),
    destinataire_raison=("audience_reason", Value("decks.audience_reason")),
    destinataire_humain="audience_human", etat_humain=("human_state", _HUMAN_STATE),
    reveille="woken", reveilles="woken_agents", remarques="remarks")

# The whole deck, with its blocks and, when feedback was sent, what changed since.
_DECK = _obj(
    "id thread_id title created_at", blocs=("blocks", ListOf(_BLOCK)),
    propositions_ouvertes="open_proposals",
    retour=("feedback", _obj(le="at", nouveaux="new")), **_DECK_FIELDS)

_DECK_SUMMARY = _obj("id thread_id title created_at", **_DECK_FIELDS)

_REMINDER = _obj(code=("code", Value("reminder.code")), texte="text", remarques="remarks",
                 en_attente="pending")

_NEWS = _obj(ajoutes="added", modifies="modified", remarques="remarks", reponses="replies")

_INBOX_ITEM = _obj(
    "id thread_id thread_subject title version_max created_at", nature=("nature", _NATURE),
    destinataire=("audience", _AUDIENCE), a_voir="to_review", blocs="blocks",
    activite_le="activity_at", vu_le="seen_at", etat=("state", Value("deck_reads.state")),
    comment=("comment", Value("deck_reads.comment")), ouvert_le="opened_at", range_le="filed_at",
    archive_le="archived_at", epingle="pinned", epingle_le="pinned_at", epingle_par="pinned_by",
    auteur="author", auteur_role="author_role",
    thread_state=("thread_state", Value("threads.state")), en_reprise="resuming",
    nouveautes=("news", _NEWS))

_DOCUMENT_LIST_ITEM = Obj({
    **_INBOX_ITEM.fields,
    **_obj("preview_attachment_ids excerpt has_images has_text has_files").fields,
})

_FILING = _obj(ranges="filed", faits="done", deja="already", inconnus="unknown", le="at")

_LIST_ORDER = {"ordre": ("order", OPAQUE), "archives": ("archived", OPAQUE)}

# One context shape for every refusal of these routes.
_DECK_REFUSAL = _obj(
    "id ids thread_id humains", bloc=("block", _BLOCK), etat=("state", _PROPOSAL_STATE),
    raison=("cause", Value("previews.reason")),
    resource=("resource", Value("refusal.resource")), retour_le="feedback_at",
    taille_max="max_size", version_attendue="expected_version", version_base="base_version",
    version_courante="current_version")

# -- request bodies ------------------------------------------------------------

_DOCUMENT_BODY = _obj(
    "title content", affichage=("display", _DISPLAY), destinataire=("audience", _AUDIENCE),
    epingle="pinned")
_ERASE_BODY = _obj(raison="reason")
_OPEN_BODY = _obj(
    "title", nature=("nature", _NATURE), choix=("choices", ListOf(_CHOICE)),
    affichage=("display", _DISPLAY), destinataire=("audience", _AUDIENCE), epingle="pinned")
_RECIPIENT_BODY = _obj(destinataire=("audience", _AUDIENCE))
_ADD_BODY = _obj(
    type=("type", _BLOCK_TYPE), contenu="content", piece="attachment", legende="caption",
    apres="after", confirmer="confirm")
_EDIT_BODY = _obj("version", contenu="content", legende="caption",
                  statut=("status", _BLOCK_STATUS))
_STATUS_BODY = _obj("version", statut=("status", _BLOCK_STATUS), silencieux="silent")
_REMARK_BODY = _obj(
    texte="body", ancre=("anchor", _ANCHOR), repond="reply_ref", silencieux="silent",
    auto_reprise="auto_resume")
_FEEDBACK_BODY = _obj(action=("action", Value("feedback.action")),
                      depuis_remarque_id="since_remark_id")
_MOVE_BODY = _obj("version", apres="after", avec_blocs="with_blocks")
_SECTION_BODY = _obj(contenu="content", apres="after")
_PROPOSE_BODY = _obj("version", contenu="content", legende="caption", archiver="archive",
                     motif="reason")
_REJECT_BODY = _obj(raison="reason")
_DONE_BODY = _obj(fini="done")


def _s2(method: str, old: str, new: str, response=OPAQUE, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _DECK_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


def _both(method: str, old: str, new: str, response, **shapes) -> tuple:
    """The same route for an agent and for the interface."""
    return (_s2(method, "/threads/{thread_id}" + old, "/threads/{thread_id}" + new, response, **shapes),
            _s2(method, "/ui/threads/{thread_id}" + old, "/ui/threads/{thread_id}" + new,
                response, **shapes))


_DOC = "/documents/{document_id}"
_ATT_OLD, _ATT = "/pieces/{attachment_id}", "/attachments/{attachment_id}"
_DECKS_OLD, _DECKS = "/travail/{document_id}", "/decks/{document_id}"
_BLK_OLD, _BLK = "/blocs/{block_id}", "/blocks/{block_id}"
_PROP_OLD, _PROP = "/propositions/{proposal_id}", "/proposals/{proposal_id}"
_REMK_OLD, _REMK = "/remarques/{remark_id}", "/remarks/{remark_id}"
_THREAD, _UI = "/threads/{thread_id}", "/ui/threads/{thread_id}"
_ALLOW = {"allow_secret_like": ("allow_secret_like", OPAQUE)}
_UPLOAD = {"nom": ("name", OPAQUE), "affichage": ("display", _DISPLAY)}
_FILE_UPLOAD = {"nom": ("name", OPAQUE), "legende": ("caption", OPAQUE), "apres": ("after", OPAQUE),
                "confirmer": ("confirm", OPAQUE)}

_DOCUMENT_RULES = (
    _s2("POST", _THREAD + "/documents", _THREAD + "/documents", _DOCUMENT, request=_DOCUMENT_BODY),
    _s2("POST", _THREAD + _DOC + "/version", _THREAD + _DOC + "/version", _DOCUMENT,
        request=_DOCUMENT_BODY),
    _s2("GET", _THREAD + "/documents", _THREAD + "/documents", _page(_DOCUMENT), query=_LIST_ORDER),
    _s2("GET", _THREAD + _DOC, _THREAD + _DOC, _DOCUMENT),
    _s2("DELETE", _UI + _DOC, _UI + _DOC, _DOCUMENT),
    _s2("POST", _UI + _DOC + "/effacer", _UI + _DOC + "/erase", _DOCUMENT_ERASED, request=_ERASE_BODY),
    *_both("POST", _DOC + "/archiver", _DOC + "/archive", _DOCUMENT),
    *_both("POST", _DOC + "/restaurer", _DOC + "/restore", _DOCUMENT),
    *_both("POST", _DOC + "/epingler", _DOC + "/pin", _DOCUMENT),
    *_both("POST", _DOC + "/desepingler", _DOC + "/unpin", _DOCUMENT),
)

_ATTACHMENT_RULES = (
    _s2("POST", _UI + "/pieces", _UI + "/attachments", _MESSAGE_DEPOSITED, query=_UPLOAD),
    _s2("POST", _THREAD + "/pieces", _THREAD + "/attachments", _MESSAGE_DEPOSITED, query=_UPLOAD),
    _s2("GET", _THREAD + "/pieces", _THREAD + "/attachments", _page(_ATTACHMENT), query=_LIST_ORDER),
    _s2("GET", _THREAD + _ATT_OLD, _THREAD + _ATT, query={"jeton": ("token", OPAQUE)}),
    _s2("GET", _THREAD + _ATT_OLD + "/jeton", _THREAD + _ATT + "/token", _obj(jeton="token")),
    _s2("GET", _THREAD + _ATT_OLD + "/apercu", _THREAD + _ATT + "/preview", _PREVIEW),
    _s2("GET", _THREAD + _ATT_OLD + "/vignette", _THREAD + _ATT + "/thumbnail",
        query={"taille": ("size", OPAQUE)}),
    *_both("POST", _ATT_OLD + "/archiver", _ATT + "/archive", _ATTACHMENT_ARCHIVED),
    *_both("POST", _ATT_OLD + "/restaurer", _ATT + "/restore", _ATTACHMENT_ARCHIVED),
    _s2("DELETE", _UI + _ATT_OLD, _UI + _ATT, _ATTACHMENT_ARCHIVED),
    _s2("POST", _UI + _ATT_OLD + "/effacer", _UI + _ATT + "/erase", _ATTACHMENT_ERASED,
        request=_ERASE_BODY),
    _s2("POST", _UI + "/secrets", _UI + "/secrets", _obj(message=("message", _MESSAGE))),
)

_PROPOSAL_RESULT = _obj(proposition=("proposal", _PROPOSAL), bloc=("block", _BLOCK),
                        reveille="woken")
_REMARK_ON_BLOCK = _obj(
    remarque=("remark", _BLOCK_REMARK), bloc_id="block_id", reveille="woken",
    repond_a="replies_to", ancre_reprise="anchor_resumed", rappel=("reminder", _REMINDER),
    bloc=("block", _BLOCK))
_REMARK_ON_DECK = _obj("document_id", remarque=("remark", _REMARK), reveille="woken")
_RESOLUTION = _obj(remarque=("remark", _REMARK), deja="already")
_FILE_ADDED = _obj(bloc=("block", _BLOCK), ligne=("line", _LINE))

_DECK_RULES = (
    _s2("POST", _THREAD + "/travail", _THREAD + "/decks", _DECK, request=_OPEN_BODY),
    _s2("GET", _THREAD + "/travail", _THREAD + "/decks", _page(_DECK_SUMMARY),
        query={"archives": ("archived", OPAQUE)}),
    _s2("GET", _THREAD + _DECKS_OLD, _THREAD + _DECKS, _DECK, query={"archives": ("archived", OPAQUE)}),
    *_both("POST", _DECKS_OLD + "/restaurer", _DECKS + "/restore", _DECK),
    *_both("POST", _DECKS_OLD + "/epingler", _DECKS + "/pin", _DECK),
    *_both("POST", _DECKS_OLD + "/desepingler", _DECKS + "/unpin", _DECK),
    _s2("POST", _THREAD + _DECKS_OLD + "/archiver", _THREAD + _DECKS + "/archive", _DECK),
    _s2("POST", _UI + _DECKS_OLD + "/archiver", _UI + _DECKS + "/archive", _DECK, request=_DONE_BODY),
    _s2("POST", _UI + _DECKS_OLD + "/destinataire", _UI + _DECKS + "/audience", _DECK,
        request=_RECIPIENT_BODY),
    _s2("POST", _THREAD + _DECKS_OLD + "/blocs", _THREAD + _DECKS + "/blocks", _BLOCK,
        request=_ADD_BODY),
    _s2("GET", _THREAD + _BLK_OLD, _THREAD + _BLK, _BLOCK),
    _s2("GET", _THREAD + _BLK_OLD + "/versions", _THREAD + _BLK + "/versions", _obj(
        bloc=("block", _BLOCK), versions=("versions", ListOf(_obj(
            "version piece_id position", geste=("operation", Value("blocs_versions.geste")),
            contenu="content", legende="caption", archive="archived",
            statut=("status", _BLOCK_STATUS), le="at", proposition="proposal",
            par=("by", _IDENTITY)))))),
    _s2("PATCH", _THREAD + _BLK_OLD, _THREAD + _BLK, _BLOCK, request=_EDIT_BODY),
    _s2("POST", _THREAD + _BLK_OLD + "/deplacer", _THREAD + _BLK + "/move", _BLOCK, request=_MOVE_BODY),
    _s2("POST", _THREAD + _BLK_OLD + "/restaurer", _THREAD + _BLK + "/restore", _BLOCK),
    _s2("POST", _THREAD + _BLK_OLD + "/archiver", _THREAD + _BLK + "/archive", _BLOCK),
    _s2("POST", _THREAD + _BLK_OLD + "/statut", _THREAD + _BLK + "/status"),
    _s2("POST", _THREAD + _BLK_OLD + "/remarques", _THREAD + _BLK + "/remarks", _REMARK_ON_BLOCK,
        request=_REMARK_BODY),
    _s2("POST", _UI + _BLK_OLD + "/statut", _UI + _BLK + "/status",
        _obj(bloc=("block", _BLOCK), reveille="woken"), request=_STATUS_BODY),
    _s2("POST", _UI + _BLK_OLD + "/remarques", _UI + _BLK + "/remarks", _REMARK_ON_BLOCK,
        request=_REMARK_BODY),
    _s2("POST", _UI + _BLK_OLD + "/deplacer", _UI + _BLK + "/move", _BLOCK, request=_MOVE_BODY),
    _s2("POST", _UI + _DECKS_OLD + "/sections", _UI + _DECKS + "/sections", _BLOCK,
        request=_SECTION_BODY),
    _s2("POST", _THREAD + _BLK_OLD + "/propositions", _THREAD + _BLK + "/proposals", _PROPOSAL_RESULT,
        request=_PROPOSE_BODY),
    _s2("GET", _THREAD + _PROP_OLD, _THREAD + _PROP, _PROPOSAL),
    _s2("POST", _THREAD + _PROP_OLD + "/accepter", _THREAD + _PROP + "/accept", _PROPOSAL_RESULT),
    _s2("POST", _THREAD + _PROP_OLD + "/refuser", _THREAD + _PROP + "/reject", _PROPOSAL_RESULT,
        request=_REJECT_BODY),
    _s2("POST", _THREAD + _PROP_OLD + "/retirer", _THREAD + _PROP + "/withdraw", _PROPOSAL_RESULT),
    _s2("POST", _UI + _BLK_OLD + "/propositions", _UI + _BLK + "/proposals", _PROPOSAL_RESULT,
        request=_PROPOSE_BODY),
    _s2("POST", _UI + _PROP_OLD + "/accepter", _UI + _PROP + "/accept", _PROPOSAL_RESULT),
    _s2("POST", _UI + _PROP_OLD + "/refuser", _UI + _PROP + "/reject", _PROPOSAL_RESULT,
        request=_REJECT_BODY),
    _s2("GET", _THREAD + _DECKS_OLD + "/remarques", _THREAD + _DECKS + "/remarks", _page(_REMARK)),
    _s2("POST", _THREAD + _DECKS_OLD + "/remarques", _THREAD + _DECKS + "/remarks", _REMARK_ON_DECK,
        request=_REMARK_BODY),
    _s2("POST", _UI + _DECKS_OLD + "/remarques", _UI + _DECKS + "/remarks", _REMARK_ON_DECK,
        request=_REMARK_BODY),
    _s2("POST", _UI + _DECKS_OLD + "/retours", _UI + _DECKS + "/feedback", _obj(
        "document_id thread_id message_id", action=("action", Value("feedback.action")),
        etat=("state", Value("deck_reads.state")), comment=("comment", Value("deck_reads.comment")),
        en_reprise="resuming", reveilles="woken"), request=_FEEDBACK_BODY),
    *_both("POST", _REMK_OLD + "/resoudre", _REMK + "/resolve", _RESOLUTION),
    *_both("POST", _REMK_OLD + "/rouvrir", _REMK + "/reopen", _RESOLUTION),
    _s2("POST", _THREAD + _DECKS_OLD + "/fichiers", _THREAD + _DECKS + "/files", _FILE_ADDED,
        query=_FILE_UPLOAD),
    _s2("POST", _UI + _DECKS_OLD + "/fichiers", _UI + _DECKS + "/files", _FILE_ADDED,
        query=_FILE_UPLOAD),
    _s2("POST", _UI + _DECKS_OLD + "/visite", _UI + _DECKS + "/visit", _obj(
        "document_id thread_id", vu_le="seen_at", ouvert_le="opened_at", nouveautes=("news", _NEWS))),
    _s2("GET", "/ui/documents", "/ui/documents", _obj(
        "total has_more next_cursor", items=("items", ListOf(_DOCUMENT_LIST_ITEM)),
        comptes=("counts", _obj(pour_moi="for_me", a_trancher="to_decide", notes="notes",
                                ranges="filed", archives="archived", nouveaux="new"))),
        query={"a_trancher": ("to_decide", OPAQUE), "modifies": ("modified", OPAQUE),
               "hier": ("yesterday", OPAQUE), "vue": ("view", _VIEW)}),
    _s2("POST", "/ui/documents/ranger", "/ui/documents/file", _FILING),
    _s2("POST", "/ui/documents/deranger", "/ui/documents/unfile", _FILING),
    _s2("POST", "/ui/documents/nouveau", "/ui/documents/new", _FILING),
)

RULES = RULES + _DOCUMENT_RULES + _ATTACHMENT_RULES + _DECK_RULES


# -- threads, messages, requests and the connector long poll -------------------

_MESSAGE_GESTURE = Obj({**_MESSAGE.fields, **obj(deja="already", already_deleted="already_deleted").fields})

_MESSAGE_PAGE = _obj(
    "total has_more next_cursor reads_from received_upto note",
    items=("items", ListOf(_MESSAGE)), delivery=("delivery", OPAQUE),
    secrets=("secrets", OPAQUE), reactions=("reactions", MapOf(_REACTIONS)))

_POSTED = _obj(
    "joined pending_delivery_note", message=("message", _MESSAGE),
    reminders=("reminders", ListOf(_THREAD_REMINDER)),
    recipients_status=("recipients_status", ListOf(_obj(
        "handle session_code live line sessions_open sessions_listening last_seen_at",
        state=("state", _RECIPIENT_STATE)))),
    pending_delivery=("pending_delivery", OPAQUE))

_REACTION_RESULT = _obj(
    "emoji change message_id thread_id", libelle="label", pose="set", notifie="notified",
    reactions=("reactions", _REACTIONS))

_REQUEST_VIEW = Obj({**_MESSAGE.fields, **obj(thread=("thread", _THREAD_REF)).fields})

_REQUEST_ITEM = Obj({**_MESSAGE.fields,
                     **obj(thread=("thread", _THREAD_REF), mine=("mine", _RECIPIENT_STATUS)).fields})

_REQUEST_PAGE = _obj("total has_more next_cursor", items=("items", ListOf(_REQUEST_ITEM)))

_STREAM_AUTHOR = _IDENT

_STREAM_ITEM = _obj(
    "cursor", kind=("kind", Value("delivery.item_kind")),
    message=("message", _obj(
        "id content summary reply_to created_at evidence_count", thread=("thread", _THREAD_REF),
        author=("author", _STREAM_AUTHOR), kind=("kind", _MESSAGE_KIND),
        external=("external", OPAQUE), regarde_doc="viewed_doc",
        regarde_doc_titre="viewed_doc_title", pour=("for", OPAQUE),
        request=("request", _obj("recipients for_me", announcement=("announcement", OPAQUE))))),
    ariane=("breadcrumb", _obj(
        "id line created_at", thread=("thread", _THREAD_REF),
        kind=("kind", Value("breadcrumbs.kind")), **{"from": ("from", _IDENT)})))

_STREAM = _obj(
    "machine timed_out",
    sessions=("sessions", ListOf(_obj(
        "session_id next_cursor total", plus="more", items=("items", ListOf(_STREAM_ITEM))))),
    refusees=("rejected", ListOf(_obj(
        "session_id successor", pris="taken", raison="cause",
        code=("code", Value("delivery.refusal"))))),
    servies=("served", OPAQUE), a_relire="reread")

_STREAM_BODY = _obj(
    attendre="wait", limite="limit",
    sessions=("sessions", ListOf(_obj(
        "session_id", bloque="blocked", apres="after", ecoute="listening",
        etat=("state", Value("sessions.pulse_state"))))))

_CREATE_THREAD_BODY = _obj(
    "subject participants human_quote refers_to goal team_id",
    type=("type", Value("threads.type")), acces=("access", _ACCESS), sans_moi="without_me",
    mandate=("mandate", _obj("take human_spoke_at line",
                             mode=("mode", Value("threads.mandate_mode")))))

_MESSAGE_BODY = _obj(
    "content summary reply_to evidence",
    request=("request", _obj(
        "recipients question options announcement", recommandee="recommended",
        remplace="replaces", en_plus="additional", confirmer="confirm")))

# Context a refusal of these routes carries.
_THREAD_REFUSAL = _obj(
    "thread_id created_by holder agent unknown content_type message_id request_id id",
    closed_reason=("closed_reason", Value("threads.closed_reason")),
    pending=("pending", ListOf(_obj(demande="request_id", destinataires="recipients"))),
    open_questions=("open_questions", OPAQUE), humains="humans", resource="resource")


def _s3(method: str, old: str, new: str, response=OPAQUE, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _THREAD_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


_M, _MN = "/threads/{thread_id}/messages/{message_id}", "/threads/{thread_id}/messages/{message_id}"
_STATE_QUERY = ("state", Value("requests.list_state"))
_DECISION_PAGE = _obj("total has_more next_cursor", items=("items", ListOf(_DECISION_ENTRY)))

_THREAD_RULES = (
    _s3("POST", "/threads", "/threads", _THREAD_VIEW, request=_CREATE_THREAD_BODY),
    _s3("GET", "/threads", "/threads", _THREAD_LIST,
        query={"palier": ("tier", _TIER), "state": ("state", _THREAD_STATE),
               "type": ("type", Value("threads.type"))}),
    _s3("GET", "/threads/{thread_id}", "/threads/{thread_id}", _THREAD_VIEW),
    _s3("PATCH", "/threads/{thread_id}", "/threads/{thread_id}", _THREAD_VIEW),
    _s3("PUT", "/threads/{thread_id}/acces", "/threads/{thread_id}/access", _THREAD_VIEW,
        request=_obj(acces=("access", _ACCESS))),
    _s3("POST", "/threads/{thread_id}/open-to-team", "/threads/{thread_id}/open-to-team",
        _THREAD_VIEW, request=_obj("confirm")),
    _s3("POST", "/threads/{thread_id}/participants", "/threads/{thread_id}/participants",
        _obj("thread_id history system_message_id", participant=("participant", _IDENT_ADDED),
             avertissement="warning", invitation_en_attente="pending_invitation",
             lancement=("launch", OPAQUE)),
        request=_obj("agent history role")),
    _s3("POST", "/threads/{thread_id}/demande-entree", "/threads/{thread_id}/join-requests",
        _obj("thread_id", demande_id="request_id", qui="who", motif="reason", libre="free",
             prevenus="warned", canal=("channel", Value("threads.join_channel"))),
        request=_obj(motif="reason")),
    _s3("POST", "/threads/{thread_id}/refuser-entree", "/threads/{thread_id}/reject-join",
        _obj("thread_id", demande_id="request_id", motif="reason", retirees="withdrawn",
             prevenu="warned"),
        request=_obj(cible="target", motif="reason")),
    _s3("POST", "/threads/{thread_id}/participants/retrait",
        "/threads/{thread_id}/participants/removal",
        _obj("thread_id system_message_id", retire="removed"), request=_obj("agent")),
    _s3("POST", "/threads/{thread_id}/join", "/threads/{thread_id}/join",
        _obj("thread_id history system_message_id", participant=("participant", _IDENT_ADDED))),
    _s3("POST", "/threads/{thread_id}/leave", "/threads/{thread_id}/leave",
        _obj("thread_id system_message_id", retire="removed", raison="reason",
             mandat_leve="mandate_lifted", cree_passe_a="creator_passed_to",
             emportees="carried_away"),
        request=_obj(raison="reason")),
    _s3("POST", "/threads/{thread_id}/close", "/threads/{thread_id}/close", _THREAD_VIEW,
        request=_obj("conclusion confirm")),
    _s3("POST", "/threads/{thread_id}/reopen", "/threads/{thread_id}/reopen", _THREAD_VIEW,
        request=_obj("reason")),
    _s3("GET", "/threads/{thread_id}/decisions", "/threads/{thread_id}/decisions", _DECISION_PAGE),
    _s3("POST", "/threads/{thread_id}/decisions", "/threads/{thread_id}/decisions",
        _DECISION_ENTRY, request=_obj("text said_by_human said_by message_id")),
    _s3("POST", "/threads/{thread_id}/mandate", "/threads/{thread_id}/mandate", _THREAD_VIEW,
        request=_obj("human_spoke_at line")),
    _s3("PUT", "/threads/{thread_id}/goal", "/threads/{thread_id}/goal", _THREAD_VIEW,
        request=_obj("goal")),
)

_MESSAGE_RULES = (
    _s3("POST", "/threads/{thread_id}/messages", "/threads/{thread_id}/messages", _POSTED,
        request=_MESSAGE_BODY),
    _s3("GET", "/threads/{thread_id}/messages", "/threads/{thread_id}/messages", _MESSAGE_PAGE,
        query={"masques": ("hidden", OPAQUE)}),
    _s3("POST", _M + "/masquer", _MN + "/hide", _MESSAGE_GESTURE),
    _s3("POST", _M + "/demasquer", _MN + "/unhide", _MESSAGE_GESTURE),
    _s3("DELETE", _M, _MN, _MESSAGE_GESTURE),
    _s3("POST", "/ui/threads/{thread_id}/messages/{message_id}/effacer",
        "/ui/threads/{thread_id}/messages/{message_id}/erase", _MESSAGE_GESTURE,
        request=_obj(raison="reason")),
    _s3("PUT", "/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}",
        "/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}", _REACTION_RESULT),
    _s3("DELETE", "/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}",
        "/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}", _REACTION_RESULT),
    _s3("PUT", _M + "/reactions/{reaction}", _MN + "/reactions/{reaction}", _REACTION_RESULT),
    _s3("DELETE", _M + "/reactions/{reaction}", _MN + "/reactions/{reaction}", _REACTION_RESULT),
)

_REQUEST_RULES = (
    _s3("GET", "/requests/{message_id}", "/requests/{message_id}", _REQUEST_VIEW),
    _s3("POST", "/requests/{message_id}/status", "/requests/{message_id}/status",
        _obj("request_id thread_id", status=("status", _RECIPIENT_STATUS),
             request=("request", _REQUEST_BLOCK)),
        request=_obj("eta_minutes result", state=("state", _REQUEST_STATE))),
    _s3("GET", "/threads/{thread_id}/requests", "/threads/{thread_id}/requests", _REQUEST_PAGE,
        query={"state": _STATE_QUERY}),
    _s3("GET", "/me/requests", "/me/requests", _REQUEST_PAGE, query={"state": _STATE_QUERY}),
    _s3("POST", "/requests/{message_id}/retrait", "/requests/{message_id}/withdraw",
        _obj("request_id thread_id system_message_id", retrait=("removal", _WITHDRAWAL)),
        request=_obj(raison="reason")),
    _s3("POST", "/requests/{message_id}/take", "/requests/{message_id}/take",
        _obj("request_id thread_id", announcement=("announcement", OPAQUE))),
    _s3("POST", "/requests/{message_id}/release", "/requests/{message_id}/release",
        _obj("request_id thread_id", announcement=("announcement", OPAQUE))),
)

_STREAM_RULES = (
    _s3("POST", "/poste/attendre", "/connector/wait", _STREAM, request=_STREAM_BODY),
)

RULES = RULES + _THREAD_RULES + _MESSAGE_RULES + _REQUEST_RULES + _STREAM_RULES


def _s4(method: str, old: str, new: str, response=OPAQUE, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _SESSION_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


_SESSION_RULES = (
    _s4("POST", "/sessions", "/sessions", _DECLARED, request=_DECLARE_BODY),
    _s4("PATCH", "/sessions/{session_id}", "/sessions/{session_id}", _SESSION_VIEW,
        request=_obj("role push_paused presence_note", presence=("presence", _PRESENCE))),
    _s4("GET", "/sessions/candidates", "/sessions/candidates", _CANDIDATES),
    _s4("DELETE", "/sessions/{session_id}", "/sessions/{session_id}", _SESSION_VIEW,
        request=_obj("reason")),
    _s4("GET", "/pulse", "/pulse", _PULSE),
)

_ACTIVITY_RULES = (
    _s4("PUT", "/poste/activite", "/connector/activity", _ACTIVITY_RECEIPT,
        request=_ACTIVITY_REPORT),
    _s4("GET", "/activite", "/activity", _ACTIVITY_NOW),
    _s4("GET", "/activite/historique", "/activity/history", _ACTIVITY_HISTORY,
        query={"depuis": ("since", OPAQUE), "pas": ("step", OPAQUE)}),
)

_CAPABILITY_RULES = (
    _s4("GET", "/capacites", "/capabilities", _CATALOG),
    _s4("GET", "/postes", "/machines", _MACHINES_VIEW),
    _s4("GET", "/sessions/{session_id}/capacites", "/sessions/{session_id}/capabilities",
        _SESSION_SHEET),
)

_AV, _AVS = "/ui/availabilities", "/ui/availabilities/{availability_id}"

_AVAILABILITY_RULES = (
    _s4("GET", _AV, _AV, OPAQUE),
    _s4("POST", _AV, _AV, _AVAILABILITY_CHANGE, request=_obj(
        "agent team_id direction expires_at liaison session", modele="model")),
    _s4("PATCH", _AVS, _AVS, _AVAILABILITY_CHANGE, request=_obj(
        "direction expires_at liaison session", modele="model")),
    _s4("DELETE", _AVS, _AVS, _obj("availability_id revoked_at threads_left stop_liaison")),
    _s4("GET", _AVS + "/activity", _AVS + "/activity", _AVAILABILITY_ACTIVITY),
    _s4("GET", "/ui/teams/{team_id}/agents", "/ui/teams/{team_id}/agents", _obj("team items")),
)

RULES = RULES + _SESSION_RULES + _ACTIVITY_RULES + _CAPABILITY_RULES + _AVAILABILITY_RULES


# -- breadcrumbs and scheduled wake-ups

_BREADCRUMB = _obj(
    "cursor id line created_at received_at to", thread=("thread", _THREAD_REF),
    kind=("kind", Value("breadcrumbs.kind")),
    received_mode=("received_mode", Value("request_statuses.received_mode")),
    **{"from": ("from", _IDENT)})

_SCHEDULE = dict(dans="in", a="to", le="at", toutes="every_interval",
                 jusqu_a="until", chaque="every", fois="times")
_SCHEDULE_BODY = _obj(**_SCHEDULE)
_SET_WAKEUP_BODY = _obj(texte="body", **_SCHEDULE)
_WAKEUP_REFUSAL = _obj("thread_id resource humains", numero="number")

_WAKEUP_SET = _obj("system_message_id", reveil=("wakeup", _SCHEDULED_WAKEUP), ligne="line")
_WAKEUP_LIST = _obj("thread_id", items=("items", ListOf(_SCHEDULED_WAKEUP)))
_WAKEUP_REMOVED = _obj("thread_id system_message_id", numero="number", retire="removed")
_WAKEUP_PREVIEW = _obj("cadence", resume="summary", premier="first", fin="end", nombre="count")


def _s4b(method: str, old: str, new: str, response, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _THREAD_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


_W, _WN = "/threads/{thread_id}/reveils", "/threads/{thread_id}/wakeups"

_BREADCRUMB_RULES = (
    _s4b("POST", "/ariane", "/breadcrumbs", _BREADCRUMB),
    _s4b("GET", "/ariane", "/breadcrumbs",
         _obj("total has_more next_cursor", items=("items", ListOf(_BREADCRUMB)))),
)

_WAKEUP_RULES = (
    _s4b("POST", _W, _WN, _WAKEUP_SET, request=_SET_WAKEUP_BODY,
         refusal_context=_WAKEUP_REFUSAL),
    _s4b("GET", _W, _WN, _WAKEUP_LIST, query={"tous": ("all", OPAQUE)},
         refusal_context=_WAKEUP_REFUSAL),
    _s4b("DELETE", _W + "/{number}", _WN + "/{number}", _WAKEUP_REMOVED,
         refusal_context=_WAKEUP_REFUSAL),
    _s4b("DELETE", "/ui" + _W + "/{number}", "/ui" + _WN + "/{number}", _WAKEUP_REMOVED,
         refusal_context=_WAKEUP_REFUSAL),
    _s4b("POST", "/ui" + _W, "/ui" + _WN, _WAKEUP_SET, request=_SET_WAKEUP_BODY,
         refusal_context=_WAKEUP_REFUSAL),
    _s4b("POST", "/ui" + _W + "/apercu", "/ui" + _WN + "/preview", _WAKEUP_PREVIEW,
         request=_SCHEDULE_BODY, refusal_context=_WAKEUP_REFUSAL),
)

RULES = RULES + _BREADCRUMB_RULES + _WAKEUP_RULES


# -- the machine routes: what a connector declares and reads, spawning and
# -- handing off sessions, the owner's choices

_CHOICE_STATE = Value("choix_inventaire.etat")
_CHOICE_KIND = Value("choix_inventaire.genre")
_ACTION_STATE = Value("actions.etat")
_END_MODE = Value("ends.mode")
_END_VIA = Value("ends.via")
_ISOLATION = Value("launches.isolation")
_WINDOW = OpenValue("quotas.window")
_CHOICE_MAP = MapOf(_CHOICE_STATE)

# Declarations: a connector pushes them, Agora reads them back.
_PRESENT = dict(presentes=("present", MapOf(_CAPABILITY_ENTRY)), absentes="missing")

_STALE_FILE = _obj(genre=("kind", Value("capabilities.stale_kind")), chemin="path",
                   depot="repository", lignes="lines", motifs="reasons")
_TOOL_GAP = _obj(consigne="instruction", lecture="reading",
                 quand=("when", Value("capabilities.gap_when")))
_REPOSITORY_ENTRY = _obj(
    nom="name", chemin="path", a_approuver="to_approve",
    source=("source", Value("inventory.repository_source")))

_INSTALLATION_BODY = _obj(
    "version permission", outil="tool", etat=("state", _INVENTORY_STATE),
    depots=("repositories", ListOf(_REPOSITORY_ENTRY)),
    modeles=("models", ListOf(_DECLARED_MODEL)),
    perimes=("stale", ListOf(_STALE_FILE)), ecarts=("gaps", ListOf(_TOOL_GAP)),
    **_PRESENT)

_HOST_BODY = _obj(
    installations=("installations", ListOf(_INSTALLATION_BODY)),
    systeme=("system", _SYSTEM), contrat="contract",
    connecteur=("connector", _obj("version", empreinte="fingerprint")),
    machine=("machine", _obj(**_PRESENT)), racines="roots",
    inventaire=("inventory", _INVENTORY))

_HOST_DECLARED = _obj(
    "machine",
    installations=("installations", ListOf(Obj({**_DECLARATION.fields, **_keys("id")}))),
    absents="missing_tools",
    ignored=("ignored", ListOf(_obj(
        "why", field=("field", OpenValue("declaration.ignored_field"))))))

# The parameters of an action, as the machine that takes it reads them: every
# kind of action (spawn, successor of a handoff, end, effort, folder listing).
_DOCUMENT_KIND = Value("handoffs.document_kind")
_INVENTORIED_THREAD = _obj(
    "id participants", sujet="subject", activite="activity", activite_paris="activity_local",
    but="goal", but_ancien="goal_stale", but_date="goal_date", seul="alone",
    demandes_pour_moi=("requests_for_me", ListOf(_obj(
        "id", de="from", etat=("state", _REQUEST_STATE)))),
    demandes_de_moi=("requests_from_me", ListOf(_obj("id", attente="waiting"))),
    reveils=("wakeups", ListOf(_obj(
        "cadence", numero="number", prochain="next_label", texte="body"))),
    documents_epingles=("pinned_documents", ListOf(_obj(
        "id version", genre=("kind", _DOCUMENT_KIND), titre="title"))),
    documents=("documents", ListOf(_obj(
        "id", genre=("kind", _DOCUMENT_KIND), titre="title"))))

_HANDOFF_CHOICE = _obj(outil="tool", modele="model", raisonnement="reasoning")

_ACTION_PARAMETERS = _obj(
    "machine role brief session session_id code session_key pid cwd job availability_id",
    outil="tool", depot="repository", dossier="folder", modele="model",
    modele_source=("model_source", Value("launches.model_source")), raisonnement="reasoning",
    isolation=("isolation", _ISOLATION), historique="history", fil="thread_id",
    brief_msg="brief_message_id", consigne="instruction", nom="name",
    # the successor of a handoff
    relais="handoff", profondeur_heritee="inherited_depth", ancienne="previous",
    demandeur_nom="requester_name", lieu="place",
    fils=("threads", ListOf(_INVENTORIED_THREAD)),
    lancees=("launched", ListOf(_obj("action_id role"))), secours_credit="credit_rescue",
    choix=("choices", _HANDOFF_CHOICE),
    # ending a session
    mode=("mode", _END_MODE), lancement="launch_id", par=("via", _END_VIA),
    sans_session="without_session", commentaire="comment", raison="reason",
    # a folder listing
    chemin="path", relire="reread")

_ACTIONS = _obj(
    "configuration",
    actions=("actions", ListOf(_obj("id type", parametres=("parameters", _ACTION_PARAMETERS)))),
    version_servie="served_version")

_MACHINE_CONFIGURATION = _obj(
    "machine version", outils=("tools", _CHOICE_MAP), racines=("roots", _CHOICE_MAP),
    comptes=("tool_accounts", _CHOICE_MAP), depots=("repositories", _CHOICE_MAP),
    racines_confiance=("trusted_roots", _CHOICE_MAP), compte="account",
    cle_publication="publication_key")

_ROTATION = _obj(
    "token machine", renouvele="renewed", emis_le="issued_at", prochaine_le="next_at",
    recouvrement_s="overlap_s")

# An action as the routes that create or close one return it.
_ACTION_FIELDS = dict(
    etat=("state", _ACTION_STATE), demandeur="requester",
    demandeur_kind=("requester_kind", Value("actions.demandeur_kind")), profondeur="depth",
    fil="thread_id", outil="tool", depot="repository", dossier="folder",
    brief_msg="brief_message_id", demande_le="requested_on", fini_le="finished_at")
_ACTION_KEYS = "id type machine role session_id detail url"
_ACTION_VIEW = _obj(_ACTION_KEYS, **_ACTION_FIELDS)
_END_VIEW = _obj(_ACTION_KEYS, mode=("mode", _END_MODE), via=("via", _END_VIA),
                 lancement="launch_id", **_ACTION_FIELDS)

_RESULT_BODY = _obj(
    "detail", statut=("status", Value("results.status")),
    donnees=("data", _obj(
        "session_key job pid url via parent", nom="name", chemin="path", racine="root",
        entrees=("entries", ListOf(_obj(
            nom="name", chemin="path", depot="repository", a_approuver="to_approve"))),
        tronque="truncated", a_approuver="to_approve", depot="repository")))

_ACCOUNTS_BODY = _obj(comptes=("tool_accounts", ListOf(_obj(
    "provider plan", provider_libelle="provider_label", libelle="label",
    type=("type", Value("comptes.type")), outils="tools", identifiant="identifier",
    etat=("state", _INVENTORY_STATE), contrat="contract",
    quotas=("quotas", ListOf(_obj(
        "scope", fenetre=("window", _WINDOW), utilisation="utilization", remise_le="resets_at"))),
    fiabilite=("reliability", _RELIABILITY), erreur="error", differe="deferred",
    demande="request", **_PRESENT))))

_ACCOUNTS_DECLARED = _obj(
    "machine", mesure_le="measured_at",
    comptes=("tool_accounts", ListOf(_obj(
        "provider", libelle="label", compte_id="tool_account_id",
        etat=("state", _INVENTORY_STATE), prochaine_lecture="next_read_at",
        quotas=("quotas", ListOf(_obj(
            "scope", fenetre=("window", _WINDOW), utilisation="utilization", remise_le="resets_at",
            fiabilite=("reliability", _RELIABILITY)))),
        erreur="error", ignore="ignored"))))

_OUT_OF_CREDIT_BODY = _obj(
    "provider scope detail session_id", fenetre=("window", _WINDOW), reprise_le="resumes_at")
_OUT_OF_CREDIT = _obj(
    "ok provider scope", compte_id="tool_account_id", fenetre=("window", _WINDOW),
    remise_le="resets_at",
    bascule=("failover", _obj(alertes="alerts", bascules="switches")))

_CONNECTIONS_BODY = _obj(connexions=("tool_connections", ListOf(_obj(
    "source", outil="tool", etat=("state", Value("tool_connections.state")), depuis="since",
    raison="reason", expire_le="expires_on", en_attente="pending", reconnexion="reconnect"))))

_CONNECTIONS_TAKEN = _obj(connexions=("tool_connections", ListOf(_obj(
    outil="tool", pris="taken", raison=("reason", Value("tool_connections.reason")),
    geste=("operation", Value("tool_connections.operation")), carte="card"))))

_HOST_SESSIONS = _obj(
    "machine",
    sessions=("sessions", ListOf(_obj(
        "session_id code adapter session_key pid",
        agent_type=("agent_type", OpenValue("agents.agent_type")), mesure_le="measured_at",
        livreur=("deliverer", Value("sessions.livreur"))))))

_METRICS_BODY = _obj(sessions=("sessions", ListOf(_obj(
    "session_id version", outil="tool", contrat="contract",
    mesures=("metrics", _obj(
        modele="model", contexte_utilise="context_used", contexte_max="context_max",
        en_tour="in_turn", mesure_du="measured_for", raisonnement="reasoning",
        nature=("nature", Value("sessions.nature")),
        etat=("state", Value("sessions.mesure_etat")), raison="reason")),
    **_PRESENT))))

_METRICS_RECEIPT = _obj(
    "machine", recu_le="received_on",
    sessions=("sessions", ListOf(_obj(
        "session_id", pris="taken", code=("code", Value("sessions.report_code")),
        raison="reason", compactages_constates="observed_compactions"))))

_WELCOME_BODY = _obj(
    "source", outil="tool", texte="body", caracteres="characters", octets="bytes",
    plafond_caracteres="max_characters", plafond_octets="max_bytes", courte="short")

_HOST_CHOICES_BODY = _obj(
    outils=("tools", _CHOICE_MAP), racines=("roots", _CHOICE_MAP),
    comptes=("tool_accounts", _CHOICE_MAP), depots=("repositories", _CHOICE_MAP),
    racines_confiance=("trusted_roots", _CHOICE_MAP))

_HOST_CHOICES = _obj("machine", gardes="kept", decide_le="decided_at", decide_par="decided_by")

_LAUNCH_FIELDS = dict(
    outil="tool", niveau=("level", Value("launches.level")), depot="repository",
    dossier="folder", modele="model", raisonnement="reasoning",
    isolation=("isolation", _ISOLATION), confirmer="confirm")
_LAUNCH_BODY = _obj("machine role brief mode", **_LAUNCH_FIELDS)
_LAUNCH_NEW_THREAD_BODY = _obj(
    "machine role brief mode",
    nouveau_fil=("new_thread", _obj(sujet="subject", but="goal")), **_LAUNCH_FIELDS)

_HANDOFF_BODY = _obj(outil="tool", modele="model", raisonnement="reasoning",
                     confirmer="confirm")

_HANDOFF_SESSION = _obj("id", nom="name")
_HANDOFF = _obj(
    "id action", etat=("state", Value("relais.etat")), raison="reason",
    passation="has_note", ancienne=("previous", _HANDOFF_SESSION),
    releve=("successor", _HANDOFF_SESSION), fin_mode=("end_mode", Value("relais.fin_mode")),
    demandeur="requester", demande_le="requested_on", echeance="due_at",
    depose_le="deposited_at", fait_le="done_at", abandonne_le="abandoned_at", vu_le="seen_at",
    declencheur=("trigger", Value("relais.declencheur")),
    contexte_declenche="triggered_context", seuil_declenche="triggered_threshold",
    fin_attente_le="end_wait_at",
    retour=("feedback", _obj(
        etat=("state", Value("handoffs.feedback")), le="at", echeance="due_at")))
_HANDOFF_ASKED = _obj(
    relais=("handoff", _HANDOFF), fin=("end_plan", Value("handoffs.end_plan")), ligne="line")

# A session changing its own effort gets the action; depositing its handoff
# note gets the handoff. Declared here, once those two shapes exist.
_OWN_SESSION_RULES = (
    _s4("POST", "/sessions/{session_id}/effort", "/sessions/{session_id}/effort",
        Obj({**_ACTION_VIEW.fields, **_keys("session_id")}),
        request=_obj(raisonnement="reasoning")),
    _s4("POST", "/sessions/{session_id}/passation", "/sessions/{session_id}/handoff-note",
        _obj(relais=("handoff", _HANDOFF), ligne="line"), request=_obj(texte="note")),
)

_CHOICE_BODY = _obj(
    "machine", genre=("kind", _CHOICE_KIND), etat=("state", _CHOICE_STATE), cle="key",
    compte_id="tool_account_id")
_CHOICE = _obj(
    "machine", genre=("kind", _CHOICE_KIND), etat=("state", _CHOICE_STATE),
    decide_le="decided_at", decide_par="decided_by", cle="key", compte_id="tool_account_id")
_DISMISSAL = _obj("machine", cle="key", ignore="ignored")

# Context a refusal of these routes carries.
_MACHINE_REFUSAL = Obj({
    **_SESSION_REFUSAL.fields, **_THREAD_REFUSAL.fields,
    **_obj(
        "action_id machine ref candidates sessions max credits phrase code active_since "
        "existing_kind minimum session",
        mode=("mode", _END_MODE), etat=("state", _ACTION_STATE),
        compte_id="tool_account_id", outil="tool", depot="repository", cle="key",
        chemin="path", relais="handoff", demandees="requested", longueur="length",
        seuil="threshold", choix_demande="requested_choice").fields})


def _s4c(method: str, old: str, new: str, response, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _MACHINE_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


_CONNECTOR_RULES = (
    _s4c("PUT", "/poste/installations", "/connector/installations", _HOST_DECLARED,
         request=_HOST_BODY),
    _s4c("GET", "/poste/dossiers", "/connector/folders", _obj("machine", dossiers="folders")),
    _s4c("GET", "/poste/actions", "/connector/actions", _ACTIONS,
         query={"attendre": ("wait", OPAQUE)}),
    _s4c("GET", "/poste/configuration", "/connector/config", _MACHINE_CONFIGURATION),
    _s4c("POST", "/poste/revoquer", "/connector/revoke",
         _obj("machine revoked_at sessions_ended"), request=_obj(raison="reason")),
    _s4c("POST", "/poste/rotation", "/connector/rotation", _ROTATION),
    _s4c("POST", "/poste/actions/{action_id}/resultat",
         "/connector/actions/{action_id}/result", _ACTION_VIEW, request=_RESULT_BODY),
    _s4c("PUT", "/poste/comptes", "/connector/tool-accounts", _ACCOUNTS_DECLARED,
         request=_ACCOUNTS_BODY),
    _s4c("POST", "/poste/credit-epuise", "/connector/out-of-credit", _OUT_OF_CREDIT,
         request=_OUT_OF_CREDIT_BODY),
    _s4c("PUT", "/poste/connexions", "/connector/tool-connections", _CONNECTIONS_TAKEN,
         request=_CONNECTIONS_BODY),
    _s4c("GET", "/poste/sessions", "/connector/sessions", _HOST_SESSIONS),
    _s4c("PUT", "/poste/sessions/mesures", "/connector/sessions/metrics", _METRICS_RECEIPT,
         request=_METRICS_BODY),
    _s4c("PUT", "/poste/sessions/{session_id}/accueil",
         "/connector/sessions/{session_id}/welcome",
         _obj("session_id", servi_le="served_at"), request=_WELCOME_BODY),
    _s4c("PUT", "/poste/choix", "/connector/choices", _HOST_CHOICES,
         request=_HOST_CHOICES_BODY),
)

_LAUNCH_RULES = (
    _s4c("POST", "/sessions/lancer", "/sessions/launch", _ACTION_VIEW,
         request=_LAUNCH_NEW_THREAD_BODY),
    _s4c("POST", "/threads/{thread_id}/sessions", "/threads/{thread_id}/sessions",
         _ACTION_VIEW, request=_LAUNCH_BODY),
    _s4c("POST", "/sessions/{session_ref}/terminer", "/sessions/{session_ref}/terminate",
         _END_VIEW),
    _s4c("POST", "/sessions/{session_ref}/relais", "/sessions/{session_ref}/handoffs",
         _HANDOFF_ASKED, request=_HANDOFF_BODY),
    _s4c("POST", "/actions/{action_id}/terminer", "/actions/{action_id}/terminate", _END_VIEW),
)

_OWNER_CHOICE_RULES = (
    _s4c("POST", "/ui/postes/choix", "/ui/machines/choices", _CHOICE, request=_CHOICE_BODY),
    _s4c("POST", "/ui/postes/depots/ignorer", "/ui/machines/projects/dismiss", _DISMISSAL,
         request=_DISMISSAL),
    _s4c("POST", "/ui/comptes/{account_id}/rattacher", "/ui/tool-accounts/{account_id}/attach",
         _obj("machine", compte_id="tool_account_id", rattache="attached"),
         request=_obj(vers="to")),
    _s4c("POST", "/ui/comptes/{account_id}/detacher", "/ui/tool-accounts/{account_id}/detach",
         _obj("machine", compte_id="tool_account_id", detache="detached"),
         request=_obj("machine")),
    _s4c("POST", "/ui/comptes/{account_id}/manuel-seulement", "/ui/tool-accounts/{account_id}/manual-only",
         _obj(compte_id="tool_account_id", manuel_seulement="manual_only"),
         request=_obj(manuel_seulement="manual_only")),
)

# -- health, display default, welcome ------------------------------------------

_HEALTH = _obj(
    "version server_time fake_clock schema machines_count read_error can_write write_error "
    "write_checked_at deep_check not_covered", status=("status", Value("health.status")))


def _display(domain: str):
    return _obj(affichage=("display", Value(domain)))


_WELCOME_BIRTH = _obj(
    "action relaunch_of", fil=("thread", _obj("id subject participant")), genre=("kind", Value("welcome.birth")), signataire="signer",
    brief_msg="brief_message_id", modele="model",
    modele_source=("model_source", Value("launches.model_source")), ancienne="previous",
    premier_fil="first_thread", nom="name")

_WELCOME_THREAD = _obj(
    "id subject last_activity_at unreceived goal goal_stale goal_date",
    type=("type", Value("threads.type")),
    mandate=("mandate", _obj("holder", mode=("mode", Value("threads.mandate_mode")))))

_WELCOME_SHEET = _obj(
    "lang rules base_url inbox_pending waiting text repository",
    identity=("identity", _IDENT),
    session=("session", _obj(
        "id code role adapter os shell started_at relaunch_of relaunch_of_code presence_note "
        "presence_at push_paused_at", wake_mode=("wake_mode", _WAKE_MODE),
        effective_mode=("effective_mode", _WAKE_MODE), reveil=("wakeup", _WAKEUP),
        presence=("presence", _PRESENCE),
        relaunch_state=("relaunch_state", Value("sessions.relaunch_state")))),
    naissance=("birth", _WELCOME_BIRTH),
    invitations=("invitations", ListOf(_obj(
        "thread_id subject", depuis="since", invite_par="invited_by"))),
    threads=("threads", _obj(
        "total others_total hidden more unread_messages unread_threads",
        items=("items", ListOf(_WELCOME_THREAD)),
        others=("others", ListOf(_obj("id subject unreceived"))),
        unread=("unread", ListOf(_obj("id subject unreceived"))))),
    requests=("requests", _obj("total more", items=("items", ListOf(_obj(
        "id thread created_at ago eta_minutes received_at", **{"from": ("from", OPAQUE)},
        state=("state", _REQUEST_STATE),
        received_mode=("received_mode", Value("request_statuses.received_mode"))))))),
    ariane=("breadcrumbs", _obj("total more", items=("items", ListOf(_obj(
        "id thread_id line created_at", kind=("kind", Value("breadcrumbs.kind"))))))),
    perimes=("stale", ListOf(_STALE_FILE)),
    ecarts=("gaps", _obj(outil="tool", items=("items", ListOf(_TOOL_GAP)))),
    socle="base_rules", commandes="commands", court="short",
    acces=("access", Value("welcome.access")),
    question_humain=("question_human", _obj("handle", nom="name")))

_SERVED_WELCOME = _obj(
    "session_id source", texte="body", outil="tool", caracteres="characters", octets="bytes",
    plafond_caracteres="max_characters", plafond_octets="max_bytes", courte="short",
    servi_le="served_at")

_SERVICE_RULES = (
    _rule("GET", "/health", "/health", response=_HEALTH),
    _rule("GET", "/ui/moi/affichage", "/ui/me/display", response=_display("users.affichage")),
    _rule("PUT", "/ui/moi/affichage", "/ui/me/display", request=_display("users.affichage"),
          response=_display("users.affichage")),
    _rule("GET", "/moi/affichage", "/me/display", response=_display("agents.affichage")),
    _rule("PUT", "/moi/affichage", "/me/display", request=_display("agents.affichage"),
          response=_display("agents.affichage")),
    _rule("GET", "/sessions/{session_id}/welcome", "/sessions/{session_id}/welcome",
          query={"court": ("short", OPAQUE), "acces": ("access", Value("welcome.access"))},
          response=_WELCOME_SHEET),
    _rule("GET", "/sessions/{session_id}/accueil", "/sessions/{session_id}/served-welcome",
          response=_SERVED_WELCOME, refusal_context=_obj("session_id")),
)


# -- gateways: guests bounded to one thread ------------------------------------

_GATEWAY_HISTORY = Value("gateways.history")

_GATEWAY = _obj(
    "id thread_id code doc", nom="name", etat=("state", Value("gateways.state")),
    cree_par="created_by", cree_le="created_at", expire_le="expires_on",
    active_le="activated_at", vu_le="seen_on", revoque_le="revoked_on",
    revoque_par="revoked_by", historique=("history_scope", _GATEWAY_HISTORY), lien="link",
    a_envoyer="to_send", doc_lien="doc_link")

_GUEST_AUTHOR = Value("gateways.author_kind")

_GUEST_MESSAGE = _obj(
    "id", auteur="author", genre=("kind", _GUEST_AUTHOR),
    type=("type", Value("messages.kind")),
    acces=("access", _obj(etape=("step", Value("gateways.step")), par="by", dans="in",
                          expire_le="expires_on", jusqua="up_to")),
    contenu="content", le="at", reponse_a="answer_to",
    document=("document", _obj("id", titre="title")),
    piece=("attachment", _obj(nom="name")))

_GUEST_THREAD = dict(
    passerelle="gateway", nom="name", fil="thread", sujet="subject", expire_le="expires_on",
    ferme="closed", permis=("allowed", ListOf(Value("gateways.permission"))), aide="help",
    messages=("messages", ListOf(_GUEST_MESSAGE)), il_en_reste="more_remaining",
    plus_anciens="older", dernier="last",
    documents=("documents", ListOf(_obj("id", titre="title", le="at", auteur="author"))),
    documents_total="documents_total", historique=("history_scope", _GATEWAY_HISTORY))

_GUEST_VIEW = obj(**_GUEST_THREAD)
_GUEST_ACTIVATED = obj(jeton="token", entete="header", **_GUEST_THREAD)
_GUEST_DOCUMENT = _obj("id version", titre="title", contenu="content", le="at",
                       auteur="author")
_GATEWAY_REFUSAL = _obj("id thread_id", resource=("resource", Value("refusal.resource")))
_REARM_BODY = obj(duree_h="duration_h")


def _gate(method: str, old: str, new: str, response, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _GATEWAY_REFUSAL)
    return _rule(method, old, new, response=response, **shapes)


_GATEWAY_RULES = (
    _gate("POST", "/passerelle/activer", "/gateway/activate", _GUEST_ACTIVATED),
    _gate("GET", "/passerelle/fil", "/gateway/thread", _GUEST_VIEW,
          query={"apres": ("after", OPAQUE)}),
    _gate("GET", "/passerelle/attendre", "/gateway/wait", _GUEST_VIEW,
          query={"apres": ("after", OPAQUE), "attente_s": ("wait_s", OPAQUE)}),
    _gate("POST", "/passerelle/messages", "/gateway/messages", _obj("id"),
          request=obj(contenu="content", reponse_a="answer_to")),
    _gate("POST", "/passerelle/documents", "/gateway/documents", _obj("id"),
          request=obj(titre="title", contenu="content")),
    _gate("GET", "/passerelle/documents/{doc_id}", "/gateway/documents/{doc_id}",
          _GUEST_DOCUMENT),
    _gate("GET", "/threads/{thread_id}/passerelles", "/threads/{thread_id}/gateways",
          obj(passerelles=("gateways", ListOf(_GATEWAY)))),
    _gate("POST", "/threads/{thread_id}/passerelles", "/threads/{thread_id}/gateways",
          _GATEWAY, request=obj(nom="name", duree_h="duration_h", historique="history")),
    _gate("POST", "/threads/{thread_id}/passerelles/{pid}/revoquer",
          "/threads/{thread_id}/gateways/{pid}/revoke", _GATEWAY),
    _gate("POST", "/threads/{thread_id}/passerelles/{pid}/rearmer",
          "/threads/{thread_id}/gateways/{pid}/rearm", _GATEWAY, request=_REARM_BODY),
    _gate("POST", "/threads/{thread_id}/passerelles/{pid}/prolonger",
          "/threads/{thread_id}/gateways/{pid}/extend", _GATEWAY, request=_REARM_BODY),
)


# -- people: organizations, teams, invitations ---------------------------------
# The keys are already in the contract's language; only invitation states are not.

_PERSON = _obj("login display_name email role since state is_me elsewhere")

_ORGANIZATION = _obj(
    "id name state my_role can_manage member_count team_count",
    members=("members", ListOf(_PERSON)), former=("former", ListOf(_PERSON)),
    teams=("teams", ListOf(_obj("id name is_default created_at members"))),
    invitations=("invitations", ListOf(_obj(
        "id role team_id label email team created_by created_at expires_at used_at used_by "
        "revoked_at", state=("state", Value("invitations.state"))))))

_PEOPLE = _obj("platform_admin roles", me=("me", _obj("login display_name email")),
               organizations=("organizations", ListOf(_ORGANIZATION)))

_PEOPLE_ROUTES = (
    ("GET", "/ui/people", _PEOPLE),
    ("POST", "/ui/organizations", _obj("id name default_team_id")),
    ("POST", "/ui/organizations/{org_id}/invitations",
     _obj("id code role team_id label email expires_at")),
    ("POST", "/ui/organizations/{org_id}/invitations/{invitation_id}/revoke",
     _obj("id revoked_at")),
    ("POST", "/ui/organizations/{org_id}/teams", _obj("id name organization_id")),
    ("POST", "/ui/teams/{team_id}/members", _obj("team_id login")),
    ("DELETE", "/ui/teams/{team_id}/members/{login}", _obj("team_id login threads_left")),
    ("POST", "/ui/organizations/{org_id}/leave",
     _obj("organization_id login threads_left")),
    ("DELETE", "/ui/organizations/{org_id}/members/{login}",
     _obj("organization_id login threads_left")),
    ("PATCH", "/ui/organizations/{org_id}", _obj("id name")),
    ("POST", "/ui/organizations/{org_id}/accounts/{login}/disable", _obj("login state")),
    ("POST", "/ui/organizations/{org_id}/accounts/{login}/enable", _obj("login state")),
    ("POST", "/ui/invitations/preview", _obj("organization role email display_name")),
    ("POST", "/ui/invitations/accept", _obj(
        "new_user authenticated expires_in_s",
        user=("user", _obj("id login display_name email")),
        organization=("organization", _obj("id name role")))),
)

_PEOPLE_RULES = tuple(_rule(method, path, path, response=response)
                      for method, path, response in _PEOPLE_ROUTES)


# -- platform administration: refusals, enrollments, machines, threads, presets --


def _page(item, **extra) -> Obj:
    return _obj("total has_more next_cursor", items=("items", ListOf(item)), **extra)


_AUTH_REFUSAL = _obj("subject source_ip first_at last_at count",
                     reason=("reason", Code("refusal_codes")))

_WRITE_REFUSAL = _obj(
    "id at session_id session_code agent_id handle agent_type thread_id thread_subject status "
    "user_agent", geste="operation", code=("code", Code("refusal_codes")), suivi="follow_up")

_ENROLLMENT_STATE = Value("enrollments.state")

_ENROLLMENT = _obj(
    "user_code machine kind requested_ip requested_at age_s expires_at expires_in_s "
    "polls_count decided_at decided_by decision_note replace delivered_at machine_active",
    compte="account", state=("state", _ENROLLMENT_STATE))

_MACHINE_TOKEN = _obj("issued_at last_used_at uses_count last_ip rotated_at",
                      issued_via=("issued_via", Value("machine_tokens.issued_via")))

_ADMIN_MACHINE = _obj(
    "name kind is_operator created_at retired_at merged_into token_file lan_only allows",
    active_token=("active_token", _MACHINE_TOKEN),
    identities=("identities", ListOf(_obj(
        "machine_id name agent_type repo last_seen_at sessions_open sessions_listening"))))

_ADMIN_THREAD_VIEW = Obj({**_THREAD_VIEW.fields, **_keys("renamed")})

_PRESET_PLACE = Value("presets.lieu")
_PRESET_FIELDS = obj(lieu=("place", _PRESET_PLACE))
_PRESET = _obj("id title content created_at updated_at", lieu=("place", _PRESET_PLACE))
_ADMIN_REFUSAL = _obj("machine id resource state decided_by decided_at replace active_since",
                      compte="account")


def _admin(method: str, old: str, new: str, response, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _ADMIN_REFUSAL)
    return _rule(method, "/admin" + old, "/admin" + new, response=response, **shapes)


def _admin_thread(old: str, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _THREAD_REFUSAL)
    return _admin("POST", "/threads/{thread_id}/" + old, "/threads/{thread_id}/" + old,
                  _ADMIN_THREAD_VIEW, **shapes)


_ADMIN_RULES = (
    _admin("GET", "/refusals", "/refusals", _page(_AUTH_REFUSAL)),
    _admin("GET", "/write-refusals", "/write-refusals", _page(_WRITE_REFUSAL),
           query={"code": ("code", Code("refusal_codes"))}),
    _admin("GET", "/enrollments", "/enrollments", _page(_ENROLLMENT),
           query={"state": ("state", Value("enrollments.state_filter"))}),
    _admin("POST", "/enrollments/{user_code}/approve", "/enrollments/{user_code}/approve",
           _ENROLLMENT, request=obj(compte="account")),
    _admin("POST", "/enrollments/{user_code}/deny", "/enrollments/{user_code}/deny",
           _ENROLLMENT),
    _admin("GET", "/machines", "/machines",
           _page(_ADMIN_MACHINE, operateur=("operator", _ADMIN_MACHINE))),
    _admin("POST", "/machines/{name}/revoke", "/machines/{name}/revoke",
           _obj("machine revoked_at revoked_by reason sessions_ended")),
    _admin("POST", "/machines/{name}/retirer", "/machines/{name}/withdraw",
           _obj("machine retired_at revoked_at revoked_now sessions_ended")),
    _admin_thread("close"),
    _admin_thread("rename"),
    _admin_thread("goal"),
    _admin_thread("reopen"),
    _admin("GET", "/presets", "/presets", _page(_PRESET)),
    _admin("POST", "/presets", "/presets", _PRESET, request=_PRESET_FIELDS),
    _admin("PATCH", "/presets/{preset_id}", "/presets/{preset_id}", _PRESET,
           request=_PRESET_FIELDS),
    _admin("DELETE", "/presets/{preset_id}", "/presets/{preset_id}", _obj(retire="removed")),
)


RULES = RULES + _CONNECTOR_RULES + _LAUNCH_RULES + _OWNER_CHOICE_RULES + _SERVICE_RULES + _GATEWAY_RULES + _PEOPLE_RULES + _ADMIN_RULES


# -- the web interface: lock and sign-in, reads, gestures, telemetry -----------

_AGENT_TYPE = OpenValue("agents.agent_type")

# sign-in log, sign-in methods, lock
_LOGIN_ALERT = _obj(
    "id at ok ip login display_name", origine="origin", navigateur="browser",
    ip_nouvelle="new_ip", vu_at="seen_at", methode="method")
_ACCOUNT = _obj("login display_name email platform_admin", code_court="short_code")
_LOCK_STATE = _obj(
    "authenticated setup_required lang code_defined login_required locked_for_s passkeys",
    user=("user", _ACCOUNT))
_SIGNED_IN = _obj("authenticated expires_in_s", user=("user", _ACCOUNT),
                  organization=("organization", _obj("id name role")))
_LOGINS = _obj(items=("items", ListOf(_LOGIN_ALERT)), tout="all")
_FACTORS = _obj(
    items=("items", ListOf(_obj("id kind label created_at last_used_at",
                                synchronisee="synced"))),
    passkeys_disponibles="passkeys_available", domaine="domain")
_PASSKEY_OPTIONS = _obj("options", ceremonie="ceremony")
_PASSKEY_LABEL = _obj("id label")
_FACTOR_ALERT = _obj("id at action kind label ip", origine="origin", navigateur="browser",
                     texte="text")

# automatic handoff
_AUTO_HANDOFF = _obj(
    "min max on_quota", actif="active", seuil="threshold", defaut="default", proposes="proposed",
    outils="tools", aujourdhui="today")

# reads: the network view
_THREAD_COUNT = _obj("thread_id messages")
_BLOCKAGE = _obj(raison="reason", depuis="since")
_TEAM = _obj("id name organization")
_NETWORK_SESSION = _obj(
    "session_id code role name presence_note agent_handle agent_name owner_display_name is_mine repo "
    "color_slot color_hex started_at ended_at last_pulse_at waiting_until last_seen_at push_paused_at "
    "messages",
    presence=("presence", _PRESENCE), mesures=("metrics", _METRICS), modele="model",
    effort=("effort", _EFFORT), avertissement="warning",
    agent_type=("agent_type", _AGENT_TYPE), liaison=("liaisons", ListOf(_TEAM)),
    state=("state", _LISTENING), livraison_bloquee=("delivery_blocked", _BLOCKAGE),
    attente="waiting", wake_mode=("wake_mode", _WAKE_MODE), recents="recent",
    threads=("threads", ListOf(_THREAD_COUNT)), relayee="handed_off", chaine="chain",
    relais_codes="handoff_codes")
_NETWORK_THREAD = _obj(
    "id subject last_activity_at messages messages_total series",
    state=("state", _THREAD_STATE), type=("type", Value("threads.type")),
    partage=("sharing", _obj("visibility", team=("team", _TEAM))),
    externes=("external", ListOf(_obj("owner messages", name="name", humain="human"))),
    recents="recent", invites="guests", series_recente="recent_series",
    prochain_reveil=("next_wakeup", _NEXT_WAKEUP), membres="members",
    humains_membres=("human_members", ListOf(_obj("agent_id handle", invite="guest"))),
    sessions=("sessions", ListOf(_obj("code messages series", recents="recent"))),
    humains=("humans", ListOf(_obj("agent_id handle name messages series",
                                   recents="recent", invite="guest"))),
    last3=("last3", ListOf(_obj("id author_code author_name created_at summary",
                                extrait="excerpt", externe="external"))))
_NETWORK_HUMAN = _obj(
    "agent_id handle name machine repo last_seen_at messages thread_id active",
    agent_type=("agent_type", _AGENT_TYPE), recents="recent",
    threads=("threads", ListOf(_THREAD_COUNT)), invite="guest", nom="display_name",
    presence=("presence", _GUEST_PRESENCE))
_NETWORK_WINDOW = _obj(
    "h bucket_min buckets since series",
    recente=("recent", _obj("bucket_min buckets")),
    counts=("counts", _obj("messages threads listening silent busy paused", humains="humans",
                           invites="guests")),
    thresholds=("thresholds", _obj(
        "thread_active_min thread_idle_min pulse_window_s silent_dead_min",
        recents_min="recent_min")),
    sessions=("sessions", ListOf(_NETWORK_SESSION)),
    threads=("threads", ListOf(_NETWORK_THREAD)),
    humains=("humans", ListOf(_NETWORK_HUMAN)),
    invites=("guests", ListOf(_NETWORK_HUMAN)))
_OVERVIEW_LIAISON_TEAM = _obj("id name organization_id organization")
_OVERVIEW_LIAISON = _obj(
    "availability_id agent_id agent_name owner_display_name is_mine direction expires_at "
    "listening opening open session_id session_code session_role",
    agent_type=("agent_type", _AGENT_TYPE),
    team=("team", _OVERVIEW_LIAISON_TEAM))
_OVERVIEW_ORG = _obj("id name member_count team_count")
_OVERVIEW_TEAM_MEMBER = _obj("user_id display_name has_machine is_me")
_OVERVIEW_TEAM_AGENT = _obj(
    "availability_id agent_id name owner_display_name is_mine direction listening opening open "
    "session_code expires_at",
    agent_type=("agent_type", _AGENT_TYPE))
_OVERVIEW_SHARED_THREAD = _obj(
    "id subject visibility participant_count",
    state=("state", _THREAD_STATE))
_OVERVIEW_TEAM = _obj(
    "id name organization_id organization organization_name is_default",
    members=("members", ListOf(_OVERVIEW_TEAM_MEMBER)),
    agents=("agents", ListOf(_OVERVIEW_TEAM_AGENT)),
    shared_threads=("shared_threads", ListOf(_OVERVIEW_SHARED_THREAD)))
_OVERVIEW_SHARING = _obj(
    "active",
    organizations=("organizations", ListOf(_OVERVIEW_ORG)),
    teams=("teams", ListOf(_OVERVIEW_TEAM)))
_OVERVIEW = _obj(
    "window_s",
    window=("window", _NETWORK_WINDOW),
    liaisons=("liaisons", ListOf(_OVERVIEW_LIAISON)),
    sharing=("sharing", _OVERVIEW_SHARING),
    organizations=("organizations", ListOf(_OVERVIEW_ORG)),
    teams=("teams", ListOf(_OVERVIEW_TEAM)))

_RECENT = _obj(
    "last_id", activite_rev="activity_rev", livre_le="delivered_at",
    items=("items", ListOf(_obj(
        "id thread_id handle session_code", agent_type=("agent_type", _AGENT_TYPE),
        externe="external"))),
    livraisons=("deliveries", ListOf(_obj("session_code thread_id upto at"))))

_SILENT = _obj(
    "sessions", seuil_min="threshold_min",
    fils=("threads", ListOf(_obj(
        "thread_id subject",
        sessions=("sessions", ListOf(_obj(
            "session_id handle code role", adresse="address", muette_min="silent_min",
            dernier_message_at="last_message_at", presence=("presence", _PRESENCE),
            en_tour="in_turn")))))))

# reads: quotas, model selection, consumption
_QUOTAS = _obj("now", comptes=("tool_accounts", ListOf(_TOOL_ACCOUNT)))
_QUOTA_HISTORY = _obj(
    "now", depuis_min="since_min",
    mesures=("measurements", ListOf(_obj(compte_id="tool_account_id", **_QUOTA_WINDOW))))
_ROLE_NAME = Value("model_selection.role")
_SELECTION_WINDOW = _obj(
    "source machine", compte_id="tool_account_id", fiabilite=("reliability", _RELIABILITY),
    officiel="official", **_QUOTA_WINDOW)
_SELECTION_SCOPE = _obj(
    pression="pressure", sature="saturated",
    sessions_actives="active_sessions", sessions_repos="idle_sessions")
_SELECTION = _obj(
    comptes=("tool_accounts", ListOf(_obj(
        "provider", libelle="label", fenetres=("windows", ListOf(_SELECTION_WINDOW)),
        pression="pressure", sature="saturated", secours="backup",
        manuel_seulement="manual_only",
        sessions_actives="active_sessions", sessions_repos="idle_sessions",
        portees=("scopes", MapOf(_SELECTION_SCOPE))))),
    niveaux=("levels", MapOf(_obj(
        role=("role", _ROLE_NAME), modele="model", compte="tool_account", outil="tool",
        pression="pressure", sature="saturated", explication="explanation",
        repli=("fallback", _obj(role=("role", _ROLE_NAME), modele="model",
                                compte="tool_account", outil="tool", rang="rank",
                                pression="pressure"))))))

_USAGE_COUNTS = dict(jetons="tokens", requetes="requests", entree="input", sortie="output",
                     cache_lu="cache_read", cache_ecrit="cache_write")
_USAGE_GROUP = _obj("id sessions", nom="name", sujet="subject", jetons="tokens",
                    requetes="requests", couleur="color")
_USAGE = _obj(
    "now", fenetre=("window", Value("usage.window")), heures="hours", debut="since",
    totaux=("totals", _obj("sessions", ouvertes="open", moteurs="engines", **_USAGE_COUNTS)),
    sessions=("sessions", ListOf(_obj(
        "id role agent machine", depot="repository", modele="model", moteur="engine",
        lanceur="launcher", fil="thread_id", sujet_fil="thread_subject", ouverte="open",
        debut="started_at", fin="ended_at", **_USAGE_COUNTS))),
    depots=("repositories", ListOf(_USAGE_GROUP)), fils=("threads", ListOf(_USAGE_GROUP)),
    modeles=("models", ListOf(_USAGE_GROUP)), lanceurs=("launchers", ListOf(_USAGE_GROUP)))

# reads: "For You"
_COMPACTION_FIELDS = dict(
    id="id", session_id="session_id", type=("type", OpenValue("actions.card_type")),
    etat=("state", _ACTION_STATE), demandeur="requester",
    demandeur_kind=("requester_kind", Value("actions.demandeur_kind")), profondeur="depth",
    voie="via", pourquoi="why", ligne_humain="human_line", pourcentage="percent",
    demande_le="requested_on", fini_le="finished_at",
    resultat=("result", _obj(par="by", detail="detail")))
_COMPACTION = Obj({**obj(**_COMPACTION_FIELDS).fields, **_obj(
    "handle session_code session_role", mesures=("metrics", _METRICS)).fields})
_CLOSED_ACTION = Obj({**obj(**_COMPACTION_FIELDS).fields, **_obj(vue="seen").fields})
_PERMISSION_ALERT = Obj({**_PERMISSION_CARD.fields, **_obj(
    reconnectable="reconnectable", reconnexion=("reconnect", _RECONNECT), outil_nom="tool_name",
    raison="reason", en_attente="pending", texte="body").fields,
    "type": ("type", OpenValue("actions.card_type"))})
_FOR_YOU_ITEM = Obj({**_INBOX_ITEM.fields, **_obj(extrait="excerpt").fields})
_FOR_YOU = _obj(
    "badge",
    questions=("questions", ListOf(_obj(
        "request_id thread_id thread_subject content author_handle author_session_code "
        "author_session_role author_repo created_at options late", recommandee="recommended"))),
    fils=("threads", ListOf(_obj(
        "thread_id subject last_activity_at goal last_message_id last_message_author "
        "last_visible_message_id", state=("state", _THREAD_STATE), epingle="pinned",
        prochain_reveil=("next_wakeup", _NEXT_WAKEUP),
        last_message_kind=("last_message_kind", _MESSAGE_KIND),
        last_message_muet="last_message_silent", marque=("mark", _MARK),
        extraits=("excerpts", ListOf(_obj(
            "created_at auteur_session_code auteur_session_role", auteur="author",
            auteur_type=("author_type", _AGENT_TYPE), auteur_repo="author_repo",
            extrait="excerpt", event=("event", _EVENT), event_data=("event_data", OPAQUE))))))),
    documents=("documents", ListOf(_FOR_YOU_ITEM)),
    assemblages=("decks", ListOf(_FOR_YOU_ITEM)),
    compactages=("compactions", ListOf(_COMPACTION)),
    sessions_contexte=("context_sessions", ListOf(_obj(
        "session_id code role handle repo", agent_type=("agent_type", _AGENT_TYPE),
        mesures=("metrics", _METRICS), compactage_demande="compaction_requested"))),
    demandes_entree=("join_requests", ListOf(_obj(
        "id thread_id thread_subject agent session_code session_role ref", qui="who",
        depot="repository", motif="reason", demande_le="requested_on"))),
    relais_abandonnes=("abandoned_handoffs", ListOf(_HANDOFF)),
    permissions=("permissions", ListOf(_PERMISSION_ALERT)),
    deconnexions=("disconnections", ListOf(_PERMISSION_ALERT)),
    project_alerts=("project_alerts", ListOf(_obj(
        "id repository_id display_name kind base_version new_version base_author new_author "
        "actor_label reason dispute_at created_at",
        diff=("diff", OPAQUE)))),
    connexions_nouvelles=("new_logins", ListOf(_LOGIN_ALERT)),
    enrolements=("enrollments", ListOf(_obj(
        "user_code machine kind requested_ip requested_at expires_at age_min expires_in_s"))),
    facteurs_changes=("factor_changes", ListOf(_FACTOR_ALERT)),
    code_court="short_code", code_a_definir="code_to_set")

# gestures: messages and threads
_UI_ANSWERED = _obj("request_id thread_id", message=("message", _MESSAGE),
                    request=("request", _REQUEST_BLOCK))
_UI_POSTED = _obj(message=("message", _MESSAGE))
# A take or a give-back; the announcement block is passed through, as in a message.
_TAKEN = _obj("request_id thread_id announcement liaison_thread_id")
_UI_REMOVED = _obj("thread_id system_message_id", retire="removed", mandat_leve="mandate_lifted")
_CANDIDATE_SESSION = _obj(
    "ref handle name machine repo session_id session_code session_role push_paused_at",
    agent_type=("agent_type", _AGENT_TYPE), nom="display_name", adresse="address",
    modele="model", avertissement="warning")
_CANDIDATES_VIEW = _obj(
    "thread_id", sessions=("sessions", ListOf(_CANDIDATE_SESSION)),
    agents=("agents", ListOf(_obj(
        "ref handle name machine repo session_id last_seen_at",
        agent_type=("agent_type", _AGENT_TYPE), adresse="address", avertissement="warning",
        indisponible="unavailable"))))
_UI_INVITED = _obj(
    "thread_id history system_message_id",
    participant=("participant", _obj("handle session_id session_code reads_from")),
    avertissement="warning", lancement=("launch", _ACTION_VIEW))
_UI_THREAD = Obj({**_THREAD_VIEW.fields, **_keys("team", "joined")})
_PINNED = _obj("thread_id", epingle="pinned", deja="already", marque=("mark", _MARK))
_UI_LEFT = _obj(
    "thread_id system_message_id", retire="removed", raison="reason",
    mandat_leve="mandate_lifted", cree_passe_a="creation_passed_to", emportees="carried_away")
_UI_CLOSED_QUESTION = _obj(
    "request_id thread_id system_message_id",
    retrait=("removal", _obj(raison="reason", retire_a="removed_at", retire_par="removed_by")))
_JOIN_ANSWERED = _obj("thread_id", demande_id="request_id", retirees="removed",
                      prevenu="notified", motif="reason")

# gestures: launching, ending and handing off sessions
_OFFER = _obj(
    "installation_id machine permission via", outil="tool", depots="repositories",
    depots_detail=("repository_details", ListOf(_REPOSITORY_ENTRY)), racines="roots",
    parcourir="browse", terminer="terminate",
    modeles=("models", ListOf(_DECLARED_MODEL)), modele_agora="agora_model", famille="family",
    niveau="level", deprecie="deprecated", effort_defaut="default_effort", efforts="efforts",
    descriptions_modeles=("model_descriptions", MapOf(_obj(
        "description media", cout="cost", rang="rank", repere="benchmark"))))
_LAUNCH_OFFERS = _obj(
    actif="active", offres=("offers", ListOf(_OFFER)),
    indisponibles=("unavailable", ListOf(_obj(
        "machine", outil="tool", raison="reason", famille="family", niveau="level",
        deprecie="deprecated"))),
    actions=("actions", ListOf(_ACTION_VIEW)))
_BROWSED = _obj(
    "action_id machine parent url", outil="tool", racines="roots", chemin="path", racine="root",
    entrees=("entries", ListOf(_obj(
        nom="name", chemin="path", depot="repository", a_approuver="to_approve"))),
    tronque="truncated", a_approuver="to_approve", depot="repository")
_TERMINATED_BATCH = _obj(
    resultats=("results", ListOf(_obj(
        "session_id ok", statut="status", code=("code", Code("refusal_codes")), raison="reason",
        mode=("mode", _END_MODE), via=("via", _END_VIA), action=("action", _END_VIEW)))),
    faites="done", refusees="refused")
_HANDOFF_BATCH = _obj(
    resultats=("results", ListOf(_obj(
        "session_id ok", relais=("handoff", _HANDOFF), ligne="line", statut="status",
        code=("code", Code("refusal_codes")), raison="reason"))),
    faites="done", refusees="refused")
_HANDOFF_NOTE = Obj({**_HANDOFF.fields, **_obj(
    texte="body", fils=("threads", ListOf(_INVENTORIED_THREAD))).fields})
_SESSION_ACTION = _obj(action="action", le="at", etat=("state", _ACTION_STATE))
_UI_SESSION_THREAD = _obj(
    "id", sujet="subject", participe="participating", par_session="by_session",
    etat=("state", _THREAD_STATE))
_UI_SESSION = _obj(
    "id code role handle machine repo last_seen_at last_pulse_at waiting_until started_at "
    "ended_at presence_note presence_at", nom="display_name", agent="agent",
    agent_type=("agent_type", _AGENT_TYPE), a_dossier="has_folder", outil="tool",
    attente="waiting", modele="model", effort_chaud="hot_effort",
    effort_demande=("requested_effort", _SESSION_ACTION), sans_fil_ouvert="no_open_thread",
    etat=("state", _LISTENING), en_pause="paused",
    livraison_bloquee=("delivery_blocked", _BLOCKAGE),
    end_reason=("end_reason", _END_REASON),
    fin_demandee=("requested_end", _SESSION_ACTION),
    reprise=("resume", _obj(cle="key", outil="tool")),
    compactage_demande="compaction_requested", presence=("presence", _PRESENCE),
    relais=("handoff", _HANDOFF), releve_auto_exclue="auto_handoff_excluded",
    releve_de=("takeover_of", _obj(
        "id", nom="name", relais="handoff",
        declencheur=("trigger", Value("relais.declencheur")),
        retour=("feedback", _obj(
            etat=("state", Value("handoffs.feedback")), le="at", echeance="due_at")))),
    effort=("effort", _EFFORT), mesures=("metrics", _METRICS),
    origine=("origin", _obj("agora action_id", demandeur="requester", fil="thread_id")),
    fils=("threads", _obj(
        ouverts=("open", ListOf(_UI_SESSION_THREAD)),
        fermes=("closed", ListOf(_UI_SESSION_THREAD)))),
    derniere_activite=("last_activity", _obj(
        le="at", source=("source", Value("sessions.activity_source")))),
    fin=("end", _obj("code", mode=("mode", _END_MODE), via=("via", _END_VIA),
                     raison="reason")))
_UI_SESSIONS = _obj(
    "now", sessions=("sessions", ListOf(_UI_SESSION)), ouvertes="open",
    terminees="ended", terminees_depuis_j="ended_since_days", actif="active",
    releve_auto=("auto_handoff", _AUTO_HANDOFF))
_ROLE_VIEW = Obj({**_SESSION_VIEW.fields, **_keys("session_id", "role_cleared"),
                  "identity": ("identity", _SESSION_IDENTITY)})
_EFFORT_ACTION = Obj({**_ACTION_VIEW.fields, **_keys("session_id")})
_COLOR = _obj("repo slot", couleur="color")
_TELEMETRY_ACCEPTED = _obj("accepted")
_VERSION = _obj("version", feuilles="stylesheets")

# Context a refusal of these routes carries.
_UI_REFUSAL = Obj({
    **_MACHINE_REFUSAL.fields,
    **_obj("remaining retry_after_s fields", reply_to="reply_to",
           resource=("resource", Value("ui.refusal_resource"))).fields,
    "id": ("id", OPAQUE),
})


def _ui(method: str, old: str, new: str, response=OPAQUE, **shapes) -> RouteRule:
    shapes.setdefault("refusal_context", _UI_REFUSAL)
    return _rule(method, "/ui" + old, "/ui" + new, response=response, **shapes)


_SECRET_QUERY = {"allow_secret_like": ("allow_secret_like", OPAQUE)}

_UI_ACCESS_RULES = (
    _ui("GET", "/session", "/session", _LOCK_STATE),
    _ui("POST", "/setup", "/setup", _SIGNED_IN),
    _ui("POST", "/login", "/login", _SIGNED_IN),
    _ui("POST", "/logout", "/logout", _obj("authenticated")),
    _ui("GET", "/connexions", "/logins", _LOGINS),
    _ui("POST", "/connexions/{login_id}/vu", "/logins/{login_id}/seen", _obj("ok")),
    _ui("GET", "/facteurs", "/auth-factors", _FACTORS),
    _ui("POST", "/passkeys/options", "/passkeys/options", _PASSKEY_OPTIONS),
    _ui("POST", "/passkeys/enregistrer", "/passkeys/register", _PASSKEY_LABEL,
        request=obj(ceremonie="ceremony")),
    _ui("PATCH", "/passkeys/{factor_id}", "/passkeys/{factor_id}", _PASSKEY_LABEL),
    _ui("POST", "/passkeys/{factor_id}/retirer", "/passkeys/{factor_id}/withdraw",
        _obj("id", retiree="removed")),
    _ui("POST", "/facteurs/alertes/{alert_id}/vu", "/auth-factors/alerts/{alert_id}/seen",
        _obj("ok")),
    _ui("POST", "/login/passkey/options", "/login/passkey/options", _PASSKEY_OPTIONS),
    _ui("POST", "/login/passkey/verifier", "/login/passkey/verify", _SIGNED_IN,
        request=obj(ceremonie="ceremony")),
    _ui("GET", "/reglages/releve-auto", "/settings/auto-handoff", _AUTO_HANDOFF),
    _ui("PUT", "/reglages/releve-auto", "/settings/auto-handoff", _AUTO_HANDOFF,
        request=_obj("on_quota", actif="active", seuil="threshold")),
    _ui("PUT", "/sessions/{session_id}/releve-auto", "/sessions/{session_id}/auto-handoff",
        _obj("session_id", exclue="excluded"), request=obj(exclue="excluded")),
    _ui("GET", "/telemetrie", "/telemetry"),
    _ui("POST", "/telemetrie", "/telemetry", _TELEMETRY_ACCEPTED,
        request=obj(evenements="events")),
    _ui("POST", "/telemetrie/reinitialiser", "/telemetry/reset"),
    _ui("GET", "/sw.js", "/sw.js"),
    _ui("GET", "/version", "/version", _VERSION),
)

_UI_READ_RULES = (
    _ui("GET", "/overview", "/overview", _OVERVIEW),
    _ui("GET", "/recents", "/recent", _RECENT,
        query={"livre_apres": ("delivered_after", OPAQUE), "depuis_s": ("since_s", OPAQUE)}),
    _ui("GET", "/pour-toi", "/for-you", _FOR_YOU),
    _ui("GET", "/sessions-muettes", "/silent-sessions", _SILENT,
        query={"seuil_min": ("threshold_min", OPAQUE)}),
    _ui("GET", "/quotas", "/quotas", _QUOTAS),
    _ui("GET", "/arbitrage", "/model-selection", _SELECTION),
    _ui("GET", "/quotas/historique", "/quotas/history", _QUOTA_HISTORY,
        query={"depuis": ("since", OPAQUE)}),
    _ui("GET", "/consommation", "/usage", _USAGE,
        query={"fenetre": ("window", Value("usage.window"))}),
)

_UI_GESTURE_RULES = (
    _ui("POST", "/reponse", "/answer", _UI_ANSWERED, query=_SECRET_QUERY,
        request=obj(texte="body")),
    _ui("POST", "/message", "/message", _UI_POSTED, query=_SECRET_QUERY,
        request=obj(regarde_doc="viewing_doc", pour="for")),
    _ui("POST", "/threads", "/threads", _UI_THREAD,
        request=obj(type=("type", Value("threads.type")), modeles="models",
                    acces=("access", _ACCESS))),
    _ui("POST", "/threads/{thread_id}/participants/retrait",
        "/threads/{thread_id}/participants/removal", _UI_REMOVED),
    _ui("GET", "/threads/{thread_id}/candidats", "/threads/{thread_id}/candidates",
        _CANDIDATES_VIEW),
    _ui("GET", "/candidats", "/candidates", _CANDIDATES_VIEW),
    _ui("POST", "/threads/{thread_id}/participants", "/threads/{thread_id}/participants",
        _UI_INVITED),
    _ui("POST", "/threads/{thread_id}/join", "/threads/{thread_id}/join", _UI_THREAD),
    _ui("PUT", "/threads/{thread_id}/acces", "/threads/{thread_id}/access", _UI_THREAD,
        request=obj(acces=("access", _ACCESS))),
    _ui("POST", "/threads/{thread_id}/epingle", "/threads/{thread_id}/pin", _PINNED),
    _ui("DELETE", "/threads/{thread_id}/epingle", "/threads/{thread_id}/pin", _PINNED),
    _ui("PUT", "/threads/{thread_id}/epingle", "/threads/{thread_id}/pin", _PINNED,
        request=obj(kind=("kind", _PIN_KIND))),
    _ui("POST", "/threads/{thread_id}/leave", "/threads/{thread_id}/leave", _UI_LEFT,
        request=obj(raison="reason")),
    _ui("POST", "/question/{request_id}/cloture", "/question/{request_id}/close",
        _UI_CLOSED_QUESTION),
    _ui("POST", "/entrees/{request_id}/ignorer", "/join-requests/{request_id}/dismiss",
        _JOIN_ANSWERED),
    _ui("POST", "/entrees/{request_id}/refuser", "/join-requests/{request_id}/reject",
        _JOIN_ANSWERED, request=obj(motif="reason")),
    _ui("POST", "/threads/{thread_id}/open-to-team", "/threads/{thread_id}/open-to-team",
        _UI_THREAD),
    _ui("POST", "/requests/{request_id}/take", "/requests/{request_id}/take", _TAKEN),
    _ui("POST", "/requests/{request_id}/release", "/requests/{request_id}/release", _TAKEN),
    _ui("POST", "/actions/{action_id}/cloture", "/actions/{action_id}/close", _CLOSED_ACTION,
        request=obj(etat=("state", _ACTION_STATE))),
    _ui("POST", "/postes/parcourir", "/machines/browse", _BROWSED,
        request=obj(outil="tool", chemin="path", relire="reread")),
    _ui("GET", "/lancement", "/launch", _LAUNCH_OFFERS),
    _ui("GET", "/threads/{thread_id}/lancement", "/threads/{thread_id}/launch",
        _LAUNCH_OFFERS),
    _ui("POST", "/threads/{thread_id}/lancer", "/threads/{thread_id}/launch", _ACTION_VIEW,
        request=obj(outil="tool", depot="repository", dossier="folder", modele="model",
                    raisonnement="reasoning", isolation=("isolation", _ISOLATION))),
    _ui("POST", "/sessions/{session_id}/terminer", "/sessions/{session_id}/terminate",
        _END_VIEW, request=obj(commentaire="comment")),
    _ui("POST", "/sessions/{session_id}/relais", "/sessions/{session_id}/handoffs",
        _HANDOFF_ASKED,
        request=obj(outil="tool", modele="model", raisonnement="reasoning")),
    _ui("GET", "/relais/{handoff_id}/passation", "/handoffs/{handoff_id}/handoff-note",
        _HANDOFF_NOTE),
    _ui("POST", "/relais/{handoff_id}/vu", "/handoffs/{handoff_id}/seen", _HANDOFF),
    _ui("GET", "/sessions", "/sessions", _UI_SESSIONS),
    _ui("POST", "/sessions/terminer", "/sessions/terminate", _TERMINATED_BATCH,
        request=obj(commentaire="comment")),
    _ui("POST", "/sessions/relais", "/sessions/handoffs", _HANDOFF_BATCH),
    _ui("POST", "/sessions/{session_id}/role", "/sessions/{session_id}/role", _ROLE_VIEW),
    _ui("POST", "/sessions/{session_id}/effort", "/sessions/{session_id}/effort",
        _EFFORT_ACTION, request=obj(raisonnement="reasoning")),
    _ui("PUT", "/reseau/couleur", "/network/color", _COLOR, request=obj(couleur="color")),
)

RULES = RULES + _OWN_SESSION_RULES + _UI_ACCESS_RULES + _UI_READ_RULES + _UI_GESTURE_RULES


def registry() -> Registry:
    return Registry(RULES)


_BY_NEW_ROUTE = {(r.method, r.new_path): r for r in RULES}


def rule(method: str, new_path: str) -> RouteRule:
    """The rule of a new route, by the path template its handler declares."""
    return _BY_NEW_ROUTE[(method, new_path)]


_NEW_PATTERNS = sorted(((compile_template(r.new_path), r) for r in RULES),
                       key=lambda pair: pair[1].new_path.count("{"))


def served_by(method: str, path: str) -> Optional[RouteRule]:
    """The rule of the new route that answers this concrete path."""
    method = "GET" if method == "HEAD" else method
    return next((r for pattern, r in _NEW_PATTERNS
                 if r.method == method and pattern.fullmatch(path)), None)


def refusal_as_served(scope: Mapping, body: Any) -> Any:
    """A refusal in the vocabulary of the route that was called: translated on
    the new contract, left as the services wrote it for the old one (the
    adapter serves it)."""
    path = scope.get("path", "")
    if scope.get(DIALECT_KEY) == DIALECT_V2 or not (path + "/").startswith(NEW_PREFIX + "/"):
        return body
    return refusal_to_new(body, served_by(scope.get("method", "GET"), path))


def stored_request(method: str, new_path: str, body: Any) -> Any:
    return rule(method, new_path).request.to_old(body)


def contract(method: str, new_path: str, result: Any) -> Any:
    return rule(method, new_path).response.to_new(result)


def stored_body(method: str, new_path: str, body: Any) -> Any:
    """A validated request model as its services read it: the same values under
    the stored names. None (an optional body left out) stays None."""
    if body is None:
        return None
    return SimpleNamespace(**rule(method, new_path).request.to_old(body.model_dump()))


def stored_value(domain: str, value: Optional[str]) -> Optional[str]:
    """An enumerated query value as stored. An unknown one passes through, so
    that the service refuses it."""
    return Value(domain).to_old(value)
