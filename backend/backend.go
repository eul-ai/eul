package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/eul-ai/eul/agent"
)

// ErrLoginRequired is returned by Open when the login of a backend is missing or
// no longer works.
var ErrLoginRequired = errors.New("authentication required")

type Backend struct {
	ID   string
	Name string
	// KeyVariable names the environment variable for the API key. It is empty when
	// the backend has a login instead.
	KeyVariable string
	// Open checks credentials and loads the model catalog. home is the resolved
	// absolute Eul application directory.
	Open func(ctx context.Context, home, apiKey string) (*Runtime, error)
	// Auth is nil when the backend has no login.
	Auth func(home string) Authenticator
}

// Runtime is an opened backend. Provider is safe for concurrent use and is
// shared by every agent that uses the backend.
type Runtime struct {
	Provider agent.Provider
	Usage    func(context.Context) (AccountUsage, error)
	Catalog  map[string]ModelMetadata
	// Reviewer names the model for reviewing access requests, which thinks at the
	// low level. It is empty when the model of the session should do that.
	Reviewer string
	// ReportsCost is true when the provider's responses carry their cost.
	ReportsCost bool
}

func (runtime *Runtime) Model(name string) (ModelMetadata, error) {
	metadata, ok := runtime.Catalog[name]
	if !ok {
		return ModelMetadata{}, &ModelNotSupportedError{Model: name, AvailableModels: slices.Sorted(maps.Keys(runtime.Catalog))}
	}
	return metadata, nil
}

type Authenticator interface {
	LoginBrowser(context.Context, func(string) error) error
	LoginDevice(context.Context, func(DeviceCode) error) error
	Logout(context.Context) error
}

type DeviceCode struct {
	VerificationURL string
	UserCode        string
}

type AccountUsage struct {
	Windows           []UsageWindow
	SessionUsageUSD   *float64
	LimitRemainingUSD *float64
}

type UsageWindow struct {
	Duration    time.Duration
	UsedPercent int
	ResetsAt    time.Time
}

// Registry lists the available backends. Its first backend is the default.
type Registry []Backend

func (registry Registry) Lookup(id string) (Backend, error) {
	if id == "" {
		return registry[0], nil
	}
	for _, candidate := range registry {
		if candidate.ID == id {
			return candidate, nil
		}
	}
	return Backend{}, fmt.Errorf("backend: backend %q is not available", id)
}
