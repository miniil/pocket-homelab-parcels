package track

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type GLS struct {
	Base string
	HTTP *http.Client
}

func NewGLS() *GLS {
	return &GLS{
		Base: "https://fds-api.mygls.be",
		HTTP: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(
				req *http.Request,
				via []*http.Request,
			) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *GLS) ID() string {
	return "gls"
}

func (c *GLS) Name() string {
	return "GLS"
}

func (c *GLS) Supports(carrier string) bool {
	return carrier == "gls"
}

type glsParcel struct {
	Number    string `json:"parcelNumber"`
	Status    string `json:"status"`
	Expected  string `json:"expectedDeliveryDate"`
	Updated   string `json:"statusUpdatedAt"`
	Delivered string `json:"deliveredTimestamp"`
}

type glsVerification struct {
	SecretKeys []struct {
		SecretKey string `json:"secretKey"`
		Details   struct {
			Parcels []glsParcel `json:"parcels"`
		} `json:"details"`
	} `json:"secretKeys"`
}

type glsHistoryEvent struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Time     string `json:"time"`
	Status   string `json:"status"`
	Location struct {
		Country string `json:"country"`
		Type    string `json:"type"`
		DepotID int    `json:"depotId"`
	} `json:"location"`
}

func glsStatus(code string) string {
	switch code {
	case "ORDER_RECEIVED":
		return StatusInfoReceived

	case "IN_TRANSIT",
		"IN_TRANSIT_INTERNATIONAL",
		"IN_WAREHOUSE":
		return StatusInTransit

	case "OUT_FOR_DELIVERY":
		return StatusOutForDelivery

	case "DELIVERED_TO_SAFEPLACE",
		"DELIVERED":
		return StatusDelivered

	case "REFUSED":
		return StatusException

	case "RETURNED_TO_SENDER":
		return StatusReturned
	}

	return StatusPending
}

func glsDescription(name, status string) string {
	switch name {
	case "parcel-data-received-sprint":
		return "Shipment information received"

	case "parcel-delivery-redirected-safeplace":
		return "Delivery instructions updated"

	case "parcel-received-outbound-export-partner":
		return "Parcel received by export partner"

	case "parcel-received-outbound-hub-label-readable-conveyable":
		return "Parcel received at transit hub"

	case "parcel-received-inbound-depot-label-readable-conveyable":
		return "Parcel received at delivery depot"

	case "parcel-loaded-by-driver":
		return "Parcel loaded for delivery"

	case "parcel-delivered-safe-place":
		return "Parcel delivered to safe place"
	}

	if s := glsStatus(status); s != StatusPending {
		return StatusLabel(s)
	}

	return "Carrier status: " + status
}

// Never expose request URLs, response bodies or secret keys
// in errors returned to the application.
func (c *GLS) call(
	ctx context.Context,
	method, path string,
	body any,
	out any,
) error {
	var reader io.Reader

	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return errors.New("GLS: invalid request")
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		method,
		strings.TrimRight(c.Base, "/")+path,
		reader,
	)

	if err != nil {
		return errors.New("GLS: invalid request")
	}

	req.Header.Set("Accept", "application/json")

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.HTTP.Do(req)

	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("GLS: connection failed")
	}

	defer res.Body.Close()

	if res.StatusCode == http.StatusTooManyRequests {
		return errors.New("GLS: too many requests")
	}

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GLS: HTTP %d", res.StatusCode)
	}

	const maxSize = 2 << 20

	raw, err := io.ReadAll(
		io.LimitReader(res.Body, maxSize+1),
	)

	if err != nil || len(raw) > maxSize {
		return errors.New("GLS: invalid response size")
	}

	if err := json.Unmarshal(raw, out); err != nil {
		return errors.New("GLS: invalid JSON response")
	}

	return nil
}

func (c *GLS) Track(
	ctx context.Context,
	r TrackingRequest,
) (*Result, error) {
	r = r.Normalized()

	if !c.Supports(r.Carrier) ||
		(r.Country != "" && r.Country != "BE") {
		return nil, ErrUnsupportedCarrier
	}

	if !ValidNumber(r.Number) {
		return nil, ErrInvalidNumber
	}

	if r.PostalCode == "" {
		return nil, ErrMissingPostalCode
	}

	result := &Result{
		Number:      r.Number,
		CarrierName: "GLS",
		Status:      StatusPending,
		Events:      []Event{},
	}

	// Step 1: verify tracking number and destination.

	var verification glsVerification

	err := c.call(
		ctx,
		http.MethodPost,
		"/shipments/verifications",
		map[string]string{
			"searchId":   r.Number,
			"postalCode": r.PostalCode,
		},
		&verification,
	)

	if err != nil {
		return nil, err
	}

	var parcel glsParcel
	var key string
	matches := 0

	for _, shipment := range verification.SecretKeys {
		for _, p := range shipment.Details.Parcels {
			if Normalize(p.Number) == r.Number {
				parcel = p
				key = shipment.SecretKey
				matches++
			}
		}
	}

	if matches == 0 {
		return result, nil
	}

	if matches != 1 || key == "" {
		return nil, errors.New(
			"GLS: ambiguous or incomplete shipment",
		)
	}

	result.Found = true
	result.Status = glsStatus(parcel.Status)
	result.ExpectedFrom = dateOnly(parcel.Expected)
	result.Text = glsDescription("", parcel.Status)
	result.At = normTime(parcel.Updated)

	if result.Status == StatusDelivered {
		if delivered := normTime(parcel.Delivered); delivered != "" {
			result.At = delivered
		}
	}

	// Step 2: retrieve the history.
	// The key exists only in memory during this request.

	var history []glsHistoryEvent

	path := "/shipments/" +
		url.PathEscape(key) +
		"/parcels/" +
		url.PathEscape(r.Number) +
		"/history"

	if err := c.call(
		ctx,
		http.MethodGet,
		path,
		nil,
		&history,
	); err != nil {
		return nil, err
	}

	seen := map[string]bool{}

	for _, h := range history {
		at := normTime(h.Time)

		if at == "" {
			continue
		}

		location := h.Location.Country

		if h.Location.Type == "depot" &&
			h.Location.DepotID > 0 {
			location = strings.TrimSpace(
				fmt.Sprintf(
					"%s Depot %d",
					location,
					h.Location.DepotID,
				),
			)
		}

		event := Event{
			At:          at,
			Status:      glsStatus(h.Status),
			Description: glsDescription(h.Name, h.Status),
			Location:    location,
		}

		fingerprint := h.ID

		if fingerprint == "" {
			fingerprint = event.Fingerprint("gls")
		}

		if seen[fingerprint] {
			continue
		}

		seen[fingerprint] = true
		result.Events = append(result.Events, event)
	}

	sortEvents(result.Events)

	if n := len(result.Events); n > 0 {
		last := result.Events[n-1]

		if last.Status == result.Status &&
			(last.Status != StatusDelivered ||
				result.At == last.At) {
			result.Text = last.Description
			result.Location = last.Location
			result.At = last.At
		}
	}

	return result, nil
}
