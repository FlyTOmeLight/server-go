package cli

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestLogHandlerDefaultsAndCase(t *testing.T) {
	config := viper.New()
	require.Empty(t, logConfig(config).Outputs)
	for handler, output := range map[string]string{
		"nOnE": "", "stDOut": "Console", "stderr": "Console", "Console": "Console", "FiLe": "File",
	} {
		config.Set("log.handler", handler)
		got := logConfig(config).Outputs
		if output == "" {
			require.Empty(t, got)
		} else {
			require.Len(t, got, 1)
			require.Equal(t, output, got[0].Type)
		}
	}
}

func TestSetConfigRejectsUnsupportedAKSK(t *testing.T) {
	for _, filename := range []string{"full_config.yaml", "default_config.yaml"} {
		t.Run(filename, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.SetConfigFile(filepath.Join("testdata", filename))
			require.ErrorContains(t, SetConfig(), "use core.api_key")
		})
	}
}

func TestSetConfigAPIKeyAndInvalidModes(t *testing.T) {
	for _, test := range []struct {
		name      string
		core      string
		wantError bool
	}{
		{name: "API key", core: "endpoint: http://localhost:8001\n  api_key: token"},
		{name: "conflicting auth", core: "endpoint: http://localhost:8001\n  api_key: token\n  access_key: ak", wantError: true},
		{name: "relative endpoint", core: "endpoint: localhost:8001", wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			filename := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(
				filename,
				[]byte("core:\n  "+test.core+"\nlog:\n  handler: NONE\n"),
				0o600,
			); err != nil {
				t.Fatal(err)
			}
			viper.SetConfigFile(filename)
			err := SetConfig()
			if (err != nil) != test.wantError {
				t.Fatalf("got error %v, wantError %v", err, test.wantError)
			}
			if !test.wantError {
				client := Config.Client
				t.Cleanup(func() {
					_ = client.Close()
					Config.Client = nil
				})
				if client.Config.Credentials.APIKey != "token" {
					t.Fatal("client lost configured API key")
				}
			}
		})
	}
}

func TestSetConfigSerializesReloadAndPreservesResourcesOnFailure(t *testing.T) {
	previous := Config
	Config = CommandConfig{}
	viper.Reset()
	t.Cleanup(func() {
		_ = Config.Client.Close()
		Config = previous
		viper.Reset()
	})
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("core:\n  endpoint: http://localhost\n"), 0o600))
	viper.SetConfigFile(path)

	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			if err := SetConfig(); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	current := Config.Client
	require.NotNil(t, current)

	require.NoError(t, os.WriteFile(path, []byte("core:\n  endpoint: invalid\nlog:\n  handler: file\n"), 0o600))
	require.ErrorContains(t, SetConfig(), "SDK endpoint")
	require.Same(t, current, Config.Client)
	_, err := os.Stat(filepath.Join(dir, "logs"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
