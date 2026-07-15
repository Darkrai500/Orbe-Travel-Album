package api

import (
	"net/http"

	"orbe/internal/db"
)

func (s *Server) handleListTrips(w http.ResponseWriter, r *http.Request) {
	trips, err := db.ListTrips(s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list trips")
		return
	}
	if trips == nil {
		trips = []*db.Trip{} // never return null in JSON
	}
	writeJSON(w, http.StatusOK, trips)
}
