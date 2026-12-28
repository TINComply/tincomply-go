// Package tincomply is the official Go client for the TIN Comply API: IRS TIN
// and name matching, EIN lookup, sanctions and watchlist screening, address
// validation, and provider and carrier checks.
//
//	client := tincomply.New("") // reads TINCOMPLY_API_KEY
//	response, err := client.TinMatch(ctx, "13-0871985", "International Business Machines Corp")
//	if err != nil { ... }
//	fmt.Println(response.Result("irs-tin-name-matching")["message"])
//
// Every call returns the API's JSON response as a [Response]. The fields of
// each response are described at https://www.tincomply.com/help-center/api.
// The package uses only the standard library.
package tincomply

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// Version is the library version.
const Version = "0.1.0"

// DefaultBaseURL is the production API root.
const DefaultBaseURL = "https://www.tincomply.com/api/v1"

// Services lists the service identifiers accepted in requestedServices and by ServiceStatus.
var Services = []string{
	"irs-tin-name-matching", "company-name-lookup-by-ein", "company-ein-lookup-by-name", "address-validation",
	"company-details-lookup-by-name-address", "list-sanctions", "fatca-giin", "legal-entity-identifier",
	"npi-registry", "medicare-enrollment", "fmcsa-carrier",
}

// ResultKeys maps each service to the key its result is returned under.
var ResultKeys = map[string]string{
	"irs-tin-name-matching":                  "irsTinNameMatchingResult",
	"company-name-lookup-by-ein":             "companyNameLookupByEinResult",
	"company-ein-lookup-by-name":             "companyEinLookupByNameResult",
	"address-validation":                     "addressValidationResult",
	"company-details-lookup-by-name-address": "companyDetailsLookupByNameAddressResult",
	"list-sanctions":                         "listSanctionsMatchResult",
	"fatca-giin":                             "fatcaGiinResult",
	"legal-entity-identifier":                "legalEntityIdentifierResult",
	"npi-registry":                           "npiRegistryResult",
	"medicare-enrollment":                    "medicareEnrollmentResult",
	"fmcsa-carrier":                          "fmcsaCarrierResult",
}

// IRSResultCodes explains the result code of an IRS TIN match.
var IRSResultCodes = map[int]string{
	0: "TIN and Name match",
	1: "TIN was missing or not 9-digit numeric",
	2: "TIN entered is not currently issued",
	3: "TIN and Name combination does not match IRS records",
	4: "Invalid TIN Matching request",
	5: "Duplicate TIN Matching request",
	6: "TIN and Name combination matches IRS SSN records",
	7: "TIN and Name combination matches IRS EIN records",
	8: "TIN and Name combination matches IRS SSN and EIN records",
}

// Response is the API's JSON response.
type Response map[string]any

// ID returns the id of the check, used with RequestDetails.
func (r Response) ID() string {
	id, _ := r["id"].(string)
	return id
}

// Result returns one service's result object, or nil when the response has none.
func (r Response) Result(service string) map[string]any {
	result, _ := r[ResultKeys[service]].(map[string]any)
	return result
}

// Pending lists the services whose result is not final yet. A result with
// completed false means its upstream source (the IRS, for example) was
// unavailable; TIN Comply retries it. Call RequestDetails later, or WaitForResult.
func (r Response) Pending() []string {
	var waiting []string
	for _, service := range Services {
		if result := r.Result(service); result != nil {
			if completed, ok := result["completed"].(bool); ok && !completed {
				waiting = append(waiting, service)
			}
		}
	}
	return waiting
}

// Complete reports whether every result in the response is final.
func (r Response) Complete() bool { return len(r.Pending()) == 0 }

// IRSMatch reports whether an IRS TIN match came back as a match (codes 0, 6,
// 7 and 8). known is false when the response has no final IRS result yet.
func (r Response) IRSMatch() (match bool, known bool) {
	result := r.Result("irs-tin-name-matching")
	if result == nil {
		return false, false
	}
	if completed, ok := result["completed"].(bool); ok && !completed {
		return false, false
	}
	code, ok := result["result"].(float64)
	if !ok {
		return false, false
	}
	switch int(code) {
	case 0, 6, 7, 8:
		return true, true
	}
	return false, true
}

// Address is an address, as its parts or on one line.
type Address struct {
	Street string `json:"street,omitempty"`
	Suite  string `json:"suite,omitempty"`
	City   string `json:"city,omitempty"`
	State  string `json:"state,omitempty"`
	Zip5   string `json:"zip5,omitempty"`
	Zip4   string `json:"zip4,omitempty"`
	// OneLine is the whole address on one line, instead of the parts.
	OneLine string `json:"address,omitempty"`
}

