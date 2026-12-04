"""The long waits opened by guests: in process memory (a single process serves
Agora): a restart forgets them, and the guest becomes "listening" again at
their next wait.
"""

from __future__ import annotations

from contextlib import contextmanager

_open: dict[int, int] = {}


@contextmanager
def wait(pid: int):
    """The duration of a long wait of gateway `pid`."""
    _open[pid] = _open.get(pid, 0) + 1
    try:
        yield
    finally:
        n = _open.get(pid, 1) - 1
        if n > 0:
            _open[pid] = n
        else:
            _open.pop(pid, None)


def is_listening(pid: int) -> bool:
    return _open.get(pid, 0) > 0
