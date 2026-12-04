"""Read tokens for a file: a `<video>` tag carries neither the interface
header nor a machine token, so the interface asks the authenticated API for a
signed token (`GET .../pieces/{n}/jeton`), and the tag carries it in the video
URL (`?jeton=…`).

The token is valid for ONE file of ONE thread, until it expires (`TTL_S`); it
reveals nothing: without it, the `X-Agora-Interface` header is still required
of the interface cookie, as everywhere. Signed with HMAC sha256 using a secret
of the process: a restart invalidates it, the database keeps nothing. The
partial requests of playback (seeking in the video) carry the same URL, hence
the same token.
"""

import hashlib
import hmac

# Two hours: long enough to play a long video and come back to it, without a
# token drifting too far from the session that asked for it.
TTL_S = 2 * 3600


def sign(secret: bytes, thread_id: int, piece_id: int, right_now: int,
           ttl: int = TTL_S) -> str:
    """`"<expiry>.<mac>"`: the HMAC of the thread, the file and the expiry (epoch
    seconds)."""
    expiration_time = int(right_now) + int(ttl)
    mac = hmac.new(secret, f"{thread_id}/{piece_id}/{expiration_time}".encode(),
                   hashlib.sha256).hexdigest()
    return f"{expiration_time}.{mac}"


def verify(secret: bytes, token_value: str, thread_id: int, piece_id: int,
             right_now: int) -> bool:
    """True if the token is correctly signed for THIS thread and THIS file, and
    not expired. Malformed: false, without error."""
    expiration_text, _, mac = str(token_value or "").partition(".")
    if not mac or not expiration_text.isdigit():
        return False
    expiration_time = int(expiration_text)
    if expiration_time < int(right_now):
        return False
    expected = hmac.new(secret, f"{thread_id}/{piece_id}/{expiration_time}".encode(),
                       hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, mac)
