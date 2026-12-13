package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

const version = "v1"

type response struct {
	APIVersion string `json:"apiVersion"`
	Data       any    `json:"data"`
}

type collection struct {
	NextPageToken string          `json:"nextPageToken,omitempty"`
	Items         []wallet.Wallet `json:"items"`
}

type failure struct {
	APIVersion string    `json:"apiVersion"`
	Error      errorBody `json:"error"`
}

type errorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// problem is the RFC 9457 representation for clients that request it.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

func writeError(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}

	status, message := describeError(err)
	headers := c.Response().Header()
	headers.Add(echo.HeaderVary, echo.HeaderAccept)
	var body any = failure{APIVersion: version, Error: errorBody{Code: status, Message: message}}
	if wantsProblem(c.Request().Header) {
		headers.Set(echo.HeaderContentType, problemMediaType)
		body = problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: message}
	}

	if err := c.JSON(status, body); err != nil {
		slog.ErrorContext(c.Request().Context(), "write error response", "status", status, "error", err)
	}
}

func describeError(err error) (int, string) {
	switch {
	case errors.Is(err, wallet.ErrNotFound):
		return http.StatusNotFound, "Wallet not found."
	case errors.Is(err, wallet.ErrInvalid):
		return http.StatusBadRequest, "Invalid wallet input."
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, wallet.ErrQueryCanceled), errors.Is(err, wallet.ErrUnavailable):
		return http.StatusServiceUnavailable, "Service temporarily unavailable."
	}

	if e, ok := errors.AsType[*echo.HTTPError](err); ok && e.Code < http.StatusInternalServerError {
		if message, ok := e.Message.(string); ok {
			return e.Code, message
		}
		return e.Code, http.StatusText(e.Code)
	}
	return http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError)
}
