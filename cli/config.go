package cli

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/spf13/viper"

	"github.com/FlyTOmeLight/server-go/logger"
	"github.com/FlyTOmeLight/server-go/sdk"
)

var ErrEndpointNotFound = errors.New(
	"CLI endpoint is empty, please run config set core.endpoint to set a valid endpoint",
)

var errClientNotInitialized = errors.New("CLI client has not been initialized")

var (
	ConfigName      string
	ConfigFilePath  string
	ConfigEnvPrefix string
	Config          CommandConfig
	configMu        sync.RWMutex
)

type CommandConfig struct {
	Client *sdk.Client
}

func SetConfig() error {
	configMu.Lock()
	defer configMu.Unlock()

	if err := viper.ReadInConfig(); err != nil {
		return err
	}
	if viper.GetString("core.endpoint") == "" {
		return ErrEndpointNotFound
	}

	client, err := newClient(viper.GetViper())
	if err != nil {
		return err
	}
	if Config.Client != nil {
		if err := Config.Client.Close(); err != nil {
			return errors.Join(err, client.Close())
		}
	}
	setLog(viper.GetViper())
	Config.Client = client
	return nil
}

func logConfig(config *viper.Viper) *logger.Config {
	result := &logger.Config{}
	switch strings.ToLower(strings.TrimSpace(config.GetString("log.handler"))) {
	case "stdout", "stderr", "console":
		result.Outputs = []logger.Output{{Type: "Console", Level: "Debug"}}
	case "file":
		result.Outputs = []logger.Output{{
			Type:       "File",
			Level:      "Info",
			Path:       "./logs/service/info.log",
			Rotation:   true,
			MaxAge:     7,
			MaxBackups: 5,
		}}
	}
	return result
}

func setLog(config *viper.Viper) {
	if err := logger.SetDefaultConfig(logConfig(config)); err != nil {
		logger.Errorf(context.Background(), "CommandLogConfigError: %v", err)
	}
}

func newClient(config *viper.Viper) (*sdk.Client, error) {
	configuration := sdk.Config{
		Endpoint: config.GetString("core.endpoint"),
		Timeout:  config.GetInt("core.timeout"),
		Retry:    config.GetInt("core.retry"),
	}

	if config.GetString("core.access_key") != "" || config.GetString("core.secret_key") != "" {
		return nil, errors.New("CLI config no longer supports access_key or secret_key; use core.api_key")
	}

	apiKey := config.GetString("core.api_key")
	if apiKey != "" {
		configuration.Credentials = &sdk.Credentials{
			AuthType: sdk.AuthTypeAPIKey,
			APIKey:   apiKey,
		}
	}

	return sdk.NewClientWithConfig(&configuration)
}
