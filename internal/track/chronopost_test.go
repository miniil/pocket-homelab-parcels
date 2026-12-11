package track

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChronopostTracking(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Error("Expected POST")
			}

			raw, _ := io.ReadAll(r.Body)

			if !strings.Contains(
				string(raw),
				"<skybillNumber>XX123456789FR</skybillNumber>",
			) {
				t.Error("Incorrect tracking number")
			}

			w.Header().Set(
				"Content-Type",
				"text/xml",
			)

			w.Write([]byte(`
<soap:Envelope
 xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
 <soap:Body>
  <ns2:trackSkybillV2Response
   xmlns:ns2="http://cxf.tracking.soap.chronopost.fr/">
   <return>
    <errorCode>0</errorCode>
    <listEventInfoComp>

     <events>
      <code>D  </code>
      <eventDate>2026-11-30T15:38:12+01:00</eventDate>
      <eventLabel>Livraison effectuée</eventLabel>
      <officeLabel>CHRONOPOST NETWORKS</officeLabel>
      <zipCode>00000</zipCode>
      <infoCompList>
       <name>Lieu</name>
       <value>Test depot - BE</value>
      </infoCompList>
      <infoCompList>
       <name>Nom du réceptionnaire</name>
       <value>PRIVATE NAME</value>
      </infoCompList>
     </events>

     <events>
      <code>DC </code>
      <eventDate>2026-11-17T14:47:34+01:00</eventDate>
      <eventLabel>Colis en préparation</eventLabel>
      <officeLabel>Web Services</officeLabel>
     </events>

     <events>
      <code>SC </code>
      <eventDate>2026-11-24T16:35:20+01:00</eventDate>
      <eventLabel>Tri effectué</eventLabel>
      <officeLabel>TEST CHRONOPOST</officeLabel>
      <zipCode>51000</zipCode>
     </events>

     <events>
      <code>TA </code>
      <eventDate>2026-11-30T08:05:12+01:00</eventDate>
      <eventLabel>Colis en cours de livraison</eventLabel>
     </events>

     <events>
      <code>SM </code>
      <eventDate>2026-11-30T10:58:35+01:00</eventDate>
      <eventLabel>Destinataire informé</eventLabel>
     </events>

     <events>
      <code>CL </code>
      <eventDate>2026-11-30T10:59:39+01:00</eventDate>
      <eventLabel>Instruction de livraison reçue</eventLabel>
     </events>

     <events>
      <code>SM </code>
      <eventDate>2026-11-30T15:45:00+01:00</eventDate>
      <eventLabel>Notification de livraison</eventLabel>
     </events>

     <skybillNumber>XX123456789FR</skybillNumber>

    </listEventInfoComp>
   </return>
  </ns2:trackSkybillV2Response>
 </soap:Body>
</soap:Envelope>
`))
		},
	))

	defer server.Close()

	c := NewChronopost()
	c.Base = server.URL

	result, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:  "XX123456789FR",
			Carrier: "chronopost",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !result.Found ||
		result.Status != StatusDelivered {
		t.Fatalf("Unexpected result: %+v", result)
	}

	if len(result.Events) != 7 {
		t.Fatalf(
			"Expected 7 events, got %d",
			len(result.Events),
		)
	}

	if result.Events[0].Status != StatusInfoReceived {
		t.Fatal("Incorrect first event")
	}

	if result.Events[1].Status != StatusInTransit {
		t.Fatal("Incorrect transit status")
	}

	if result.Events[3].Status != StatusOutForDelivery ||
		result.Events[4].Status != StatusOutForDelivery {
		t.Fatal("Informational event changed status")
	}

	if result.At != "2026-11-30T15:38:12+01:00" {
		t.Fatal("Delivery timestamp was overwritten")
	}

	if result.Text != "Livraison effectuée" {
		t.Fatal("Delivery description was overwritten")
	}

	if result.Location != "Test depot - BE" {
		t.Fatal("Incorrect location")
	}

	raw, _ := json.Marshal(result)

	if strings.Contains(string(raw), "PRIVATE NAME") {
		t.Fatal("Personal information leaked")
	}
}

func TestChronopostServiceError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`
<Envelope>
 <Body>
  <trackSkybillV2Response>
   <return>
    <errorCode>99</errorCode>
   </return>
  </trackSkybillV2Response>
 </Body>
</Envelope>
`))
		},
	))

	defer server.Close()

	c := NewChronopost()
	c.Base = server.URL

	_, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:  "XX123456789FR",
			Carrier: "chronopost",
		},
	)

	if err == nil {
		t.Fatal("Expected service error")
	}
}

func TestChronopostSOAPFault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`
<Envelope>
 <Body>
  <Fault>
   <faultcode>Server</faultcode>
  </Fault>
 </Body>
</Envelope>
`))
		},
	))

	defer server.Close()

	c := NewChronopost()
	c.Base = server.URL

	_, err := c.Track(
		context.Background(),
		TrackingRequest{
			Number:  "XX123456789FR",
			Carrier: "chronopost",
		},
	)

	if err == nil {
		t.Fatal("Expected SOAP fault")
	}
}
