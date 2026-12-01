package viperhook_test

import (
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/FlyTOmeLight/server-go/conf/viperhook"
)

func TestDecodeHookResolvesPlaceholdersAndPreservesDefaults(t *testing.T) {
	t.Setenv("VIPERHOOK_USER", "alice")
	v := viper.New()
	if err := v.MergeConfigMap(map[string]any{
		"service": map[string]any{
			"user":    "${env: VIPERHOOK_USER}",
			"timeout": "5s",
			"tags":    "alpha,beta",
		},
	}); err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		User    string
		Timeout time.Duration
		Tags    []string
	}
	if err := v.UnmarshalKey("service", &cfg, viperhook.DecodeHook()); err != nil {
		t.Fatal(err)
	}
	if cfg.User != "alice" || cfg.Timeout != 5*time.Second || len(cfg.Tags) != 2 || cfg.Tags[0] != "alpha" ||
		cfg.Tags[1] != "beta" {
		t.Fatalf("unexpected decoded config: %+v", cfg)
	}
}
