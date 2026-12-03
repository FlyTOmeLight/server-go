package conf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/fsnotify/fsnotify"
	"github.com/go-viper/mapstructure/v2"
	"gopkg.in/yaml.v3"
)

const (
	EnvServerConfigPath = "SERVER_CONFIG_PATH"
	DefaultConfigPath   = "conf/server/config.toml"
	defaultDeployMode   = DeployModeCloud
	reloadDebounce      = 50 * time.Millisecond
)

// Load reads a complete file with an independent parser. No process globals are changed.
func Load(path string) (*Config, error) {
	if path == "" {
		path = os.Getenv(EnvServerConfigPath)
		if path == "" {
			path = DefaultConfigPath
		}
	}
	raw, err := loadSettingsFile(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	return resolveConfig(raw)
}

// FromSettings creates a validated configuration from caller-owned settings.
func FromSettings(settings map[string]any) (*Config, error) {
	return resolveConfig(normalizeMap(cloneMap(settings)))
}

// resolveConfig freezes placeholder values before a configuration is decoded or published.
func resolveConfig(raw map[string]any) (*Config, error) {
	settings, err := resolveSettings(raw)
	if err != nil {
		return nil, fmt.Errorf("resolve configuration: %w", err)
	}
	return decodeConfig(normalizeMap(settings))
}

func decodeConfig(settings map[string]any) (*Config, error) {
	var config Config
	if err := decodeValue(settings, &config); err != nil {
		return nil, fmt.Errorf("decode configuration: %w", err)
	}
	if err := config.check(); err != nil {
		return nil, err
	}
	config.settings = cloneMap(settings)
	// Store effective defaults in the snapshot so later reloads compare like values.
	data, err := toml.Marshal(config)
	if err != nil {
		return nil, err
	}
	var effectiveRaw map[string]any
	if err := toml.Unmarshal(data, &effectiveRaw); err != nil {
		return nil, err
	}
	effective := normalizeMap(effectiveRaw)
	for _, key := range []string{"appname", "appcode", "runmode", "feature", "deploymode", "services", "httpserver", "fakeauth"} {
		delete(config.settings, key)
		if value, ok := effective[key]; ok {
			config.settings[key] = cloneValue(value)
		}
	}
	return &config, nil
}

func loadSettingsFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	switch strings.ToLower(filepath.Ext(path)) {
	case "", ".toml":
		if err := toml.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
	case ".yaml", ".yml":
		if err := yaml.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
	case ".json":
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported configuration format %q", filepath.Ext(path))
	}
	return normalizeMap(raw), nil
}

func normalizeMap(input map[string]any) map[string]any {
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[strings.ToLower(key)] = normalizeValue(value)
	}
	return output
}

func normalizeValue(value any) any {
	if value == nil {
		return nil
	}
	if m, ok := value.(map[string]any); ok {
		return normalizeMap(m)
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Map:
		if v.IsNil() {
			return nil
		}
		if v.Type().Key().Kind() == reflect.String {
			out := make(map[string]any, v.Len())
			for entries := v.MapRange(); entries.Next(); {
				out[strings.ToLower(entries.Key().String())] = normalizeValue(
					entries.Value().Interface(),
				)
			}
			return out
		}
	case reflect.Slice:
		if v.IsNil() {
			return nil
		}
		out := make([]any, v.Len())
		for i := range v.Len() {
			out[i] = normalizeValue(v.Index(i).Interface())
		}
		return out
	case reflect.Array:
		out := make([]any, v.Len())
		for i := range v.Len() {
			out[i] = normalizeValue(v.Index(i).Interface())
		}
		return out
	}
	return value
}

func stringToWeakSliceHookFunc(sep string) mapstructure.DecodeHookFunc {
	return func(f reflect.Type, t reflect.Type, data any) (any, error) {
		if f.Kind() != reflect.String || t.Kind() != reflect.Slice || t.Elem().Kind() == reflect.Uint8 {
			return data, nil
		}
		raw := data.(string)
		if raw == "" {
			return []string{}, nil
		}
		return strings.Split(raw, sep), nil
	}
}

func decodeValue(input any, target any) error {
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Metadata:         nil,
		WeaklyTypedInput: true,
		Result:           target,
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			stringToWeakSliceHookFunc(","),
		),
	})
	if err != nil {
		return err
	}
	return decoder.Decode(input)
}

func lookupKey(settings map[string]any, key string) (any, bool) {
	if settings == nil {
		return nil, false
	}
	lower := strings.ToLower(key)
	if value, ok := settings[lower]; ok {
		return value, true
	}
	if !strings.Contains(lower, ".") {
		return nil, false
	}
	var current any = settings
	for _, part := range strings.Split(lower, ".") {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := m[part]
		if !exists {
			return nil, false
		}
		current = next
	}
	return current, true
}

