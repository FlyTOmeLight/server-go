package core

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type Engine = gin.Engine

type Router = gin.IRouter

type RouterGroup = gin.RouterGroup

type Context = gin.Context

type HandlerFunc = gin.HandlerFunc

type ResponseWriter = gin.ResponseWriter

// H is a map used for structured HTTP responses.
type H = gin.H

const (
	DebugMode   = gin.DebugMode
	ReleaseMode = gin.ReleaseMode
	TestMode    = gin.TestMode
)

// SetMode sets the process-wide Gin mode.
func SetMode(value string) {
	gin.SetMode(value)
}

// NewEngine creates an HTTP engine without default middleware.
func NewEngine() *Engine {
	return gin.New()
}

// CreateTestContext creates a context backed by w and a fresh engine for tests.
func CreateTestContext(w http.ResponseWriter) (*Context, *Engine) {
	return gin.CreateTestContext(w)
}
