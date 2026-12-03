package safe

import (
	"errors"
	"fmt"
	"time"
)

// ChainIDToName maps chain IDs to their Safe API chain names.
var ChainIDToName = map[string]string{
	"1":        "eth", // Ethereum Mainnet
	"11155111": "sep", // Sepolia
	"560048":   "hod", // Hoodi
}

// MinCheckInterval is the shortest allowed interval between Safe API polls.
// Each poll of one Safe costs at least two API requests, so polling faster
// than this burns a monthly quota within days.
const MinCheckInterval = time.Minute

// Config holds configuration for the Safe API client.
type Config struct {
	Enabled  bool   `yaml:"enabled" default:"true"`
	Endpoint string `yaml:"endpoint" default:"https://api.safe.global"`
	APIKey   string `yaml:"apiKey"`
	// CheckInterval is how often each Safe controller polls the Safe API. A
	// controller can override it with its own checkInterval.
	CheckInterval time.Duration `yaml:"checkInterval" default:"5m"`
}

// Validate validates the Safe configuration.
func (c *Config) Validate() error {
	if !c.Enabled {
		return nil
	}

	if c.Endpoint == "" {
		return errors.New("endpoint is required")
	}

	if c.APIKey == "" {
		return errors.New("apiKey is required for Transaction Service API")
	}

	if err := ValidateCheckInterval(c.CheckInterval); err != nil {
		return err
	}

	return nil
}

// ValidateCheckInterval returns an error if d is shorter than MinCheckInterval.
func ValidateCheckInterval(d time.Duration) error {
	if d < MinCheckInterval {
		return fmt.Errorf("checkInterval %s is below the minimum of %s", d, MinCheckInterval)
	}

	return nil
}