// UnmarshalKey decodes the effective values of a section in this snapshot.
func (c *Config) UnmarshalKey(key string, target any) error {
	if c == nil {
		return errors.New("configuration is nil")
	}
	value, ok := lookupKey(c.settings, key)
	if !ok {
		return fmt.Errorf("configuration section %s is missing", key)
	}
	return decodeValue(cloneValue(value), target)
}

// Unmarshal decodes all snapshot settings without changing another configuration.
func (c *Config) Unmarshal(target any) error {
	if c == nil {
		return errors.New("configuration is nil")
	}
	return decodeValue(cloneMap(c.settings), target)
}

// Clone transfers an independent snapshot to the caller.
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	copy := *c
	copy.Services = append([]string(nil), c.Services...)
	copy.HTTPServer.TrustedProxies = slices.Clone(c.HTTPServer.TrustedProxies)
	copy.HTTPServer.Trace.PrefixFilters = append([]string(nil), c.HTTPServer.Trace.PrefixFilters...)
	copy.HTTPServer.Trace.SuffixFilters = append([]string(nil), c.HTTPServer.Trace.SuffixFilters...)
	copy.HTTPServer.ConsoleProxyNames = append([]string(nil), c.HTTPServer.ConsoleProxyNames...)
	copy.HTTPServer.AllowAPIPathNoHandlerAPIError = append(
		[]string(nil),
		c.HTTPServer.AllowAPIPathNoHandlerAPIError...)
	copy.HTTPServer.Assets = append([]HTTPServerAssetConfig(nil), c.HTTPServer.Assets...)
	copy.Feature = cloneValue(c.Feature)
	copy.settings = cloneMap(c.settings)
	return &copy
}

func cloneMap(input map[string]any) map[string]any {
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = cloneValue(value)
	}
	return output
}

func cloneValue(value any) any {
	if value == nil {
		return nil
	}
	return cloneCollection(reflect.ValueOf(value)).Interface()
}

func cloneCollection(value reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Interface:
		if !value.IsNil() {
			out := reflect.New(value.Type()).Elem()
			out.Set(cloneCollection(value.Elem()))
			return out
		}
	case reflect.Map:
		if !value.IsNil() {
			out := reflect.MakeMapWithSize(value.Type(), value.Len())
			for entries := value.MapRange(); entries.Next(); {
				out.SetMapIndex(entries.Key(), cloneCollection(entries.Value()))
			}
			return out
		}
	case reflect.Slice:
		if !value.IsNil() {
			out := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
			for i := range value.Len() {
				out.Index(i).Set(cloneCollection(value.Index(i)))
			}
			return out
		}
	case reflect.Array:
		out := reflect.New(value.Type()).Elem()
		for i := range value.Len() {
			out.Index(i).Set(cloneCollection(value.Index(i)))
		}
		return out
	}
	return value
}

// Prepare validates a replacement and returns a non-failing commit action.
// Prepare must not mutate live resources before returning successfully. Prepare and
// commit may change subscriptions but must not call Bind, Update, or Reload.
type Prepare func(previous, next *Config, changedKeys []string) (commit func(), err error)

// Manager owns configuration snapshots, reload subscriptions, and a file watcher.
type Manager struct {
	path string

	mu      sync.RWMutex
	current *Config
	cancel  context.CancelFunc
	done    chan struct{}

	reloadMu sync.Mutex // serializes Bind and Update through commit

	subscriberMu sync.Mutex
	handlers     map[uint64]Prepare
	nextID       uint64
}

func NewManager(path string) (*Manager, error) {
	if path == "" {
		path = os.Getenv(EnvServerConfigPath)
		if path == "" {
			path = DefaultConfigPath
		}
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	config, err := Load(absolute)
	if err != nil {
		return nil, err
	}
	return &Manager{path: absolute, current: config, handlers: make(map[uint64]Prepare)}, nil
}

// NewManagerFromConfig constructs an instance from explicit, already effective values.
func NewManagerFromConfig(config *Config) (*Manager, error) {
	if config == nil {
		return nil, errors.New("configuration is nil")
	}
	data, err := toml.Marshal(config)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err = toml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	normalized, err := decodeConfig(normalizeMap(raw))
	if err != nil {
		return nil, err
	}
	// A Config loaded from a file also carries application-specific sections.
	if config.settings != nil {
		values := cloneMap(config.settings)
		for _, key := range []string{"appname", "appcode", "runmode", "feature", "deploymode", "services", "httpserver", "fakeauth"} {
			delete(values, key)
			if value, exists := normalized.settings[key]; exists {
				values[key] = cloneValue(value)
			}
		}
		normalized.settings = values
	}
	return &Manager{current: normalized, handlers: make(map[uint64]Prepare)}, nil
}

func (m *Manager) Snapshot() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current.Clone()
}

