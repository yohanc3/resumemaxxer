package jobpostingdescriptionfetcher

import (
	"encoding/json"
	"html"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// JobPosting may be a single object, an array, or a member of @graph.
func jobPosting(doc *goquery.Document) Description {
	var postings []map[string]any
	var visit func(any)
	visit = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				visit(item)
			}
		case map[string]any:
			visit(x["@graph"])
			description, _ := x["description"].(string)
			if isPosting(x["@type"]) && description != "" {
				postings = append(postings, x)
			}
		}
	}
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, s *goquery.Selection) {
		var obj any
		if json.Unmarshal([]byte(s.Text()), &obj) == nil {
			visit(obj)
		}
	})
	if len(postings) != 1 {
		return Description{}
	}
	job := postings[0]
	raw, _ := job["description"].(string)
	d := metadataBlocks(raw)

	// Some boards publish only the introduction in description.
	responsibilities, _ := job["responsibilities"].(string)
	qualifications, _ := job["qualifications"].(string)
	d.addSection("Responsibilities", responsibilities)
	d.addSection("Qualifications", qualifications)
	return d
}

func (d *Description) addSection(title, raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}

	// Meta separates entire requirements with nonbreaking spaces.
	if !strings.Contains(raw, "<") && strings.Count(raw, "&nbsp;") >= 2 {
		parts := strings.Split(raw, "&nbsp;")
		if hasMultiwordItems(parts) {
			raw = strings.Join(parts, "\n")
		}
	}
	items := metadataBlocks(raw)
	if len(items.Blocks) == 0 || strings.Contains(d.Text(), items.Text()) {
		return
	}

	d.appendLine("heading", title)
	for _, item := range items.Blocks {
		if item.Kind == "paragraph" && len(items.Blocks) > 1 {
			item.Kind = "bullet"
		}
		d.appendLine(item.Kind, item.Text)
	}
}

func hasMultiwordItems(parts []string) bool {
	for _, part := range parts {
		if len(strings.Fields(part)) < 3 {
			return false
		}
	}
	return true
}

func metadataBlocks(raw string) Description {
	if strings.Contains(raw, "&lt;") && !strings.Contains(raw, "<") {
		raw = html.UnescapeString(raw)
	}
	if !strings.Contains(raw, "<") {
		raw = html.UnescapeString(raw)
		raw = strings.ReplaceAll(html.EscapeString(raw), "\n", "<br>")
	}
	fragment, err := goquery.NewDocumentFromReader(strings.NewReader(raw))
	if err != nil {
		return Description{}
	}
	fragment.Find("script,style,template,form,button").Remove()
	return blocks(fragment.Find("body"), "json-ld")
}

func isPosting(value any) bool {
	switch v := value.(type) {
	case string:
		return v == "JobPosting" || v == "https://schema.org/JobPosting"
	case []any:
		for _, item := range v {
			if isPosting(item) {
				return true
			}
		}
	}
	return false
}
