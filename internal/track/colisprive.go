package track

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

var colisPriveNumber = regexp.MustCompile(`^S\d{11}B\d{4}$`)

var cpRows = regexp.MustCompile(
	`(?is)<tr\b[^>]*class\s*=\s*["'][^"']*\bbandeauText\b[^"']*["'][^>]*>(.*?)</tr\s*>`,
)

var cpDate = regexp.MustCompile(
	`(?is)<td\b[^>]*headers\s*=\s*["']th-date["'][^>]*>(.*?)</td\s*>`,
)

var cpText = regexp.MustCompile(
	`(?is)<td\b[^>]*headers\s*=\s*["']th-statut["'][^>]*>(.*?)</td\s*>`,
)

var cpStatus = regexp.MustCompile(
	`(?is)<div\b[^>]*class\s*=\s*["'][^"']*\bdivStatut\b[^"']*["'][^>]*>`,
)

var cpDiv = regexp.MustCompile(`(?is)</?div\b[^>]*>`)

func ColisPriveNumber(number string) bool {
	return colisPriveNumber.MatchString(Normalize(number))
}

func cpClean(s string) string {
	return strings.Join(strings.Fields(PlainText(s)), " ")
}

func cpClassify(text string) string {
	t := strings.ToLower(text)
	t = strings.ReplaceAll(t, "’", "'")

	contains := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}

	switch {
	case contains("en cours de préparation",
		"confié prochainement",
		"en attente de prise en charge"):
		return StatusInfoReceived

	case contains("retour à l'expéditeur",
		"retourné à l'expéditeur"):
		return StatusReturned

	case contains("non livré",
		"pas pu être livré",
		"pas été livré",
		"échec de livraison",
		"adresse incorrecte",
		"impossible de livrer"):
		return StatusException

	case contains("disponible en point relais",
		"à votre disposition en point relais"):
		return StatusPickup

	case contains("en cours de livraison",
		"en tournée de livraison"):
		return StatusOutForDelivery

	case contains("a été livré",
		"est livré",
		"remis en main propre",
		"déposé dans votre boîte aux lettres"):
		return StatusDelivered

	case contains("pris en charge",
		"en cours d'acheminement",
		"en transit",
		"arrivé dans",
		"a quitté"):
		return StatusInTransit
	}

	return ""
}

func cpCurrentText(body string) string {
	start := cpStatus.FindStringIndex(body)
	if start == nil {
		return ""
	}

	rest := body[start[1]:]
	depth := 1

	for _, pos := range cpDiv.FindAllStringIndex(rest, -1) {
		tag := strings.ToLower(rest[pos[0]:pos[1]])

		if strings.HasPrefix(tag, "</") {
			depth--
		} else {
			depth++
		}

		if depth == 0 {
			return strings.TrimSpace(
				strings.TrimPrefix(cpClean(rest[:pos[0]]), "Statut"),
			)
		}
	}

	return ""
}

func ParseColisPrive(number, body string) (*Result, error) {
	result := &Result{
		Number:      number,
		CarrierName: "Colis Privé",
		Events:      []Event{},
	}

	for _, row := range cpRows.FindAllStringSubmatch(body, -1) {
		d := cpDate.FindStringSubmatch(row[1])
		t := cpText.FindStringSubmatch(row[1])

		if len(d) < 2 || len(t) < 2 {
			continue
		}

		date, err := time.Parse("02/01/2006", cpClean(d[1]))
		if err != nil {
			continue
		}

		description := cpClean(t[1])
		if description == "" {
			continue
		}

		status := cpClassify(description)
		if status == "" {
			status = StatusPending
		}

		result.Events = append(result.Events, Event{
			At:          date.Format(time.RFC3339),
			Status:      status,
			Description: description,
		})
	}

	if len(result.Events) == 0 {
		return nil, fmt.Errorf("Colis Privé: historique introuvable")
	}

	current := cpCurrentText(body)

	sort.SliceStable(result.Events, func(i, j int) bool {
		a, b := result.Events[i], result.Events[j]
		if a.At == b.At {
			return a.Description != current && b.Description == current
		}
		return a.At < b.At
	})

	latest := result.Events[len(result.Events)-1]

	result.Found = true
	result.Text = latest.Description
	result.At = latest.At
	result.Status = cpClassify(latest.Description)

	if current != "" {
		result.Text = current
		result.Status = cpClassify(current)
	}

	return result, nil
}

func GetColisPrive(ctx context.Context, number string) (*Result, error) {
	number = Normalize(number)

	if !ColisPriveNumber(number) {
		return nil, fmt.Errorf("Colis Privé: numéro de suivi complet requis")
	}

	endpoint := "https://www.colisprive.com/moncolis/pages/detailColis.aspx?numColis=" +
		url.QueryEscape(number)

	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, endpoint, nil,
	)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "text/html")
	req.Header.Set("Accept-Language", "fr-BE,fr;q=0.9")

	client := &http.Client{Timeout: 30 * time.Second}

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Colis Privé: HTTP %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	return ParseColisPrive(number, string(body))
}
