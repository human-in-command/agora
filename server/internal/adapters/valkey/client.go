// Package valkey provides Cluster-profile infrastructure adapters implementing
// Agora core ports (EventBus via Valkey Pub/Sub and EphemeralStore via Valkey
// hashes, GETDEL strings, Lua scripts, and SET NX PX distributed locks).
package valkey

import (
	"context"
	"fmt"
	"time"

	vk "github.com/valkey-io/valkey-go"
)

const (
	// DefaultKeyPrefix is prepended to all EphemeralStore keys in Valkey.
	DefaultKeyPrefix = "agora:v1:"
	// DefaultChannelPrefix is prepended to EventBus Pub/Sub channels in Valkey.
	DefaultChannelPrefix = "chan:"
)

// Config configures a Valkey client connection.
type Config struct {
	Addresses []string
	Username  string
	Password  string
	DB        int
	// DialTimeout bounds initial connection establishment (defaults to 5s).
	DialTimeout time.Duration
}

// NewClient constructs a Valkey client configured for low-latency ephemeral
// operations and verifies connectivity with PING.
func NewClient(ctx context.Context, cfg Config) (vk.Client, error) {
	if len(cfg.Addresses) == 0 {
		return nil, fmt.Errorf("valkey: at least one address is required")
	}
	opts := vk.ClientOption{
		InitAddress:  cfg.Addresses,
		Username:     cfg.Username,
		Password:     cfg.Password,
		SelectDB:     cfg.DB,
		DisableCache: true,
	}
	if cfg.DialTimeout > 0 {
		opts.Dialer.Timeout = cfg.DialTimeout
	}
	client, err := vk.NewClient(opts)
	if err != nil {
		return nil, fmt.Errorf("valkey: create client: %w", err)
	}
	if err := client.Do(ctx, client.B().Ping().Build()).Error(); err != nil {
		client.Close()
		return nil, fmt.Errorf("valkey: ping: %w", err)
	}
	return client, nil
}
