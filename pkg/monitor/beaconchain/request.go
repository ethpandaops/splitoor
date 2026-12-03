package beaconchain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (c *client) get(ctx context.Context, path, url string) ([]byte, error) {
	start := time.Now()

	httpMethod := http.MethodGet

	c.metrics.ObserveRequest(httpMethod, path)

	var rsp *http.Response

	var err error

	defer func() {
		rspCode := "none"
		if rsp != nil {
			rspCode = strconv.Itoa(rsp.StatusCode)
		}

		c.metrics.ObserveResponse(httpMethod, path, rspCode, time.Since(start))
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}

	if c.apikey != "" {
		req.Header.Set("apikey", c.apikey)
	}

	client := &http.Client{Timeout: time.Minute}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status code: %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return data, nil
}

func (c *client) getValidators(ctx context.Context, pubkeys []string) (*Response[[]Validator], error) {
	path := "api/v1/validator"
	url := fmt.Sprintf("%s/%s/%s", c.url, path, strings.Join(pubkeys, ","))

	data, err := c.get(ctx, path, url)
	if err != nil {
		return nil, err
	}

	// response can be a single or list of validators
	// still returns OK if validators are not found
	resp := new(Response[[]Validator])
	if unmarshalErr := json.Unmarshal(data, resp); unmarshalErr != nil {
		// Try single validator response
		singleResp := new(Response[Validator])
		if err2 := json.Unmarshal(data, singleResp); err2 != nil {
			return nil, unmarshalErr
		}

		// After calling new() and successfully unmarshaling, singleResp can't be nil
		// Note: This check was identified by linter as always false

		resp.Status = singleResp.Status

		// Initialize empty data array to avoid nil references later
		if resp.Data == nil {
			resp.Data = make([]Validator, 0)
		}

		// Only add data if we have valid content
		if singleResp.Status == StatusOK {
			resp.Data = []Validator{singleResp.Data}
		}
	}

	return resp, nil
}

func (c *client) getValidator(ctx context.Context, pubkey string) (*Response[Validator], error) {
	path := "api/v1/validator"
	url := fmt.Sprintf("%s/%s/%s", c.url, path, pubkey)

	data, err := c.get(ctx, path, url)
	if err != nil {
		return nil, err
	}

	resp := new(Response[Validator])
	if unmarshalErr := json.Unmarshal(data, resp); unmarshalErr != nil {
		return nil, unmarshalErr
	}

	return resp, nil
}
