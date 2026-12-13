package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/elnormous/contenttype"
	"github.com/labstack/echo/v4"
)

const problemMediaType = "application/problem+json"

func validContentType(values []string) bool {
	if len(values) != 1 {
		return false
	}

	value := compactMediaFields(values[0])
	// Only one optional charset is supported. A duplicate would be lost in the map.
	if strings.Count(value, ";") > 1 {
		return false
	}
	media, err := contenttype.ParseMediaType(value)
	if err != nil || media.MIME() != echo.MIMEApplicationJSON {
		return false
	}
	params := media.Parameters
	return len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8")
}

func wantsProblem(headers http.Header) bool {
	accept := compactMediaFields(strings.Join(headers.Values(echo.HeaderAccept), ","))
	accept = strings.Trim(accept, ", \t")
	if accept == "" {
		return false
	}
	offers := []contenttype.MediaType{
		contenttype.NewMediaType(echo.MIMEApplicationJSON),
		contenttype.NewMediaType(problemMediaType),
	}
	choice, _, err := contenttype.GetAcceptableMediaTypeFromHeader(accept, offers)
	return err == nil && choice.MIME() == problemMediaType
}

// RFC 9110 sections 5.6.1 and 5.6.6 allow empty list members and parameters.
// Quoted parameter values can contain both delimiters and escaped quotes.
var quotedValueOrSeparators = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|[;,](?:[ \t]*[;,])+`)

func compactMediaFields(value string) string {
	compacted := quotedValueOrSeparators.ReplaceAllStringFunc(value, func(part string) string {
		if strings.HasPrefix(part, `"`) {
			return part
		}
		if strings.Contains(part, ",") {
			return ","
		}
		return ";"
	})
	return strings.TrimRight(compacted, "; \t")
}
