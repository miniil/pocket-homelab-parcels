package track

import (
	"context"
	"errors"
	"testing"
)

// Fake provider used only by automated tests.
type testNativeProvider struct {
	id       string
	carriers []string
	received TrackingRequest
}

func (p *testNativeProvider) ID() string {
	return p.id
}

func (p *testNativeProvider) Name() string {
	return p.id
}

func (p *testNativeProvider) Supports(carrier string) bool {
	for _, c := range p.carriers {
		if carrier == c {
			return true
		}
	}

	return false
}

func (p *testNativeProvider) Track(
	ctx context.Context,
	request TrackingRequest,
) (*Result, error) {
	p.received = request

	if request.PostalCode == "" {
		return nil, ErrMissingPostalCode
	}

	return &Result{
		Number: request.Number,
		Found:  true,
		Status: StatusInTransit,
		Text:   "Parcel in transit",
	}, nil
}

func TestNativeProviderRegistry(t *testing.T) {
	registry := NewProviderRegistry()

	bpost := &testNativeProvider{
		id:       "bpost",
		carriers: []string{"post-be"},
	}

	postnl := &testNativeProvider{
		id:       "postnl",
		carriers: []string{"postnl", "post-nl"},
	}

	if err := registry.Register(bpost); err != nil {
		t.Fatal(err)
	}

	if err := registry.Register(postnl); err != nil {
		t.Fatal(err)
	}

	t.Run("Resolve bpost", func(t *testing.T) {
		p, ok := registry.Resolve("post-be")

		if !ok || p.ID() != "bpost" {
			t.Fatal("bpost provider not found")
		}
	})

	t.Run("Resolve PostNL alias", func(t *testing.T) {
		p, ok := registry.Resolve("post-nl")

		if !ok || p.ID() != "postnl" {
			t.Fatal("PostNL provider not found")
		}
	})

	t.Run("Duplicate provider rejected", func(t *testing.T) {
		if registry.Register(bpost) == nil {
			t.Fatal("duplicate provider accepted")
		}
	})

	t.Run("Unsupported carrier", func(t *testing.T) {
		if _, ok := registry.Resolve("unknown"); ok {
			t.Fatal("unexpected provider")
		}
	})

	t.Run("List providers", func(t *testing.T) {
		if len(registry.List()) != 2 {
			t.Fatal("expected two providers")
		}
	})

	t.Run("Track parcel", func(t *testing.T) {
		result, err := registry.Track(
			context.Background(),
			TrackingRequest{
				Number:     "RR 123456785 BE",
				Carrier:    " POST-BE ",
				PostalCode: "4053",
				Country:    "be",
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if result.Status != StatusInTransit {
			t.Fatal("unexpected tracking status")
		}

		if result.Number != "RR123456785BE" {
			t.Fatal("tracking number not normalized")
		}

		if bpost.received.Country != "BE" {
			t.Fatal("country not normalized")
		}
	})

	t.Run("Detect carrier automatically", func(t *testing.T) {
		_, err := registry.Track(
			context.Background(),
			TrackingRequest{
				Number:     "RR123456785BE",
				PostalCode: "4053",
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if bpost.received.Carrier != "post-be" {
			t.Fatal("carrier not detected")
		}
	})

	t.Run("Missing postal code", func(t *testing.T) {
		_, err := registry.Track(
			context.Background(),
			TrackingRequest{
				Number:  "RR123456785BE",
				Carrier: "post-be",
			},
		)

		if !errors.Is(err, ErrMissingPostalCode) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("Invalid tracking number", func(t *testing.T) {
		_, err := registry.Track(
			context.Background(),
			TrackingRequest{
				Number:  "123",
				Carrier: "post-be",
			},
		)

		if !errors.Is(err, ErrInvalidNumber) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("Unsupported tracking request", func(t *testing.T) {
		_, err := registry.Track(
			context.Background(),
			TrackingRequest{
				Number:  "123456789012",
				Carrier: "unknown",
			},
		)

		if !errors.Is(err, ErrUnsupportedCarrier) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("Cancelled request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := registry.Track(
			ctx,
			TrackingRequest{
				Number:     "RR123456785BE",
				Carrier:    "post-be",
				PostalCode: "4053",
			},
		)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
