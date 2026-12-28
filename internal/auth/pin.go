// nexxo-fp: d31ff1f9
package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

const pinTries = 5

var pinPattern = regexp.MustCompile("^[0-9]{6}$")

// weakPIN refuses one repeated digit and straight runs up or down.
func weakPIN(pin string) bool {
	return strings.Count(pin, pin[:1]) == len(pin) ||
		strings.Contains("0123456789", pin) || strings.Contains("9876543210", pin)
}

func (s *Service) pinState(w http.ResponseWriter, r *http.Request, user edge.User) {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	tries, err := s.wrongTries(ctx, user.ID)
	state := "active"
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		state = "none"
	case err != nil:
		fail(w, r, err)
		return
	case tries >= pinTries:
		state = "locked"
	}
	edge.JSON(w, http.StatusOK, struct {
		State string `json:"state"`
		Tries int    `json:"triesLeft"`
	}{state, pinTries - tries})
}

func (s *Service) wrongTries(ctx context.Context, userID string) (tries int, err error) {
	err = s.pool.QueryRow(ctx, "SELECT tries FROM app.transfer_pins WHERE user_id=$1", userID).Scan(&tries)
	return tries, err
}

type pinChange struct {
	Password *string `json:"password"`
	PIN      *string `json:"pin"`
}

// setPIN asks for the password, so a stolen session alone cannot approve
// transfers. It sets the first PIN, replaces one and ends a lock.
func (s *Service) setPIN(w http.ResponseWriter, r *http.Request, user edge.User) {
	network, ok := s.admitNetwork(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	var body pinChange
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if body.Password == nil || body.PIN == nil || !pinPattern.MatchString(*body.PIN) || weakPIN(*body.PIN) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	version, ok := s.confirmPassword(w, r, user.Handle, network, *body.Password)
	if !ok {
		return
	}
	var phc string
	err := s.withHashSlot(r.Context(), func() { phc = encodePHC(newPasswordHash(*body.PIN)) })
	if err == nil {
		err = s.endSessions(r, "SELECT app.set_pin($1,$2,$3)", version, phc)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	done(w, r, "pin_set", http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}

// ApprovePIN implements edge.Approve. A try is counted before the comparison and
// given back after a correct one.
func (s *Service) ApprovePIN(w http.ResponseWriter, r *http.Request, userID, pin string) (int, error) {
	// One deadline for the whole check. The transfer after it has its own.
	deadline := time.Now().Add(storeTimeout)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	tries, err := s.wrongTries(ctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, edge.PINNotSet
	case err != nil:
		return 0, err
	case tries >= pinTries:
		return 0, edge.PINLocked
	case pin == "":
		return 0, edge.PINRequired
	}
	if err = s.takeSlot(ctx); err != nil {
		return 0, err
	}
	// From here on a client that leaves must not cost its owner a try.
	owner := context.WithoutCancel(r.Context())
	ctx, stop := context.WithDeadline(owner, deadline)
	defer stop()
	// Keep the slot until a correct try is settled. The slots then bound how many
	// tries are open, so right PINs sent together do not add up to a lock.
	defer func() { <-s.slots }()
	version, try, match, err := s.comparePIN(ctx, userID, pin)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, edge.PINLocked
	case err != nil:
		return 0, err
	case !match:
		return 0, edge.PINIncorrect
	}
	ctx, finish := context.WithTimeout(owner, time.Second)
	defer finish()
	if _, err = s.pool.Exec(ctx, "SELECT app.clear_pin_tries($1,$2,$3)", userID, version, try); err != nil {
		// The PIN was right. The owner only has fewer tries until the next one.
		event(w, r, "pin_tries_not_cleared", http.StatusOK)
	}
	return version, nil
}

// comparePIN runs in the caller's hashing slot.
func (s *Service) comparePIN(ctx context.Context, userID, pin string) (version, try int, match bool, err error) {
	var encoded string
	if err = s.pool.QueryRow(ctx, "SELECT pin_phc, version, tries FROM app.reserve_pin_try($1)", userID).
		Scan(&encoded, &version, &try); err != nil {
		return 0, 0, false, err
	}
	var salt [passwordSaltBytes]byte
	var expected [passwordHashBytes]byte
	if err = decodePHC(encoded, &salt, &expected); err != nil {
		return 0, 0, false, err
	}
	actual := derivePasswordHash(pin, salt)
	return version, try, subtle.ConstantTimeCompare(actual[:], expected[:]) == 1, nil
}
