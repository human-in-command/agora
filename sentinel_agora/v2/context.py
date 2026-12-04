"""The single access point to the instance configuration, set once by
`create_app` (`definir`), re-read by `courant()` on every call: nothing is frozen
at import, and tests that build several apps with different configurations
always see it up to date.

`courant()` is the only door, everywhere; `app.state.config` no longer exists.
Services keep receiving the configuration as an explicit parameter: only the
place where a route or function fetches it matters.

Before `definir` (pure tests that never call `create_app` and call a deep
service directly): the default configuration (`config.Config()`), the same
values each service used to hardcode: no behaviour changes.
"""

from .config import Config

_config: object = Config()


def define(config) -> None:
    global _config
    _config = config


def current():
    return _config
