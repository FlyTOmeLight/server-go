package command

import (
	"context"
	"net/url"

	"github.com/FlyTOmeLight/server-go/cli"

	sdk "github.com/FlyTOmeLight/server-go/examples/example-hello-world/sdk/go/helloworldv1"
)

func initClient(ctx context.Context) (*sdk.Client, error) {
	base, err := cli.Client(ctx)
	if err != nil {
		return nil, err
	}
	config := *base.Config
	config.Endpoint, err = url.JoinPath(config.Endpoint, "/helloworld/internal")
	if err != nil {
		return nil, err
	}
	return sdk.NewClientWithConfig(&config)
}
