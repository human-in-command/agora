"""People and their groups (glossary): platform, users, organizations, members,
teams, team members, audit log. Pattern of `db/identities/`:
- `schema.py`: the creation SQL;
- `lectures.py`: read and write (default owner, first user);
- `connexion.py`: "code" factors and interface sessions;
- `organisations.py`: organizations, members, teams, invitations and audit log.

The rules are pure, in `domain/personnes.py`.
"""

from ...domain.people import OwnerNotFound
from . import connexion
from .reads import (
    AddressTaken,
    LoginTaken,
    DisplayNameTaken,
    PlatformAlreadyInstalled,
    create_first_user,
    create_user,
    is_platform_admin,
    set_email,
    set_organization,
    set_user,
    owner_or_default,
    default_owner,
    user_by_email,
    user_by_login,
    account_exists,
)
from .schema import SQL, SQL_V34, SQL_V37, SQL_V48, SQL_V92, SQL_V93, TABLES, TABLES_V34, TABLES_V37, TABLES_V48

SCHEMA = "".join(stmt + ";\n" for stmt in SQL)

__all__ = ["SQL", "SQL_V34", "SQL_V37", "SQL_V48", "SQL_V92", "SQL_V93", "SCHEMA", "TABLES", "TABLES_V34", "TABLES_V37",
           "TABLES_V48", "OwnerNotFound",
           "PlatformAlreadyInstalled", "LoginTaken", "AddressTaken", "set_email",
           "user_by_email", "DisplayNameTaken", "default_owner", "owner_or_default",
           "user_by_login", "account_exists", "set_user", "set_organization",
           "create_first_user", "create_user", "is_platform_admin",
           "connexion"]
