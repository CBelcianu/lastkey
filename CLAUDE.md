# LastKey: working conventions

## Design

- Follow **SOLID** and **A Philosophy of Software Design** (APoSD) as general
  guidelines.
- Prefer a few deep modules with small interfaces over many shallow ones.
  Split modules by what they know, not by layer or by the order things
  happen. Avoid pass-through layers, such as a generic repository wrapping
  every table.
- Hide information: callers shouldn't need to know a module's internals,
  data formats or failure handling.
- Define errors out of existence where the semantics allow, and handle the
  rest in one place rather than in every caller.
- Keep extension points open for extension and closed for modification. For
  example, new game modes and rating models plug in through
  `rating.Register` without changes to shared code.
- Performance is a primary goal: nothing on the game path waits on a
  database or the network beyond the player's own connection.

Designs: [docs/accounts-and-ratings.md](docs/accounts-and-ratings.md),
[docs/hosting-handoff.md](docs/hosting-handoff.md),
[docs/profile-stats.md](docs/profile-stats.md).

## Commits

- Use [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/):
  `type(scope): description`, with types such as `feat`, `fix`, `perf`,
  `refactor`, `test`, `docs`, `chore`. Scopes: `server`, `web`, `loadbot`,
  `infra`.
- Keep unrelated changes in separate commits; a fix found while building a
  feature is its own `fix:` commit.
- Each commit should build and pass tests on its own.
- No `Co-Authored-By` or other AI attribution trailers.

## Checks before committing

```bash
cd server && gofmt -l . && go vet ./... && go test -race ./...
```
Database tests skip without `LASTKEY_TEST_DATABASE_URL` (see the README); set
it when a change touches SQL or migrations.
```bash
cd web && npm run check && npm run build
```
```bash
cd infra && gofmt -l . && go vet ./... && go test ./...
```
