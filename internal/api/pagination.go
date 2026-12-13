package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func parseListFilter(c echo.Context) (wallet.Filter, error) {
	userID := c.Param("id")
	if c.Path() != walletsPath && userID == "" {
		return wallet.Filter{}, echo.NewHTTPError(http.StatusBadRequest, "Missing user ID.")
	}
	// URL.Query silently discards malformed parameters, which could drop a filter.
	query, err := url.ParseQuery(c.Request().URL.RawQuery)
	if err != nil {
		return wallet.Filter{}, echo.NewHTTPError(http.StatusBadRequest, "Invalid query.")
	}
	kind := query.Get("walletType")
	if !query.Has("walletType") {
		kind = query.Get("wallet_type")
	}

	const defaultPageSize, maxPageSize = 50, 1000
	size := defaultPageSize
	if query.Has("pageSize") {
		requested, err := strconv.ParseUint(query.Get("pageSize"), 10, 31)
		if err != nil || len(query["pageSize"]) != 1 {
			return wallet.Filter{}, echo.NewHTTPError(http.StatusBadRequest, "Invalid pageSize.")
		}
		if requested != 0 {
			size = min(int(requested), maxPageSize)
		}
	}

	// One extra row tells us whether another page exists without a count query.
	filter := wallet.Filter{UserID: userID, Type: kind, Limit: size + 1}
	if query.Has("pageToken") {
		id, ok := parsePageToken(query.Get("pageToken"), filter)
		if !ok || len(query["pageToken"]) != 1 {
			return wallet.Filter{}, echo.NewHTTPError(http.StatusBadRequest, "Invalid pageToken.")
		}
		filter.AfterID = &id
	}
	return filter, nil
}

// The checksum detects corruption and filter changes. It grants no access.
// The cursor ends with the last returned wallet's signed PostgreSQL integer ID.
func encodePageToken(filter wallet.Filter, id int) string {
	digest := sha256.Sum256(fmt.Appendf(nil, "%d:%q:%q", id, filter.UserID, filter.Type))
	cursor := binary.BigEndian.AppendUint32(digest[:], uint32(id))
	return base64.RawURLEncoding.EncodeToString(cursor)
}

func parsePageToken(token string, filter wallet.Filter) (int, bool) {
	var cursor [sha256.Size + 4]byte
	if len(token) != base64.RawURLEncoding.EncodedLen(len(cursor)) {
		return 0, false
	}
	n, err := base64.RawURLEncoding.Decode(cursor[:], []byte(token))
	if err != nil || n != len(cursor) {
		return 0, false
	}
	id := int(int32(binary.BigEndian.Uint32(cursor[sha256.Size:])))
	return id, token == encodePageToken(filter, id)
}
