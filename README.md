<p align="center"><a href="https://www.tincomply.com/help-center/api"><img src="https://raw.githubusercontent.com/TINComply/tincomply-go/main/assets/header.svg" alt="TIN Comply Go module: IRS TIN matching, EIN lookup, sanctions screening and address validation" width="100%"></a></p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/TINComply/tincomply-go"><img src="https://img.shields.io/github/v/tag/TINComply/tincomply-go?label=Go&color=008496&logo=go&logoColor=white" alt="Go module version"></a>
  <a href="https://github.com/TINComply/tincomply-go/actions/workflows/tests.yml"><img src="https://github.com/TINComply/tincomply-go/actions/workflows/tests.yml/badge.svg" alt="Tests"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-29D96B" alt="MIT license"></a>
</p>

# TIN Comply for Go

Official Go client for the [TIN Comply API](https://www.tincomply.com/help-center/api): IRS TIN and name matching, EIN lookup, sanctions and watchlist screening, address validation, and provider and carrier checks.

Standard library only. Go 1.21 or later.

```sh
go get github.com/TINComply/tincomply-go
```

## Use

Create an API key in the TIN Comply portal under **Admin > API Key Management** and put it in the `TINCOMPLY_API_KEY` environment variable.

```go
package main

import (
	"context"
	"fmt"
	"log"

	tincomply "github.com/TINComply/tincomply-go"
)

func main() {
	client := tincomply.New("") // reads TINCOMPLY_API_KEY
	response, err := client.TinMatch(context.Background(), "13-0871985", "International Business Machines Corp")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(response.Result("irs-tin-name-matching")["message"])
	match, known := response.IRSMatch()
	fmt.Println("Match:", match, "Final:", known)
}
```

Every method takes a `context.Context` and returns the API's JSON response as a `tincomply.Response` (a `map[string]any`).

| Method | What it does |
|---|---|
| `TinMatch(ctx, tin, name)` | IRS TIN and name matching |
| `CompanyNameByEIN(ctx, tin)` | The company name registered to an EIN |
| `EINByCompanyName(ctx, name)` | Candidate companies, with masked EINs, for a name |
| `RevealEIN(ctx, id, resultID)` | The full EIN of one candidate |
| `ValidateAddress(ctx, address)` | USPS address validation and standardization |
| `CompanyDetails(ctx, name, address)` | Company details by name, address or both |
| `ScreenSanctions(ctx, name)` | OFAC SDN and 330+ other sanctions and watchlists |
| `ValidateGIIN(ctx, giin)` | FATCA GIIN validation |
| `ValidateLEI(ctx, lei)` | Legal Entity Identifier validation |
| `NPILookup(ctx, npi, name)` | NPI registry lookup |
| `MedicareEnrollment(ctx, npi)` | Medicare enrollment and opt-out status |
| `Carrier(ctx, dot)` | FMCSA motor carrier verification |
| `Validate(ctx, fields, services...)` | Several services in one check |
| `RequestDetails(ctx, id)` | A check you already ran |
| `History(ctx, options)` | Past checks, newest first |
| `Status(ctx)`, `ServiceStatus(ctx, service)` | Service status, no key needed |

## Several services in one check

```go
response, err := client.Validate(ctx,
	tincomply.Fields{TIN: "13-0871985", Name: "International Business Machines Corp"},
	"irs-tin-name-matching", "list-sanctions")
```

## When a result is not ready

If a source such as the IRS is unavailable, the result comes back with `completed` false and TIN Comply retries it. Keep the id and ask again later.

```go
if !response.Complete() {
	response, err = client.WaitForResult(ctx, response.ID(), 5*time.Minute, 5*time.Second)
	var pending *tincomply.PendingError
	if errors.As(err, &pending) {
		// still waiting on pending.Pending; try again later with the same id
	}
}
```

## Errors

An error status from the API is returned as `*tincomply.APIError`, with `Status` (400 invalid request, 401 key problem, 404 id not found), `Message`, and for a 400 the problems by field in `Fields`.

```go
var apiErr *tincomply.APIError
if errors.As(err, &apiErr) && apiErr.Status == 400 {
	fmt.Println(apiErr.Fields)
}
```

## Tests

```sh
go test ./...
```

The tests run against a local test server and never call the real API.

## Other languages

| Language | Repository | Install |
|---|---|---|
| Python | [tincomply-python](https://github.com/TINComply/tincomply-python) | `pip install tincomply` |
| JavaScript and TypeScript | [tincomply-node](https://github.com/TINComply/tincomply-node) | `npm install tincomply` |
| .NET | [tincomply-dotnet](https://github.com/TINComply/tincomply-dotnet) | `dotnet add package TinComply` |
| Java | [tincomply-java](https://github.com/TINComply/tincomply-java) | `com.tincomply:tincomply` |
| PHP | [tincomply-php](https://github.com/TINComply/tincomply-php) | `composer require tincomply/tincomply` |

Examples in ten languages, recipes for complete tasks and the OpenAPI description are in [TINComply/tincomply-api-examples](https://github.com/TINComply/tincomply-api-examples).

## Help

- API reference: https://www.tincomply.com/help-center/api
- Get an API key: https://www.tincomply.com/signup
- Service status: https://www.tincomply.com/status
- Questions: dev@tincomply.com
- Bugs in this library: [open an issue](https://github.com/TINComply/tincomply-go/issues)

## License

[MIT](LICENSE)
