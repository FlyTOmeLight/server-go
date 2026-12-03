package mongodb

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConfigClientOptions(t *testing.T) {
	t.Run("URI with overrides", func(t *testing.T) {
		cfg := Config{
			URI:                    "mongodb://user:password@host1:27017,host2:27018/app?authSource=app&replicaSet=uri-rs&maxPoolSize=20&connectTimeoutMS=2000",
			DB:                     "app",
			Collection:             "items",
			AuthSource:             "admin",
			ReplicaSet:             "app-rs",
			MinPoolSize:            2,
			MaxPoolSize:            10,
			MaxConnecting:          3,
			MaxConnIdleTime:        time.Minute,
			ServerSelectionTimeout: 3 * time.Second,
			Timeout:                4 * time.Second,
		}
		opts, err := cfg.clientOptions()
		require.NoError(t, err)
		require.Equal(t, []string{"host1:27017", "host2:27018"}, opts.Hosts)
		require.Equal(t, "user", opts.Auth.Username)
		require.Equal(t, "password", opts.Auth.Password)
		require.Equal(t, "admin", opts.Auth.AuthSource)
		require.Equal(t, "app-rs", *opts.ReplicaSet)
		require.Equal(t, uint64(2), *opts.MinPoolSize)
		require.Equal(t, uint64(10), *opts.MaxPoolSize)
		require.Equal(t, uint64(3), *opts.MaxConnecting)
		require.Equal(t, time.Minute, *opts.MaxConnIdleTime)
		require.Equal(t, 2*time.Second, *opts.ConnectTimeout)
		require.Equal(t, 3*time.Second, *opts.ServerSelectionTimeout)
		require.Equal(t, 4*time.Second, *opts.Timeout)
	})

	t.Run("host and port without authentication", func(t *testing.T) {
		cfg := Config{Host: "::1", Port: 27017, DB: "app", Collection: "items", ConnectTimeout: time.Second}
		opts, err := cfg.clientOptions()
		require.NoError(t, err)
		require.Equal(t, []string{"[::1]:27017"}, opts.Hosts)
		require.Nil(t, opts.Auth)
		require.Equal(t, time.Second, *opts.ConnectTimeout)
	})
}

func TestConfigURIAuthenticationOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, user, password, replicaSet       string
		wantUser, wantPassword, wantReplicaSet string
	}{
		{name: "URI only", wantUser: "uri-user", wantPassword: "uri-pass", wantReplicaSet: "uri-rs"},
		{name: "username only", user: "app-user", wantUser: "app-user", wantPassword: "uri-pass", wantReplicaSet: "uri-rs"},
		{name: "password only", password: "app-pass", wantUser: "uri-user", wantPassword: "app-pass", wantReplicaSet: "uri-rs"},
		{name: "replica set only", replicaSet: "app-rs", wantUser: "uri-user", wantPassword: "uri-pass", wantReplicaSet: "app-rs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{
				URI:        "mongodb://uri-user:uri-pass@host/app?authSource=admin&replicaSet=uri-rs",
				DB:         "app",
				Collection: "items",
				User:       tc.user,
				Password:   tc.password,
				ReplicaSet: tc.replicaSet,
			}
			opts, err := cfg.clientOptions()
			require.NoError(t, err)
			require.Equal(t, tc.wantUser, opts.Auth.Username)
			require.Equal(t, tc.wantPassword, opts.Auth.Password)
			require.True(t, opts.Auth.PasswordSet)
			require.Equal(t, "admin", opts.Auth.AuthSource)
			require.Equal(t, tc.wantReplicaSet, *opts.ReplicaSet)
		})
	}
}

func TestConfigURIAuthSourcePreservedWithSeparateCredentials(t *testing.T) {
	cfg := Config{
		URI:        "mongodb://host:27017/app?authSource=customdb",
		DB:         "app",
		Collection: "items",
		User:       "app-user",
		Password:   "app-pass",
	}
	opts, err := cfg.clientOptions()
	require.NoError(t, err)
	require.NotNil(t, opts.Auth)
	require.Equal(t, "app-user", opts.Auth.Username)
	require.Equal(t, "app-pass", opts.Auth.Password)
	require.True(t, opts.Auth.PasswordSet)
	require.Equal(t, "customdb", opts.Auth.AuthSource)

	cfg.AuthSource = "override-db"
	opts, err = cfg.clientOptions()
	require.NoError(t, err)
	require.Equal(t, "override-db", opts.Auth.AuthSource)
}
