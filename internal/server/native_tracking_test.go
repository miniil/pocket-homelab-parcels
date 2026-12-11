package server

import (
	"context"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

type fakeNativeProvider struct{}

func (p *fakeNativeProvider) ID() string {
	return "bpost"
}

func (p *fakeNativeProvider) Name() string {
	return "bpost"
}

func (p *fakeNativeProvider) Supports(carrier string) bool {
	return carrier == "post-be"
}

func (p *fakeNativeProvider) Track(
	ctx context.Context,
	request track.TrackingRequest,
) (*track.Result, error) {
	if request.PostalCode == "" {
		return nil, track.ErrMissingPostalCode
	}

	at := "2026-11-13T15:43:00+01:00"

	return &track.Result{
		Number:      request.Number,
		Found:       true,
		Status:      track.StatusDelivered,
		Text:        "Envoi distribué",
		At:          at,
		CarrierName: "bpost",
		Events: []track.Event{
			{
				At:          "2026-11-13T11:11:00+01:00",
				Status:      track.StatusOutForDelivery,
				Description: "Envoi en route pour distribution",
			},
			{
				At:          at,
				Status:      track.StatusDelivered,
				Description: "Envoi distribué",
			},
		},
	}, nil
}

func TestNativeProviderSelection(t *testing.T) {
	a := newApp(t, nil)

	a.s.nativeProviders = track.NewProviderRegistry()

	if err := a.s.nativeProviders.Register(
		&fakeNativeProvider{},
	); err != nil {
		t.Fatal(err)
	}

	st := store.Settings{
		TrackCainiao: true,
	}

	p := store.Parcel{
		TrackingNumber:        "RR123456785BE",
		Carrier:               "post-be",
		Status:                track.StatusPending,
		DestinationPostalCode: "4053",
		DestinationCountry:    "BE",
	}

	if got := a.s.providerFor(st, p); got != "bpost" {
		t.Fatalf("expected bpost, got %q", got)
	}

	st.Track17Key = "test-key"

	if got := a.s.providerFor(st, p); got != "bpost" {
		t.Fatalf("native provider should have priority, got %q", got)
	}

	p.DestinationPostalCode = ""

	if got := a.s.providerFor(st, p); got != "17track" {
		t.Fatalf("expected 17track fallback, got %q", got)
	}

	st.Track17Key = ""

	if got := a.s.providerFor(st, p); got != "" {
		t.Fatalf("unexpected provider: %q", got)
	}

	p.DestinationPostalCode = "4053"
	p.Status = track.StatusDelivered

	if got := a.s.providerFor(st, p); got != "" {
		t.Fatalf("delivered parcel should not be tracked: %q", got)
	}

	p.Status = track.StatusPending
	p.Archived = true

	if got := a.s.providerFor(st, p); got != "" {
		t.Fatalf("archived parcel should not be tracked: %q", got)
	}
}

func TestNativeTrackingApplies(t *testing.T) {
	a := newApp(t, nil)

	a.s.nativeProviders = track.NewProviderRegistry()

	if err := a.s.nativeProviders.Register(
		&fakeNativeProvider{},
	); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	uid := a.ids["Alice"]

	p := &store.Parcel{
		Title:                 "Native tracking test",
		TrackingNumber:        "RR123456785BE",
		Carrier:               "post-be",
		Status:                track.StatusPending,
		DestinationPostalCode: "4053",
		DestinationCountry:    "BE",
		StatusAt:              time.Now().UTC().Format(time.RFC3339),
	}

	if err := a.st.CreateParcel(ctx, uid, p); err != nil {
		t.Fatal(err)
	}

	changed, err := a.s.checkParcel(ctx, uid, p)

	if err != nil {
		t.Fatal(err)
	}

	if !changed {
		t.Fatal("expected tracking changes")
	}

	got, err := a.st.GetParcel(ctx, uid, p.ID)

	if err != nil {
		t.Fatal(err)
	}

	if got.Provider != "bpost" {
		t.Fatalf("provider not persisted: %q", got.Provider)
	}

	if got.Status != track.StatusDelivered {
		t.Fatalf("unexpected status: %q", got.Status)
	}

	if got.DeliveredAt == "" {
		t.Fatal("delivery date missing")
	}

	if got.NextCheckAt != "" {
		t.Fatal("delivered parcel must not be checked again")
	}

	events, err := a.st.ListEvents(ctx, uid, p.ID)

	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 {
		t.Fatalf("expected two events, got %d", len(events))
	}

	for _, e := range events {
		if e.Source != "bpost" {
			t.Fatalf("unexpected event source: %q", e.Source)
		}
	}
}

func TestNativeCompletedParcel(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]

	for _, status := range []string{
		track.StatusDelivered,
		track.StatusReturned,
		track.StatusExpired,
	} {
		p := &store.Parcel{
			Status:                status,
			Carrier:               "post-be",
			TrackingNumber:        "RR123456785BE",
			DestinationPostalCode: "1000",
			Provider:              "bpost",
		}

		changed, err := a.s.checkParcel(ctx, uid, p)

		if changed || err != nil {
			t.Fatalf(
				"Completed parcel %s: changed=%v err=%v",
				status, changed, err,
			)
		}

		if p.Provider != "bpost" {
			t.Fatal("Historical provider was lost")
		}
	}

	p := &store.Parcel{
		Status:   track.StatusInTransit,
		Archived: true,
		Provider: "bpost",
	}

	changed, err := a.s.checkParcel(ctx, uid, p)

	if changed || err != nil {
		t.Fatalf("Archived parcel: changed=%v err=%v",
			changed, err)
	}
}
