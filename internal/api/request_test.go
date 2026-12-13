package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/go-cmp/cmp"
	"github.com/labstack/echo/v4"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

const walletBody = `{"userId":7,"userName":"Jo","walletName":"Travel","walletType":"Savings","balance":15.90}`

func TestReadWallet(t *testing.T) {
	longName := strings.Repeat("ก", 255)
	tests := []struct {
		name, contentType, body string
		headers                 http.Header
		want                    wallet.Wallet
	}{
		{
			name:        "canonical at byte limit",
			contentType: "application/json",
			body:        walletBody + strings.Repeat(" ", 65536-len(walletBody)),
			want:        wallet.Wallet{UserID: 7, UserName: "Jo", Name: "Travel", Type: "Savings", Balance: "15.90"},
		},
		{
			name:        "aliases and precise negative",
			contentType: `Application/JSON; charset="UTF-8"`,
			body:        `{"user_id":-2147483648,"user_name":" ","wallet_name":"Home","wallet_type":"Credit Card","balance":-1.000000000000000001}`,
			want:        wallet.Wallet{UserID: -2147483648, UserName: " ", Name: "Home", Type: "Credit Card", Balance: "-1.000000000000000001"},
		},
		{
			name:        "identity coding across field lines",
			contentType: "application/json",
			headers:     http.Header{"Content-Encoding": {", IdEnTiTy\t, ,", "identity"}},
			body:        walletBody,
			want:        wallet.Wallet{UserID: 7, UserName: "Jo", Name: "Travel", Type: "Savings", Balance: "15.90"},
		},
		{
			name:        "content range ignored on post",
			contentType: "application/json",
			headers:     http.Header{"Content-Range": {"bytes 0-88/120"}},
			body:        walletBody,
			want:        wallet.Wallet{UserID: 7, UserName: "Jo", Name: "Travel", Type: "Savings", Balance: "15.90"},
		},
		{
			name:        "surrogate pair, literal escape and replacement characters",
			contentType: "application/json",
			body:        `{"userId":7,"user_name":"\\uD800\uFfFd�","walletName":"\uD834\udd1e","walletType":"Savings","balance":15.90}`,
			want:        wallet.Wallet{UserID: 7, UserName: "\\uD800\uFFFD\uFFFD", Name: "𝄞", Type: "Savings", Balance: "15.90"},
		},
		{
			name:        "mixed aliases and ignored fields",
			contentType: "application/json",
			body:        `{"id":3,"createdAt":"yesterday","extra":[{"userId":42}],"userId":2147483647,"userName":"Jo","wallet_name":"` + longName + `","walletType":"Crypto Wallet","balance":1e-400}`,
			want:        wallet.Wallet{UserID: 2147483647, UserName: "Jo", Name: longName, Type: "Crypto Wallet", Balance: "1e-400"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := walletContext(test.contentType, strings.NewReader(test.body))
			for name, values := range test.headers {
				c.Request().Header[name] = values
			}
			got, err := readWallet(c)
			if err != nil {
				t.Fatalf("readWallet(%s) failed: %v", test.name, err)
			}
			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("readWallet(%s) mismatch (-want +got)\n%s", test.name, diff)
			}
		})
	}
}

func TestReadWalletInvalidBody(t *testing.T) {
	replace := func(old, replacement string) string {
		return strings.Replace(walletBody, old, replacement, 1)
	}
	tests := []struct{ name, body string }{
		{name: "empty", body: ""},
		{name: "wrong root", body: "[]"},
		{name: "beyond JSON nesting limit", body: walletWithExtra(nestedArray(10000))},
		{name: "truncated", body: strings.TrimSuffix(walletBody, "}")},
		{name: "malformed key", body: replace(`"walletType"`, `walletType`)},
		{name: "malformed value", body: replace("15.90", "1e")},
		{name: "trailing object", body: walletBody + "{}"},
		{name: "trailing garbage", body: walletBody + "!"},
		{name: "invalid UTF-8", body: replace("Jo", "\xff")},
		{name: "unpaired high surrogate", body: replace("Jo", `Jo\uD800`)},
		{name: "unpaired low surrogate in alias", body: replace(`"walletName":"Travel"`, `"wallet_name":"\udfff"`)},
		{name: "high surrogate followed by non-surrogate", body: replace("Travel", `\uDBFF\u0041`)},
		{name: "unpaired surrogate after literal backslash", body: replace("Jo", `\\\uD800`)},
		{name: "unpaired surrogate beside replacement character", body: replace("Travel", `\ufffd\udc00`)},
		{name: "duplicate", body: replace("15.90", `0,"balance":1`)},
		{name: "duplicate escaped key", body: replace("15.90", `1,"b\u0061lance":1`)},
		{name: "duplicate unknown key", body: replace("15.90", `1,"x":null,"x":3`)},
		{name: "alias after canonical", body: replace("15.90", `1,"user_id":7`)},
		{name: "canonical after alias", body: replace(`"userName"`, `"user_name":null,"userName"`)},
		{name: "wrong key case", body: replace(`"userId"`, `"userID"`)},
		{name: "missing user", body: replace(`"userId":7,`, "")},
		{name: "zero user", body: replace("7", "0")},
		{name: "fractional user", body: replace("7", "1.5")},
		{name: "quoted user", body: replace("7", `"7"`)},
		{name: "user too high", body: replace("7", "2147483648")},
		{name: "user too low", body: replace("7", "-2147483649")},
		{name: "empty user name", body: replace("Jo", "")},
		{name: "long user name", body: replace("Jo", strings.Repeat("ก", 256))},
		{name: "empty wallet name", body: replace("Travel", "")},
		{name: "long wallet name", body: replace("Travel", strings.Repeat("w", 256))},
		{name: "invalid type", body: replace("Savings", "savings")},
		{name: "missing balance", body: replace(`,"balance":15.90`, "")},
		{name: "null balance", body: replace("15.90", "null")},
		{name: "quoted balance", body: replace("15.90", `"15.90"`)},
		{name: "zero balance", body: replace("15.90", "0")},
		{name: "negative zero exponent", body: replace("15.90", "-0.00E+42")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := readWallet(walletContext("application/json", strings.NewReader(test.body)))
			if httpErr, ok := errors.AsType[*echo.HTTPError](err); !ok || httpErr.Code != http.StatusBadRequest || httpErr.Message != "Bad Request" {
				t.Errorf("readWallet(%s) error = %v, want HTTP 400 Bad Request", test.name, err)
			}
		})
	}
}

