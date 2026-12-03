package gaussdb

import (
	"fmt"
	"testing"

	"github.com/HuaweiCloudDeveloper/gaussdb-go/gaussdbconn"
	"github.com/stretchr/testify/require"

	"github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

func TestGaussDBDSN(t *testing.T) {
	const params = "application_name='custom%2F value'"
	for _, custom := range []bool{false, true} {
		config := &db.Config{
			Host: `test host'\`, Port: 5432, User: `test user'\`, DB: `test db'\`,
			Password: `p%@/'\ ass' sslmode=require`,
		}
		wantApp := "server-go"
		if custom {
			config.DSNParams = params
			wantApp = "custom%2F value"
		}
		dsn := gaussdbDSN(config)
		parsed, err := gaussdbconn.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Host != config.Host || parsed.Port != uint16(config.Port) ||
			parsed.User != config.User ||
			parsed.Password != config.Password ||
			parsed.Database != config.DB {
			t.Fatalf("libpq connection fields did not round-trip: %q", dsn)
		}
		if parsed.TLSConfig != nil || len(parsed.Fallbacks) != 0 {
			t.Fatalf("password changed sslmode: %q", dsn)
		}
		if parsed.RuntimeParams["application_name"] != wantApp {
			t.Fatalf(
				"application_name = %q, want %q",
				parsed.RuntimeParams["application_name"],
				wantApp,
			)
		}
		if got := parsed.RuntimeParams["TimeZone"]; got != "Asia/Shanghai" {
			t.Fatalf("TimeZone = %q, want Asia/Shanghai", got)
		}
	}
}

func TestGaussDBTLSAndTimeZone(t *testing.T) {
	config := &db.Config{Host: "localhost", User: "tester", DB: "test", SSLMode: "require", TimeZone: "UTC"}
	parsed, err := gaussdbconn.ParseConfig(gaussdbDSN(config))
	require.NoError(t, err)
	require.EqualValues(t, 5432, parsed.Port)
	require.NotNil(t, parsed.TLSConfig)
	require.Equal(t, "UTC", parsed.RuntimeParams["TimeZone"])
}

func TestGaussDBErrorMapping(t *testing.T) {
	for _, test := range []struct {
		code string
		want error
	}{
		{code: "23505", want: apierr.ErrorResourceIsExists},
		{code: "22P02", want: apierr.NewInvalidParameter("invalid input syntax")},
	} {
		err := fmt.Errorf("wrapped: %w", &gaussdbconn.GaussdbError{Code: test.code, Detail: "sensitive input"})
		require.Equal(t, test.want, db.NewError(err))
	}
	cause := &gaussdbconn.GaussdbError{Code: "XX000"}
	require.ErrorIs(t, db.NewError(cause), cause)
}
