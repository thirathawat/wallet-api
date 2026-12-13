package swagger

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/labstack/echo/v4"
	"sigs.k8s.io/yaml"
)

func TestRegisterUI(t *testing.T) {
	server := echo.New()
	Register(server)
	tests := []struct {
		file        string
		contentType string
	}{
		{file: "index.html", contentType: "text/html; charset=utf-8"},
		{file: "doc.json", contentType: "application/json"},
		{file: "local.json", contentType: "application/json"},
		{file: "doc.yaml", contentType: "application/yaml"},
		{file: "swagger-ui.css", contentType: "text/css; charset=utf-8"},
		{file: "swagger-ui-bundle.js", contentType: "application/javascript"},
		{file: "swagger-ui-standalone-preset.js", contentType: "application/javascript"},
		{file: "favicon-32x32.png", contentType: "image/png"},
		{file: "favicon-16x16.png", contentType: "image/png"},
	}
	for _, test := range tests {
		path := "/swagger/" + test.file
		rec := get(server, path)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("Register GET %s = (%d, %d bytes), want 200 with content", path, rec.Code, rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Type"); got != test.contentType {
			t.Errorf("Register GET %s Content-Type = %q, want %q", path, got, test.contentType)
		}
	}
	index := get(server, "/swagger/index.html")
	if strings.Contains(index.Body.String(), "doc.json") || strings.Contains(index.Body.String(), "doc.yaml") {
		t.Error("Register GET /swagger/index.html offers a production document with bearer authentication")
	}
	for _, link := range []string{"local.json", "./swagger-ui.css", "./swagger-ui-bundle.js", "./swagger-ui-standalone-preset.js"} {
		if !strings.Contains(index.Body.String(), link) {
			t.Errorf("Register GET /swagger/index.html missing local link %q", link)
		}
	}
}

func TestRegisterDocuments(t *testing.T) {
	server := echo.New()
	Register(server)
	encoded := get(server, "/swagger/doc.json")
	source := get(server, "/swagger/doc.yaml")

	var fromJSON, fromYAML map[string]any
	if err := json.Unmarshal(encoded.Body.Bytes(), &fromJSON); err != nil {
		t.Fatalf("decoding GET /swagger/doc.json: %v", err)
	}
	if err := yaml.UnmarshalStrict(source.Body.Bytes(), &fromYAML); err != nil {
		t.Fatalf("decoding GET /swagger/doc.yaml: %v", err)
	}
	if diff := cmp.Diff(fromYAML, fromJSON); diff != "" {
		t.Errorf("Register documents (-fromYAML +fromJSON)\n%s", diff)
	}
	if got := fromJSON["openapi"]; got != "3.0.3" {
		t.Errorf("Register GET /swagger/doc.json version = %v, want 3.0.3", got)
	}

	wantSecurity := []any{map[string]any{"bearerAuth": []any{}}}
	if diff := cmp.Diff(wantSecurity, fromJSON["security"]); diff != "" {
		t.Errorf("Register production security (-want +got)\n%s", diff)
	}
	components, _ := fromJSON["components"].(map[string]any)
	schemes, _ := components["securitySchemes"].(map[string]any)
	bearer, _ := schemes["bearerAuth"].(map[string]any)
	if bearer["type"] != "http" || bearer["scheme"] != "bearer" {
		t.Errorf("Register bearerAuth = %v, want HTTP bearer", bearer)
	}

	var local map[string]any
	if err := json.Unmarshal(get(server, "/swagger/local.json").Body.Bytes(), &local); err != nil {
		t.Fatalf("decoding GET /swagger/local.json: %v", err)
	}
	delete(fromJSON, "security")
	delete(components, "securitySchemes")
	if diff := cmp.Diff(fromJSON, local); diff != "" {
		t.Errorf("Register local document without credentials (-want +got)\n%s", diff)
	}
}

