package resumehandler

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/ledongthuc/pdf"
)

func extractResumePDF(fileBytes []byte) (text, github, linkedin string, err error) {

	reader, err := pdf.NewReader(bytes.NewReader(fileBytes), int64(len(fileBytes)))
	if err != nil {
		return "", "", "", err
	}

	var plain strings.Builder

	for pageNumber := 1; pageNumber <= reader.NumPage(); pageNumber++ {

		page := reader.Page(pageNumber)
		if page.V.IsNull() {
			continue
		}

		pageText, err := page.GetPlainText(nil)
		if err != nil {
			return "", "", "", err
		}

		plain.WriteString("\n" + pageText)

		// GetPlainText reads the visible labels, not the URLs behind them.
		links := page.V.Key("Annots")
		for i := 0; i < links.Len(); i++ {
			uri := strings.TrimSpace(links.Index(i).Key("A").Key("URI").Text())
			// Check the host and path to accept trailing slashes and exclude repository links.
			u, err := url.Parse(uri)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
				continue
			}

			path := strings.Trim(u.Path, "/")
			switch strings.ToLower(u.Hostname()) {
			case "github.com", "www.github.com":
				if github == "" && path != "" && strings.Count(path, "/") == 0 {
					github = "github.com/" + path
				}
			case "linkedin.com", "www.linkedin.com":
				if linkedin == "" && strings.HasPrefix(path, "in/") && strings.Count(path, "/") == 1 {
					linkedin = "linkedin.com/" + path
				}
			}
		}
	}

	return plain.String(), github, linkedin, nil
}
