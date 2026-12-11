package track

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata"
)

const bpostMaxResponse = 2 << 20

type Bpost struct {
	Base string
	HTTP *http.Client
}

func NewBpost() *Bpost {
	return &Bpost{
		Base: "https://track.bpost.cloud/track",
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

func (b *Bpost) ID() string {
	return "bpost"
}

func (b *Bpost) Name() string {
	return "bpost"
}

func (b *Bpost) Supports(carrier string) bool {
	return carrier == "post-be" || carrier == "bpost"
}

type bpostTranslation struct {
	Description string `json:"description"`
}

type bpostEvent struct {
	Date string                      `json:"date"`
	Time string                      `json:"time"`
	Key  map[string]bpostTranslation `json:"key"`
}

type bpostItem struct {
	ActiveStep struct {
		Name  string `json:"name"`
		Label struct {
			Main map[string]string `json:"main"`
		} `json:"label"`
	} `json:"activeStep"`

	Events []bpostEvent `json:"events"`

	ActualDeliveryInformation struct {
		ActualDeliveryTime struct {
			Day string `json:"day"`
		} `json:"actualDeliveryTime"`
	} `json:"actualDeliveryInformation"`
}

type bpostResponse struct {
	Error json.RawMessage `json:"error"`
	Items []bpostItem     `json:"items"`
}

func bpostEventTime(day, hour string) string {
	loc, err := time.LoadLocation("Europe/Brussels")

	if err != nil {
		return ""
	}

	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
	} {
		parsed, err := time.ParseInLocation(
			layout,
			strings.TrimSpace(day+" "+hour),
			loc,
		)

		if err == nil {
			return parsed.Format(time.RFC3339)
		}
	}

	return ""
}

func bpostDescription(e bpostEvent) string {
	for _, language := range []string{"FR", "EN", "NL", "DE"} {
		if d := strings.TrimSpace(
			e.Key[language].Description,
		); d != "" {
			return d
		}
	}

	return ""
}

// Prefer conservative status recognition.
// Unknown statuses must not mark a parcel delivered.
// bpostEventStatus maps the French descriptions used by bpost.
func bpostEventStatus(e bpostEvent) string {
	fr := strings.ToLower(
		strings.TrimSpace(e.Key["FR"].Description),
	)

	groups := []struct {
		status string
		words  []string
	}{
		{
			StatusReturned,
			[]string{
				"retour à l'expéditeur",
				"renvoyé à l'expéditeur",
			},
		},
		{
			StatusException,
			[]string{
				"échec de livraison",
				"distribution impossible",
				"non distribué",
				"tentative de distribution",
				"n'a pas pu être distribué",
			},
		},
		{
			StatusPickup,
			[]string{
				"disponible au point",
				"prêt à être retiré",
				"disponible pour enlèvement",
			},
		},
		{
			StatusDelivered,
			[]string{
				"envoi distribué",
				"colis livré",
				"envoi livré",
			},
		},
		{
			StatusOutForDelivery,
			[]string{
				"envoi en route pour distribution",
				"en cours de distribution",
				"en cours de livraison",
			},
		},
		{
			StatusInfoReceived,
			[]string{
				"préparation chez l'expéditeur",
				"étiquette créée",
				"données d'envoi reçues",
			},
		},
		{
			StatusInTransit,
			[]string{
				"déposé à l'entreprise postale",
				"prêt au départ",
				"prêt à être traité par bpost",
				"arrivée au dépôt",
				"départ du bureau d'échange",
				"arrivé chez le transporteur",
				"préparation par le facteur",
				"en cours de transport",
				"en cours de traitement",
				"en route",
			},
		},
	}

	for _, group := range groups {
		for _, word := range group.words {
			if strings.Contains(fr, word) {
				return group.status
			}
		}
	}

	return firstNonEmpty(
		Classify(e.Key["EN"].Description),
		StatusPending,
	)
}

func bpostStatus(step string) string {
	switch strings.ToLower(strings.TrimSpace(step)) {
	case "delivered":
		return StatusDelivered
	case "out_for_delivery":
		return StatusOutForDelivery
	case "ready_for_pickup", "available_for_pickup":
		return StatusPickup
	case "in_transit":
		return StatusInTransit
	case "label_created", "announced":
		return StatusInfoReceived
	case "returned_to_sender":
		return StatusReturned
	case "delivery_failed":
		return StatusException
	}

	return ""
}

func (b *Bpost) Track(
	ctx context.Context,
	request TrackingRequest,
) (*Result, error) {
	request = request.Normalized()

	if !ValidNumber(request.Number) {
		return nil, ErrInvalidNumber
	}

	if !b.Supports(request.Carrier) {
		return nil, ErrUnsupportedCarrier
	}

	if request.PostalCode == "" {
		return nil, ErrMissingPostalCode
	}

	query := url.Values{
		"itemIdentifier": {request.Number},
		"postalCode":     {request.PostalCode},
	}

	endpoint := strings.TrimRight(b.Base, "/") +
		"/items?" + query.Encode()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		endpoint,
		nil,
	)

	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")

	res, err := b.HTTP.Do(req)

	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		// Do not expose the request URL containing private data.
		return nil, fmt.Errorf(
			"%w: bpost connection failed",
			ErrTrackingUnavailable,
		)
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"%w: bpost HTTP %d",
			ErrTrackingUnavailable,
			res.StatusCode,
		)
	}

	raw, err := io.ReadAll(
		io.LimitReader(res.Body, bpostMaxResponse+1),
	)

	if err != nil {
		return nil, fmt.Errorf("cannot read bpost response")
	}

	if len(raw) > bpostMaxResponse {
		return nil, fmt.Errorf("bpost response too large")
	}

	var data bpostResponse

	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid bpost JSON response")
	}

	if len(data.Error) > 0 &&
		string(data.Error) != "null" &&
		string(data.Error) != `""` {
		return nil, fmt.Errorf(
			"%w: bpost rejected the tracking request",
			ErrTrackingUnavailable,
		)
	}

	result := &Result{
		Number:      request.Number,
		CarrierName: "bpost",
		Status:      StatusPending,
		Events:      []Event{},
	}

	if len(data.Items) == 0 {
		return result, nil
	}

	if len(data.Items) != 1 {
		return nil, fmt.Errorf("unexpected number of bpost items")
	}

	item := data.Items[0]

	for _, e := range item.Events {
		description := bpostDescription(e)
		at := bpostEventTime(e.Date, e.Time)

		if description == "" || at == "" {
			continue
		}

		status := bpostEventStatus(e)

		result.Events = append(result.Events, Event{
			At:          at,
			Status:      status,
			Description: description,
		})
	}

	sortEvents(result.Events)

	if n := len(result.Events); n > 0 {
		last := result.Events[n-1]

		result.Text = last.Description
		result.At = last.At
		result.Status = last.Status
		result.Found = true
	}

	label := firstNonEmpty(
		item.ActiveStep.Label.Main["FR"],
		item.ActiveStep.Label.Main["EN"],
		item.ActiveStep.Label.Main["NL"],
	)

	if result.Text == "" {
		result.Text = label
	}

	status := bpostStatus(item.ActiveStep.Name)

	// Pickup-point delivery is not necessarily collection
	// by the recipient. Do not infer final delivery from
	// ambiguous active-step names or event descriptions.
	if status != "" && status != StatusDelivered {
		result.Status = status
		result.Found = true
	}

	if result.Status == StatusDelivered {
		result.Status = StatusPending
	}

	// Only the explicit delivered step confirms final delivery
	// in this initial implementation.
	if status == StatusDelivered {
		result.Status = StatusDelivered
		result.Found = true
	}

	return result, nil
}
