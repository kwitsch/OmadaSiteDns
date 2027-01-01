# Repository instructions

## Language

Keep this repository entirely in English: all text, code, identifiers, comments, log messages, documentation, commit messages, branch names, pull request titles and descriptions, issues, and review comments. This applies even when the conversation with the user is in another language.

## Project

A DNS server in Go for the devices of a TP-Link Omada site. It is shipped only as the container image `ghcr.io/kwitsch/omadasitedns`. `README.md` describes the behavior and every setting.

| Path                  | Content                                                                              |
| --------------------- | ------------------------------------------------------------------------------------ |
| `cmd/omadasitedns/`   | the service: wiring, signal handling, exit codes                                     |
| `internal/config/`    | reads `OSD_*` variables and Docker secrets, applies defaults, validates              |
| `internal/crawler/`   | reads networks, clients and gateway from the controller at intervals                 |
| `internal/domains/`   | finds the domain of an address by its network                                        |
| `internal/hostname/`  | converts client names and checks host names                                          |
| `internal/cache/`     | known hosts in memory                                                                |
| `internal/server/`    | DNS server                                                                           |
| `internal/metrics/`   | query counters and optional Prometheus endpoint                                      |
| `internal/querylog/`  | optional query log in InfluxDB                                                       |
| `internal/fakeomada/` | fake controller for the tests; `serve/` runs it for the smoke test                   |
| `.github/scripts/`    | smoke test of the container image, used by CI                                        |

Data flow: `crawler` reads the controller through [omadaclient](https://github.com/kwitsch/omadaclient) and stores hosts in `cache`; `server` answers from `cache` and passes each query to `metrics` and `querylog`.

## Commands

```bash
go test ./...                                # unit tests
go test -race ./...                          # as in CI
golangci-lint run                            # linters and format check
golangci-lint fmt                            # format
go mod tidy -diff                            # go.mod and go.sum are tidy
shellcheck .github/scripts/*.sh
actionlint                                   # workflows
hadolint Dockerfile
docker build -t omadasitedns . && .github/scripts/smoke-test.sh omadasitedns
```

The race detector needs a 48-bit address space on arm64. On a Raspberry Pi it fails with `unsupported VMA range`; run the tests without `-race` there and leave the race check to CI.

## Behavior to preserve

- Names of environment variables (including the spelling `INTERVALL`), exit codes, the ports, the path in the image, the names of the InfluxDB fields and the names and labels of the metrics are the public interface. Do not change them without need, and name a change in the pull request.
- A failure of the controller after startup never removes hosts and never stops the DNS server.
- A known name without the requested record type is an empty `NOERROR` answer. `NXDOMAIN` would make resolvers treat the name as missing for every type.
- A slow or unreachable InfluxDB never delays an answer.
- The metrics endpoint is disabled by default. A failure after startup never stops the DNS server.
- TLS certificates of the controller are verified unless `OSD_SITE_SKIPVERIFY` is set. Keep the switch: most controllers have a self-signed certificate.
- Every session of the web API on the controller is closed after use, also on shutdown.
- Never log the password, the API key, the client secret or the InfluxDB token.
- The clients of `omadaclient` are not safe for concurrent use: only the crawler uses it after startup.
- Use a released version of `omadaclient`, never a `replace` directive.
- A new or changed setting is documented in the table in `README.md` in the same change.

## Go

- The binary is static (`CGO_ENABLED=0`) and runs in a `scratch` image: no shell, no files except the CA certificates.
- Prefer the standard library; a new dependency needs a reason.
- Fix a linter finding instead of silencing it. A `//nolint` names its linter and gives the reason.
- Log with `log/slog`.

## Tests

- Write the test before the logic wherever possible. A bug fix starts with a regression test that fails without the fix.
- Tests never contact a real controller or an external network, and they do not wait for real intervals: use `fakeomada`, `httptest` and `testing/synctest`.
- Example data uses the documentation addresses `192.0.2.0/24`, `198.51.100.0/24` and `203.0.113.0/24`, never data of a real network.
- What only shows in the container (user, port, secrets, signals) belongs in the smoke test.

## CI and releases

- `ci.yml` runs on every pull request: linters, tests with the race detector, smoke test of the image, build for all platforms. It needs no secrets. `codeql-analysis.yml` runs CodeQL.
- `publish.yml` runs the same checks and then pushes to `ghcr.io`: the branch `development` becomes `development`, a tag such as `v1.2.3` becomes `v1.2.3` and `latest`. A push to `main` publishes nothing.
- Actions are pinned to a commit with the version as a comment; Dependabot updates them. The versions of `golangci-lint`, `actionlint` and `hadolint` in `ci.yml` are raised by hand.

## Commits and pull requests

- Do not commit to `main`. Work on a branch and open a pull request.
- Before the pull request, run the service the way a user does and state in the description what was tried and what it showed.
- Do not add a `Co-authored-by:` trailer or a `Generated with` footer.
