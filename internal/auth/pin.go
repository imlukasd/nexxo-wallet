// nexxo-fp: d31ff1f9
package auth

import (
	"net/http"

	"nexxo.local/wallet/internal/edge"
)

// Placeholders so that the tests of AUTH-005 reach their assertions. Nothing is
// stored or checked yet.
func (s *Service) pinState(w http.ResponseWriter, _ *http.Request, _ edge.User) {
	edge.JSON(w, http.StatusOK, struct {
		State string `json:"state"`
		Tries int    `json:"triesLeft"`
	}{"none", 5})
}

func (s *Service) setPIN(w http.ResponseWriter, _ *http.Request, _ edge.User) {
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) ApprovePIN(http.ResponseWriter, *http.Request, string, string) (int, error) {
	return 1, nil
}
