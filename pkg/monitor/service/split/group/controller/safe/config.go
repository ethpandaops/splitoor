package safe

import (
	"errors"
	"time"

	"github.com/ethpandaops/splitoor/pkg/monitor/safe"
)

type Config struct {
	Address   string   `yaml:"address"`
	Signers   []string `yaml:"signers"`
	Threshold int      `yaml:"threshold"`
	// CheckInterval overrides the global safe.checkInterval for this Safe.
	// Zero uses the global value.
	CheckInterval time.Duration `yaml:"checkInterval"`
}

func (c *Config) Validate() error {
	if c == nil {
		return errors.New("config is nil")
	}

	if c.Address == "" {
		return errors.New("address is required")
	}

	if c.Threshold == 0 {
		return errors.New("threshold is required")
	}

	if len(c.Signers) == 0 {
		return errors.New("signers is required")
	}

	return c.ValidateCheckInterval()
}

// ValidateCheckInterval checks the override, if one is set.
func (c *Config) ValidateCheckInterval() error {
	if c.CheckInterval == 0 {
		return nil
	}

	return safe.ValidateCheckInterval(c.CheckInterval)
}
