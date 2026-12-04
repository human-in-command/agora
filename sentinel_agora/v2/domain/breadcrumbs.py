"""Pure rules and constants of a breadcrumb trail entry. It lives in
`domain/` so that `db` and `domain` do not depend on the presentation layer.
Pure: no database, no network, no clock."""

ARIANE_LINE_MAX = 200
SUBJECT_ELLIPSIS = "…"


def thread_link(thread_id: int) -> str:
    return f"GET /v2/threads/{thread_id}"


def ariane_line(before: str, thread_id: int, subject: str, after: str = "") -> str:
    """`<before> #<id> « <subject> »<after> : GET /v2/threads/<id>`, in at most
    200 characters: only the subject is shortened if needed."""
    head, tail = f"{before} #{thread_id} « ", f" »{after} : {thread_link(thread_id)}"
    room = ARIANE_LINE_MAX - len(head) - len(tail)
    subject = " ".join((subject or "").split())
    if len(subject) > room:
        subject = subject[:max(room - 1, 0)] + SUBJECT_ELLIPSIS
    return (head + subject + tail)[:ARIANE_LINE_MAX]