// Fields holds the fields of a multi-service validation. Set the ones your services need.
type Fields struct {
	Address
	TIN  string `json:"tin,omitempty"`
	Name string `json:"name,omitempty"`
	GIIN string `json:"giin,omitempty"`
	LEI  string `json:"lei,omitempty"`
	NPI  string `json:"npi,omitempty"`
	DOT  string `json:"dot,omitempty"`
}

// HistoryOptions filters History. Zero values are left out.
type HistoryOptions struct {
	Page       int    `json:"page,omitempty"`
	Count      int    `json:"count,omitempty"`
	Search     string `json:"search,omitempty"`
	IncludeAPI bool   `json:"includeApi,omitempty"`
}

// APIError is returned when the API answers with an error status.
type APIError struct {
	// Status is the HTTP status code: 400 invalid request, 401 key missing or
	// lacking permission, 404 id not found.
	Status int
	// Message is a readable summary.
	Message string
	// Fields lists the problems by field for a 400.
	Fields map[string][]string
	// Body is the raw response body.
	Body string
}

func (e *APIError) Error() string { return e.Message }

// ErrNoAPIKey is returned when a call needs a key and none was given.
var ErrNoAPIKey = errors.New("tincomply: no API key; pass one to New or set TINCOMPLY_API_KEY")

// PendingError is returned by WaitForResult when the timeout passes first.
type PendingError struct {
	Response Response
	Pending  []string
}

func (e *PendingError) Error() string {
	return "tincomply: still waiting on " + strings.Join(e.Pending, ", ")
}

// Client calls the TIN Comply API. Create one with New.
type Client struct {
	apiKey string
	// BaseURL is the API root. Change it only for testing.
	BaseURL string
	// HTTPClient is used for every request. The default has a 60 second timeout.
	HTTPClient *http.Client
}

// New creates a client. When apiKey is empty, the TINCOMPLY_API_KEY
// environment variable is used.
func New(apiKey string) *Client {
	if apiKey == "" {
		apiKey = os.Getenv("TINCOMPLY_API_KEY")
	}
	return &Client{apiKey: apiKey, BaseURL: DefaultBaseURL, HTTPClient: &http.Client{Timeout: 60 * time.Second}}
}

// TinMatch runs IRS TIN and name matching. One check.
func (c *Client) TinMatch(ctx context.Context, tin, name string) (Response, error) {
	return c.one(ctx, "irs-tin-name-matching", Fields{TIN: tin, Name: name})
}

// CompanyNameByEIN looks up the company name registered to an EIN.
func (c *Client) CompanyNameByEIN(ctx context.Context, tin string) (Response, error) {
	return c.one(ctx, "company-name-lookup-by-ein", Fields{TIN: tin})
}

// EINByCompanyName finds candidate companies, with masked EINs, for a company name.
func (c *Client) EINByCompanyName(ctx context.Context, name string) (Response, error) {
	return c.one(ctx, "company-ein-lookup-by-name", Fields{Name: name})
}

// RevealEIN reveals the full EIN of one candidate from EINByCompanyName.
// id is the lookup's id and resultID the candidate's id.
func (c *Client) RevealEIN(ctx context.Context, id, resultID string) (Response, error) {
	return c.send(ctx, http.MethodPost, "/request-details/reveal-ein", map[string]string{"id": id, "resultId": resultID}, true)
}

// ValidateAddress runs USPS address validation and standardization.
func (c *Client) ValidateAddress(ctx context.Context, address Address) (Response, error) {
	return c.one(ctx, "address-validation", Fields{Address: address})
}

// CompanyDetails looks up company details by name, address or both.
func (c *Client) CompanyDetails(ctx context.Context, name string, address Address) (Response, error) {
	return c.one(ctx, "company-details-lookup-by-name-address", Fields{Name: name, Address: address})
}

// ScreenSanctions screens a name against sanctions and watchlists (OFAC SDN and 330+ others).
func (c *Client) ScreenSanctions(ctx context.Context, name string) (Response, error) {
	return c.one(ctx, "list-sanctions", Fields{Name: name})
}

// ValidateGIIN validates a FATCA GIIN against the IRS FFI list.
func (c *Client) ValidateGIIN(ctx context.Context, giin string) (Response, error) {
	return c.one(ctx, "fatca-giin", Fields{GIIN: giin})
}

// ValidateLEI validates a Legal Entity Identifier.
func (c *Client) ValidateLEI(ctx context.Context, lei string) (Response, error) {
	return c.one(ctx, "legal-entity-identifier", Fields{LEI: lei})
}

// NPILookup looks up a provider in the NPI registry. Pass a name to have it compared, or "".
func (c *Client) NPILookup(ctx context.Context, npi, name string) (Response, error) {
	return c.one(ctx, "npi-registry", Fields{NPI: npi, Name: name})
}