func TestReadWalletRejectedHeaders(t *testing.T) {
	tests := []struct {
		name, method, header string
		values               []string
		wantStatus           int
		wantAcceptEncoding   []string
	}{
		{name: "unsupported coding", method: "POST", header: "Content-Encoding", values: []string{"gzip"}, wantStatus: 415, wantAcceptEncoding: []string{"identity"}},
		{name: "unsupported coding in list", method: "PUT", header: "Content-Encoding", values: []string{"identity, br"}, wantStatus: 415, wantAcceptEncoding: []string{"identity"}},
		{name: "unsupported coding on later line", method: "POST", header: "Content-Encoding", values: []string{"identity", "gzip"}, wantStatus: 415, wantAcceptEncoding: []string{"identity"}},
		{name: "conflicting media types", method: "POST", header: "Content-Type", values: []string{"application/json", "text/plain"}, wantStatus: 415},
		{name: "repeated media type", method: "PUT", header: "Content-Type", values: []string{"application/json", "application/json"}, wantStatus: 415},
		{name: "combined media types", method: "PUT", header: "Content-Type", values: []string{"application/json, text/plain"}, wantStatus: 415},
		{name: "partial put", method: "PUT", header: "Content-Range", values: []string{"bytes 0-88/120"}, wantStatus: 400},
		{name: "empty content range", method: "PUT", header: "Content-Range", values: []string{""}, wantStatus: 400},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := walletContext("application/json", strings.NewReader(walletBody))
			c.Request().Method = test.method
			c.Request().Header[test.header] = test.values
			_, err := readWallet(c)
			if httpErr, ok := errors.AsType[*echo.HTTPError](err); !ok || httpErr.Code != test.wantStatus || httpErr.Message != http.StatusText(test.wantStatus) {
				t.Errorf("readWallet(%s) error = %v, want HTTP %d %s", test.name, err, test.wantStatus, http.StatusText(test.wantStatus))
			}
			if diff := cmp.Diff(test.wantAcceptEncoding, c.Response().Header().Values("Accept-Encoding")); diff != "" {
				t.Errorf("readWallet(%s) Accept-Encoding mismatch (-want +got)\n%s", test.name, diff)
			}
		})
	}
}

func TestReadWalletHTTPError(t *testing.T) {
	tests := []struct {
		name, contentType string
		body              io.Reader
		want              int
	}{
		{name: "missing media type", contentType: "", body: strings.NewReader(walletBody), want: 415},
		{name: "wrong media type", contentType: "text/plain", body: strings.NewReader(walletBody), want: 415},
		{name: "malformed media type", contentType: "application/json; charset", body: strings.NewReader(walletBody), want: 415},
		{name: "wrong charset", contentType: "application/json; charset=latin1", body: strings.NewReader(walletBody), want: 415},
		{name: "wrong parameter", contentType: "application/json; profile=test", body: strings.NewReader(walletBody), want: 415},
		{name: "request body deadline", contentType: "application/json", body: iotest.ErrReader(os.ErrDeadlineExceeded), want: 408},
		{name: "read error", contentType: "application/json", body: iotest.ErrReader(errors.New("private diagnostic")), want: 400},
		{name: "body too large", contentType: "application/json", body: strings.NewReader(walletBody + strings.Repeat(" ", 65537-len(walletBody))), want: 413},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := readWallet(walletContext(test.contentType, test.body))
			if httpErr, ok := errors.AsType[*echo.HTTPError](err); !ok || httpErr.Code != test.want || httpErr.Message != http.StatusText(test.want) {
				t.Errorf("readWallet(%s) error = %v, want HTTP %d %s", test.name, err, test.want, http.StatusText(test.want))
			}
		})
	}
}

func TestReadWalletIgnoredValues(t *testing.T) {
	tests := []struct{ name, extra string }{
		{name: "duplicate in an ignored object", extra: `{"x":0,"x":1}`},
		{name: "unpaired surrogate in ignored string", extra: `"\uD800"`},
		{name: "at JSON nesting limit", extra: nestedArray(9999)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := walletWithExtra(test.extra)
			got, err := readWallet(walletContext("application/json", strings.NewReader(body)))
			if err != nil {
				t.Fatalf("readWallet(%s): %v", test.name, err)
			}
			want := wallet.Wallet{UserID: 7, UserName: "Jo", Name: "Travel", Type: "Savings", Balance: "15.90"}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("readWallet(%s) mismatch (-want +got)\n%s", test.name, diff)
			}
		})
	}
}

func walletContext(contentType string, body io.Reader) echo.Context {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wallets", body)
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	return echo.New().NewContext(req, httptest.NewRecorder())
}

func walletWithExtra(extra string) string {
	return strings.TrimSuffix(walletBody, "}") + `,"extra":` + extra + "}"
}

func nestedArray(depth int) string {
	return strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)
}
