package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/labstack/echo/v4"
)

// V1 has no entity tags. Only * can match an existing representation.
// A quoted opaque tag may itself contain commas (RFC 9110, sections 8 and 13).
const entityTag = `(?:W/)?"[^\x00-\x20"\x7f]*"`

var tagList = regexp.MustCompile(`^[ \t,]*` + entityTag + `(?:[ \t]*,[ \t,]*` + entityTag + `)*[ \t,]*$`)

func writeConditionalResponse(c echo.Context, data any) error {
	unchanged, err := evaluateConditions(c.Request().Header)
	if err != nil {
		return err
	}
	if unchanged {
		return c.NoContent(http.StatusNotModified)
	}
	return c.JSON(http.StatusOK, response{APIVersion: version, Data: data})
}

func checkWriteConditions(headers http.Header) error {
	match, err := evaluateConditions(headers)
	if err != nil {
		return err
	}
	if match {
		return echo.ErrPreconditionFailed
	}
	return nil
}

// evaluateConditions checks If-Match first, then reports an If-None-Match hit.
func evaluateConditions(headers http.Header) (bool, error) {
	if values := headers.Values("If-Match"); len(values) != 0 {
		match, err := matchesRepresentation(values)
		if err != nil {
			return false, err
		}
		if !match {
			return false, echo.ErrPreconditionFailed
		}
	}

	return matchesRepresentation(headers.Values("If-None-Match"))
}

func matchesRepresentation(values []string) (bool, error) {
	value := strings.Trim(strings.Join(values, ","), " \t")
	switch {
	case value == "*":
		return true, nil
	case strings.Trim(value, ", \t") == "" || tagList.MatchString(value):
		return false, nil
	default:
		return false, echo.NewHTTPError(http.StatusBadRequest, "Invalid entity tag condition.")
	}
}
