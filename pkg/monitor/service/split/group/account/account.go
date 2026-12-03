package account

import (
	"context"
	"math/big"
	"time"

	"github.com/0xsequence/ethkit/ethcoder"
	"github.com/sirupsen/logrus"

	spl "github.com/ethpandaops/splitoor/pkg/0xsplits/split"
	"github.com/ethpandaops/splitoor/pkg/ethereum"
	"github.com/ethpandaops/splitoor/pkg/ethereum/execution"
)

type Account struct {
	log                 logrus.FieldLogger
	name                string
	monitor             string
	address             string
	allocation          uint32
	shouldGatherMetrics bool
	ethereumPool        *ethereum.Pool

	client *spl.Client

	contract *ethcoder.ABI

	metrics *Metrics
}

func NewAccount(log logrus.FieldLogger, monitor, name, address string, allocation uint32, shouldGatherMetrics bool, ethereumPool *ethereum.Pool) *Account {
	return &Account{
		log:                 log.WithField("account", address),
		monitor:             monitor,
		name:                name,
		address:             address,
		allocation:          allocation,
		shouldGatherMetrics: shouldGatherMetrics,
		ethereumPool:        ethereumPool,
		metrics:             GetMetricsInstance("splitoor_split_account", monitor),
	}
}

func (a *Account) SetClient(client *spl.Client) {
	a.client = client
}

func (a *Account) SetContract(contract *ethcoder.ABI) {
	a.contract = contract
}

func (a *Account) Start(ctx context.Context) error {
	if !a.shouldGatherMetrics {
		return nil
	}

	a.tick(ctx)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second * 12):
				a.tick(ctx)
			}
		}
	}()

	return nil
}

func (a *Account) Stop(ctx context.Context) error {
	return nil
}

func (a *Account) Address() string {
	return a.address
}

func (a *Account) Allocation() uint32 {
	return a.allocation
}

func (a *Account) tick(ctx context.Context) {
	for _, node := range a.ethereumPool.GetHealthyExecutionNodes() {
		if ctx.Err() != nil {
			return
		}

		if err := a.gatherNodeMetrics(ctx, node); err != nil {
			if ctx.Err() != nil {
				return
			}
		}
	}
}

func (a *Account) gatherNodeMetrics(ctx context.Context, node *execution.Node) error {
	balance, err := node.BalanceAt(ctx, a.address)
	if err != nil {
		a.log.WithError(err).WithField("node", node.Name()).Error("Error fetching balance")

		return err
	}

	if balance == nil {
		a.log.WithField("node", node.Name()).Error("Balance is nil")

		return nil
	}

	balanceFloat := new(big.Float).SetInt(balance)
	balanceFloat64, _ := balanceFloat.Float64()

	a.metrics.UpdateBalance(balanceFloat64, []string{a.name, node.Name(), a.address})

	if a.client == nil || a.contract == nil {
		return nil
	}

	splitBalance, err := a.client.GetETHBalance(ctx, node, a.contract, a.address)
	if err != nil {
		a.log.WithError(err).WithField("node", node.Name()).Error("Error fetching split account balance")

		return err
	}

	if splitBalance == nil {
		a.log.WithField("node", node.Name()).Error("Split account balance is nil")

		return nil
	}

	splitBalanceFloat := new(big.Float).SetInt(splitBalance)
	splitBalanceFloat64, _ := splitBalanceFloat.Float64()

	a.metrics.UpdateSplitBalance(splitBalanceFloat64, []string{a.name, node.Name(), a.address})

	return nil
}
