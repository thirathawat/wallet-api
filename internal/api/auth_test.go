package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/labstack/echo/v4"
)

func TestRequireBearer(t *testing.T) {
	const (
		token         = "Abc-123._~+/=="
		authorization = "Bearer " + token
		challenge     = `Bearer realm="wallet-api"`
	)

	type result struct {
		Status    int
		Challenge string
		Message   string
		Calls     int
	}
	allowed := result{Status: http.StatusNoContent, Calls: 1}
	missing := result{Status: http.StatusUnauthorized, Challenge: challenge, Message: "A bearer token is required."}
	invalid := result{Status: http.StatusUnauthorized, Challenge: challenge + `, error="invalid_token"`, Message: "The bearer token is invalid."}
	ambiguous := result{Status: http.StatusBadRequest, Challenge: challenge + `, error="invalid_request"`, Message: "Send one bearer token in the Authorization header."}

	tests := []struct {
		name    string
		token   string
		headers []string
		query   string
		want    result
	}{
		{name: "exact token", token: token, headers: []string{authorization}, want: allowed},
		{name: "mixed case scheme and spaces", token: token, headers: []string{"bEaReR   " + token}, query: "?wallet_type=Savings", want: allowed},
		{name: "no credentials", token: token, want: missing},
		{name: "unsupported scheme", token: token, headers: []string{"Basic " + token}, want: missing},
		{name: "tab separator", token: token, headers: []string{"Bearer\t" + token}, want: missing},
		{name: "query only", token: "sample", query: "?access_token=sample", want: missing},
		{name: "wrong token", token: token, headers: []string{"Bearer rejected"}, want: invalid},
		{name: "wrong case", token: token, headers: []string{"Bearer abc-123._~+/=="}, want: invalid},
		{name: "missing padding", token: token, headers: []string{"Bearer Abc-123._~+/"}, want: invalid},
		{name: "extra credentials", token: token, headers: []string{authorization + " more"}, want: invalid},
		{name: "blank bearer", token: token, headers: []string{"Bearer   "}, want: invalid},
		{name: "duplicate headers", token: token, headers: []string{authorization, authorization}, want: ambiguous},
		{name: "conflicting headers", token: token, headers: []string{"Bearer rejected", authorization}, want: ambiguous},
		{name: "header and query", token: token, headers: []string{authorization}, query: "?access_token=rejected", want: ambiguous},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got result
			server := echo.New()
			server.GET("/", func(c echo.Context) error {
				got.Calls++
				return c.NoContent(http.StatusNoContent)
			}, requireBearer(test.token))
			server.HTTPErrorHandler = func(err error, c echo.Context) {
				httpErr, ok := errors.AsType[*echo.HTTPError](err)
				if !ok {
					t.Fatalf("requireBearer(%s) returned %T, want *echo.HTTPError", test.name, err)
				}
				got.Message, _ = httpErr.Message.(string)
				server.DefaultHTTPErrorHandler(err, c)
			}

			req := httptest.NewRequest(http.MethodGet, "/"+test.query, nil)
			for _, header := range test.headers {
				req.Header.Add("Authorization", header)
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			got.Status = rec.Code
			got.Challenge = rec.Header().Get("WWW-Authenticate")
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("requireBearer(%s) (-want +got)\n%s", test.name, diff)
			}
		})
	}
}

func TestValidBearerToken(t *testing.T) {
	tests := []struct {
		token string
		want  bool
	}{
		{token: "a", want: true},
		{token: "Z09-._~+/===", want: true},
		{token: "", want: false},
		{token: " ", want: false},
		{token: "=a", want: false},
		{token: "==", want: false},
		{token: "a=b", want: false},
		{token: "has space", want: false},
		{token: "a\n", want: false},
		{token: "päss", want: false},
		{token: "a,b", want: false},
	}
	for _, test := range tests {
		if got := validBearerToken(test.token); got != test.want {
			t.Errorf("validBearerToken(%q) = %t, want %t", test.token, got, test.want)
		}
	}
}
