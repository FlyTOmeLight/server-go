package conf

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func configFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(
		path,
		[]byte("AppName='test'\nAppCode=100\nRunMode='release'\n"+content),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAuthenticationDefaults(t *testing.T) {
	for _, test := range []struct {
		mode, configured string
		want             AuthType
	}{
		{mode: RunModeDebug, want: AuthTypeFake},
		{mode: RunModeTest, want: AuthTypeFake},
		{mode: RunModeRelease, want: ""},
		{mode: RunModeRelease, configured: "[HTTPServer]\nAuthType='Fake'\n", want: AuthTypeFake},
		{mode: RunModeRelease, configured: "[HTTPServer]\nAuthType='AuthCenter'\n", want: AuthTypeAuthCenter},
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		content := fmt.Sprintf("AppName='test'\nAppCode=100\nRunMode='%s'\n%s", test.mode, test.configured)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		config, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := config.HTTPServer.AuthType; got != test.want {
			t.Errorf(
				"mode=%s config=%q: AuthType = %q, want %q",
				test.mode,
				test.configured,
				got,
				test.want,
			)
		}
	}
}

func TestHTTPServerConfigValidation(t *testing.T) {
	for _, test := range []struct {
		name, settings, errorField string
	}{
		{name: "negative read timeout", settings: "ReadTimeout=-1", errorField: "ReadTimeout"},
		{name: "negative write timeout", settings: "WriteTimeout=-1", errorField: "WriteTimeout"},
		{name: "negative idle timeout", settings: "IdleTimeout=-1", errorField: "IdleTimeout"},
		{name: "negative header timeout", settings: "ReadHeaderTimeout=-1", errorField: "ReadHeaderTimeout"},
		{name: "negative prestop delay", settings: "PreStopDelay=-1", errorField: "PreStopDelay"},
		{name: "negative header size", settings: "MaxHeaderBytes=-1", errorField: "MaxHeaderBytes"},
		{name: "missing certificate", settings: "[HTTPServer.TLS]\nEnable=true\nKeyFile='key.pem'", errorField: "TLS.CertFile"},
		{name: "missing key", settings: "[HTTPServer.TLS]\nEnable=true\nCertFile='cert.pem'", errorField: "TLS.KeyFile"},
		{name: "TLS disabled", settings: "[HTTPServer.TLS]\nEnable=false"},
		{name: "same address", settings: "Listen='127.0.0.1:9090'\nAdminListen='127.0.0.1:9090'", errorField: "AdminListen"},
		{name: "same ephemeral port", settings: "Listen='127.0.0.1:0'\nAdminListen='127.0.0.1:0'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(configFile(t, "[HTTPServer]\n"+test.settings+"\n"))
			if test.errorField == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "HTTPServer."+test.errorField) {
				t.Fatalf("expected validation error for %s, got %v", test.errorField, err)
			}
		})
	}
}

func TestLoadSwaggerDocPrefix(t *testing.T) {
	for _, test := range []struct{ config, want string }{
		{config: "[HTTPServer]\nSwaggerEnable=true\n"},
		{config: "[HTTPServer]\nSwaggerEnable=true\nSwaggerDocPrefix='configured-doc'\n", want: "configured-doc"},
	} {
		config, err := Load(configFile(t, test.config))
		if err != nil {
			t.Fatal(err)
		}
		if got := config.HTTPServer.SwaggerDocPrefix; got != test.want {
			t.Errorf("SwaggerDocPrefix = %q, want %q", got, test.want)
		}
	}
}

