package server

import (
	"context"
	"testing"
)

func TestParcelDestination(t *testing.T) {
	a := newApp(t, nil)

	p := a.expect(
		201,
		a.alice,
		"POST",
		"/api/v1/parcels",
		map[string]any{
			"title":                   "Destination test",
			"destination_postal_code": "4053",
			"destination_country":     "be",
		},
	)

	pid := id(p)

	if p["destination_postal_code"] != "4053" ||
		p["destination_country"] != "BE" {
		t.Fatalf("unexpected destination: %v", p)
	}

	t.Run("Persisted destination", func(t *testing.T) {
		stored, err := a.st.GetParcel(
			context.Background(),
			a.ids["Alice"],
			int64(num(p, "id")),
		)

		if err != nil {
			t.Fatal(err)
		}

		if stored.DestinationPostalCode != "4053" ||
			stored.DestinationCountry != "BE" {
			t.Fatal("destination was not persisted")
		}
	})

	t.Run("Update destination", func(t *testing.T) {
		got := a.ok(
			a.alice,
			"PUT",
			"/api/v1/parcels/"+pid,
			map[string]any{
				"destination_postal_code": " 1234 ab ",
				"destination_country":     "nl",
			},
		)

		if got["destination_postal_code"] != "1234 AB" ||
			got["destination_country"] != "NL" {
			t.Fatalf("unexpected destination: %v", got)
		}
	})

	t.Run("Preserve unspecified fields", func(t *testing.T) {
		got := a.ok(
			a.alice,
			"PUT",
			"/api/v1/parcels/"+pid,
			map[string]any{
				"title": "Updated title",
			},
		)

		if got["destination_postal_code"] != "1234 AB" ||
			got["destination_country"] != "NL" {
			t.Fatal("destination fields were lost")
		}
	})

	t.Run("Invalid country", func(t *testing.T) {
		a.expect(
			400,
			a.alice,
			"PUT",
			"/api/v1/parcels/"+pid,
			map[string]any{
				"destination_country": "Belgium",
			},
		)
	})

	t.Run("Invalid postal code", func(t *testing.T) {
		a.expect(
			400,
			a.alice,
			"PUT",
			"/api/v1/parcels/"+pid,
			map[string]any{
				"destination_postal_code": "1234<script>",
			},
		)
	})

	t.Run("Other user cannot access destination", func(t *testing.T) {
		a.expect(
			404,
			a.bob,
			"GET",
			"/api/v1/parcels/"+pid,
			nil,
		)
	})

	t.Run("Clear destination", func(t *testing.T) {
		got := a.ok(
			a.alice,
			"PUT",
			"/api/v1/parcels/"+pid,
			map[string]any{
				"destination_postal_code": "",
				"destination_country":     "",
			},
		)

		if got["destination_postal_code"] != "" ||
			got["destination_country"] != "" {
			t.Fatal("destination was not cleared")
		}
	})

	t.Run("Optional destination", func(t *testing.T) {
		got := a.expect(
			201,
			a.alice,
			"POST",
			"/api/v1/parcels",
			map[string]any{
				"title": "Parcel without destination",
			},
		)

		if got["destination_postal_code"] != "" ||
			got["destination_country"] != "" {
			t.Fatal("unexpected default destination")
		}
	})
}
