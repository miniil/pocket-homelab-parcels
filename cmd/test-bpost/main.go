package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

func main() {
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("Tracking number: ")
	number, _ := reader.ReadString('\n')

	fmt.Print("Destination postal code: ")
	postalCode, _ := reader.ReadString('\n')

	ctx, cancel := context.WithTimeout(
		context.Background(),
		20*time.Second,
	)

	defer cancel()

	provider := track.NewBpost()

	result, err := provider.Track(
		ctx,
		track.TrackingRequest{
			Number:     strings.TrimSpace(number),
			Carrier:    "post-be",
			PostalCode: strings.TrimSpace(postalCode),
		},
	)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	output, err := json.MarshalIndent(result, "", "  ")

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	fmt.Println(string(output))
}
