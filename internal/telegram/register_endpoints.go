package telegram

import (
	"log/slog"
	"net/http"
	"net/url"
)

func (t *TelegramHandler) RegisterEndpoints(mux *http.ServeMux) {
	mux.HandleFunc("GET /overleaf/{objectKeyBase}", func(w http.ResponseWriter, r *http.Request) {
		objectKeyBase := r.PathValue("objectKeyBase")

		presignedURL, err := t.objectStorage.GetPresignedURL(r.Context(), objectKeyBase+".tex")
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
