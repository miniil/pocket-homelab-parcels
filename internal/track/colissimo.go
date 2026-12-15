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
)

type Colissimo struct {
	Base string
	HTTP *http.Client
}

var _ Provider = (*Colissimo)(nil)

func NewColissimo() *Colissimo {
	return &Colissimo{
		Base: "https://www.laposte.fr/ssu/sun/back/suivi-unifie/",
		HTTP: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Colissimo) ID() string {
	return "colissimo"
}

func (c *Colissimo) Name() string {
	return "La Poste / Colissimo"
}

func (c *Colissimo) Supports(carrier string) bool {
	return carrier == "post-fr" || carrier == "colissimo"
}

type colissimoEvent struct {
	Group   string `json:"group"`
	Code    string `json:"code"`
	Label   string `json:"label"`
	Date    string `json:"date"`
	Country string `json:"country"`
}

type colissimoResponse struct {
	ReturnCode int `json:"returnCode"`
	Shipment   struct {
		Number  string           `json:"idShip"`
		Product string           `json:"product"`
		IsFinal bool             `json:"isFinal"`
		Events  []colissimoEvent `json:"event"`

		CurrentState struct {
			Code       string `json:"code"`
			LongLabel  string `json:"longLabel"`
			ShortLabel string `json:"shortLabel"`
		} `json:"currentState"`
	} `json:"shipment"`
}

func colissimoStatus(code, label string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	t := strings.ToLower(label)
	t = strings.ReplaceAll(t, "’", "'")

	switch code {
	case "EXPANN", "DR1":
		return StatusInfoReceived
	}

	contains := func(values ...string) bool {
		for _, v := range values {
			if strings.Contains(t, v) {
				return true
			}
		}
		return false
	}

	switch {
	case contains(
		"bientôt nous être confié",
		"en cours de préparation",
		"en train d'être préparé"):
		return StatusInfoReceived

	case contains(
		"retour à l'expéditeur",
		"retourné à l'expéditeur"):
		return StatusReturned

	case contains(
		"n'a pas pu être livré",
		"n'a pas été livré",
		"échec de livraison",
		"incident de livraison"):
		return StatusException

	case contains(
		"disponible en point de retrait",
		"disponible en bureau de poste"):
		return StatusPickup

	case contains(
		"en cours de livraison",
		"en tournée de livraison"):
		return StatusOutForDelivery

	case contains(
		"a été livré",
		"est livré",
		"remis en main propre"):
		return StatusDelivered

	case contains(
		"en cours d'acheminement",
		"en transit",
		"pris en charge",
		"a quitté"):
		return StatusInTransit
	}

	return ""
}

func ParseColissimo(number string, raw []byte) (*Result, error) {
	var responses []colissimoResponse

	if err := json.Unmarshal(raw, &responses); err != nil {
		return nil, fmt.Errorf("Colissimo: invalid JSON response")
	}

	if len(responses) == 0 {
		return nil, fmt.Errorf("Colissimo: empty response")
	}

	answer := responses[0]

	if answer.ReturnCode != 200 {
		return nil, fmt.Errorf(
			"Colissimo: service error %d",
			answer.ReturnCode,
		)
	}

	shipment := answer.Shipment

	if Normalize(shipment.Number) != Normalize(number) {
		return nil, fmt.Errorf("Colissimo: unexpected tracking number")
	}

	result := &Result{
		Number:      number,
		CarrierName: "La Poste",
		Events:      []Event{},
	}

	if strings.EqualFold(shipment.Product, "colissimo") {
		result.CarrierName = "Colissimo"
	}

	for _, item := range shipment.Events {
		at := normTime(item.Date)
		label := strings.TrimSpace(item.Label)

		if at == "" || label == "" {
			continue
		}

		status := colissimoStatus(item.Group, label)

		if status == "" {
			status = colissimoStatus(item.Code, label)
		}

		result.Events = append(result.Events, Event{
			At:          at,
			Status:      status,
			Description: label,
			Location:    item.Country,
		})
	}

	sortEvents(result.Events)

	previousStatus := StatusPending

	for i := range result.Events {
		e := &result.Events[i]

		if e.Status != "" {
			previousStatus = e.Status
			result.Status = e.Status
			result.Text = e.Description
			result.At = e.At
			result.Location = e.Location
		} else {
			e.Status = previousStatus
		}
	}

	current := shipment.CurrentState
	label := strings.TrimSpace(current.LongLabel)

	if label == "" {
		label = strings.TrimSpace(current.ShortLabel)
	}

	status := colissimoStatus(current.Code, label)

	if status != "" && len(result.Events) > 0 {
		latest := result.Events[len(result.Events)-1]

		result.Status = status
		result.Text = label
		result.At = latest.At
		result.Location = latest.Location
	}

	result.Found = len(result.Events) > 0

	return result, nil
}

func (c *Colissimo) Track(
	ctx context.Context,
	r TrackingRequest,
) (*Result, error) {

	r = r.Normalized()

	if !c.Supports(r.Carrier) {
		return nil, ErrUnsupportedCarrier
	}

	if !ValidNumber(r.Number) {
		return nil, ErrInvalidNumber
	}

	endpoint := strings.TrimRight(c.Base, "/") +
		"/" + url.PathEscape(r.Number) + "?lang=fr"

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		endpoint,
		nil,
	)

	if err != nil {
		return nil, err
	}

	req.Header.Set(
		"User-Agent",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36",
	)

	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "fr-BE,fr;q=0.9")

	res, err := c.HTTP.Do(req)

	if err != nil {
		return nil, err
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Colissimo: HTTP %d", res.StatusCode)
	}

	const maxSize = 2 << 20

	raw, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))

	if err != nil || len(raw) > maxSize {
		return nil, fmt.Errorf("Colissimo: invalid response size")
	}

	return ParseColissimo(r.Number, raw)
}
