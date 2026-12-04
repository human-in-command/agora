"""Support for the move of the contract, code and database to English names.

Everything here is temporary: it declares the old and new names, lets the old
contract be served on top of the new one, counts who still calls the old one and
migrates the database both ways. Once no client calls the old contract, the
package is deleted.

- `names` / `names.json`: the declarative tables of names;
- `values`: reversible conversion between stored and contract values;
- `adapter`: translation of old requests and new responses, route by route;
- `counters`: calls per dialect, route, machine and connector version;
- `completeness`: nothing served may be missing from the tables;
- `lexicon` / `lexicon.json`: word list used to compose internal names;
- `lots` / `lots.json`: which server file belongs to which renaming lot;
- `migration`: reversible database migrations and their rehearsal on a copy;
- `migrations`: the migrations declared for this database, and the way back;
- `routes`: the route rules of the adapter;
- `wiring`: how the call counter is connected to the application.

The application imports `adapter`, `routes`, `wiring` and `migrations`; with no
rule and no migration declared, none of them changes what is served or stored.
"""
