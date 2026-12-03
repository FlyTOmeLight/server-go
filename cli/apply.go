package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/FlyTOmeLight/server-go/errors"
)

var (
	handlers   map[string]*ApplyHandler
	handlersMu sync.RWMutex
)

type CommandSpec struct {
	Kind     string `yaml:"kind" json:"kind"`
	Metadata any    `yaml:"metadata" json:"metadata"`
}

type HandlerFunc func(args any) error

type ApplyHandler struct {
	input          any
	handler        HandlerFunc
	contextHandler func(context.Context, any) error
}

type applyRegistrationKey struct{}

// RegisterCommandApplyHandler attaches a domain's apply handler to its command.
// Append transfers registrations to the owning CommandLine before execution.
func RegisterCommandApplyHandler(
	cmd *cobra.Command,
	kind string,
	input any,
	handler func(context.Context, any) error,
) error {
	registered := &ApplyHandler{input: input, contextHandler: handler}
	if err := registered.validate(kind); err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	registrations, _ := ctx.Value(applyRegistrationKey{}).(map[string]*ApplyHandler)
	if registrations == nil {
		registrations = make(map[string]*ApplyHandler)
	}
	registrations[strings.ToLower(kind)] = registered
	cmd.SetContext(context.WithValue(ctx, applyRegistrationKey{}, registrations))
	return nil
}

func (h *ApplyHandler) validate(kind string) error {
	if h == nil || (h.handler == nil && h.contextHandler == nil) {
		return fmt.Errorf("apply handler for %q must not be nil", kind)
	}
	input := reflect.ValueOf(h.input)
	if input.Kind() != reflect.Pointer || input.IsNil() || input.Type().Elem().Kind() != reflect.Struct {
		return fmt.Errorf("apply input for %q must be a non-nil struct pointer", kind)
	}
	return nil
}

func (h *ApplyHandler) Handle(kind string, meta any) error {
	return h.HandleContext(context.Background(), kind, meta)
}

// HandleContext preserves cancellation while converting metadata for the handler.
func (h *ApplyHandler) HandleContext(ctx context.Context, kind string, meta any) error {
	if err := h.validate(kind); err != nil {
		return err
	}
	inputType := reflect.TypeOf(h.input).Elem()
	inputContent := reflect.New(inputType).Interface()

	buf, err := json.Marshal(meta)
	if err != nil {
		return errors.NewError(
			http.StatusInternalServerError,
			kind+"InvalidMetadata",
			fmt.Sprintf("json marshal error: %v", err),
		)
	}
	err = json.Unmarshal(buf, inputContent)
	if err != nil {
		return errors.NewError(
			http.StatusInternalServerError,
			kind+"InvalidMetadata",
			fmt.Sprintf("json unmarshal error: %v", err),
		)
	}

	if h.contextHandler != nil {
		return h.contextHandler(ctx, inputContent)
	}
	return h.handler(inputContent)
}

func GetApplyHandler(kind string) (*ApplyHandler, error) {
	handlersMu.RLock()
	defer handlersMu.RUnlock()
	return getApplyHandler(handlers, kind)
}

func applyHandlersSnapshot() map[string]*ApplyHandler {
	handlersMu.RLock()
	defer handlersMu.RUnlock()
	snapshot := make(map[string]*ApplyHandler, len(handlers))
	maps.Copy(snapshot, handlers)
	return snapshot
}

func getApplyHandler(registered map[string]*ApplyHandler, kind string) (*ApplyHandler, error) {
	k := strings.ToLower(kind)
	applyHandler, ok := registered[k]
	if !ok {
		return nil, errors.NewError(
			http.StatusInternalServerError,
			k+"InvalidKind",
			fmt.Sprintf("kind: %s is invalid", k),
		)
	}
	return applyHandler, nil
}

func RegisterApplyHandler(kind string, input any, handler HandlerFunc) error {
	registered := &ApplyHandler{input: input, handler: handler}
	if err := registered.validate(kind); err != nil {
		return err
	}
	handlersMu.Lock()
	defer handlersMu.Unlock()
	if handlers == nil {
		handlers = make(map[string]*ApplyHandler)
	}
	handlers[strings.ToLower(kind)] = registered
	return nil
}