// MedicareEnrollment checks a provider's Medicare enrollment and opt-out status.
func (c *Client) MedicareEnrollment(ctx context.Context, npi string) (Response, error) {
	return c.one(ctx, "medicare-enrollment", Fields{NPI: npi})
}

// Carrier verifies a motor carrier with the FMCSA by USDOT number.
func (c *Client) Carrier(ctx context.Context, dot string) (Response, error) {
	return c.one(ctx, "fmcsa-carrier", Fields{DOT: dot})
}

// Validate runs several services in one call, for one check. With no
// services, the API runs every enabled service the fields support.
func (c *Client) Validate(ctx context.Context, fields Fields, services ...string) (Response, error) {
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	if len(services) > 0 {
		body["requestedServices"] = services
	}
	return c.send(ctx, http.MethodPost, "/validate", body, true)
}

// RequestDetails returns a check you already ran, with its full results. It uses no check.
func (c *Client) RequestDetails(ctx context.Context, id string) (Response, error) {
	return c.send(ctx, http.MethodPost, "/request-details", map[string]string{"id": id}, true)
}

// History lists past checks, newest first.
func (c *Client) History(ctx context.Context, options HistoryOptions) (Response, error) {
	return c.send(ctx, http.MethodPost, "/history", options, true)
}

// WaitForResult polls RequestDetails every interval until every result is
// final or timeout passes, when it returns a *PendingError.
func (c *Client) WaitForResult(ctx context.Context, id string, timeout, interval time.Duration) (Response, error) {
	deadline := time.Now().Add(timeout)
	for {
		last, err := c.RequestDetails(ctx, id)
		if err != nil {
			return nil, err
		}
		waiting := last.Pending()
		if len(waiting) == 0 {
			return last, nil
		}
		if time.Now().Add(interval).After(deadline) {
			return last, &PendingError{Response: last, Pending: waiting}
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// Status returns the operating status of every validation service. No API key needed.
func (c *Client) Status(ctx context.Context) (Response, error) {
	return c.send(ctx, http.MethodGet, "/status", nil, false)
}

// ServiceStatus returns the operating status of one service. No API key needed.
func (c *Client) ServiceStatus(ctx context.Context, service string) (Response, error) {
	if _, ok := ResultKeys[service]; !ok {
		return nil, fmt.Errorf("tincomply: unknown service %q", service)
	}
	return c.send(ctx, http.MethodGet, "/status/"+url.PathEscape(service), nil, false)
}

func (c *Client) one(ctx context.Context, service string, fields Fields) (Response, error) {
	return c.send(ctx, http.MethodPost, "/validate/"+service, fields, true)
}

func (c *Client) send(ctx context.Context, method, path string, body any, auth bool) (Response, error) {
	if auth && c.apiKey == "" {
		return nil, ErrNoAPIKey
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, payload)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "tincomply-go/"+Version)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if auth {
		request.Header.Set("X-API-Key", c.apiKey)
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("tincomply: could not reach the API: %w", err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("tincomply: could not read the response: %w", err)
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		var result Response
		if err := json.Unmarshal(text, &result); err != nil {
			return nil, &APIError{Status: response.StatusCode, Message: fmt.Sprintf("The API answered %d without a JSON object.", response.StatusCode), Body: string(text)}
		}
		return result, nil
	}
	return nil, apiError(response.StatusCode, text)
}

func apiError(status int, text []byte) *APIError {
	e := &APIError{Status: status, Body: string(text), Message: fmt.Sprintf("The API answered HTTP %d.", status)}
	var body map[string]any
	if json.Unmarshal(text, &body) != nil {
		return e
	}
	if message, ok := body["message"].(string); ok {
		e.Message = message
		return e
	}
	if list, ok := body["errors"].([]any); ok && len(list) > 0 {
		e.Message = joinAny(list)
		return e
	}
	e.Fields = map[string][]string{}
	var problems []string
	names := make([]string, 0, len(body))
	for name := range body {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		items, ok := body[name].([]any)
		if !ok {
			items = []any{body[name]}
		}
		for _, item := range items {
			s := fmt.Sprint(item)
			e.Fields[name] = append(e.Fields[name], s)
			if name == "*" || name == "Request" {
				problems = append(problems, s)
			} else {
				problems = append(problems, name+": "+s)
			}
		}
	}
	if len(problems) > 0 {
		e.Message = strings.Join(problems, "; ")
	}
	return e
}

func joinAny(list []any) string {
	parts := make([]string, len(list))
	for i, item := range list {
		parts[i] = fmt.Sprint(item)
	}
	return strings.Join(parts, "; ")
}
