// Package api serves the versioned wallet HTTP endpoints.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/thirathawat/wallet-api/internal/swagger"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

// Wallets supplies the wallet operations exposed by the API.
type Wallets interface {
	CheckReady(context.Context) error
	List(context.Context, wallet.Filter) ([]wallet.Wallet, error)
	Fetch(context.Context, int) (wallet.Wallet, error)
	Create(context.Context, wallet.Wallet) (wallet.Wallet, error)
	Update(context.Context, wallet.Wallet) error
	Delete(context.Context, int) error
}

const (
	prefix      = "/api/" + version
	walletsPath = prefix + "/wallets"
)

// Config selects local development or authenticated service access.
type Config struct {
	Production  bool
	BearerToken string
}

// New registers the wallet routes and health probes. Production requires a
// valid service token. Only the local server serves Swagger UI.
func New(store Wallets, cfg Config) (*echo.Echo, error) {
	if cfg.Production && !validBearerToken(cfg.BearerToken) {
		return nil, errors.New("production requires a valid API_BEARER_TOKEN")
	}

	server := echo.New()
	server.HTTPErrorHandler = writeError
	if cfg.Production {
		server.Use(requestLogger())
	}
	server.Use(middleware.RecoverWithConfig(middleware.RecoverConfig{DisablePrintStack: true}))

	h := handler{store: store}
	server.GET("/healthz", func(c echo.Context) error { return c.NoContent(http.StatusNoContent) }, preventCaching)
	server.GET("/readyz", h.ready, preventCaching)
	if !cfg.Production {
		swagger.Register(server)
	}

	const requestTimeout = 5 * time.Second
	chain := []echo.MiddlewareFunc{preventCaching, middleware.ContextTimeout(requestTimeout)}
	if cfg.Production {
		chain = append(chain, requireBearer(cfg.BearerToken))
	}

	const itemPath = walletsPath + "/:id"
	readMethods := []string{http.MethodGet, http.MethodHead}
	server.Match(readMethods, walletsPath, h.list, chain...)
	server.Match(readMethods, prefix+"/users/:id/wallets", h.list, chain...)
	server.Match(readMethods, itemPath, h.fetch, chain...)
	server.POST(walletsPath, h.create, chain...)
	server.PUT(itemPath, h.update, chain...)
	server.DELETE(itemPath, h.delete, chain...)
	return server, nil
}

type handler struct {
	store Wallets
}

func (h handler) ready(c echo.Context) error {
	const probeTimeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(c.Request().Context(), probeTimeout)
	defer cancel()
	if err := h.store.CheckReady(ctx); err != nil {
		return c.NoContent(http.StatusServiceUnavailable)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h handler) list(c echo.Context) error {
	filter, err := parseListFilter(c)
	if err != nil {
		return err
	}

	items, err := h.store.List(c.Request().Context(), filter)
	if err != nil {
		return err
	}

	// The wire format requires an array even when the store returns no rows.
	if len(items) == 0 {
		items = []wallet.Wallet{}
	}
	page := collection{Items: items}
	// parseListFilter reserves one lookahead row beyond a positive page size.
	if len(items) == filter.Limit {
		page.Items = items[:len(items)-1]
		page.NextPageToken = encodePageToken(filter, page.Items[len(page.Items)-1].ID)
	}
	return writeConditionalResponse(c, page)
}

func (h handler) fetch(c echo.Context) error {
	id, err := parseID(c.Param("id"))
	if err != nil {
		return err
	}

	item, err := h.store.Fetch(c.Request().Context(), id)
	if err != nil {
		return err
	}
	return writeConditionalResponse(c, item)
}

func (h handler) create(c echo.Context) error {
	input, err := readWallet(c)
	if err != nil {
		return err
	}
	if err := checkWriteConditions(c.Request().Header); err != nil {
		return err
	}

	item, err := h.store.Create(c.Request().Context(), input)
	if err != nil {
		return err
	}

	c.Response().Header().Set(echo.HeaderLocation, walletsPath+"/"+strconv.Itoa(item.ID))
	return c.JSON(http.StatusCreated, response{APIVersion: version, Data: item})
}

func (h handler) update(c echo.Context) error {
	id, err := parseID(c.Param("id"))
	if err != nil {
		return err
	}
	item, err := readWallet(c)
	if err != nil {
		return err
	}

	if err := h.checkItemWrite(c, id); err != nil {
		return err
	}

	item.ID = id
	if err := h.store.Update(c.Request().Context(), item); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (h handler) delete(c echo.Context) error {
	id, err := parseID(c.Param("id"))
	if err != nil {
		return err
	}
	if err := h.checkItemWrite(c, id); err != nil {
		return err
	}

	if err := h.store.Delete(c.Request().Context(), id); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

// A missing wallet takes precedence over a failed precondition. Successful
// writes remain a single atomic operation and need no preliminary read.
func (h handler) checkItemWrite(c echo.Context, id int) error {
	err := checkWriteConditions(c.Request().Header)
	if errors.Is(err, echo.ErrPreconditionFailed) {
		if _, lookupErr := h.store.Fetch(c.Request().Context(), id); lookupErr != nil {
			return lookupErr
		}
	}
	return err
}

func requestLogger() echo.MiddlewareFunc {
	return middleware.RequestLoggerWithConfig(middleware.RequestLoggerConfig{
		HandleError:  true,
		LogMethod:    true,
		LogRoutePath: true,
		LogStatus:    true,
		LogLatency:   true,
		LogValuesFunc: func(c echo.Context, v middleware.RequestLoggerValues) error {
			slog.InfoContext(c.Request().Context(), "HTTP request", "method", v.Method, "route", v.RoutePath, "status", v.Status, "durationMs", v.Latency.Milliseconds())
			return nil
		},
	})
}

func preventCaching(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
		return next(c)
	}
}

func parseID(raw string) (int, error) {
	id, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "Invalid wallet ID.")
	}
	return int(id), nil
}
