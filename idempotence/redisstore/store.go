// Package redisstore provides a shared Redis store for idempotent operations.
package redisstore

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/idempotence"
	"github.com/FlyTOmeLight/server-go/logger"
)

const redisComplete = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
	redis.call('PSETEX', KEYS[1], ARGV[2], ARGV[3])
	return 1
end
return 0`

const redisRelease = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0`

// Client is the subset of go-redis used by Store.
type Client interface {
	SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd
	Get(ctx context.Context, key string) *redis.StringCmd
	Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd
}

// Options configures shared idempotence records. LockTTL must cover execution
// and Redis finalization. After the lease expires a new caller can claim the
// key and the previous owner cannot publish a terminal record.
// A nonpositive MaxBodyBytes defaults to 1 MiB.
type Options struct {
	Prefix       string
	TTL          time.Duration
	LockTTL      time.Duration
	PollInterval time.Duration
	MaxBodyBytes int
}

// Store coordinates execution across replicas using a shared Redis client.
type Store struct {
	client Client
	opts   Options
	closed chan struct{}
	once   sync.Once
}

var (
	_ idempotence.Store = (*Store)(nil)
	_ Client            = (*redis.Client)(nil)
	_ Client            = redis.UniversalClient(nil)
)

type redisRecord struct {
	Owner           string                `json:"owner,omitempty"`
	Fingerprint     [32]byte              `json:"fingerprint"`
	Response        *idempotence.Response `json:"response,omitempty"`
	ExecutionFailed bool                  `json:"executionFailed,omitempty"`
}

// New constructs a store. The caller owns the Redis client's lifecycle.
func New(client Client, opts Options) *Store {
	if opts.Prefix == "" {
		opts.Prefix = "idempotence"
	}
	if opts.TTL <= 0 {
		opts.TTL = 24 * time.Hour
	}
	if opts.LockTTL <= 0 {
		opts.LockTTL = time.Minute
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 50 * time.Millisecond
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = idempotence.DefaultMaxBodyBytes
	}
	return &Store{client: client, opts: opts, closed: make(chan struct{})}
}

// MaxBodyBytes is the response capture limit to use with this store.
func (s *Store) MaxBodyBytes() int { return s.opts.MaxBodyBytes }

// Do claims the operation or waits for its Redis record to change.
func (s *Store) Do(
	ctx context.Context,
	key idempotence.Key,
	fingerprint [32]byte,
	execute func() (idempotence.Response, error),
) (idempotence.Response, error) {
	redisKey := s.redisKey(key)
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return idempotence.Response{}, err
		}
		select {
		case <-s.closed:
			return idempotence.Response{}, idempotence.ErrClosed
		default:
		}

		value, err := s.client.Get(ctx, redisKey).Result()
		if errors.Is(err, redis.Nil) {
			owner, err := uuid.NewRandom()
			if err != nil {
				return idempotence.Response{}, err
			}
			claim, err := json.Marshal(redisRecord{Owner: owner.String(), Fingerprint: fingerprint})
			if err != nil {
				return idempotence.Response{}, err
			}
			claimed, err := s.client.SetNX(ctx, redisKey, string(claim), s.opts.LockTTL).Result()
			if err != nil {
				return idempotence.Response{}, err
			}
			if claimed {
				return s.execute(ctx, redisKey, string(claim), fingerprint, execute)
			}
			continue
		}
		if err != nil {
			return idempotence.Response{}, err
		}

		var record redisRecord
		if err := json.Unmarshal([]byte(value), &record); err != nil {
			return idempotence.Response{}, err
		}
		if record.Fingerprint != fingerprint {
			return idempotence.Response{}, idempotence.ErrConflict
		}
		if record.Owner == "" {
			if record.ExecutionFailed || record.Response == nil {
				return idempotence.Response{}, idempotence.ErrExecutionFailed
			}
			if record.Response.NonReplayable {
				return idempotence.Response{}, idempotence.ErrResponseNotReplayable
			}
			return *record.Response, nil
		}

		if timer == nil {
			timer = time.NewTimer(s.opts.PollInterval)
		} else {
			timer.Reset(s.opts.PollInterval)
		}
		select {
		case <-ctx.Done():
			return idempotence.Response{}, ctx.Err()
		case <-s.closed:
			return idempotence.Response{}, idempotence.ErrClosed
		case <-timer.C:
		}
	}
}

func (s *Store) execute(
	ctx context.Context,
	key, claim string,
	fingerprint [32]byte,
	execute func() (idempotence.Response, error),
) (response idempotence.Response, err error) {
	// A panic leaves an ownerless terminal record and continues to the
	// caller's recovery handler.
	record := &redisRecord{Fingerprint: fingerprint}
	defer func() {
		finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var updated int64
		var finalizeErr error
		if record != nil {
			if record.Response == nil {
				record.ExecutionFailed = true
				record.Response = terminalResponse(
					"IdempotentOutcomeUnknown",
					idempotence.ErrExecutionFailed,
				)
			}
			data, marshalErr := json.Marshal(record)
			if marshalErr != nil {
				err = errors.Join(err, marshalErr)
				return
			}
			ttlMillis := max(int64(1), s.opts.TTL.Milliseconds())
			updated, finalizeErr = s.client.Eval(finalizeCtx, redisComplete, []string{key}, claim, ttlMillis, string(data)).
				Int64()
		} else {
			updated, finalizeErr = s.client.Eval(finalizeCtx, redisRelease, []string{key}, claim).Int64()
		}
		if finalizeErr != nil {
			err = errors.Join(err, finalizeErr)
		} else if updated == 0 {
			logger.Warnf(
				finalizeCtx,
				"Idempotence Redis lease lost before finalizing key %s (LockTTL=%s)",
				key,
				s.opts.LockTTL,
			)
		}
	}()

	response, err = execute()
	switch {
	case err != nil || response.Status >= http.StatusBadRequest:
		record = nil
	case response.NonReplayable || len(response.Body) > s.opts.MaxBodyBytes:
		record.Response = terminalResponse(
			"IdempotentResponseNotReplayable",
			idempotence.ErrResponseNotReplayable,
		)
		record.Response.NonReplayable = true
	default:
		record.Response = &response
	}
	return response, err
}

// Older replicas replay Response directly and ignore the terminal markers.
func terminalResponse(code string, err error) *idempotence.Response {
	body, _ := json.Marshal(apierr.Error{
		Code: code, Message: err.Error(), Status: http.StatusConflict, StatusCode: http.StatusConflict,
	})
	return &idempotence.Response{
		Status: http.StatusConflict,
		Header: http.Header{"Content-Type": {"application/json; charset=utf-8"}},
		Body:   body,
	}
}

func (s *Store) redisKey(key idempotence.Key) string {
	var encoded []byte
	for _, part := range [...]string{key.TenantID, key.UserID, key.ProjectID, key.Operation, key.Token} {
		encoded = binary.AppendUvarint(encoded, uint64(len(part)))
		encoded = append(encoded, part...)
	}
	sum := sha256.Sum256(encoded)
	return s.opts.Prefix + ":" + hex.EncodeToString(sum[:])
}

// Close wakes waiting callers and leaves the shared Redis client open.
func (s *Store) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
