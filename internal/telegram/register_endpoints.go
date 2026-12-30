package telegram

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
)

func (t *TelegramHandler) RegisterEndpoints(mux *http.ServeMux) {
	mux.HandleFunc("GET /download/{token}", func(w http.ResponseWriter, r *http.Request) {
		// Resolve the random token to one PDF and its owner's original resume name.
		var resume Alert
		err := t.db.QueryRowContext(r.Context(), `
			SELECT t.object_key_base, COALESCE(p.parsed_resume->'Header'->>'FirstName', ''),
			       COALESCE(p.parsed_resume->'Header'->>'LastName', '')
			FROM tailored_resumes t
			LEFT JOIN parsed_resumes p ON p.subscriber_id = t.subscriber_id
			WHERE t.download_token = $1
		`, r.PathValue("token")).Scan(&resume.ObjectKeyBase, &resume.FirstName, &resume.LastName)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Could not load resume", http.StatusInternalServerError)
			return
		}

		link, err := t.objectStorage.GetPresignedURL(r.Context(), resume.ObjectKeyBase+".pdf", resume.filename())
		if err != nil {
			http.Error(w, "Could not prepare download", http.StatusBadGateway)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, link, http.StatusFound)
	})

	mux.HandleFunc("GET /overleaf/{objectKeyBase}", func(w http.ResponseWriter, r *http.Request) {
		objectKeyBase := r.PathValue("objectKeyBase")

		presignedURL, err := t.objectStorage.GetPresignedURL(r.Context(), objectKeyBase+".tex", "")
		if err != nil {
			slog.Error("error when getting presigned url", slog.String("error", err.Error()), slog.String("objectKeyBase", objectKeyBase))
			return
		}

		overleafURL, err := url.Parse("https://www.overleaf.com/docs")
		if err != nil {
			slog.Error("error when getting overleaf url", slog.String("error", err.Error()), slog.String("objectKeyBase", objectKeyBase))
			return
		}

		params := url.Values{}
		params.Add("snip_uri", presignedURL)
		overleafURL.RawQuery = params.Encode()

		http.Redirect(w, r, overleafURL.String(), 302)
	})
}
