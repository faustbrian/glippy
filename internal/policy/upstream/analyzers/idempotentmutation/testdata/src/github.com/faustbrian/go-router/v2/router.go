package router

import "net/http"

type Middleware = func(http.Handler) http.Handler

type NamedMiddleware struct {
	Name       string
	Middleware Middleware
}

type Route struct {
	Name       string
	Methods    []string
	Path       string
	Handler    http.Handler
	Middleware []NamedMiddleware
}

type Option func(*Builder)

type Builder struct{}

func New(...Option) *Builder { return &Builder{} }

func WithMiddleware(...NamedMiddleware) Option { return nil }

func WithNotFound(http.Handler) Option { return nil }

func (*Builder) Register(Route) error { return nil }

func (*Builder) Mount(string, http.Handler) error { return nil }
