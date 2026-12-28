// Unit tests. They run against a local test server, never the real API.
package tincomply

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

const testKey = "test-key"

type call struct {
	Method, Path, Key string
	Body              map[string]any
}

func stub(t *testing.T) (*Client, *[]call, *int) {
	t.Helper()
	var calls []call
	details := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("X-API-Key"), body})
		reply := func(status int, payload string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, payload)
		}
		if r.Method == http.MethodGet {
			reply(200, `{"list-sanctions":{"code":0,"message":"Operational"}}`)
			return
		}
		if r.Header.Get("X-API-Key") != testKey {
			reply(401, `{"message":"Invalid API Key"}`)
			return
		}
		switch r.URL.Path {
		case "/validate/list-sanctions":
			if body["name"] == nil {
				reply(400, `{"*":["At least one field is required."],"Request":["Name missing for the requested List service"]}`)
				return
			}
			reply(200, `{"id":"abc","listSanctionsMatchResult":{"completed":true}}`)
		case "/validate/irs-tin-name-matching":
			if body["name"] == "PENDING CO" {
				reply(200, `{"id":"pend","irsTinNameMatchingResult":{"completed":false}}`)
				return
			}
			reply(200, `{"id":"irs1","irsTinNameMatchingResult":{"result":7,"message":"TIN and Name combination matches IRS EIN records","completed":true}}`)
		case "/request-details":
			switch body["id"] {
			case "pend":
				details++
				if details >= 2 {
					reply(200, `{"id":"pend","irsTinNameMatchingResult":{"result":3,"completed":true}}`)
				} else {
					reply(200, `{"id":"pend","irsTinNameMatchingResult":{"completed":false}}`)
				}
			case "never":
				reply(200, `{"id":"never","irsTinNameMatchingResult":{"completed":false}}`)
			default:
				reply(404, `{"url":"/api/v1/request-details","errors":["The id provided could not be found"]}`)
			}
		default:
			reply(200, `{"id":"x"}`)
		}
	}))
	t.Cleanup(server.Close)
	client := New(testKey)
	client.BaseURL = server.URL + "/"
	return client, &calls, &details
}

func TestEveryServiceGoesToItsEndpoint(t *testing.T) {
	c, calls, _ := stub(t)
	ctx := context.Background()
	cases := []struct {
		run  func() (Response, error)
		path string
		body map[string]any
	}{
		{func() (Response, error) { return c.TinMatch(ctx, "130871985", "ACME") }, "/validate/irs-tin-name-matching", map[string]any{"tin": "130871985", "name": "ACME"}},
		{func() (Response, error) { return c.CompanyNameByEIN(ctx, "130871985") }, "/validate/company-name-lookup-by-ein", map[string]any{"tin": "130871985"}},
		{func() (Response, error) { return c.EINByCompanyName(ctx, "ACME") }, "/validate/company-ein-lookup-by-name", map[string]any{"name": "ACME"}},
		{func() (Response, error) {
			return c.ValidateAddress(ctx, Address{Street: "1 Main St", City: "Austin", State: "TX", Zip5: "78701"})
		}, "/validate/address-validation", map[string]any{"street": "1 Main St", "city": "Austin", "state": "TX", "zip5": "78701"}},
		{func() (Response, error) { return c.ValidateAddress(ctx, Address{OneLine: "1 Main St, Austin TX"}) }, "/validate/address-validation", map[string]any{"address": "1 Main St, Austin TX"}},
		{func() (Response, error) { return c.CompanyDetails(ctx, "ACME", Address{City: "Austin"}) }, "/validate/company-details-lookup-by-name-address", map[string]any{"name": "ACME", "city": "Austin"}},
		{func() (Response, error) { return c.ScreenSanctions(ctx, "ACME") }, "/validate/list-sanctions", map[string]any{"name": "ACME"}},
		{func() (Response, error) { return c.ValidateGIIN(ctx, "98Q96B.00000.LE.250") }, "/validate/fatca-giin", map[string]any{"giin": "98Q96B.00000.LE.250"}},
		{func() (Response, error) { return c.ValidateLEI(ctx, "5493001KJTIIGC8Y1R12") }, "/validate/legal-entity-identifier", map[string]any{"lei": "5493001KJTIIGC8Y1R12"}},
		{func() (Response, error) { return c.NPILookup(ctx, "1234567893", "") }, "/validate/npi-registry", map[string]any{"npi": "1234567893"}},
		{func() (Response, error) { return c.NPILookup(ctx, "1234567893", "DR A") }, "/validate/npi-registry", map[string]any{"npi": "1234567893", "name": "DR A"}},
		{func() (Response, error) { return c.MedicareEnrollment(ctx, "1234567893") }, "/validate/medicare-enrollment", map[string]any{"npi": "1234567893"}},
		{func() (Response, error) { return c.Carrier(ctx, "123456") }, "/validate/fmcsa-carrier", map[string]any{"dot": "123456"}},
		{func() (Response, error) { return c.RevealEIN(ctx, "abc", "r1") }, "/request-details/reveal-ein", map[string]any{"id": "abc", "resultId": "r1"}},
		{func() (Response, error) {
			return c.History(ctx, HistoryOptions{Page: 2, Count: 10, Search: "acme", IncludeAPI: true})
		}, "/history", map[string]any{"page": 2.0, "count": 10.0, "search": "acme", "includeApi": true}},
		{func() (Response, error) { return c.History(ctx, HistoryOptions{}) }, "/history", map[string]any{}},
		{func() (Response, error) {
			return c.Validate(ctx, Fields{TIN: "130871985", Name: "ACME"}, "irs-tin-name-matching", "list-sanctions")
		}, "/validate", map[string]any{"tin": "130871985", "name": "ACME", "requestedServices": []any{"irs-tin-name-matching", "list-sanctions"}}},
		{func() (Response, error) { return c.Validate(ctx, Fields{Name: "ACME"}) }, "/validate", map[string]any{"name": "ACME"}},
	}
	for _, tc := range cases {
		if _, err := tc.run(); err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		last := (*calls)[len(*calls)-1]
		if last.Path != tc.path || !reflect.DeepEqual(last.Body, tc.body) || last.Key != testKey || last.Method != "POST" {
			t.Errorf("%s: got %s %v", tc.path, last.Path, last.Body)
		}
	}
}

