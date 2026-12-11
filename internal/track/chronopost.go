package track

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Chronopost struct {
	Base string
	HTTP *http.Client
}

func NewChronopost() *Chronopost {
	return &Chronopost{
		Base: "https://ws.chronopost.fr/tracking-cxf/TrackingServiceWS",
		HTTP: &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(
				req *http.Request,
				via []*http.Request,
			) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

var _ Provider = (*Chronopost)(nil)

func (c *Chronopost) ID() string {
	return "chronopost"
}

func (c *Chronopost) Name() string {
	return "Chronopost"
}

func (c *Chronopost) Supports(carrier string) bool {
	return carrier == "chronopost"
}

// SOAP response

type chronopostResponse struct {
	Body struct {
		Fault *struct {
			Code string `xml:"faultcode"`
		} `xml:"Fault"`

		Response struct {
			Return *struct {
				ErrorCode *int `xml:"errorCode"`

				Parcel struct {
					Number string            `xml:"skybillNumber"`
					Events []chronopostEvent `xml:"events"`
				} `xml:"listEventInfoComp"`
			} `xml:"return"`
		} `xml:"trackSkybillV2Response"`
	} `xml:"Body"`
}

type chronopostEvent struct {
	Code    string `xml:"code"`
	Date    string `xml:"eventDate"`
	Label   string `xml:"eventLabel"`
	Office  string `xml:"officeLabel"`
	ZipCode string `xml:"zipCode"`

	Info []struct {
		Name  string `xml:"name"`
		Value string `xml:"value"`
	} `xml:"infoCompList"`
}

// Only confirmed tracking codes.
// Unknown codes must not change the parcel's current status.

func chronopostStatus(code string) string {
	switch strings.TrimSpace(code) {
	case "DC":
		return StatusInfoReceived

	case "SC", "TS", "TP":
		return StatusInTransit

	case "TA":
		return StatusOutForDelivery

	case "D":
		return StatusDelivered

	case "SM", "CL":
		return ""
	}

	return ""
}

func chronopostLocation(e chronopostEvent) string {
	// Prefer the actual partner depot location.
	for _, info := range e.Info {
		if strings.EqualFold(
			strings.TrimSpace(info.Name),
			"Lieu",
		) {
			return strings.TrimSpace(info.Value)
		}
	}

	office := strings.TrimSpace(e.Office)

	switch office {
	case "", "Web Services", "CHRONOPOST NETWORKS":
		return ""
	}

	zip := strings.TrimSpace(e.ZipCode)

	if zip != "" && zip != "00000" {
		return office + " (" + zip + ")"
	}

	return office
}

func (c *Chronopost) Track(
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

	var number bytes.Buffer

	if err := xml.EscapeText(
		&number,
		[]byte(r.Number),
	); err != nil {
		return nil, ErrInvalidNumber
	}

	payload := `<?xml version="1.0" encoding="UTF-8"?>
<soapenv:Envelope
 xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/"
 xmlns:trk="http://cxf.tracking.soap.chronopost.fr/">
 <soapenv:Header/>
 <soapenv:Body>
  <trk:trackSkybillV2>
   <language>fr</language>
   <skybillNumber>` + number.String() + `</skybillNumber>
  </trk:trackSkybillV2>
 </soapenv:Body>
</soapenv:Envelope>`

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.Base,
		strings.NewReader(payload),
	)

	if err != nil {
		return nil, errors.New(
			"Chronopost: invalid request",
		)
	}

	req.Header.Set(
		"Content-Type",
		"text/xml; charset=utf-8",
	)

	req.Header.Set("SOAPAction", `""`)
	req.Header.Set("Accept", "text/xml")

	res, err := c.HTTP.Do(req)

	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, errors.New(
			"Chronopost: connection failed",
		)
	}

	defer res.Body.Close()

	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errors.New(
			"Chronopost: too many requests",
		)
	}

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"Chronopost: HTTP %d",
			res.StatusCode,
		)
	}

	const maxSize = 2 << 20

	raw, err := io.ReadAll(
		io.LimitReader(res.Body, maxSize+1),
	)

	if err != nil || len(raw) > maxSize {
		return nil, errors.New(
			"Chronopost: invalid response size",
		)
	}

	var response chronopostResponse

	if err := xml.Unmarshal(raw, &response); err != nil {
		return nil, errors.New(
			"Chronopost: invalid XML response",
		)
	}

	if response.Body.Fault != nil {
		return nil, errors.New(
			"Chronopost: SOAP fault",
		)
	}

	answer := response.Body.Response.Return

	if answer == nil || answer.ErrorCode == nil {
		return nil, errors.New(
			"Chronopost: incomplete response",
		)
	}

	if *answer.ErrorCode != 0 {
		return nil, fmt.Errorf(
			"Chronopost: service error %d",
			*answer.ErrorCode,
		)
	}

	result := &Result{
		Number:      r.Number,
		CarrierName: "Chronopost",
		Status:      StatusPending,
		Events:      []Event{},
	}

	if len(answer.Parcel.Events) == 0 {
		return result, nil
	}

	if Normalize(answer.Parcel.Number) != r.Number {
		return nil, errors.New(
			"Chronopost: unexpected parcel number",
		)
	}

	// Sort before assigning statuses to informational events.

	type parsedEvent struct {
		event Event
		code  string
	}

	var parsed []parsedEvent

	for _, e := range answer.Parcel.Events {
		at := normTime(e.Date)
		label := strings.TrimSpace(e.Label)

		if at == "" || label == "" {
			continue
		}

		parsed = append(parsed, parsedEvent{
			code: strings.TrimSpace(e.Code),
			event: Event{
				At:          at,
				Description: label,
				Location:    chronopostLocation(e),
			},
		})
	}

	// Stable chronological sort.
	// Preserve the carrier's ordering for identical timestamps.

	for i := 1; i < len(parsed); i++ {
		for j := i; j > 0 &&
			ParseTime(parsed[j].event.At).Before(
				ParseTime(parsed[j-1].event.At),
			); j-- {
			parsed[j], parsed[j-1] =
				parsed[j-1], parsed[j]
		}
	}

	currentStatus := StatusPending
	seen := map[string]bool{}
	hasKnownStatus := false

	for _, p := range parsed {
		e := p.event
		status := chronopostStatus(p.code)

		if status != "" {
			currentStatus = status
			hasKnownStatus = true
		}

		e.Status = currentStatus

		key := e.Fingerprint("chronopost")

		if seen[key] {
			continue
		}

		seen[key] = true
		result.Events = append(result.Events, e)

		// Informational events are kept in the history,
		// but must not replace the main tracking status.

		if status != "" {
			result.Status = status
			result.Text = e.Description
			result.Location = e.Location
			result.At = e.At
		}
	}

	result.Found = len(result.Events) > 0

	if result.Found && !hasKnownStatus {
		last := result.Events[len(result.Events)-1]

		result.Text = last.Description
		result.Location = last.Location
		result.At = last.At
	}

	return result, nil
}
