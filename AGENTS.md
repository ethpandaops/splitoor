# splitoor

One binary with two jobs. `splitoor monitor` watches 0xSplits v1 splits,
their Safe or EOA controllers and validators, sends notifications and
exports Prometheus metrics. The other subcommands (`split`,
`deploy-contract`) deploy and drive 0xSplits contracts.
[README.md](README.md) documents the config and the CLI.

## Commands

`make help` lists every target.

```bash
make check       # lint, race tests, govulncheck, go mod tidy check: what CI runs
make lint test   # golangci-lint; go test -race ./...
make fmt         # gofumpt and goimports, through golangci-lint
make build       # static binary in build/bin/splitoor, version stamped in
make image       # splitoor:local from the Dockerfile
```

- Before finishing, run `make lint test`. If you touched go.mod, also run
  `make vuln tidy-check`.
- Toolchain pins move together. Go is pinned in `go.mod`, `.tool-versions`
  and the `Dockerfile`, and releases use the newest `goreleaser-cross` at
  or below it. golangci-lint is pinned in `.tool-versions` and
  `.github/workflows/ci.yml`. Images are pinned by tag and digest and
  actions by commit; Dependabot proposes weekly bumps.
- Releases are built by goreleaser (`.goreleaser.yaml`,
  `goreleaser-*.Dockerfile`) when a tag is pushed. The ldflags set
  `github.com/ethpandaops/splitoor/cmd.Release` and `.GitCommit`.

## Layout

- `cmd/`: cobra commands. `cmd/config.go` loads YAML and expands `${VAR}`
  placeholders.
- `pkg/0xsplits/`: the SplitMain contract (embedded bytecode and ABI) and
  the split operations the CLI runs.
- `pkg/ethereum/`: a pool of execution and beacon nodes with health checks.
- `pkg/monitor/`: the monitor.
  - `server.go` owns the metrics, pprof and healthcheck HTTP servers and
    shutdown.
  - `service/split` and `service/validator` run one group per configured
    split or validator set. A split group has one controller
    (`controller/eoa` or `controller/safe`).
  - `safe/` and `beaconchain/` are the external API clients.
    `notifier/` fans events out to Discord, Telegram, SMTP and SES.
  - `event/` defines the notification events.

## Rules

- Metric names, their labels and config keys are a public interface: dashboards,
  alerts and deployed configs depend on them. Add new ones rather than
  renaming. If one has to change, keep the old one working and say so in the
  PR. Config keys are camelCase.
- The Safe Transaction Service API key has a monthly quota (50,000
  requests on the Builder plan). Each Safe poll costs 2 requests plus 1
  for each new or changed queued transaction. Don't add Safe API calls
  without working out the monthly volume. Read on-chain state through
  `pkg/ethereum` where you can.
- When an upstream check fails, leave gauges at their last good value and
  let a `*_last_success_timestamp_seconds` gauge go stale. Never drop a
  series: alerts read no data as healthy.
- Each package registers its Prometheus collectors once
  (`GetMetricsInstance` behind a `sync.Once`), so tests in a package share
  them and don't run in parallel.
- Log through the injected `logrus.FieldLogger`, with fields
  (`WithField`/`WithError`) rather than formatted messages. Wrap errors
  with `fmt.Errorf("...: %w", err)`.
- Tests are table-driven with testify. HTTP clients are tested against
  `httptest` servers. Where a test controls time, inject the clock.
- Fix lint findings rather than suppressing them. A suppression covers one
  line, names the linter and says why: `//nolint:<linter> // why`.
