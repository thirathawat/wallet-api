// Package wallet defines the records and filters shared by the wallet API and its store.
package wallet

import (
	"encoding/json"
	"errors"
	"time"
)

// ErrNotFound reports that the requested wallet ID does not exist.
var ErrNotFound = errors.New("wallet not found")

// ErrInvalid reports input outside the wallet schema's accepted values.
var ErrInvalid = errors.New("invalid wallet")

// ErrQueryCanceled reports that the store canceled a wallet query.
var ErrQueryCanceled = errors.New("wallet query canceled")

// ErrUnavailable reports that the wallet store could not serve the request.
var ErrUnavailable = errors.New("wallet store unavailable")

// Wallet describes a user's wallet, including its server-assigned ID and creation time.
// Balance preserves decimal digits between the JSON and PostgreSQL boundaries.
type Wallet struct {
	ID        int         `json:"id,string"`
	UserID    int         `json:"userId"`
	UserName  string      `json:"userName"`
	Name      string      `json:"walletName"`
	Type      string      `json:"walletType"`
	Balance   json.Number `json:"balance"`
	CreatedAt time.Time   `json:"createdAt"`
}

// Filter selects wallets in ascending ID order. A zero limit selects no rows.
// AfterID is an exclusive lower bound. A nil bound includes every ID, even zero.
// PostgreSQL interprets UserID so its integer conversion rules apply.
type Filter struct {
	UserID  string
	Type    string
	AfterID *int
	Limit   int
}