// Subscribe installs a staged replacement hook. Changes to subscriptions take effect
// on the next update that collects its handlers. Call the returned function to unsubscribe.
func (m *Manager) Subscribe(handler Prepare) func() {
	if handler == nil {
		return func() {}
	}
	m.subscriberMu.Lock()
	defer m.subscriberMu.Unlock()
	m.nextID++
	id := m.nextID
	m.handlers[id] = handler
	return func() {
		m.subscriberMu.Lock()
		defer m.subscriberMu.Unlock()
		delete(m.handlers, id)
	}
}

// Bind initializes a subscriber from the current snapshot and then subscribes it
// under the same reload lock. A replacement cannot be missed during construction.
func (m *Manager) Bind(handler Prepare) (func(), error) {
	if handler == nil {
		return nil, errors.New("configuration subscriber is nil")
	}
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	current := m.Snapshot()
	commit, err := handler(current.Clone(), current, nil)
	if err != nil {
		return nil, err
	}
	if commit != nil {
		commit()
	}
	return m.Subscribe(handler), nil
}

func (m *Manager) subscribers() []Prepare {
	m.subscriberMu.Lock()
	defer m.subscriberMu.Unlock()
	ids := make([]uint64, 0, len(m.handlers))
	for id := range m.handlers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	handlers := make([]Prepare, 0, len(ids))
	for _, id := range ids {
		handlers = append(handlers, m.handlers[id])
	}
	return handlers
}

func changedKeys(previous, next *Config) []string {
	keys := make(map[string]struct{})
	for k := range previous.settings {
		keys[k] = struct{}{}
	}
	for k := range next.settings {
		keys[k] = struct{}{}
	}
	var changed []string
	for key := range keys {
		if !reflect.DeepEqual(previous.settings[key], next.settings[key]) {
			changed = append(changed, key)
		}
	}
	sort.Strings(changed)
	return changed
}

// Update validates all subscribers before publishing a replacement.
// If a commit panics, Update reports the failure after running every commit.
func (m *Manager) Update(next *Config) error {
	if next == nil {
		return errors.New("configuration is nil")
	}
	normalized, err := NewManagerFromConfig(next)
	if err != nil {
		return err
	}
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	previous := m.Snapshot()
	candidate := normalized.Snapshot()
	keys := changedKeys(previous, candidate)
	if len(keys) == 0 {
		return nil
	}
	var commits []func()
	for _, handler := range m.subscribers() {
		commit, err := handler(previous.Clone(), candidate.Clone(), append([]string(nil), keys...))
		if err != nil {
			return err
		}
		if commit != nil {
			commits = append(commits, commit)
		}
	}
	m.mu.Lock()
	m.current = candidate
	m.mu.Unlock()
	var commitErrors []error
	for _, commit := range commits {
		if err := commitSubscriber(commit); err != nil {
			commitErrors = append(commitErrors, err)
		}
	}
	return errors.Join(commitErrors...)
}

func commitSubscriber(commit func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("configuration subscriber commit panic: %v", recovered)
		}
	}()
	commit()
	return nil
}

func (m *Manager) Reload() error {
	if m.path == "" {
		return errors.New("configuration has no file path")
	}
	next, err := Load(m.path)
	if err != nil {
		return err
	}
	return m.Update(next)
}

func (m *Manager) reloadForWatch() (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("configuration reload panic: %v", recovered)
		}
	}()
	return m.Reload()
}

// Watch starts one owned watcher and reports reload errors and panics to onError.
func (m *Manager) Watch(ctx context.Context, onError func(error)) error {
	if m.path == "" {
		return errors.New("configuration has no file path")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return errors.New("configuration watcher is already running")
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err = watcher.Add(filepath.Dir(m.path)); err != nil {
		watcher.Close()
		return err
	}
	watchCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	done := make(chan struct{})
	m.done = done
	go func() {
		defer close(done)
		defer watcher.Close()
		var timer *time.Timer
		var reload <-chan time.Time
		for {
			select {
			case <-watchCtx.Done():
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if (filepath.Clean(event.Name) != m.path && filepath.Base(event.Name) != "..data") ||
					event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) == 0 {
					continue
				}
				if timer == nil {
					timer = time.NewTimer(reloadDebounce)
					defer timer.Stop()
				} else {
					timer.Reset(reloadDebounce)
				}
				reload = timer.C
			case <-reload:
				if watchCtx.Err() != nil {
					return
				}
				reload = nil
				if err := m.reloadForWatch(); err != nil && onError != nil {
					onError(err)
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				if onError != nil {
					onError(err)
				}
			}
		}
	}()
	return nil
}

// Close cancels and waits for the watcher; it is safe to call more than once.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.RLock()
	cancel, done := m.cancel, m.done
	m.mu.RUnlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
