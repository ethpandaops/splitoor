package safe_test

import (
	"testing"
	"time"

	"github.com/creasty/defaults"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/splitoor/pkg/monitor/safe"
)

func TestConfig_Defaults(t *testing.T) {
	var c safe.Config

	require.NoError(t, defaults.Set(&c))

	assert.True(t, c.Enabled)
	assert.Equal(t, "https://api.safe.global", c.Endpoint)
	assert.Equal(t, 5*time.Minute, c.CheckInterval)
}

func TestConfig_Validate(t *testing.T) {
	valid := func() safe.Config {
		return safe.Config{Enabled: true, Endpoint: "https://api.safe.global", APIKey: "key", CheckInterval: 5 * time.Minute}
	}

	tests := []struct {
		name    string
		mutate  func(c *safe.Config)
		wantErr string
	}{
		{name: "valid", mutate: func(*safe.Config) {}},
		{name: "minimum interval", mutate: func(c *safe.Config) { c.CheckInterval = safe.MinCheckInterval }},
		{name: "interval below minimum", mutate: func(c *safe.Config) { c.CheckInterval = 12 * time.Second }, wantErr: "below the minimum"},
		{name: "zero interval", mutate: func(c *safe.Config) { c.CheckInterval = 0 }, wantErr: "below the minimum"},
		{name: "missing endpoint", mutate: func(c *safe.Config) { c.Endpoint = "" }, wantErr: "endpoint is required"},
		{name: "missing api key", mutate: func(c *safe.Config) { c.APIKey = "" }, wantErr: "apiKey is required"},
		{name: "disabled skips checks", mutate: func(c *safe.Config) { *c = safe.Config{Enabled: false} }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := valid()
			tt.mutate(&c)

			err := c.Validate()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
