package modbus

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tbrandon/mbserver"
)

type registerFunc func(context.Context, uint8, int) (any, error)

func (f registerFunc) GetRegister(ctx context.Context, slaveID uint8, register int) (any, error) {
	return f(ctx, slaveID, register)
}

func TestStartReturnsBindFailure(t *testing.T) {
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer reserved.Close()
	host, portString, _ := net.SplitHostPort(reserved.Addr().String())
	port, _ := strconv.Atoi(portString)
	service := NewDefaultModbusService(
		host,
		port,
		registerFunc(func(context.Context, uint8, int) (any, error) { return uint16(42), nil }),
	)
	if err := service.Start(context.Background()); err == nil {
		t.Fatal("expected a bind error")
	}
	if service.ListenAddress() != "" {
		t.Fatal("failed startup retained a listener")
	}
	if err := service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestServiceHandlesFragmentedTCPFramesAndStopsConnections(t *testing.T) {
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "inherited")
	service := NewDefaultModbusService(
		"127.0.0.1",
		0,
		registerFunc(func(ctx context.Context, slaveID uint8, register int) (any, error) {
			if ctx.Value(contextKey{}) != "inherited" || slaveID != 1 || register != 10 {
				t.Errorf(
					"register request lost context or addressing: slave=%d register=%d",
					slaveID,
					register,
				)
			}
			return uint16(42), nil
		}),
	)
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Stop(context.Background()) })
	connection, err := net.Dial("tcp", service.ListenAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	packet := readRequest(10).Bytes()
	if _, err := connection.Write(packet[:5]); err != nil {
		t.Fatal(err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("partial TCP frame unexpectedly produced a response")
	} else if networkErr, ok := err.(net.Error); !ok || !networkErr.Timeout() {
		t.Fatalf("expected read timeout for partial frame, got %v", err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := connection.Write(packet[5:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Write(packet[8:]); err != nil {
		t.Fatal(err)
	}
	response := readResponse(t, connection)
	if response.GetFunction() != 3 || string(response.GetData()) != string([]byte{2, 0, 42}) {
		t.Fatalf("wrong response: %v", response)
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err == nil {
		t.Fatal("Stop left the accepted TCP connection open")
	}
	if err := service.Wait(stopCtx); err != nil {
		t.Fatal(err)
	}
}

func TestStopCancelsRegisterAPIAndRetainsCompletionAfterTimeout(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	service := NewDefaultModbusService(
		"127.0.0.1",
		0,
		registerFunc(func(ctx context.Context, _ uint8, _ int) (any, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			// Simulate cleanup that outlives the caller's first Stop deadline.
			<-release
			return nil, ctx.Err()
		}),
	)
	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		_ = service.Stop(context.Background())
	})
	connection, err := net.Dial("tcp", service.ListenAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err := connection.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("register request did not start")
	}
	stopCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := service.Stop(stopCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled first Stop, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel register API")
	}
	close(release)
	stopCtx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop lost worker completion: %v", err)
	}
}

func TestConcurrentStopAndCloseDrainActiveConnections(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseWorker := sync.OnceFunc(func() { close(release) })
	service := NewDefaultModbusService("127.0.0.1", 0, registerFunc(
		func(ctx context.Context, _ uint8, register int) (any, error) {
			if register != 0 {
				return uint16(42), nil
			}
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
			return nil, ctx.Err()
		},
	))
	startTestService(t, service)
	defer releaseWorker()
	longCall := dialTestService(t, service)
	if _, err := longCall.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("register worker did not start")
	}
	var idle []net.Conn
	for range 8 {
		conn := dialTestService(t, service)
		if _, err := conn.Write(readRequest(1).Bytes()); err != nil {
			t.Fatal(err)
		}
		readResponse(t, conn)
		idle = append(idle, conn)
	}
	service.mu.Lock()
	active := len(service.activeConns)
	service.mu.Unlock()
	if active != len(idle)+1 {
		t.Fatalf("tracked %d active connections, want %d", active, len(idle)+1)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	const stopCallers = 4
	results := make(chan error, stopCallers+1)
	beginStop := make(chan struct{})
	for range stopCallers {
		go func() {
			<-beginStop
			results <- service.Stop(ctx)
		}()
	}
	go func() {
		<-beginStop
		results <- service.Close()
	}()
	for _, conn := range idle[:len(idle)/2] {
		go func() {
			<-beginStop
			_ = conn.Close()
		}()
	}
	close(beginStop)
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("Stop did not cancel the active register call")
	}
	for _, conn := range append(idle[len(idle)/2:], longCall) {
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("connection remained open during shutdown: %v", err)
		}
	}
	select {
	case err := <-results:
		t.Fatalf("Stop returned before the active worker exited: %v", err)
	default:
	}
	releaseWorker()
	for range stopCallers + 1 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent Stop did not finish after the worker exited")
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.activeConns) != 0 {
		t.Fatalf("shutdown retained %d active connections", len(service.activeConns))
	}
}

