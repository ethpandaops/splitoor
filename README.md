# Splitoor

- Monitor splits, validators and provide notifications on relevant events
- Deploy and manage 0xSplits v1 contracts via CLI


## Getting Started

### Download a release

Download the latest release from the [Releases page](https://github.com/ethpandaops/splitoor/releases). Extract and run with:

```bash
./splitoor --help
```

### Docker

Available as a docker image at [ethpandaops/splitoor](https://hub.docker.com/r/ethpandaops/splitoor/tags)
#### Images

- `latest` - distroless, multiarch
- `latest-debian` - debian, multiarch
- `$version` - distroless, multiarch, pinned to a release (i.e. `0.1.0`)
- `$version-debian` - debian, multiarch, pinned to a release (i.e. `0.1.0-debian`)

**Quick start**

```bash
docker run -d  --name splitoor -v $HOST_DIR_CHANGE_ME/config.yaml:/opt/splitoor/config.yaml -p 9090:9090 -it ethpandaops/splitoor:latest monitor --config /opt/splitoor/config.yaml;
docker logs -f splitoor;
```

### Kubernetes via Helm

- [splitoor](https://github.com/skylenet/ethereum-helm-charts/tree/master/charts/splitoor)

```bash
helm repo add ethereum-helm-charts https://ethpandaops.github.io/ethereum-helm-charts

# monitor
helm install splitoor ethereum-helm-charts/splitoor -f your_values.yaml
```

### Building yourself

Needs Go (version in `go.mod`), make and, for linting, golangci-lint (version in `.tool-versions`).

```sh
git clone https://github.com/ethpandaops/splitoor.git
cd splitoor
make build    # build/bin/splitoor
./build/bin/splitoor monitor --config example_config.yaml
```

`make check` runs the same lint, tests, govulncheck and tidy check as CI. `make image` builds a `splitoor:local` container image.

## Usage

Splitoor has two main running modes: a monitor and interacting with 0xSplits v1 contracts.

### Monitor

Look at the [example_config.yaml](./example_config.yaml) for an example configuration.

```bash
# defaults to config.yaml in current directory
splitoor monitor --config <CONFIG_FILE>
```

#### Environment variables

The monitor config file can reference environment variables, so credentials can be kept out of the file:

```yaml
safe:
  apiKey: "${SAFE_API_KEY}"
beaconchain:
  apiKey: "${BEACONCHAIN_API_KEY:-}"
  batchSize: ${BEACONCHAIN_BATCH_SIZE:-100}
```

- `${VAR}` is replaced with the value of `VAR`. If `VAR` is unset or empty, splitoor refuses to start and names the variable.
- `${VAR:-default}` uses `default` when `VAR` is unset or empty. `${VAR:-}` makes the variable optional.
- Only the `${...}` form is expanded: `$VAR` and any other `$` are kept as written.
- Placeholders are expanded in values only, after the YAML is parsed. Keys and comments are never expanded, and a value containing quotes, `#`, tabs or newlines arrives exactly as set.
- An unquoted placeholder takes the type of its value, so `batchSize: ${BEACONCHAIN_BATCH_SIZE:-100}` can fill a number. A quoted placeholder, or a value such as `null` that would otherwise decode as empty, is always a string.

#### Safe API quota

Safe controllers read the Safe Transaction Service, whose API keys have a monthly quota (50,000 requests on the Builder plan).

- `safe.checkInterval` (default `5m`, minimum `1m`) sets how often each Safe is polled. A Safe controller's `checkInterval` overrides it for that Safe. Balances are read over RPC every 12s and do not count.
- A poll costs 2 requests (the Safe and its queue), plus 1 for each queued transaction that is new or has changed since the last poll. At `5m` that is about 17,300 requests per Safe per month, or 26,000 if a queued transaction changes every poll. The 50,000/month Builder plan therefore fits 2 Safes at the typical rate (~34,600), but 2 Safes in the worst case (~52,000) exceed it. For guaranteed headroom, use 1 Safe per Builder key or a longer interval.
- When a 429 reports the quota used up (`x-ratelimit-remaining: 0`), splitoor stops calling the API until `x-ratelimit-reset`, checking again at least hourly, and logs once. Other 429s are retried after a short backoff.

Metrics to alert on:

| Metric | Meaning |
| --- | --- |
| `splitoor_safe_ratelimit_remaining` | Requests left in the quota |
| `splitoor_safe_ratelimit_limit` | Quota size |
| `splitoor_safe_ratelimit_reset_timestamp_seconds` | When the quota resets (Unix time) |
| `splitoor_safe_ratelimit_info{plan}` | The API plan, always 1 |
| `splitoor_safe_quota_exhausted` | 1 while requests are paused for the quota |
| `splitoor_split_controller_safe_last_success_timestamp_seconds` | Last complete check of a Safe (0 until the first) |

When a check fails, the other `splitoor_split_controller_*` Safe gauges keep their last good value, so alert on staleness, for example `time() - splitoor_split_controller_safe_last_success_timestamp_seconds > 3 * 300`.

### 0xSplits

Splitoor can interact with [0xSplits v1](https://docs.splits.org/core/split) contracts.

#### Deploy contract

Deploy the 0xSplits v1 contract

> Not required if using mainnet/sepolia/holesky as contracts are already deployed

```bash
splitoor deploy-contract \
  --el-rpc-url http://localhost:8545 \
  --deployer-address <DEPLOYER_ADDRESS> \
  --deployer-private-key <DEPLOYER_PRIVATE_KEY>
```

#### Create split

Create a new split.

```bash
splitoor split create \
  --el-rpc-url http://localhost:8545 \
  --deployer-address <DEPLOYER_ADDRESS> # does not need to be the controller or a recipient \
  --deployer-private-key <DEPLOYER_PRIVATE_KEY> \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --controller <CONTROLLER_ADDRESS> \
  --recipients <RECIPIENT_1_ADDRESS>,<RECIPIENT_2_ADDRESS> \
  --percentages 500000,500000 # 50%, 50%
```

#### Update split

Update a split's recipients and percentages.

```bash
splitoor split update \
  --el-rpc-url http://localhost:8545 \
  --deployer-address <DEPLOYER_ADDRESS> # must be the controller of the split \
  --deployer-private-key <DEPLOYER_PRIVATE_KEY> \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --split <SPLIT_ADDRESS> \
  --recipients <RECIPIENT_1_ADDRESS>,<RECIPIENT_2_ADDRESS> \
  --percentages 600000,400000 # 60%, 40%
```

#### Calculate split hash

Calculate the keccak256 hash of split recipients and percentages.

```bash
splitoor split calculate-hash \
  --recipients <RECIPIENT_1_ADDRESS>,<RECIPIENT_2_ADDRESS> \
  --percentages 600000,400000 # 60%, 40%
```

#### Get split status

Get the current controller and hash of a split.

```bash
splitoor split status \
  --el-rpc-url http://localhost:8545 \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --split <SPLIT_ADDRESS>
```

#### Distribute ETH

Distribute ETH to the split's recipients.

```bash
splitoor split distribute \
  --el-rpc-url http://localhost:8545 \
  --deployer-address <DEPLOYER_ADDRESS> \
  --deployer-private-key <DEPLOYER_PRIVATE_KEY> \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --split <SPLIT_ADDRESS> \
  --recipients <RECIPIENT_1_ADDRESS>,<RECIPIENT_2_ADDRESS> \
  --percentages 600000,400000 # 60%, 40%
```

#### Get ETH balance

Get the distributed ETH balance of an address on the splits contract. This can be from multiple splits.

```bash
splitoor split balance \
  --el-rpc-url http://localhost:8545 \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --address <ADDRESS>
```

#### Withdraw

Withdraw from the splits contract.

```bash
splitoor split withdraw \
  --el-rpc-url http://localhost:8545 \
  --private-key <DEPLOYER_PRIVATE_KEY> \
  --contract <CONTRACT_ADDRESS> # Can omit if using mainnet/sepolia/holesky \
  --address <ADDRESS>
  --withdraw-eth # omit if only withdrawing ERC20s \
  # --tokens <TOKEN_1_ADDRESS>,<TOKEN_2_ADDRESS> # optional, comma separated list of tokens addresses to withdraw
```
