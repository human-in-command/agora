# API Contract: Response Types, OpenAPI and Generated Screen Types

The server decides, the screen displays: their contract comes from the Go response types ([axiom 6](axioms.md#the-architecture)).

## Response Types

- A response is a named Go structure, one type per shape, with no `map[string]any` and no `any` field. JSON that is free by nature is a `json.RawMessage`.
- A value from a closed list is a named type of `server/internal/domain/`, sent as a code. The screen writes the sentence.
- Before changing the type of a value, find every place that reads it: `v, _ := x["key"].(bool)` becomes false without any error when the type changes.
- A nil pointer stored in an `any` field is written as `null` instead of being absent.
- A route or payload change updates `server/api/openapi.v3.yaml` in the same change.
- `server/api/openapi.v3.yaml` stays written by hand (descriptions, parameters). CI runs
  `cd server && go run ./cmd/odea-webcontract -openapi api/openapi.v3.yaml`: it compares the routes in both directions, then the
  fields, requiredness and nullability of the single type each route writes. Today's differences are frozen in
  `server/api/openapi-differences/<domain>.txt` (one file per domain: the first path segment after `/api/v3`, `ui/` ignored; the check imposes which file a line sits in, so two lots on different domains never edit the same file), and the routes the program cannot type (they answer a file, a stream or a
  redirect) in `server/api/untypable-routes.txt`. A new difference or a new untypable route fails; so does a listed
  line that no longer exists (delete it). The lists only shrink: fix the spec or the code, never add a line.

## Generated Screen Types

- `tests/front/types/api.generated.d.ts` is written from the Go response types by
  `cd server && go run ./cmd/odea-webcontract`: one interface per Go type a route writes, and `Routes`,
  the response of each JSON route keyed by its Go pattern. Never edit it by hand: CI runs
  `go run ./cmd/odea-webcontract -check` and fails when the file differs from the Go types.
- A screen names the route it reads on its `api()` call: `/** @type {Reply<'GET /api/v3/ui/usage'>} */`,
  with a `Reply` typedef importing the generated file. `tests/front/web-contract.test.mjs` checks that
  the named route is the one the call reads. A response kept in a module variable carries the type of its
  route too: `/** @type {Reply<'GET /api/v3/ui/usage'> | null} */ let usage = null;`.
- Mapping: a pointer, slice or map may encode as `null` (`T | null`, `T[] | null`); `omitempty` and
  `omitzero` make the key optional; `time.Time` is a `string`; a named string type with constants is the
  union of its values; an interface with an unexported method is the union of the package types that
  implement it; `any`, `map[string]any` and `json.RawMessage` are `Untyped`. A type with its own
  `MarshalJSON` declares its shape with a `WebContractType() string` method returning a constant,
  otherwise the generator fails.
- The `Untyped` count has a descending ceiling in `tests/front/types/api-untyped-ceiling.json`: type the
  Go response, regenerate, and lower the ceiling in the same change.
- The hand-written types of `tests/front/types/api.d.ts` give way to the generated ones, screen by screen.
