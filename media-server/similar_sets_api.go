package main

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/renderer"
	"github.com/stevecastle/shrike/tasks"
)

// RegisterSimilarSetsRoutes wires the sets of near-identical images the
// group-similar job builds (media/similar_sets.go).
//
//	GET /api/similar-sets                        — every set, the file that stands for it first
//	GET /api/similar-sets/near?path=&threshold=  — the images similar to one, looked up live
func RegisterSimilarSetsRoutes(mux *http.ServeMux, deps *Dependencies) {
	mux.HandleFunc("/api/similar-sets", renderer.ApplyMiddlewares(similarSetsHandler(deps), renderer.RolePublicRead))
	mux.HandleFunc("/api/similar-sets/near", renderer.ApplyMiddlewares(similarNearHandler(deps), renderer.RolePublicRead))
}

func similarSetsHandler(deps *Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpError(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		view, err := media.SimilarSets(r.Context(), deps.DB)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, view)
	}
}

type similarNearItem struct {
	tasks.SimilarHit
	// CopyOf is the first file with the same contents: the one asked about or
	// an item before this one. Empty if there is none.
	CopyOf string `json:"copyOf,omitempty"`
	// MatchOf is the first file that this one is a copy of, or that looks the
	// same and is censored as much. Empty if there is none.
	MatchOf string `json:"matchOf,omitempty"`
	// Censored is how much of the picture its tags say is covered, from 0 for
	// nothing to 2: the level the stored sets give for their files.
	Censored int `json:"censored"`
}

func similarNearHandler(deps *Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpError(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		path := strings.TrimSpace(r.URL.Query().Get("path"))
		if path == "" {
			httpError(w, "path required", http.StatusBadRequest)
			return
		}
		pct := 98.0
		if v := r.URL.Query().Get("threshold"); v != "" {
			var err error
			if pct, err = strconv.ParseFloat(v, 64); err != nil || !(pct >= 1 && pct <= 100) {
				httpError(w, "threshold must be a percentage from 1 to 100", http.StatusBadRequest)
				return
			}
		}
		items, err := tasks.SimilarImagesNear(deps.DB, path, pct)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		paths := []string{path}
		for _, it := range items {
			paths = append(paths, it.Path)
		}
		copyOf, err := media.CopyOf(r.Context(), deps.DB, paths)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		matchOf, err := tasks.SimilarMatchOf(r.Context(), deps.DB, paths)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		censored, err := media.CensorLevels(r.Context(), deps.DB, paths)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		near := make([]similarNearItem, len(items))
		for i, it := range items {
			near[i] = similarNearItem{SimilarHit: it, CopyOf: copyOf[it.Path], MatchOf: matchOf[it.Path], Censored: censored[it.Path]}
		}
		writeJSON(w, map[string]any{"items": near, "censored": censored[path]})
	}
}