func TestRegisterReadValidationAndBoolEncoding(t *testing.T) {
	service := NewDefaultModbusService(
		"127.0.0.1",
		0,
		registerFunc(func(context.Context, uint8, int) (any, error) { return true, nil }),
	)
	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Stop(context.Background()) })
	connection, err := net.Dial("tcp", service.ListenAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(time.Second))
	if _, err := connection.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	if response := readResponse(t, connection); string(response.GetData()) != string([]byte{2, 0, 1}) {
		t.Fatalf("true did not encode as one 16-bit register: %v", response)
	}
	invalid := readRequest(0)
	invalid.SetData([]byte{0})
	if _, err := connection.Write(invalid.Bytes()); err != nil {
		t.Fatal(err)
	}
	if response := readResponse(t, connection); mbserver.GetException(response) != mbserver.IllegalDataValue {
		t.Fatalf("malformed read did not return Modbus error: %v", response)
	}
}

func TestConcurrentConnectionsReadIndependently(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	service := NewDefaultModbusService("127.0.0.1", 0, registerFunc(
		func(ctx context.Context, _ uint8, register int) (any, error) {
			if register == 0 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return uint16(42 + register), nil
		},
	))
	startTestService(t, service)
	first := dialTestService(t, service)
	second := dialTestService(t, service)
	if _, err := first.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first register call did not start")
	}
	if _, err := second.Write(readRequest(1).Bytes()); err != nil {
		t.Fatal(err)
	}
	if data := readResponse(t, second).GetData(); !bytes.Equal(data, []byte{2, 0, 43}) {
		t.Fatalf("second connection read %v", data)
	}
	close(release)
	if data := readResponse(t, first).GetData(); !bytes.Equal(data, []byte{2, 0, 42}) {
		t.Fatalf("first connection read %v", data)
	}
}

func TestConnectionLimitAndReadTimeout(t *testing.T) {
	service := NewDefaultModbusServiceWithOptions(
		"127.0.0.1", 0,
		registerFunc(func(context.Context, uint8, int) (any, error) { return uint16(42), nil }),
		ServiceOptions{MaxConnections: 1, ReadTimeout: 500 * time.Millisecond},
	)
	startTestService(t, service)
	first := dialTestService(t, service)
	if _, err := first.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	readResponse(t, first)
	if _, err := first.Write(readRequest(0).Bytes()[:mbapHeaderSize+1]); err != nil {
		t.Fatal(err)
	}
	extra := dialTestService(t, service)
	if _, err := extra.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("extra connection was not closed: %v", err)
	}
	if _, err := first.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("partial frame connection was not closed on timeout: %v", err)
	}
	replacement := dialTestService(t, service)
	if _, err := replacement.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	if response := readResponse(t, replacement); mbserver.GetException(response) != mbserver.Success {
		t.Fatalf("replacement connection did not get the available slot: %v", response)
	}
}

func TestWriteTimeoutClosesConnection(t *testing.T) {
	service := NewDefaultModbusServiceWithOptions(
		"127.0.0.1", 0,
		registerFunc(func(context.Context, uint8, int) (any, error) { return uint16(42), nil }),
		ServiceOptions{WriteTimeout: 100 * time.Millisecond},
	)
	connection, peer := net.Pipe()
	defer peer.Close()
	defer connection.Close()
	done := make(chan struct{})
	service.workers.Add(1)
	go func() {
		defer close(done)
		service.serveConnection(t.Context(), connection)
	}()
	if err := peer.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(readRequest(0).Bytes()); err != nil {
		t.Fatal(err)
	}
	// A net.Pipe write cannot finish until the peer reads, which it does not do.
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unread response did not time out")
	}
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("connection remained open after write timeout: %v", err)
	}
}

