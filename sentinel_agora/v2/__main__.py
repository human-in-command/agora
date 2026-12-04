"""Entry point: `python -m sentinel_agora.v2`.

Refuses to start (code 1, cause in the log) if: the configuration is absent or
invalid; `AGORA_V2_CLOCK_FILE` is set without `testing.fake_clock: true`; the
database is neither new nor a v2 database.
"""

import asyncio
import gc
import logging
import signal
import sys

import setproctitle
import uvicorn

from . import VERSION, shutdown, clock, interface
from .app import create_app
from .config import load_config
from .db import Database

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s | %(name)-20s | %(levelname)-7s | %(message)s",
    datefmt="%H:%M:%S",
)
logger = logging.getLogger("agora.v2")


# The only trusted proxy (the reverse proxy, which reaches Agora locally).
MANDATE_HOLDER = "127.0.0.1"


def _config_uvicorn(app, config) -> uvicorn.Config:
    """The graceful stop is bounded (`arret.DELAI_GRACIEUX_S`).
    `X-Forwarded-For` and `X-Forwarded-Proto` are only trusted from
    `MANDATAIRE`, set here rather than left to uvicorn's default (which the
    FORWARDED_ALLOW_IPS variable would widen): the real IP and scheme decide the
    cookie, the session duration and the attempt limit. No more `server` header
    (the proxy already removes it outside; directly on the LAN, uvicorn no
    longer states its version)."""
    return uvicorn.Config(
        app=app, host=config.api.host, port=config.api.port,
        log_level="warning", access_log=False,
        proxy_headers=True, forwarded_allow_ips=MANDATE_HOLDER,
        server_header=False,
        timeout_graceful_shutdown=shutdown.GRACEFUL_DELAY_S)


def _stop(server) -> None:
    """The stop signal: uvicorn closes the listener, long waits give up at once
    (`arret`) instead of holding their 25 s."""
    server.should_exit = True
    shutdown.ask()


class _Server(uvicorn.Server):
    """During `serve()`, uvicorn sets its own signal handler (`signal.signal`,
    over the loop's): it is the one that receives SIGTERM. It also raises the
    stop flag, through the loop: a signal handler does not touch an
    `asyncio.Event` directly."""

    def __init__(self, config: uvicorn.Config, boucle: asyncio.AbstractEventLoop):
        super().__init__(config)
        self._loop = boucle

    def handle_exit(self, sig, frame) -> None:
        super().handle_exit(sig, frame)
        self._loop.call_soon_threadsafe(shutdown.ask)


def _tune_gc() -> None:
    """A full collection stops the event loop for tens of milliseconds, mostly
    walking objects that live as long as the process (modules, routes, models):
    put them out of its reach, and collect the young generations less often (a
    large response allocates hundreds of thousands of short-lived objects)."""
    gc.collect()
    gc.freeze()
    gc.set_threshold(10_000, 20, 20)


async def run() -> int:
    setproctitle.setproctitle("sentinel-agora-v2")
    try:
        config = load_config()
        fake = clock.check_startup(config.testing.fake_clock)
    except Exception as e:
        logger.error("Demarrage refuse : %s", e)
        return 1
    if fake:
        logger.warning("Horloge truquee active (fichier %s) : instance de TEST", fake)

    # The v34 migration takes over the previous interface code.
    db = Database(config.database.path, interface.code_path(config))
    try:
        await db.connect()
    except Exception as e:
        logger.error("Demarrage refuse : %s", e)
        await db.close()
        return 1
    logger.info("Agora v2 %s, base %s (schema %s)", VERSION, config.database.path,
                db.schema_state)

    loop = asyncio.get_running_loop()
    server = _Server(_config_uvicorn(create_app(db, config), config), loop)
    _tune_gc()
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, _stop, server)
    logger.info("Agora v2 a l'ecoute sur http://%s:%d", config.api.host, config.api.port)
    try:
        await server.serve()
    finally:
        await db.close()
        logger.info("Agora v2 arrete.")
    return 0


def main() -> None:
    sys.exit(asyncio.run(run()))


if __name__ == "__main__":
    main()
