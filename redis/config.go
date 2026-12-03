package redis

import (
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"
)

// Config supplies Redis addresses and driver options. Both constructors enable
// context deadlines for socket I/O.
type Config = redis.UniversalOptions

func clientOptions(config *Config) (*redis.UniversalOptions, error) {
	if config == nil {
		return nil, errors.New("config is nil")
	}
	if len(config.Addrs) == 0 {
		return nil, errors.New("redis Addrs must contain at least one address")
	}
	for _, addr := range config.Addrs {
		if strings.TrimSpace(addr) == "" {
			return nil, errors.New("redis Addrs must not contain an empty address")
		}
	}
	opts := *config
	opts.ContextTimeoutEnabled = true
	return &opts, nil
}