func TestRejectsInvalidMBAPHeaders(t *testing.T) {
	service := NewDefaultModbusService("127.0.0.1", 0, registerFunc(
		func(context.Context, uint8, int) (any, error) {
			t.Error("invalid frame reached the register API")
			return nil, errors.New("unexpected register call")
		},
	))
	startTestService(t, service)
	for _, test := range []struct {
		name     string
		protocol uint16
		length   uint16
	}{
		{name: "empty body", length: 0},
		{name: "missing function", length: 1},
		{name: "over protocol limit", length: 255},
		{name: "wrong protocol", protocol: 1, length: 6},
	} {
		t.Run(test.name, func(t *testing.T) {
			connection := dialTestService(t, service)
			header := [mbapHeaderSize]byte{}
			binary.BigEndian.PutUint16(header[2:4], test.protocol)
			binary.BigEndian.PutUint16(header[4:6], test.length)
			if _, err := connection.Write(header[:]); err != nil {
				t.Fatal(err)
			}
			if _, err := connection.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Fatalf("connection did not close on invalid header: %v", err)
			}
		})
	}
}

func TestRegisterReadRejectsOutOfRangeAndPartialValues(t *testing.T) {
	service := NewDefaultModbusService("127.0.0.1", 0, registerFunc(
		func(_ context.Context, _ uint8, address int) (any, error) {
			switch address {
			case 10:
				return int32(0x01020304), nil
			case 20:
				return float64(1), nil
			default:
				return uint16(42), nil
			}
		},
	))
	startTestService(t, service)
	connection := dialTestService(t, service)
	for _, test := range []struct {
		name            string
		register, count uint16
		exception       mbserver.Exception
		data            []byte
	}{
		{name: "last valid address", register: 65535, count: 1, exception: mbserver.Success, data: []byte{2, 0, 42}},
		{name: "address overflow", register: 65535, count: 2, exception: mbserver.IllegalDataAddress, data: nil},
		{name: "short int32", register: 10, count: 1, exception: mbserver.IllegalDataAddress, data: nil},
		{name: "complete int32", register: 10, count: 2, exception: mbserver.Success, data: []byte{4, 1, 2, 3, 4}},
		{name: "short float64 after uint16", register: 19, count: 4, exception: mbserver.IllegalDataAddress, data: nil},
		{name: "complete float64", register: 20, count: 4, exception: mbserver.Success, data: []byte{8, 0x3f, 0xf0, 0, 0, 0, 0, 0, 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := readRequest(test.register)
			mbserver.SetDataWithRegisterAndNumber(request, test.register, test.count)
			if _, err := connection.Write(request.Bytes()); err != nil {
				t.Fatal(err)
			}
			response := readResponse(t, connection)
			if exception := mbserver.GetException(response); exception != test.exception {
				t.Fatalf("exception = %v, want %v", exception, test.exception)
			}
			if test.data != nil && !bytes.Equal(response.GetData(), test.data) {
				t.Fatalf("data = %v, want %v", response.GetData(), test.data)
			}
		})
	}
}

func startTestService(t *testing.T, service *DefaultModbusService) {
	t.Helper()
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := service.Stop(ctx); err != nil {
			t.Errorf("stop test service: %v", err)
		}
	})
}

func dialTestService(t *testing.T, service *DefaultModbusService) net.Conn {
	t.Helper()
	connection, err := net.DialTimeout("tcp", service.ListenAddress(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if err := connection.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return connection
}

func readRequest(register uint16) *mbserver.TCPFrame {
	frame := &mbserver.TCPFrame{TransactionIdentifier: 1, Device: 1, Function: 3}
	mbserver.SetDataWithRegisterAndNumber(frame, register, 1)
	return frame
}

func readResponse(t *testing.T, connection net.Conn) *mbserver.TCPFrame {
	t.Helper()
	header := make([]byte, 6)
	if _, err := io.ReadFull(connection, header); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, int(binary.BigEndian.Uint16(header[4:6])))
	if _, err := io.ReadFull(connection, body); err != nil {
		t.Fatal(err)
	}
	frame, err := mbserver.NewTCPFrame(append(header, body...))
	if err != nil {
		t.Fatal(err)
	}
	return frame
}
