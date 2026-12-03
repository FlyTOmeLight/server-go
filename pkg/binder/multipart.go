package binder

import (
	"context"
	stderrors "errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin/binding"

	"github.com/FlyTOmeLight/server-go/errors"
)

// MaxMultipartBytes is the default total multipart request size limit.
const MaxMultipartBytes = 32 << 20

const multipartMemory = 8 << 20

type multipartLimitKey struct{}

type boundedMultipartBody struct {
	io.ReadCloser
	limit   int64
	checked bool
}

// WithMultipartBodyLimit overrides the total multipart body size allowed by
// Bind(c, dst).All(). A nonpositive limit selects MaxMultipartBytes.
// All rejects previously parsed forms of unknown size unless it verified the
// original body against the same or a stricter limit.
func WithMultipartBodyLimit(request *http.Request, limit int64) *http.Request {
	return request.WithContext(context.WithValue(request.Context(), multipartLimitKey{}, limit))
}

// Gin exposes its form mapping without validation, but its multipart file mapper
// is private. Keep file assignment here so All can validate after URI/query merge.
func bindMultipart(request *http.Request, target any) error {
	if err := parseMultipart(request); err != nil {
		return err
	}
	if _, err := bindMultipartFiles(
		reflect.ValueOf(target),
		reflect.StructField{},
		request.MultipartForm.File,
	); err != nil {
		return err
	}
	values := maps.Clone(request.MultipartForm.Value)
	for key, files := range request.MultipartForm.File {
		if len(files) > 0 {
			delete(values, key)
		}
	}
	return binding.MapFormWithTag(target, values, "form")
}

func parseMultipart(request *http.Request) error {
	limit, _ := request.Context().Value(multipartLimitKey{}).(int64)
	if limit <= 0 {
		limit = MaxMultipartBytes
	}
	tooLarge := func() error {
		return errors.NewError(
			http.StatusRequestEntityTooLarge,
			"PayloadTooLarge",
			"multipart body exceeds size limit",
		)
	}
	if request.ContentLength > limit {
		return tooLarge()
	}
	bounded, _ := request.Body.(*boundedMultipartBody)
	if request.MultipartForm != nil && request.ContentLength <= 0 &&
		(bounded == nil || !bounded.checked || bounded.limit > limit) {
		return tooLarge()
	}
	if request.MultipartForm == nil && request.Body != nil {
		bounded = &boundedMultipartBody{ReadCloser: http.MaxBytesReader(nil, request.Body, limit), limit: limit}
		request.Body = bounded
	}
	err := request.ParseMultipartForm(multipartMemory)
	if err == nil && bounded != nil && !bounded.checked {
		// The parser may stop at the final boundary before reading the epilogue.
		_, err = io.Copy(io.Discard, bounded)
		bounded.checked = err == nil
	}
	var oversized *http.MaxBytesError
	if stderrors.As(err, &oversized) || stderrors.Is(err, multipart.ErrMessageTooLarge) {
		return tooLarge()
	}
	return err
}

func bindMultipartFiles(
	value reflect.Value,
	field reflect.StructField,
	files map[string][]*multipart.FileHeader,
) (bool, error) {
	if !value.IsValid() || field.Tag.Get("form") == "-" {
		return false, nil
	}
	key, _, _ := strings.Cut(field.Tag.Get("form"), ",")
	if key == "" {
		key = field.Name
	}
	if headers := files[key]; len(headers) > 0 {
		return true, setMultipartFiles(value, headers)
	}
	if value.Kind() == reflect.Ptr {
		if value.IsNil() {
			candidate := reflect.New(value.Type().Elem())
			set, err := bindMultipartFiles(candidate.Elem(), field, files)
			if err == nil && set {
				value.Set(candidate)
			}
			return set, err
		}
		return bindMultipartFiles(value.Elem(), field, files)
	}
	if value.Kind() != reflect.Struct {
		return false, nil
	}
	set := false
	for index := range value.NumField() {
		child := value.Type().Field(index)
		if child.PkgPath != "" && !child.Anonymous {
			continue
		}
		childSet, err := bindMultipartFiles(value.Field(index), child, files)
		if err != nil {
			return false, err
		}
		set = set || childSet
	}
	return set, nil
}

func setMultipartFiles(value reflect.Value, files []*multipart.FileHeader) error {
	switch value.Kind() {
	case reflect.Ptr:
		if _, ok := value.Interface().(*multipart.FileHeader); ok {
			value.Set(reflect.ValueOf(files[0]))
			return nil
		}
	case reflect.Struct:
		if _, ok := value.Interface().(multipart.FileHeader); ok {
			value.Set(reflect.ValueOf(*files[0]))
			return nil
		}
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice {
			value.Set(reflect.MakeSlice(value.Type(), len(files), len(files)))
		} else if value.Len() != len(files) {
			return binding.ErrMultiFileHeaderLenInvalid
		}
		for index, file := range files {
			if err := setMultipartFiles(value.Index(index), []*multipart.FileHeader{file}); err != nil {
				return err
			}
		}
		return nil
	}
	return binding.ErrMultiFileHeader
}
