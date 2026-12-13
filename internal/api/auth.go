package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"regexp"
	"strings"

	"github.com/labstack/echo/v4"
)

// requireBearer expects a token already validated by New.
func requireBearer(token string) echo.MiddlewareFunc {
	const challenge = `Bearer realm="wallet-api"`
	// Compare fixed-length digests so the comparison cannot reveal the token length.
	expected := sha256.Sum256([]byte(token))
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			headers := c.Request().Header
			authorization := headers.Get(echo.HeaderAuthorization)
			if len(headers.Values(echo.HeaderAuthorization)) > 1 || (authorization != "" && c.QueryParams().Has("access_token")) {
				c.Response().Header().Set(echo.HeaderWWWAuthenticate, challenge+`, error="invalid_request"`)
				return echo.NewHTTPError(http.StatusBadRequest, "Send one bearer token in the Authorization header.")
			}

			scheme, credentials, _ := strings.Cut(authorization, " ")
			if !strings.EqualFold(scheme, "Bearer") {
				c.Response().Header().Set(echo.HeaderWWWAuthenticate, challenge)
				return echo.NewHTTPError(http.StatusUnauthorized, "A bearer token is required.")
			}
			provided := sha256.Sum256([]byte(strings.TrimLeft(credentials, " ")))
			if subtle.ConstantTimeCompare(provided[:], expected[:]) != 1 {
				c.Response().Header().Set(echo.HeaderWWWAuthenticate, challenge+`, error="invalid_token"`)
				return echo.NewHTTPError(http.StatusUnauthorized, "The bearer token is invalid.")
			}
			return next(c)
		}
	}
}

// RFC 6750 section 2.1 permits padding only at the end of a nonempty token.
var bearerTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func validBearerToken(token string) bool {
	return bearerTokenPattern.MatchString(token)
}