func TestRegisterWalletOperations(t *testing.T) {
	server := echo.New()
	Register(server)
	rec := get(server, "/swagger/doc.json")
	type reference struct {
		Ref string `json:"$ref"`
	}
	type responses map[string]reference
	type operation struct {
		Responses  responses
		Parameters []reference
	}
	var doc struct {
		Paths      map[string]map[string]operation
		Components struct {
			Parameters map[string]struct {
				Name string
				In   string
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decoding GET /swagger/doc.json: %v", err)
	}

	const prefix = "#/components/responses/"
	bad := reference{prefix + "BadRequest"}
	auth := reference{prefix + "Unauthorized"}
	missing := reference{prefix + "NotFound"}
	unchanged := reference{prefix + "NotModified"}
	precondition := reference{prefix + "PreconditionFailed"}
	timeout := reference{prefix + "RequestTimeout"}
	large := reference{prefix + "ContentTooLarge"}
	media := reference{prefix + "UnsupportedMediaType"}
	failure := reference{prefix + "InternalError"}
	unavailable := reference{prefix + "Unavailable"}
	list := responses{
		"200": {prefix + "WalletList"}, "304": unchanged, "400": bad, "401": auth,
		"412": precondition, "500": failure, "503": unavailable,
	}
	want := map[string]map[string]responses{
		"/api/v1/wallets": {
			"get": list,
			"post": {
				"201": {prefix + "Created"}, "400": bad, "401": auth, "408": timeout, "412": precondition,
				"413": large, "415": media, "500": failure, "503": unavailable,
			},
		},
		"/api/v1/users/{id}/wallets": {"get": list},
		"/api/v1/wallets/{id}": {
			"get": {
				"200": {prefix + "Wallet"}, "304": unchanged, "400": bad, "401": auth,
				"404": missing, "412": precondition, "500": failure, "503": unavailable,
			},
			"put": {
				"204": {prefix + "NoContent"}, "400": bad, "401": auth, "404": missing,
				"408": timeout, "412": precondition, "413": large, "415": media, "500": failure, "503": unavailable,
			},
			"delete": {
				"204": {prefix + "NoContent"}, "400": bad, "401": auth, "404": missing,
				"412": precondition, "500": failure, "503": unavailable,
			},
		},
	}
	got := make(map[string]map[string]responses)
	for path, methods := range doc.Paths {
		got[path] = make(map[string]responses)
		for method, op := range methods {
			got[path][method] = op.Responses
			var headers []string
			for _, param := range op.Parameters {
				p := doc.Components.Parameters[strings.TrimPrefix(param.Ref, "#/components/parameters/")]
				if p.In == "header" {
					headers = append(headers, p.Name)
				}
			}
			if (method == "put" || method == "post") && !slices.Contains(headers, "Content-Encoding") {
				t.Errorf("Register %s %s missing Content-Encoding header", method, path)
			}
			for _, name := range []string{"If-Match", "If-None-Match"} {
				if !slices.Contains(headers, name) {
					t.Errorf("Register %s %s missing %s header", method, path, name)
				}
			}
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Register wallet operations (-want +got)\n%s", diff)
	}
}

func TestRegisterWalletSchemas(t *testing.T) {
	server := echo.New()
	Register(server)
	rec := get(server, "/swagger/doc.json")
	type spelling struct {
		Required []string
	}
	type choice struct {
		OneOf []spelling
	}
	type property struct {
		Type                               string
		Enum                               []string
		MinLength                          int
		MaxLength                          int
		Format                             string
		Minimum, Maximum                   float64
		ExclusiveMinimum, ExclusiveMaximum bool
		Not                                map[string][]int
		ReadOnly                           bool
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties           map[string]property
				Required             []string
				AllOf                []choice
				AdditionalProperties bool
				Example              map[string]any
			}
			Responses map[string]struct {
				Content map[string]struct{}
				Headers map[string]struct {
					Required bool
					Schema   struct{ Enum []string }
				}
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decoding GET /swagger/doc.json: %v", err)
	}

	nonzero := map[string][]int{"enum": {0}}
	wallet := map[string]property{
		"id":         {Type: "string"},
		"userId":     {Type: "integer", Format: "int32", Not: nonzero},
		"userName":   {Type: "string", MinLength: 1, MaxLength: 255},
		"walletName": {Type: "string", MinLength: 1, MaxLength: 255},
		"walletType": {Type: "string", Enum: []string{"Savings", "Credit Card", "Crypto Wallet"}},
		"balance":    {Type: "number"},
		"createdAt":  {Type: "string", Format: "date-time"},
	}
	if diff := cmp.Diff(wallet, doc.Components.Schemas["wallet.Wallet"].Properties); diff != "" {
		t.Errorf("Register wallet.Wallet (-want +got)\n%s", diff)
	}

	request := doc.Components.Schemas["wallet.Request"]
	want := map[string]property{
		"userId": wallet["userId"], "user_id": wallet["userId"],
		"userName": wallet["userName"], "user_name": wallet["userName"],
		"walletName": wallet["walletName"], "wallet_name": wallet["walletName"],
		"walletType": wallet["walletType"], "wallet_type": wallet["walletType"],
		"balance": {Type: "number", Not: nonzero, Minimum: -99999999.995, Maximum: 99999999.995, ExclusiveMinimum: true, ExclusiveMaximum: true},
	}
	if diff := cmp.Diff(want, request.Properties); diff != "" {
		t.Errorf("Register wallet.Request (-want +got)\n%s", diff)
	}
	if diff := cmp.Diff([]string{"balance"}, request.Required); diff != "" {
		t.Errorf("Register wallet.Request required (-want +got)\n%s", diff)
	}
	if !request.AdditionalProperties {
		t.Error("Register wallet.Request must allow unknown fields")
	}
	choices := []choice{
		{OneOf: []spelling{{Required: []string{"userId"}}, {Required: []string{"user_id"}}}},
		{OneOf: []spelling{{Required: []string{"userName"}}, {Required: []string{"user_name"}}}},
		{OneOf: []spelling{{Required: []string{"walletName"}}, {Required: []string{"wallet_name"}}}},
		{OneOf: []spelling{{Required: []string{"walletType"}}, {Required: []string{"wallet_type"}}}},
	}
	if diff := cmp.Diff(choices, request.AllOf); diff != "" {
		t.Errorf("Register wallet.Request spellings (-want +got)\n%s", diff)
	}
	example := map[string]any{"userId": 1.0, "userName": "John Doe", "walletName": "Travel", "walletType": "Savings", "balance": 12.34}
	if diff := cmp.Diff(example, request.Example); diff != "" {
		t.Errorf("Register wallet.Request example (-want +got)\n%s", diff)
	}
	responses := doc.Components.Responses
	if _, ok := responses["Created"].Headers["Location"]; !ok {
		t.Error("Register 201 missing Location")
	}
	for _, name := range []string{"BadRequest", "Unauthorized"} {
		if _, ok := responses[name].Headers["WWW-Authenticate"]; !ok {
			t.Errorf("Register %s missing WWW-Authenticate", name)
		}
	}
	if responses["BadRequest"].Headers["WWW-Authenticate"].Required {
		t.Error("Register requires an authentication challenge on unrelated 400 responses")
	}
	if diff := cmp.Diff([]string{"identity"}, responses["UnsupportedMediaType"].Headers["Accept-Encoding"].Schema.Enum); diff != "" {
		t.Errorf("Register 415 Accept-Encoding (-want +got)\n%s", diff)
	}
	for _, name := range []string{"NoContent", "NotModified"} {
		if response, ok := responses[name]; !ok || response.Content != nil {
			t.Errorf("Register %s response = %v, want a response without content", name, response)
		}
	}
	media := map[string]struct{}{"application/json": {}, "application/problem+json": {}}
	for _, name := range []string{"BadRequest", "Unauthorized", "NotFound", "RequestTimeout", "PreconditionFailed", "ContentTooLarge", "UnsupportedMediaType", "InternalError", "Unavailable"} {
		if diff := cmp.Diff(media, responses[name].Content); diff != "" {
			t.Errorf("Register %s media (-want +got)\n%s", name, diff)
		}
	}
}

func TestMustDocumentsInvalidSpecification(t *testing.T) {
	for _, source := range []string{"components: {}\npaths: {}\npaths: {}", "components: []"} {
		t.Run(source, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("mustDocuments(%q) succeeded, want panic", source)
				}
			}()
			mustDocuments([]byte(source))
		})
	}
}

func get(server *echo.Echo, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}
