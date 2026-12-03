package mongodb

import (
	"context"
	"errors"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type Module struct {
	Config *Config
	Client *DB
	mu     sync.Mutex
}

func (m *Module) Initialize(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Client != nil {
		return errors.New("mongodb module is already initialized")
	}
	client, err := NewClientWithConfig(ctx, m.Config)
	if err != nil {
		return err
	}
	if client.config.InternalQueryExecMaxBlockingSortBytes > 0 {
		err := client.Database("admin").RunCommand(ctx, bson.D{
			{Key: "setParameter", Value: 1},
			{
				Key:   "internalQueryExecMaxBlockingSortBytes",
				Value: client.config.InternalQueryExecMaxBlockingSortBytes,
			},
		}).Err()
		if err != nil {
			return errors.Join(err, disconnectAfterInitFailure(ctx, client.Client))
		}
	}
	m.Client = client
	return nil
}

func (m *Module) Close(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Client == nil {
		return nil
	}
	if err := m.Client.Disconnect(ctx); err != nil {
		return err
	}
	m.Client = nil
	return nil
}
