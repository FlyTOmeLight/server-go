package mongodb

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

func TestTransactionAbortsOnPanic(t *testing.T) {
	type contextKey struct{}
	for _, tc := range []struct {
		name              string
		cancelBeforePanic bool
	}{
		{name: "panic"},
		{name: "panic after cancellation", cancelBeforePanic: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), contextKey{}, "request"))
			defer cancel()
			var aborts int
			monitor := &event.CommandMonitor{
				Started: func(ctx context.Context, command *event.CommandStartedEvent) {
					if command.CommandName == "abortTransaction" {
						aborts++
						require.NoError(t, ctx.Err())
						require.Equal(t, "request", ctx.Value(contextKey{}))
						deadline, ok := ctx.Deadline()
						require.True(t, ok)
						require.Positive(t, time.Until(deadline))
						require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
					}
				},
			}
			ok := bson.D{{Key: "ok", Value: 1}}
			deployment := drivertest.NewMockDeployment(ok, ok, ok)
			conn, err := mongo.Connect(
				options.Client().SetMonitor(monitor),
				&options.ClientOptions{Deployment: deployment},
			)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Disconnect(context.Background())) })
			client := &DB{Client: conn}
			collection := conn.Database("db").Collection("items")
			require.PanicsWithValue(t, "callback panic", func() {
				_, _ = client.Transaction(ctx, func(txCtx context.Context) (any, error) {
					if _, err := collection.InsertOne(
						txCtx,
						bson.D{{Key: "item", Value: 1}},
					); err != nil {
						return nil, err
					}
					if tc.cancelBeforePanic {
						cancel()
					}
					panic("callback panic")
				})
			})
			require.Equal(t, 1, aborts)
			require.Zero(t, conn.NumberSessionsInProgress())
		})
	}
}
