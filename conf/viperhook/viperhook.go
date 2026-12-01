// Package viperhook provides the optional Viper DecoderConfigOption integrating
// server-go/conf placeholder resolution without requiring viper inside server-go/conf.
package viperhook

import (
	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"

	"github.com/FlyTOmeLight/server-go/conf"
)

// DecodeHook returns a viper.DecoderConfigOption that resolves ${secret: ...},
// ${env: ...}, and ${file: ...} placeholders while preserving Viper's default
// time.Duration and comma-separated string slice conversions.
func DecodeHook() viper.DecoderConfigOption {
	return viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
		conf.ValueDecodeHookFunc(),
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
	))
}
