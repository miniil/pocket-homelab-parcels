package track

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Tracking provider errors.
var (
	ErrUnsupportedCarrier  = errors.New("unsupported carrier")
	ErrMissingPostalCode   = errors.New("destination postal code required")
	ErrMissingCountry      = errors.New("destination country required")
	ErrInvalidNumber       = errors.New("invalid tracking number")
	ErrTrackingUnavailable = errors.New("tracking temporarily unavailable")
)

// TrackingRequest contains the information a provider
// may need to retrieve tracking events.
type TrackingRequest struct {
	Number     string
	Carrier    string
	PostalCode string
	Country    string
}

// Normalized returns a normalized tracking request.
func (r TrackingRequest) Normalized() TrackingRequest {
	r.Number = Normalize(r.Number)
	r.Carrier = strings.ToLower(strings.TrimSpace(r.Carrier))
	r.PostalCode = strings.ToUpper(strings.TrimSpace(r.PostalCode))
	r.Country = strings.ToUpper(strings.TrimSpace(r.Country))

	if r.Carrier == "" {
		r.Carrier = Detect(r.Number)
	}

	return r
}

// Provider describes a native tracking provider.
type Provider interface {
	ID() string
	Name() string
	Supports(carrier string) bool
	Track(ctx context.Context, request TrackingRequest) (*Result, error)
}

// ProviderRegistry contains the available native providers.
// Providers are registered at startup, before concurrent use.
type ProviderRegistry struct {
	providers []Provider
}

// NewProviderRegistry creates a provider registry.
func NewProviderRegistry() *ProviderRegistry {
	return &ProviderRegistry{
		providers: make([]Provider, 0),
	}
}

// Register adds a provider to the registry.
func (r *ProviderRegistry) Register(p Provider) error {
	if p == nil {
		return errors.New("provider cannot be nil")
	}

	id := strings.TrimSpace(p.ID())

	if id == "" || id != p.ID() {
		return errors.New("invalid provider ID")
	}

	if _, exists := r.Get(id); exists {
		return fmt.Errorf("provider %q already registered", id)
	}

	r.providers = append(r.providers, p)

	return nil
}

// Get finds a provider by its ID.
func (r *ProviderRegistry) Get(id string) (Provider, bool) {
	for _, p := range r.providers {
		if p.ID() == id {
			return p, true
		}
	}

	return nil, false
}

// Resolve finds the first provider supporting a carrier.
// Registration order determines priority.
func (r *ProviderRegistry) Resolve(carrier string) (Provider, bool) {
	carrier = strings.ToLower(strings.TrimSpace(carrier))

	for _, p := range r.providers {
		if p.Supports(carrier) {
			return p, true
		}
	}

	return nil, false
}

// List returns the registered providers.
func (r *ProviderRegistry) List() []Provider {
	return append([]Provider(nil), r.providers...)
}

// Track retrieves tracking information using a native provider.
func (r *ProviderRegistry) Track(
	ctx context.Context,
	request TrackingRequest,
) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	request = request.Normalized()

	if !ValidNumber(request.Number) {
		return nil, ErrInvalidNumber
	}

	provider, ok := r.Resolve(request.Carrier)

	if !ok {
		return nil, fmt.Errorf(
			"%w: %s",
			ErrUnsupportedCarrier,
			request.Carrier,
		)
	}

	return provider.Track(ctx, request)
}

// RequiresPostalCode reports whether a native provider
// needs the destination postal code.
func RequiresPostalCode(provider string) bool {
	switch provider {
	case "bpost", "gls":
		return true
	default:
		return false
	}
}