func TestStatusNeedsNoKey(t *testing.T) {
	c, calls, _ := stub(t)
	c.apiKey = ""
	ctx := context.Background()
	if _, err := c.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if (*calls)[0].Key != "" {
		t.Error("status sent a key")
	}
	if _, err := c.ServiceStatus(ctx, "list-sanctions"); err != nil || (*calls)[1].Path != "/status/list-sanctions" {
		t.Errorf("service status: %v", err)
	}
	if _, err := c.ServiceStatus(ctx, "nope"); err == nil {
		t.Error("unknown service accepted")
	}
	before := len(*calls)
	if _, err := c.ScreenSanctions(ctx, "ACME"); !errors.Is(err, ErrNoAPIKey) || len(*calls) != before {
		t.Errorf("missing key: %v", err)
	}
}

func TestErrors(t *testing.T) {
	c, _, _ := stub(t)
	ctx := context.Background()
	var apiErr *APIError

	bad := New("wrong")
	bad.BaseURL = c.BaseURL
	if _, err := bad.ScreenSanctions(ctx, "ACME"); !errors.As(err, &apiErr) || apiErr.Status != 401 || apiErr.Message != "Invalid API Key" {
		t.Errorf("401: %v", err)
	}
	if _, err := c.ScreenSanctions(ctx, ""); !errors.As(err, &apiErr) || apiErr.Status != 400 ||
		!reflect.DeepEqual(apiErr.Fields["Request"], []string{"Name missing for the requested List service"}) {
		t.Errorf("400: %v", err)
	}
	if _, err := c.RequestDetails(ctx, "missing"); !errors.As(err, &apiErr) || apiErr.Status != 404 || apiErr.Message != "The id provided could not be found" {
		t.Errorf("404: %v", err)
	}
	down := New(testKey)
	down.BaseURL = "http://127.0.0.1:1"
	down.HTTPClient = &http.Client{Timeout: 2 * time.Second}
	if _, err := down.ScreenSanctions(ctx, "ACME"); err == nil || errors.As(err, &apiErr) {
		t.Errorf("connection failure: %v", err)
	}
}

func TestPendingAndWait(t *testing.T) {
	c, _, details := stub(t)
	ctx := context.Background()
	done, _ := c.TinMatch(ctx, "130871985", "ACME")
	if match, known := done.IRSMatch(); !done.Complete() || !match || !known || done.ID() != "irs1" {
		t.Error("complete response misread")
	}
	waiting, _ := c.TinMatch(ctx, "130871985", "PENDING CO")
	if _, known := waiting.IRSMatch(); waiting.Complete() || known || !reflect.DeepEqual(waiting.Pending(), []string{"irs-tin-name-matching"}) {
		t.Error("pending response misread")
	}
	final, err := c.WaitForResult(ctx, waiting.ID(), 10*time.Second, 10*time.Millisecond)
	if match, known := final.IRSMatch(); err != nil || match || !known || *details != 2 {
		t.Errorf("wait: %v", err)
	}
	var pending *PendingError
	if _, err := c.WaitForResult(ctx, "never", 50*time.Millisecond, 20*time.Millisecond); !errors.As(err, &pending) ||
		!reflect.DeepEqual(pending.Pending, []string{"irs-tin-name-matching"}) {
		t.Errorf("timeout: %v", err)
	}
}
