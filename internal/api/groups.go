package api

import (
	"errors"
	"net/http"

	"trackferry/internal/store"
)

// groups lists device groups. One group is one playback target; every member plays the
// same song from the same queue.
func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Groups(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": list})
}

type groupInput struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

func (s *Server) groupCreate(w http.ResponseWriter, r *http.Request) {
	var in groupInput
	if !readJSON(w, r, &in) {
		return
	}
	g, err := s.Store.CreateGroup(r.Context(), in.Name, in.Members)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_group", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) groupUpdate(w http.ResponseWriter, r *http.Request) {
	var in groupInput
	if !readJSON(w, r, &in) {
		return
	}
	g, err := s.Store.UpdateGroup(r.Context(), r.PathValue("id"), in.Name, in.Members)
	if errors.Is(err, store.ErrGroupNotFound) {
		writeError(w, http.StatusNotFound, "no_group", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_group", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) groupDelete(w http.ResponseWriter, r *http.Request) {
	err := s.Store.DeleteGroup(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrGroupNotFound) {
		writeError(w, http.StatusNotFound, "no_group", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
