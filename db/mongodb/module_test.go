package mongodb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver"

	serrors "github.com/FlyTOmeLight/server-go/errors"
	"github.com/FlyTOmeLight/server-go/sdk"
)

func TestNewError(t *testing.T) {
	require.NoError(t, NewError(nil))
	notFound := fmt.Errorf("find item: %w", mongo.ErrNoDocuments)
	require.ErrorIs(t, NewError(notFound), serrors.ErrorResourceNotFound)

	duplicate := mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000, Message: "duplicate key"}}}
	require.ErrorIs(t, NewError(duplicate), serrors.ErrorResourceIsExists)

	cause := mongo.CommandError{Code: 2, Message: "bad value"}
	unknown := fmt.Errorf("write item: %w", cause)
	got := NewError(unknown)
	require.ErrorIs(t, got, serrors.ErrorInternalError)
	require.ErrorIs(t, got, unknown)
	var commandError mongo.CommandError
	require.ErrorAs(t, got, &commandError)
	require.Equal(t, cause, commandError)
}

func TestModuleRejectsMissingConfigAndCancelledInitialization(t *testing.T) {
	if err := (&Module{}).Initialize(context.Background()); err == nil {
		t.Fatal("missing configuration accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	module := &Module{
		Config: &Config{
			Host:       "127.0.0.1",
			Port:       1,
			User:       "user",
			Password:   "password",
			DB:         "db",
			Collection: "items",
		},
	}
	if err := module.Initialize(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled initialization: %v", err)
	}
	if module.Client != nil {
		t.Fatal("failed initialization published a client")
	}
	if err := module.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

type cancellableDeployment struct{ driver.SingleServerDeployment }

func (cancellableDeployment) Disconnect(ctx context.Context) error { return ctx.Err() }

func TestModuleRetainsClientForCloseRetry(t *testing.T) {
	conn, err := mongo.Connect(&options.ClientOptions{Deployment: cancellableDeployment{}})
	if err != nil {
		t.Fatal(err)
	}
	client := &DB{Client: conn}
	module := &Module{Client: client}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := module.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled close: %v", err)
	}
	if module.Client != client {
		t.Fatal("failed close discarded the client")
	}
	if err := module.Close(t.Context()); err != nil || module.Client != nil {
		t.Fatalf("close retry: client=%v error=%v", module.Client, err)
	}
}

func TestModuleConcurrentClose(t *testing.T) {
	conn, err := mongo.Connect()
	require.NoError(t, err)
	module := &Module{Client: &DB{Client: conn}}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			if err := module.Close(t.Context()); err != nil {
				t.Errorf("closing module: %v", err)
			}
		})
	}
	workers.Wait()
	require.Nil(t, module.Client)
}

func TestGetFindOptionsPreservesSortPriority(t *testing.T) {
	client := &DB{}
	request := sdk.PagingRequest{
		PageNo: 2, PageSize: 10,
		Orders: []string{`{"z":"asc","a":"asc","z":"desc","ignored":null}`, `{"id":"asc"}`},
	}
	want := bson.D{{Key: "z", Value: -1}, {Key: "a", Value: 1}, {Key: "id", Value: 1}}
	for range 32 {
		got := findOptions(t, client, request)
		require.Equal(t, want, got.Sort)
		require.Equal(t, int64(10), *got.Limit)
		require.Equal(t, int64(10), *got.Skip)
	}
	for _, invalid := range []string{`[]`, `{"id":1}`, `{"id":"asc"} {}`} {
		if _, err := client.GetFindOptions(sdk.PagingRequest{Orders: []string{invalid}}); err == nil {
			t.Errorf("invalid sort accepted: %s", invalid)
		}
	}
}

func TestGetFindOptionsSaturatesOffset(t *testing.T) {
	got := findOptions(t, &DB{}, sdk.PagingRequest{PageNo: math.MaxInt, PageSize: 200})
	require.Equal(t, int64(math.MaxInt), *got.Skip)
	require.Equal(t, int64(200), *got.Limit)
}

func findOptions(t *testing.T, client *DB, request sdk.PagingRequest) options.FindOptions {
	t.Helper()
	builder, err := client.GetFindOptions(request)
	require.NoError(t, err)
	var got options.FindOptions
	for _, set := range builder.List() {
		require.NoError(t, set(&got))
	}
	return got
}

func TestDefaultCollectionConcurrentAccess(t *testing.T) {
	conn, err := mongo.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { require.NoError(t, conn.Disconnect(context.Background())) })
	client := &DB{Client: conn, config: &Config{DB: "test"}}
	client.SetDefaultCollection("first")
	var workers sync.WaitGroup
	for _, name := range []string{"first", "second"} {
		workers.Go(func() {
			for range 100 {
				client.SetDefaultCollection(name)
				collection := client.GetDefaultCollection()
				if collection == nil ||
					(collection.Name() != "first" && collection.Name() != "second") {
					t.Errorf("unexpected default collection: %v", collection)
					return
				}
			}
		})
	}
	workers.Wait()
}