func TestHTTPServerConfigSnapshotOwnsTrustedProxies(t *testing.T) {
	manager, err := NewManager(configFile(t, `[HTTPServer]
Listen="127.0.0.1:8080"
AdminListen="127.0.0.1:9090"
ReadHeaderTimeout=2500
PreStopDelay=3000
TrustedProxies=["192.0.2.0/24", "2001:db8::1"]
[HTTPServer.TLS]
Enable=true
CertFile="cert.pem"
KeyFile="key.pem"
ClientCAFile="client-ca.pem"
`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := manager.Snapshot()
	want := HTTPServerConfig{
		Listen: "127.0.0.1:8080", AdminListen: "127.0.0.1:9090",
		ReadHeaderTimeout: 2500, PreStopDelay: 3000,
		TrustedProxies: []string{"192.0.2.0/24", "2001:db8::1"},
		TLS: HTTPServerTLSConfig{
			Enable: true, CertFile: "cert.pem", KeyFile: "key.pem", ClientCAFile: "client-ca.pem",
		},
	}
	if !reflect.DeepEqual(snapshot.HTTPServer, want) {
		t.Fatalf("HTTPServer = %#v, want %#v", snapshot.HTTPServer, want)
	}
	snapshot.HTTPServer.TrustedProxies[0] = "198.51.100.0/24"
	var decoded HTTPServerConfig
	if err := manager.Snapshot().UnmarshalKey("HTTPServer", &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(manager.Snapshot().HTTPServer, want) || !reflect.DeepEqual(decoded, want) {
		t.Fatal("editing the snapshot changed the manager's proxy list")
	}
}

func TestLoadAndIsolation(t *testing.T) {
	path := configFile(t, "[Feature]\nOld=true\n[DB]\nDriver='SQLite'\nDB='one.db'\n")
	manager, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	old := manager.Snapshot()
	old.AppName = "changed"
	old.Feature.(map[string]any)["old"] = false
	if manager.Snapshot().AppName != "test" || manager.Snapshot().Feature.(map[string]any)["old"] != true {
		t.Fatal("snapshot mutation leaked")
	}
	var section struct{ Driver, DB string }
	if err := manager.Snapshot().UnmarshalKey("DB", &section); err != nil {
		t.Fatal(err)
	}
	if section.DB != "one.db" {
		t.Fatal(section)
	}
	var keys []string
	manager.Subscribe(
		func(previous, next *Config, changed []string) (func(), error) { keys = changed; return nil, nil },
	)
	os.WriteFile(
		path,
		[]byte("AppName='test'\nAppCode=100\nRunMode='release'\n[NewSection]\nEnabled=true\n"),
		0o600,
	)
	if err := manager.Reload(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(keys, []string{"db", "feature", "newsection"}) {
		t.Fatalf("keys = %v", keys)
	}
	if err := manager.Snapshot().UnmarshalKey("DB", &section); err == nil {
		t.Fatal("deleted section remains")
	}
	if old.settings["db"] == nil {
		t.Fatal("old snapshot changed")
	}
}

func TestNilSubscribers(t *testing.T) {
	manager, err := NewManager(configFile(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if unsubscribe, err := manager.Bind(nil); err == nil || unsubscribe != nil {
		t.Fatal("Bind accepted a nil subscriber")
	}
	unsubscribe := manager.Subscribe(nil)
	next := manager.Snapshot()
	next.AppName = "updated"
	if err := manager.Update(next); err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	unsubscribe()
}

func TestPrepareCanChangeSubscriptions(t *testing.T) {
	manager, err := NewManager(configFile(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	var unsubscribe func()
	manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		if next.AppName == "first" {
			unsubscribe()
			manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
				calls = append(calls, "new: "+next.AppName)
				return nil, nil
			})
		}
		return nil, nil
	})
	unsubscribe = manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		calls = append(calls, "old: "+next.AppName)
		return nil, nil
	})
	for _, name := range []string{"first", "second"} {
		next := manager.Snapshot()
		next.AppName = name
		done := make(chan error, 1)
		go func() { done <- manager.Update(next) }()
		if err := waitForConfigEvent(t, done, "update with subscription changes"); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"old: first", "new: second"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("subscriber calls = %v, want %v", calls, want)
	}
}

func TestBindReceivesConcurrentUpdate(t *testing.T) {
	manager, err := NewManager(configFile(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	next := manager.Snapshot()
	next.AppName = "updated"
	building := make(chan struct{})
	finishBuild := make(chan struct{})
	releaseBuild := sync.OnceFunc(func() { close(finishBuild) })
	defer releaseBuild()
	committed := make(chan string, 2)
	bound := make(chan error, 1)
	go func() {
		_, err := manager.Bind(func(_, next *Config, keys []string) (func(), error) {
			if len(keys) == 0 {
				manager.Subscribe(func(_, _ *Config, _ []string) (func(), error) { return nil, nil })()
				close(building)
				<-finishBuild
			}
			return func() { committed <- next.AppName }, nil
		})
		bound <- err
	}()
	waitForConfigEvent(t, building, "initial build")
	starting := make(chan struct{})
	updated := make(chan error, 1)
	go func() {
		close(starting)
		updated <- manager.Update(next)
	}()
	waitForConfigEvent(t, starting, "concurrent update start")
	select {
	case err := <-updated:
		t.Fatalf("update completed during the initial build: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	releaseBuild()
	if err := waitForConfigEvent(t, bound, "bind completion"); err != nil {
		t.Fatal(err)
	}
	if err := waitForConfigEvent(t, updated, "concurrent update completion"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"test", "updated"} {
		if got := waitForConfigEvent(t, committed, "bound subscriber commit"); got != want {
			t.Fatalf("bound subscriber committed %q, want %q", got, want)
		}
	}
}

func TestUpdateSerializesPrepareAndCommit(t *testing.T) {
	manager, err := NewManager(configFile(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	first, second := manager.Snapshot(), manager.Snapshot()
	first.AppName, second.AppName = "first", "second"
	committing := make(chan struct{})
	finishCommit := make(chan struct{})
	releaseCommit := sync.OnceFunc(func() { close(finishCommit) })
	defer releaseCommit()
	secondPreparing := make(chan string, 1)
	committed := make(chan string, 2)
	manager.Subscribe(func(previous, next *Config, _ []string) (func(), error) {
		if next.AppName == "second" {
			secondPreparing <- previous.AppName
		}
		return func() {
			if next.AppName == "first" {
				close(committing)
				<-finishCommit
			}
			committed <- next.AppName
		}, nil
	})
	firstDone := make(chan error, 1)
	go func() { firstDone <- manager.Update(first) }()
	waitForConfigEvent(t, committing, "first commit start")
	starting := make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		close(starting)
		secondDone <- manager.Update(second)
	}()
	waitForConfigEvent(t, starting, "second update start")
	select {
	case <-secondPreparing:
		t.Fatal("second update prepared before the first commit completed")
	case <-time.After(100 * time.Millisecond):
	}
	releaseCommit()
	for _, done := range []<-chan error{firstDone, secondDone} {
		if err := waitForConfigEvent(t, done, "update completion"); err != nil {
			t.Fatal(err)
		}
	}
	if got := waitForConfigEvent(t, secondPreparing, "second prepare"); got != "first" {
		t.Fatalf("second prepare saw %q as the previous snapshot, want first", got)
	}
	for _, want := range []string{"first", "second"} {
		if got := waitForConfigEvent(t, committed, "subscriber commit"); got != want {
			t.Fatalf("subscriber committed %q, want %q", got, want)
		}
	}
	if got := manager.Snapshot().AppName; got != "second" {
		t.Fatalf("final snapshot AppName = %q, want second", got)
	}
}

func waitForConfigEvent[T any](t *testing.T, events <-chan T, event string) T {
	t.Helper()
	select {
	case value := <-events:
		return value
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", event)
		var zero T
		return zero
	}
}

func TestCloneCopiesTypedCollections(t *testing.T) {
	type names map[string]string
	feature := map[string]any{
		"labels": names{"env": "test"},
		"ports":  []int{80},
		"items":  []map[string]any{{"paths": []string{"/ping"}, "empty": nil}},
		"nested": map[int][1][]int{1: {{2}}},
		"nil":    []int(nil),
	}
	snapshot := (&Config{Feature: feature, settings: feature}).Clone()
	cloned := snapshot.Feature.(map[string]any)
	if !reflect.DeepEqual(cloned, feature) || !reflect.DeepEqual(snapshot.settings, feature) {
		t.Fatalf("clone changed collection values or types: %#v", cloned)
	}
	cloned["labels"].(names)["env"] = "production"
	cloned["ports"].([]int)[0] = 443
	cloned["items"].([]map[string]any)[0]["paths"].([]string)[0] = "/other"
	snapshot.settings["nested"].(map[int][1][]int)[1][0][0] = 3
	if feature["labels"].(names)["env"] != "test" || feature["ports"].([]int)[0] != 80 ||
		feature["items"].([]map[string]any)[0]["paths"].([]string)[0] != "/ping" ||
		feature["nested"].(map[int][1][]int)[1][0][0] != 2 {
		t.Fatalf("clone shares storage with the original: %#v", feature)
	}
}

func TestInvalidReplacementPreservesSnapshot(t *testing.T) {
	path := configFile(t, "")
	manager, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte("AppName=''"), 0o600)
	for i := 0; i < 2; i++ {
		if err := manager.Reload(); err == nil {
			t.Fatal("invalid reload accepted")
		}
	}
	if manager.Snapshot().AppName != "test" {
		t.Fatal("valid configuration lost")
	}
	for i := 0; i < 2; i++ {
		if _, err := NewManager(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Fatal("missing file accepted")
		}
	}
}

func TestManagerFromLoadedConfigPreservesSections(t *testing.T) {
	config, err := Load(configFile(t, "[DB]\nDriver='SQLite'\nDB='one.db'\n"))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManagerFromConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	var section struct{ Driver, DB string }
	if err := manager.Snapshot().UnmarshalKey("DB", &section); err != nil {
		t.Fatal(err)
	}
	if section.DB != "one.db" {
		t.Fatal(section)
	}
}

func TestConcurrentSnapshots(t *testing.T) {
	manager, err := NewManagerFromConfig(&Config{AppName: "test", AppCode: 100, RunMode: "release"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				snapshot := manager.Snapshot()
				snapshot.AppName = "other"
				if err := manager.Update(snapshot); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestWatchAndClose(t *testing.T) {
	path := configFile(t, "")
	manager, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 1)
	manager.Subscribe(func(old, next *Config, _ []string) (func(), error) {
		return func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := manager.Watch(ctx, func(err error) { t.Log(err) }); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte("AppName='updated'\nAppCode=100\nRunMode='release'\n"), 0o600)
	select {
	case <-changed:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not reload")
	}
	if manager.Snapshot().AppName != "updated" {
		t.Fatal("replacement missing")
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWatchContinuesAfterPreparePanic(t *testing.T) {
	path := configFile(t, "")
	manager, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	committed := make(chan string, 1)
	manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		if next.AppName == "panics" {
			panic("subscriber prepare failed")
		}
		return func() { committed <- next.AppName }, nil
	})
	reloadErrors := make(chan error, 1)
	if err := manager.Watch(t.Context(), func(err error) {
		select {
		case reloadErrors <- err:
		default:
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := manager.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	writeVersion := func(name string) {
		t.Helper()
		contents := fmt.Sprintf("AppName=%q\nAppCode=100\nRunMode='release'\n", name)
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeVersion("panics")
	if err := waitForConfigEvent(
		t,
		reloadErrors,
		"panic report",
	); !strings.Contains(
		err.Error(),
		"subscriber prepare failed",
	) {
		t.Fatalf("watcher reported %v, want subscriber panic", err)
	}
	if got := manager.Snapshot().AppName; got != "test" {
		t.Fatalf("watcher published %q after a prepare panic", got)
	}
	writeVersion("recovered")
	if got := waitForConfigEvent(t, committed, "reload after panic"); got != "recovered" {
		t.Fatalf("watcher committed %q, want recovered", got)
	}
	if got := manager.Snapshot().AppName; got != "recovered" {
		t.Fatalf("snapshot AppName = %q, want recovered", got)
	}
}

func TestWatchReportsCommitPanicAfterOtherSubscribersCommit(t *testing.T) {
	path := configFile(t, "")
	manager, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		return func() {
			if next.AppName == "panics" {
				panic("subscriber commit failed")
			}
		}, nil
	})
	committed := make(chan string, 2)
	manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		return func() {
			if got := manager.Snapshot().AppName; got != next.AppName {
				t.Errorf("commit saw snapshot %q, want %q", got, next.AppName)
			}
			committed <- next.AppName
		}, nil
	})
	reloadErrors := make(chan error, 1)
	if err := manager.Watch(t.Context(), func(err error) {
		select {
		case reloadErrors <- err:
		default:
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := manager.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{"panics", "recovered"} {
		contents := fmt.Sprintf("AppName=%q\nAppCode=100\nRunMode='release'\n", name)
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if name == "panics" {
			err := waitForConfigEvent(t, reloadErrors, "commit panic report")
			if !strings.Contains(err.Error(), "subscriber commit failed") {
				t.Fatalf("watcher reported %v, want commit panic", err)
			}
		}
		if got := waitForConfigEvent(t, committed, "later subscriber"); got != name {
			t.Fatalf("later subscriber committed %q, want %q", got, name)
		}
	}
}

func TestWatchConfigMapSymlinkReload(t *testing.T) {
	dir := t.TempDir()
	writeVersion := func(version, appName string) {
		t.Helper()
		versionDir := filepath.Join(dir, version)
		if err := os.Mkdir(versionDir, 0o700); err != nil {
			t.Fatal(err)
		}
		contents := fmt.Sprintf("AppName=%q\nAppCode=100\nRunMode='release'\n", appName)
		if err := os.WriteFile(filepath.Join(versionDir, "config.toml"), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeVersion("..old", "old")
	link("..old", "..data")
	link(filepath.Join("..data", "config.toml"), "config.toml")
	manager, err := NewManager(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	updated := make(chan string, 1)
	manager.Subscribe(func(_, next *Config, _ []string) (func(), error) {
		return func() { updated <- next.AppName }, nil
	})
	if err := manager.Watch(context.Background(), func(err error) { t.Error(err) }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	writeVersion("..new", "new")
	link("..new", "..data_tmp")
	if err := os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "..old")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-updated:
		if got != "new" {
			t.Fatalf("reloaded AppName = %q, want new", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not reload the new ConfigMap version")
	}
}

func TestPlaceholderSnapshotsAndReload(t *testing.T) {
	for _, source := range []string{"env", "file"} {
		t.Run(source, func(t *testing.T) {
			var placeholder string
			var setValue func(string)
			if source == "env" {
				placeholder = "${env: SERVER_GO_SNAPSHOT_TEST}"
				setValue = func(value string) { t.Setenv("SERVER_GO_SNAPSHOT_TEST", value) }
			} else {
				secretPath := filepath.Join(t.TempDir(), "secret")
				placeholder = "${file: " + secretPath + "}"
				setValue = func(value string) {
					if err := os.WriteFile(secretPath, []byte(value+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			setValue("first")
			manager, err := NewManager(configFile(t, fmt.Sprintf("[Business]\nPassword=%q\n", placeholder)))
			if err != nil {
				t.Fatal(err)
			}
			previous := manager.Snapshot()
			read := func(config *Config) string {
				t.Helper()
				var business struct{ Password string }
				if err := config.UnmarshalKey("Business", &business); err != nil {
					t.Fatal(err)
				}
				return business.Password
			}
			setValue("second")
			if got := read(previous); got != "first" {
				t.Fatalf("snapshot reread its source: %q", got)
			}
			if got := read(manager.Snapshot()); got != "first" {
				t.Fatalf("unpublished source change: %q", got)
			}
			rejected := errors.New("business change requires restart")
			unsubscribe := manager.Subscribe(func(old, next *Config, keys []string) (func(), error) {
				if read(old) != "first" || read(next) != "second" ||
					!reflect.DeepEqual(keys, []string{"business"}) {
					t.Fatalf(
						"unexpected reload: old=%q next=%q keys=%v",
						read(old),
						read(next),
						keys,
					)
				}
				return nil, rejected
			})
			if err := manager.Reload(); !errors.Is(err, rejected) {
				t.Fatalf("effective change was not validated: %v", err)
			}
			if got := read(manager.Snapshot()); got != "first" {
				t.Fatalf("rejected replacement published: %q", got)
			}
			unsubscribe()
			if err := manager.Reload(); err != nil {
				t.Fatal(err)
			}
			if read(manager.Snapshot()) != "second" || read(previous) != "first" {
				t.Fatal("reload did not preserve independent effective snapshots")
			}
		})
	}
}

func TestPlaceholdersResolveOnceBeforeDecoding(t *testing.T) {
	t.Setenv("SERVER_GO_LITERAL_TEST", "${env: SERVER_GO_INNER_TEST}")
	t.Setenv("SERVER_GO_INNER_TEST", "must not replace literal")
	t.Setenv("SERVER_GO_PORT_TEST", "1234")
	config, err := FromSettings(map[string]any{
		"AppName": "${env: SERVER_GO_LITERAL_TEST}", "AppCode": 100, "RunMode": "test",
		"Business": map[string]any{
			"Names": []any{"${env: SERVER_GO_LITERAL_TEST}"},
			"Port":  "${env: SERVER_GO_PORT_TEST}",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManagerFromConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Update(manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		AppName  string
		Business struct {
			Names []string
			Port  int
		}
	}
	if err := manager.Snapshot().Unmarshal(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AppName != "${env: SERVER_GO_INNER_TEST}" ||
		!reflect.DeepEqual(decoded.Business.Names, []string{decoded.AppName}) || decoded.Business.Port != 1234 {
		t.Fatalf("effective values changed during decoding: %+v", decoded)
	}
}

func TestUnresolvedBusinessPlaceholderRejectsLoad(t *testing.T) {
	path := configFile(
		t,
		fmt.Sprintf("[Business]\nPassword=%q\n", "${file: "+filepath.Join(t.TempDir(), "missing")+"}"),
	)
	if _, err := Load(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load returned %v, want fs.ErrNotExist", err)
	}
}

func TestTypedPlaceholderInputs(t *testing.T) {
	t.Setenv("SERVER_GO_TYPED_INPUT_TEST", "first")
	business := map[string]string{"Password": "${env: SERVER_GO_TYPED_INPUT_TEST}"}
	config, err := FromSettings(map[string]any{
		"AppName": "test", "AppCode": 100, "RunMode": "test",
		"Business": business,
		"Tokens":   []map[string]string{{"Password": "${env: SERVER_GO_TYPED_INPUT_TEST}"}},
		"Labels":   map[string][]string{"Names": {"${env: SERVER_GO_TYPED_INPUT_TEST}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SERVER_GO_TYPED_INPUT_TEST", "second")
	business["Password"] = "caller changed input"
	var decoded struct {
		Business struct{ Password string }
		Tokens   []struct{ Password string }
		Labels   struct{ Names []string }
	}
	if err := config.Unmarshal(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Business.Password != "first" || len(decoded.Tokens) != 1 ||
		decoded.Tokens[0].Password != "first" || !reflect.DeepEqual(decoded.Labels.Names, []string{"first"}) {
		t.Fatalf("typed input was not resolved into an independent snapshot: %+v", decoded)
	}
}

func TestLoadFormatsNestedKeysAndDecoderHooks(t *testing.T) {
	t.Setenv("SERVER_GO_FORMAT_PORT", "8081")
	yamlPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(yamlPath, []byte(`
AppName: yaml-app
AppCode: 101
RunMode: release
HTTPServer:
  Listen: "127.0.0.1:${env: SERVER_GO_FORMAT_PORT}"
  TLS:
    Enable: true
    CertFile: cert.pem
    KeyFile: key.pem
Business:
  Timeout: 2500ms
  Tags: alpha,beta
  EmptyTags: ""
  Payload: alpha,beta
`), 0o600); err != nil {
		t.Fatal(err)
	}
	yamlCfg, err := Load(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	var tlsCfg HTTPServerTLSConfig
	if err := yamlCfg.UnmarshalKey("HTTPServer.TLS", &tlsCfg); err != nil {
		t.Fatal(err)
	}
	if !tlsCfg.Enable || tlsCfg.CertFile != "cert.pem" || tlsCfg.KeyFile != "key.pem" {
		t.Fatalf("nested HTTPServer.TLS = %+v", tlsCfg)
	}
	var business struct {
		Timeout   time.Duration
		Tags      []string
		EmptyTags []string
		Payload   []byte
	}
	if err := yamlCfg.UnmarshalKey("Business", &business); err != nil {
		t.Fatal(err)
	}
	if business.Timeout != 2500*time.Millisecond || !reflect.DeepEqual(business.Tags, []string{"alpha", "beta"}) ||
		len(business.EmptyTags) != 0 || string(business.Payload) != "alpha,beta" {
		t.Fatalf("business hooks decoded = %+v", business)
	}

	jsonPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(jsonPath, []byte(`{
  "AppName": "json-app",
  "AppCode": 102,
  "RunMode": "test",
  "Business": {"Count": "42"}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonCfg, err := Load(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var countCfg struct {
		Business struct{ Count int }
	}
	if err := jsonCfg.Unmarshal(&countCfg); err != nil {
		t.Fatal(err)
	}
	if jsonCfg.AppName != "json-app" || countCfg.Business.Count != 42 {
		t.Fatalf("json config decoded = %+v / %+v", jsonCfg, countCfg)
	}

	unsupportedPath := filepath.Join(t.TempDir(), "config.ini")
	if err := os.WriteFile(unsupportedPath, []byte("AppName=bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(
		unsupportedPath,
	); err == nil ||
		!strings.Contains(err.Error(), "unsupported configuration format") {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}
