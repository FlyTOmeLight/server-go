package console

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/constants"
	serrors "github.com/FlyTOmeLight/server-go/errors"
)

// Bound both the bytes captured from the handler and the decoded JSON.
const maxConsoleResponseBytes = 8 << 20

var errConsoleResponseTooLarge = errors.New("Console response exceeds size limit")

type captureWriter struct {
	target      gin.ResponseWriter
	header      http.Header
	body        bytes.Buffer
	status      int
	streaming   bool
	oversized   bool
	gzipChecked bool
	gzipBody    []byte
	gzipErr     error
}

func (w *captureWriter) Header() http.Header { return w.header }

func (w *captureWriter) Unwrap() http.ResponseWriter { return w.target }

// ResponseTruncated is called by idempotence after the handler writes its response.
func (w *captureWriter) ResponseTruncated() bool {
	if w.streaming {
		return false
	}
	_, err := w.responseBody()
	return err != nil
}

func (w *captureWriter) CloseNotify() <-chan bool { return w.target.CloseNotify() }

func (w *captureWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	mediaType, _, _ := mime.ParseMediaType(w.header.Get("Content-Type"))
	switch strings.ToLower(mediaType) {
	case "text/event-stream":
		_ = http.NewResponseController(w.target).SetWriteDeadline(time.Time{})
	case "application/zip", "application/pdf", "application/octet-stream":
	default:
		return
	}
	w.streaming = true
	w.copyHeaders()
	w.header = w.target.Header()
	w.target.WriteHeader(status)
	w.target.WriteHeaderNow()
}

func (w *captureWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.streaming {
		return w.target.Write(p)
	}
	if !w.fits(len(p)) {
		// Console reports overflow after the inner handler and its middleware finish.
		return len(p), nil
	}
	return w.body.Write(p)
}

func (w *captureWriter) WriteString(s string) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.streaming {
		return w.target.WriteString(s)
	}
	if !w.fits(len(s)) {
		return len(s), nil
	}
	return w.body.WriteString(s)
}

func (w *captureWriter) fits(size int) bool {
	w.gzipChecked, w.gzipBody, w.gzipErr = false, nil, nil
	if w.oversized {
		return false
	}
	if size > maxConsoleResponseBytes-w.body.Len() {
		w.oversized = true
		w.body = bytes.Buffer{}
	}
	return !w.oversized
}

func (w *captureWriter) Flush() {
	w.WriteHeader(http.StatusOK)
	if w.streaming {
		w.target.Flush()
	}
}

func (w *captureWriter) copyHeaders() {
	for name, values := range w.header {
		w.target.Header()[name] = values
	}
}

func (w *captureWriter) responseBody() ([]byte, error) {
	if w.oversized {
		return nil, errConsoleResponseTooLarge
	}
	if !strings.EqualFold(w.header.Get("Content-Encoding"), "gzip") {
		return w.body.Bytes(), nil
	}
	if !w.gzipChecked {
		w.gzipBody, w.gzipErr = decodeGzip(w.body.Bytes())
		w.gzipChecked = true
	}
	return w.gzipBody, w.gzipErr
}

func decodeGzip(compressed []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, maxConsoleResponseBytes+1))
	if len(body) > maxConsoleResponseBytes {
		return nil, errConsoleResponseTooLarge
	}
	return body, err
}

func (w *captureWriter) respond(appCode int) error {
	body, err := w.responseBody()
	if err != nil {
		return err
	}
	response, err := w.envelope(body, appCode)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		return err
	}
	data := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	w.copyHeaders()
	header := w.target.Header()
	header.Set("Content-Length", strconv.Itoa(len(data)))
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Del("Content-Encoding")
	header.Del("Transfer-Encoding")
	w.target.WriteHeader(http.StatusOK)
	_, _ = w.target.Write(data)
	return nil
}

func (w *captureWriter) envelope(body []byte, appCode int) (Response, error) {
	requestID := w.header.Get(constants.HeaderRequestID)
	if len(body) > 0 && !json.Valid(body) {
		wrong := serrors.Error{
			Code: "InappropriateJSON", Message: string(body), RequestID: requestID,
			Status: http.StatusInternalServerError,
		}
		wrong.SetStatusCode(appCode)
		return Response{Error: &wrong}, nil
	}
	if w.status/100 != 2 && w.status/100 != 3 {
		wrong := serrors.Error{}
		if len(body) == 0 {
			wrong.Code = http.StatusText(w.status)
			wrong.Message = wrong.Code
		} else if err := json.Unmarshal(body, &wrong); err != nil {
			return Response{}, err
		}
		if wrong.Status == 0 {
			wrong.Status = w.status
		}
		if wrong.RequestID == "" {
			wrong.RequestID = requestID
		}
		wrong.SetStatusCode(appCode)
		return Response{Error: &wrong}, nil
	}
	response := Response{Error: &serrors.Error{Code: "Success", RequestID: requestID}}
	if len(body) > 0 && !bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		response.Data = json.RawMessage(body)
	}
	return response, nil
}
