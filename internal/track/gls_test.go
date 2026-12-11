package track

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGLSTracking(t *testing.T) {
	const number = "12345678901"

	calls := 0

	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			calls++

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			switch r.URL.Path {
			case "/shipments/verifications":
				if r.Method != http.MethodPost {
					t.Error("Expected POST")
				}

				var body map[string]string

				if err := json.NewDecoder(r.Body).
					Decode(&body); err != nil {
					t.Error(err)
				}

				if body["searchId"] != number ||
					body["postalCode"] != "1000" {
					t.Error("Unexpected request")
				}

				w.Write([]byte(`{
  "secretKeys": [{
    "secretKey": "fake-secret",
    "details": {
      "parcels": [
        {
          "parcelNumber": "99999999999",
          "status": "ORDER_RECEIVED"
        },
        {
          "parcelNumber": "12345678901",
          "status": "DELIVERED_TO_SAFEPLACE",
          "expectedDeliveryDate":
            "2026-05-27T00:00:00Z",
          "statusUpdatedAt":
            "2026-05-27T16:31:24Z",
          "deliveredTimestamp":
            "2026-05-27T16:23:52Z"
        }
      ]
    }
  }]
}`))

			case "/shipments/fake-secret/parcels/" +
				number + "/history":

				if r.Method != http.MethodGet {
					t.Error("Expected GET")
				}

				w.Write([]byte(`[
  {
    "id": "event-3",
    "name": "parcel-delivered-safe-place",
    "time": "2026-05-27T16:23:52Z",
    "status": "DELIVERED_TO_SAFEPLACE",
    "location": {
      "country": "BE",
      "fullAddress": "PRIVATE ADDRESS"
    }
  },
  {
    "id": "event-2",
    "name": "parcel-loaded-by-driver",
    "time": "2026-05-27T06:14:37Z",
    "status": "OUT_FOR_DELIVERY",
    "location": {
      "country": "BE",
      "type": "depot",
      "depotId": 73
    }
  },
  {
    "id": "event-1",
    "name": "parcel-data-received-sprint",
    "time": "2026-05-26T13:53:49Z",
    "status": "ORDER_RECEIVED"
  }
]`))

			default:
				http.NotFound(w, r)
			}
		},
	))

	defer server.Close()

	c := NewGLS()
	c.Base = server.URL

	result, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:     number,
			Carrier:    "gls",
			PostalCode: "1000",
			Country:    "BE",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !result.Found ||
		result.Status != StatusDelivered {
		t.Fatalf("Unexpected result: %+v", result)
	}

	if len(result.Events) != 3 {
		t.Fatalf(
			"Expected 3 events, got %d",
			len(result.Events),
		)
	}

	if result.Events[0].Status != StatusInfoReceived ||
		result.Events[2].Status != StatusDelivered {
		t.Fatal("Incorrect event ordering")
	}

	if result.At != "2026-05-27T16:23:52Z" {
		t.Fatal("Incorrect delivery timestamp")
	}

	if result.ExpectedFrom != "2026-05-27" {
		t.Fatal("Incorrect expected date")
	}

	raw, _ := json.Marshal(result)

	if strings.Contains(string(raw), "fake-secret") ||
		strings.Contains(string(raw), "PRIVATE ADDRESS") {
		t.Fatal("Sensitive data leaked")
	}

	if calls != 2 {
		t.Fatalf("Expected 2 requests, got %d", calls)
	}
}

func TestGLSNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"secretKeys":[]}`))
		},
	))

	defer server.Close()

	c := NewGLS()
	c.Base = server.URL

	result, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:     "12345678901",
			Carrier:    "gls",
			PostalCode: "1000",
			Country:    "BE",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Found {
		t.Fatal("Unexpected parcel found")
	}
}

func TestGLSMissingPostalCode(t *testing.T) {
	c := NewGLS()

	_, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:  "12345678901",
			Carrier: "gls",
			Country: "BE",
		},
	)

	if err != ErrMissingPostalCode {
		t.Fatalf("Unexpected error: %v", err)
	}
}
