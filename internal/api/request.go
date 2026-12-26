package api

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func readWallet(c echo.Context) (wallet.Wallet, error) {
	const maxBodyBytes = 64 << 10
	req := c.Request()
	if req.Method == http.MethodPut && len(req.Header.Values("Content-Range")) > 0 {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusBadRequest)
	}
	if !validContentEncoding(req.Header.Values(echo.HeaderContentEncoding)) {
		c.Response().Header().Set(echo.HeaderAcceptEncoding, "identity")
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusUnsupportedMediaType)
	}
	if !validContentType(req.Header.Values(echo.HeaderContentType)) {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusUnsupportedMediaType)
	}

	body, err := io.ReadAll(http.MaxBytesReader(c.Response().Writer, req.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusRequestEntityTooLarge)
	}
	if networkErr, ok := errors.AsType[net.Error](err); ok && networkErr.Timeout() {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusRequestTimeout)
	}
	if err != nil || !utf8.Valid(body) {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusBadRequest)
	}

	// The bytes are valid UTF-8. Defer Unicode escape checks to the fields
	// we write so ignored values keep their v1 behavior.
	var fields map[string]walletField
	if err := jsonv2.Unmarshal(body, &fields, jsontext.AllowInvalidUTF8(true)); err != nil {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusBadRequest)
	}

	// Require exactly one spelling of each v1 field.
	decode := func(name, alias string, dst any) bool {
		raw, hasName := fields[name]
		alternate, hasAlias := fields[alias]
		if hasName == hasAlias {
			return false
		}
		if hasAlias {
			raw = alternate
		}
		return jsonv2.Unmarshal(raw, dst) == nil
	}

	var userID int32
	var userName, name, kind string
	balance := fields["balance"]
	walletTypes := []string{"Savings", "Credit Card", "Crypto Wallet"}
	valid := decode("userId", "user_id", &userID) && userID != 0 &&
		decode("userName", "user_name", &userName) && validName(userName) &&
		decode("walletName", "wallet_name", &name) && validName(name) &&
		decode("walletType", "wallet_type", &kind) && slices.Contains(walletTypes, kind) &&
		validBalance(balance)
	if !valid {
		return wallet.Wallet{}, echo.NewHTTPError(http.StatusBadRequest)
	}
	return wallet.Wallet{
		UserID:   int(userID),
		UserName: userName,
		Name:     name,
		Type:     kind,
		Balance:  json.Number(balance),
	}, nil
}

func validContentEncoding(values []string) bool {
	for _, value := range values {
		for coding := range strings.SplitSeq(value, ",") {
			coding = strings.Trim(coding, " \t")
			if coding != "" && !strings.EqualFold(coding, "identity") {
				return false
			}
		}
	}
	return true
}

type walletField jsontext.Value

// UnmarshalJSONFrom preserves the submitted decimal digits and limits
// duplicate key checks to the wallet's top-level fields.
func (f *walletField) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	return jsonv2.UnmarshalDecode(dec, (*jsontext.Value)(f), jsontext.AllowDuplicateNames(true))
}

func validName(name string) bool {
	const maxNameRunes = 255
	return name != "" && utf8.RuneCountInString(name) <= maxNameRunes
}

func validBalance(raw walletField) bool {
	// For a validated JSON value, the first significant digit distinguishes
	// nonzero numbers from zero (including 0e5) without floating-point underflow.
	digits := bytes.TrimLeft(raw, "-0.")
	return len(digits) > 0 && digits[0] >= '1' && digits[0] <= '9'
}
