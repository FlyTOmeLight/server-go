package mongodb

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Config struct {
	// URI supplies the hosts and initial client options. When empty, Host and Port are required.
	URI string

	Host                                  string
	Port                                  int
	User                                  string
	Password                              string
	AuthSource                            string
	ReplicaSet                            string
	DB                                    string
	Collection                            string
	InternalQueryExecMaxBlockingSortBytes int

	// Nonzero pool sizes and durations override the URI or driver defaults.
	MinPoolSize uint64

	MaxPoolSize            uint64
	MaxConnecting          uint64
	MaxConnIdleTime        time.Duration
	ConnectTimeout         time.Duration
	ServerSelectionTimeout time.Duration
	Timeout                time.Duration
}

func (c *Config) clientOptions() (*options.ClientOptions, error) {
	if c.DB == "" {
		return nil, errors.New("MongoDB Config.DB is empty")
	}
	if c.Collection == "" {
		return nil, errors.New("MongoDB Config.Collection is empty")
	}
	if c.ConnectTimeout < 0 || c.ServerSelectionTimeout < 0 || c.Timeout < 0 || c.MaxConnIdleTime < 0 {
		return nil, errors.New("MongoDB timeouts and connection idle time must be non-negative")
	}

	opts := options.Client()
	if c.URI != "" {
		opts.ApplyURI(c.URI)
	} else {
		if c.Host == "" {
			return nil, errors.New("MongoDB Config.Host is empty")
		}
		if c.Port < 1 || c.Port > 65535 {
			return nil, errors.New("MongoDB Config.Port must be between 1 and 65535")
		}
		opts.SetHosts([]string{net.JoinHostPort(c.Host, strconv.Itoa(c.Port))})
	}
	if c.URI == "" && (c.User == "") != (c.Password == "") {
		return nil, errors.New("MongoDB Config.User and Config.Password must be provided together")
	}
	if c.User != "" || c.Password != "" || (c.AuthSource != "" && opts.Auth != nil) {
		var auth options.Credential
		if opts.Auth != nil {
			auth = *opts.Auth
		}
		if c.User != "" {
			auth.Username = c.User
		}
		if c.Password != "" {
			auth.Password = c.Password
			auth.PasswordSet = true
		}
		if c.AuthSource != "" {
			auth.AuthSource = c.AuthSource
		} else if auth.AuthSource == "" && c.URI != "" {
			auth.AuthSource = uriAuthSource(c.URI)
		}
		opts.SetAuth(auth)
	}
	if c.ReplicaSet != "" {
		opts.SetReplicaSet(c.ReplicaSet)
	}
	if c.MinPoolSize != 0 {
		opts.SetMinPoolSize(c.MinPoolSize)
	}
	if c.MaxPoolSize != 0 {
		opts.SetMaxPoolSize(c.MaxPoolSize)
	}
	if c.MaxConnecting != 0 {
		opts.SetMaxConnecting(c.MaxConnecting)
	}
	if c.MaxConnIdleTime != 0 {
		opts.SetMaxConnIdleTime(c.MaxConnIdleTime)
	}
	if c.ConnectTimeout != 0 {
		opts.SetConnectTimeout(c.ConnectTimeout)
	}
	if c.ServerSelectionTimeout != 0 {
		opts.SetServerSelectionTimeout(c.ServerSelectionTimeout)
	}
	if c.Timeout != 0 {
		opts.SetTimeout(c.Timeout)
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	return opts, nil
}

func uriAuthSource(rawURI string) string {
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return ""
	}
	for key, values := range parsed.Query() {
		if strings.EqualFold(key, "authSource") && len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return ""
}
