package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

func main() {
	var number, postalCode string

	fmt.Print("Tracking number: ")
	fmt.Scanln(&number)

	fmt.Print("Postal code: ")
	fmt.Scanln(&postalCode)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		40*time.Second,
	)

	defer cancel()

	client := track.NewGLS()

	result, err := client.Track(
		ctx,
		track.TrackingRequest{
			Number:     number,
			Carrier:    "gls",
			PostalCode: postalCode,
			Country:    "BE",
		},
	)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")

	if err := enc.Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
