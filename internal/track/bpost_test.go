package track

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBpostTracking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/items" {
				t.Error("unexpected endpoint")
			}

			if r.URL.Query().Get("itemIdentifier") !=
				"RR123456785BE" {
				t.Error("incorrect tracking number")
			}

			if r.URL.Query().Get("postalCode") != "4053" {
				t.Error("incorrect postal code")
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			fmt.Fprint(w, `{
                "items": [{
                    "activeStep": {
                        "name": "in_transit",
                        "label": {
                            "main": {
                                "FR": "En cours de transport"
                            }
                        }
                    },
                    "events": [{
                        "date": "2026-12-09",
                        "time": "08:30:00",
                        "key": {
                            "FR": {
                                "description":
                                    "Votre colis est en route"
                            },
                            "EN": {
                                "description":
                                    "Your parcel is on its way"
                            }
                        }
                    }]
                }]
            }`)
		},
	))

	defer srv.Close()

	b := NewBpost()
	b.Base = srv.URL

	registry := NewProviderRegistry()

	if err := registry.Register(b); err != nil {
		t.Fatal(err)
	}

	result, err := registry.Track(
		context.Background(),
		TrackingRequest{
			Number:     "RR123456785BE",
			Carrier:    "post-be",
			PostalCode: "4053",
			Country:    "BE",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !result.Found ||
		result.Status != StatusInTransit {
		t.Fatalf("unexpected result: %+v", result)
	}

	if result.Text != "Votre colis est en route" {
		t.Fatalf("unexpected description: %s", result.Text)
	}

	if len(result.Events) != 1 {
		t.Fatal("expected one tracking event")
	}

	if result.At != "2026-12-09T08:30:00+01:00" {
		t.Fatalf("incorrect event time: %s", result.At)
	}
}

func TestBpostMissingPostalCode(t *testing.T) {
	b := NewBpost()

	_, err := b.Track(
		context.Background(),
		TrackingRequest{
			Number:  "RR123456785BE",
			Carrier: "post-be",
		},
	)

	if !errors.Is(err, ErrMissingPostalCode) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBpostResponses(t *testing.T) {
	cases := []struct {
		name      string
		code      int
		body      string
		wantError bool
		found     bool
		status    string
	}{
		{
			"Not found",
			200,
			`{"items":[]}`,
			false,
			false,
			StatusPending,
		},
		{
			"API error",
			200,
			`{"error":"NO_DATA_FOUND"}`,
			true,
			false,
			"",
		},
		{
			"Rate limited",
			429,
			"",
			true,
			false,
			"",
		},
		{
			"Invalid JSON",
			200,
			`<html>Error</html>`,
			true,
			false,
			"",
		},
		{
			"Delivered",
			200,
			`{"items":[{
                "activeStep":{"name":"delivered"}
            }]}`,
			false,
			true,
			StatusDelivered,
		},
		{
			"Ambiguous delivery",
			200,
			`{"items":[{
                "activeStep":{
                    "name":"delivered_kariboo_point"
                }
            }]}`,
			false,
			false,
			StatusPending,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.code)
					fmt.Fprint(w, tc.body)
				},
			))

			defer srv.Close()

			b := NewBpost()
			b.Base = srv.URL

			result, err := b.Track(
				context.Background(),
				TrackingRequest{
					Number:     "RR123456785BE",
					Carrier:    "post-be",
					PostalCode: "4053",
				},
			)

			if (err != nil) != tc.wantError {
				t.Fatalf("unexpected error: %v", err)
			}

			if err == nil {
				if result.Found != tc.found ||
					result.Status != tc.status {
					t.Fatalf(
						"unexpected result: %+v",
						result,
					)
				}
			}
		})
	}
}

func TestBpostFrenchEventStatus(t *testing.T) {
	cases := map[string]string{
		"Envoi déposé à l'entreprise postale locale":                 StatusInTransit,
		"Envoi prêt au départ":                                       StatusInTransit,
		"Votre colis international est prêt à être traité par bpost": StatusInTransit,
		"Arrivée au dépôt":                                           StatusInTransit,
		"Départ du bureau d'échange":                                 StatusInTransit,
		"Envoi en cours de préparation chez l'expéditeur":            StatusInfoReceived,
		"Envoi arrivé chez le transporteur local":                    StatusInTransit,
		"L'envoi est en cours de préparation par le facteur":         StatusInTransit,
		"Envoi en route pour distribution":                           StatusOutForDelivery,
		"Envoi distribué":                                            StatusDelivered,
		"Envoi non distribué":                                        StatusException,
		"Description inconnue":                                       StatusPending,
	}

	for description, want := range cases {
		event := bpostEvent{
			Key: map[string]bpostTranslation{
				"FR": {Description: description},
			},
		}

		got := bpostEventStatus(event)

		if got != want {
			t.Errorf(
				"%q: got %q, want %q",
				description, got, want,
			)
		}
	}
}
