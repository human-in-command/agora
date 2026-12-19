package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type apiClient struct {
	baseURL    string
	httpClient *http.Client
	pollClient *http.Client
}

func newAPIClient(cfg config) *apiClient {
	poolSize := cfg.Concurrency + cfg.Machines + 16
	tr := &http.Transport{
		MaxIdleConns:        poolSize * 2,
		MaxIdleConnsPerHost: poolSize * 2,
		MaxConnsPerHost:     0,
		IdleConnTimeout:     60 * time.Second,
	}
	pollTr := tr.Clone()
	return &apiClient{
		baseURL: cfg.BaseURL,
		httpClient: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: tr,
		},
		pollClient: &http.Client{
			Timeout:   time.Duration(cfg.PollWaitSeconds+15) * time.Second,
			Transport: pollTr,
		},
	}
}

func (c *apiClient) doJSON(ctx context.Context, client *http.Client, method, path string, headers map[string]string, body any) (int, map[string]any, http.Header, time.Duration, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, 0, fmt.Errorf("marshal %s %s: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, nil, 0, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	start := time.Now()
	resp, err := client.Do(req)
	dur := time.Since(start)
	if err != nil {
		return 0, nil, nil, dur, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, resp.Header, dur, fmt.Errorf("read %s %s: %w", method, path, err)
	}
	var parsed map[string]any
	if len(bytes.TrimSpace(rawResp)) > 0 {
		_ = json.Unmarshal(rawResp, &parsed)
	}
	return resp.StatusCode, parsed, resp.Header, dur, nil
}

func extractOperatorCookie(hdrs http.Header) string {
	for _, raw := range hdrs.Values("Set-Cookie") {
		parts := strings.Split(raw, ";")
		if len(parts) == 0 {
			continue
		}
		kv := strings.SplitN(strings.TrimSpace(parts[0]), "=", 2)
		if len(kv) != 2 {
			continue
		}
		if (kv[0] == "__Host-odea_interface" || kv[0] == "odea_interface") && kv[1] != "" {
			return kv[1]
		}
	}
	return ""
}

func (c *apiClient) ensureOperatorCookie(ctx context.Context, cfg config) (string, error) {
	status, _, hdrs, _, err := c.doJSON(ctx, c.httpClient, http.MethodPost, "/api/v3/ui/setup",
		map[string]string{"X-Agora-Interface": "1"},
		map[string]any{
			"login":             cfg.AdminLogin,
			"email":             cfg.AdminLogin + "@example.com",
			"display_name":      "Loadtest Admin",
			"organization_name": "Loadtest Org",
			"personal_code":     cfg.AdminCode,
		},
	)
	if err != nil {
		return "", fmt.Errorf("setup request: %w", err)
	}
	if status == http.StatusCreated {
		if ck := extractOperatorCookie(hdrs); ck != "" {
			return ck, nil
		}
	}

	// Instance already initialized (or setup did not set cookie directly): log in.
	status, body, hdrs, _, err := c.doJSON(ctx, c.httpClient, http.MethodPost, "/api/v3/ui/login",
		map[string]string{"X-Agora-Interface": "1"},
		map[string]any{
			"login": cfg.AdminLogin,
			"code":  cfg.AdminCode,
		},
	)
	if err != nil {
		return "", fmt.Errorf("login request: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("login failed: status=%d body=%v", status, body)
	}
	ck := extractOperatorCookie(hdrs)
	if ck == "" {
		return "", errors.New("login succeeded but did not return odea_interface cookie")
	}
	return ck, nil
}
