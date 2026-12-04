"""The WebAuthn ceremonies of passkeys, through the `webauthn` library
(py_webauthn): the standard library does not verify an ECDSA signature, and
writing it ourselves would be the riskiest choice. The rules are pure
(`domain/passkeys.py`); the reads and writes, in `db/personnes/connexion.py`;
the routes, in `routes/ui/passkeys.py`.

The library is imported at the first ceremony: absent (a service copy whose
venv does not yet have its dependencies), passkeys are simply unavailable
(`bibliotheque()` returns None, the screen does not show the button) and the
code works as before.
"""

from __future__ import annotations

import importlib
import json
import logging
from typing import Optional

from ..domain import passkeys as dp

logger = logging.getLogger(__name__)

RP_NAME = "Agora"
_MISSING = object()
_lib = None


def library():
    """The `webauthn` module, or None if not installed (logged once)."""
    global _lib
    if _lib is None:
        try:   # importlib: the library is optional when the module loads
            _lib = (importlib.import_module("webauthn"),
                    importlib.import_module("webauthn.helpers.structs"))
        except ImportError:
            logger.warning("passkeys indisponibles : la bibliotheque `webauthn` n'est pas "
                           "installee (requirements.lock)")
            _lib = _MISSING
    return None if _lib is _MISSING else _lib


def available_ones(cfg, scheme: str, host: Optional[str]) -> bool:
    """Are passkeys offered for this request? The configured domain, HTTPS under
    that name, and the library present.
    """
    return dp.available(scheme, host, cfg.passkey_rp_id) and library() is not None


def required_origin(cfg) -> str:
    return f"https://{cfg.passkey_rp_id}"


def _options_json(options) -> dict:
    wa, _ = library()
    return json.loads(wa.options_to_json(options))


def options_inscription(cfg, user_id: int, nom: str, display_name_of: str, defi: bytes,
                        excluded_ones: list[str]) -> dict:
    """The options of `navigator.credentials.create`: discoverable passkey (the
    sign-in button asks for no identifier), user verification required,
    attestation `none`; the account's already registered passkeys are excluded.
    """
    wa, s = library()
    options = wa.generate_registration_options(
        rp_id=cfg.passkey_rp_id, rp_name=RP_NAME, user_name=nom, user_display_name=display_name_of,
        user_id=dp.user_handle(user_id), challenge=defi, timeout=dp.CHALLENGE_DURATION_S * 1000,
        attestation=s.AttestationConveyancePreference.NONE,
        authenticator_selection=s.AuthenticatorSelectionCriteria(
            resident_key=s.ResidentKeyRequirement.REQUIRED,
            user_verification=s.UserVerificationRequirement.REQUIRED),
        exclude_credentials=[s.PublicKeyCredentialDescriptor(id=dp.from_b64url(c))
                             for c in excluded_ones])
    return _options_json(options)


def check_registration(cfg, credential: dict, defi: bytes) -> tuple[str, dict]:
    """(base64url identifier, factor data) of a valid registration; raises
    `passkey_refusee` otherwise (the exact reason goes to the service log, not
    to the screen).
    """
    wa, _ = library()
    try:
        v = wa.verify_registration_response(
            credential=credential, expected_challenge=defi, expected_rp_id=cfg.passkey_rp_id,
            expected_origin=required_origin(cfg), require_user_verification=True)
    except Exception as e:   # InvalidRegistrationResponse, and any invalid shape
        logger.info("inscription de passkey refusee : %s", e)
        raise dp.passkey_rejected(422) from None
    transports = (credential.get("response") or {}).get("transports") \
        if isinstance(credential, dict) else None
    data = dp.passkey_data(v.credential_public_key, v.sign_count, v.aaguid,
                              v.credential_backed_up,
                              transports if isinstance(transports, list) else None)
    return dp.b64url(v.credential_id), data


def connection_options(cfg, defi: bytes) -> dict:
    """The options of `navigator.credentials.get`, without a list of passkeys: the
    browser proposes those of the domain (no identifier to type).
    """
    wa, s = library()
    options = wa.generate_authentication_options(
        rp_id=cfg.passkey_rp_id, challenge=defi, timeout=dp.CHALLENGE_DURATION_S * 1000,
        user_verification=s.UserVerificationRequirement.REQUIRED)
    return _options_json(options)


def check_connection(cfg, credential: dict, defi: bytes, facteur: dict) -> dict:
    """The updated factor data (signature counter) if the signature is good;
    raises `passkey_refusee` otherwise.
    """
    wa, _ = library()
    data = facteur["data"]
    try:
        v = wa.verify_authentication_response(
            credential=credential, expected_challenge=defi, expected_rp_id=cfg.passkey_rp_id,
            expected_origin=required_origin(cfg),
            credential_public_key=dp.from_b64url(data["public_key"]),
            credential_current_sign_count=int(data.get("sign_count") or 0),
            require_user_verification=True)
    except Exception as e:   # InvalidAuthenticationResponse, and any invalid shape
        logger.info("connexion par passkey refusee : %s", e)
        raise dp.passkey_rejected() from None
    return {**data, "sign_count": int(v.new_sign_count),
            "backed_up": bool(v.credential_backed_up)}


def identifier_of(credential) -> Optional[str]:
    """The (base64url) identifier announced by the browser response, or None if it
    does not have its shape: the database search is made on it, the library
    then verifies that it really is the one that signed.
    """
    if not isinstance(credential, dict):
        return None
    raw = credential.get("rawId") or credential.get("id")
    if not isinstance(raw, str) or not 1 <= len(raw) <= dp.CREDENTIAL_ID_MAX:
        return None
    try:
        return dp.b64url(dp.from_b64url(raw))
    except ValueError:
        return None
