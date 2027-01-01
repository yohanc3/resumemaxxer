package jobpostingdescriptionfetcher

import (
	"errors"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	dom "golang.org/x/net/html"
)

// Keep the original order, including paragraphs that follow a list.
type Block struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type Description struct {
	Source string  `json:"source"`
	Blocks []Block `json:"blocks"`
}

func (d Description) Text() string {
	lines := make([]string, 0, len(d.Blocks))
	for _, b := range d.Blocks {
		line := b.Text
		if b.Kind == "bullet" {
			line = "- " + line
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

var errNoDescription = errors.New("no usable job description")

// Prefer scoped markup over flattened metadata when the page retains more structure.
var containers = []string{
	`#ftlform [id^="requisitionDescriptionInterface."][class="text"]:has(p)`,
	`[data-testid="content-section-description"], .rm-qualification-heading, [data-testid="qualifications-list"]`,
	`#jobdetails-jobsummary, #jobdetails-jobdescription, #jobdetails-minimumqualifications, #jobdetails-preferredqualifications`,
	`.job-details__description-content[data-bind], .job-details__description-header[data-bind]`,
	`[data-automation-id="jobPostingDescription"], .job__description, .ashby-job-posting-description, .jv-job-detail-description`,
	`.posting-page .section-wrapper .section.page-centered:not(.posting-header):not(.last-section-apply)`,
	`[itemprop="description"], .jobdescription, .job-description-data, .opportunity-description-responsive-wrapper`,
	`[data-testid="marcom-web-rich-text"], [class*="job-content__rich-text"], .iCIMS_JobContent, #job-description, .job-description`,
}

func extract(markup string) (Description, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(markup))
	if err != nil {
		return Description{}, err
	}
	metadata := jobPosting(doc)
	doc.Find(`script,style,template,noscript,nav,footer,form:not(#ftlform),button,svg,iframe,[hidden],[aria-hidden="true"],[role="navigation"],[role="dialog"]`).Remove()
	doc.Find(`[data-testid="qualifications-list"]`).PrevFiltered("h3").AddClass("rm-qualification-heading")
	for _, selector := range containers {
		nodes := doc.Find(selector)
		if nodes.Length() == 0 {
			continue
		}
		d := blocks(nodes, "container")
		if usable(d) && len(d.Text())*2 >= len(metadata.Text()) {
			return d, nil
		}
	}
	if usable(metadata) {
		return metadata, nil
	}
	doc.Find("aside,form,.application-page,header").Remove()
	main := doc.Find("main,article,[role=main]").First()
	if main.Length() == 0 {
		main = doc.Find("body")
	}
	d := blocks(main, "content")
	for i, b := range d.Blocks {
		if endOfPosting.MatchString(b.Text) {
			d.Blocks = d.Blocks[:i]
			break
		}
	}
	if usable(d) && jobTerms.MatchString(d.Text()) {
		return d, nil
	}
	return Description{}, errNoDescription
}

var sectionTitle = regexp.MustCompile(`(?i)^(role overview|responsibilities|qualifications|requirements|preferred skills|what you.ll (do|bring)|about the role|work authorization|pay transparency)$`)
var jobTerms = regexp.MustCompile(`(?i)\b(responsibilities|qualifications|requirements|what you.ll do|about the role|what you.ll bring|experience with|years of experience)\b`)
var endOfPosting = regexp.MustCompile(`(?i)^(similar jobs|related jobs|recommended jobs|apply for this (job|position)|step 1 of [0-9]+|first name\*?)$`)
var noise = regexp.MustCompile(`(?i)^(share on:|powered by smartrecruiters.*|copy link|email a friend|submit resume|job info(rmation)?|copy to clipboard|apply( now)?[.!]?|#li-[a-z0-9-]+|back to search results|back to job openings|back to jobs|share this job|submit application|create (a )?job alert|accept all cookies)$`)

func usable(d Description) bool {
	// A navigation menu can be long. Require at least one substantial line.
	if len(d.Text()) < 240 {
		return false
	}
	for _, b := range d.Blocks {
		if len(b.Text) >= 50 {
			return true
		}
	}
	return false
}

func (d *Description) appendLine(kind, text string) {
	if text == "" || noise.MatchString(text) {
		return
	}
	if strings.HasPrefix(text, "#") {
		rest := strings.TrimLeft(text, "#")
		if rest == "" || strings.HasPrefix(rest, " ") {
			kind = "heading"
			text = strings.TrimSpace(rest)
		}
	}
	if strings.HasPrefix(text, "•") || strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
		kind = "bullet"
		text = strings.TrimSpace(strings.TrimLeft(text, "•-*"))
	}
	if text == "" {
		return
	}
	if kind == "paragraph" && len(text) < 95 && looksLikeHeading(text) {
		kind = "heading"
	}
	if n := len(d.Blocks); n > 0 && d.Blocks[n-1].Text == text {
		return
	}
	d.Blocks = append(d.Blocks, Block{kind, text})
}

func looksLikeHeading(text string) bool {
	if strings.HasSuffix(text, ":") || sectionTitle.MatchString(text) {
		return true
	}
	return len(text) > 4 && strings.ToUpper(text) == text && strings.ToLower(text) != text && !strings.ContainsAny(text, "$€£")
}

func blocks(nodes *goquery.Selection, source string) Description {
	d := Description{Source: source}
	var line strings.Builder
	flush := func(kind string) {
		text := strings.Join(strings.Fields(strings.ReplaceAll(line.String(), "\u200b", "")), " ")
		line.Reset()
		d.appendLine(kind, text)
	}
	var walk func(*dom.Node, string)
	walk = func(n *dom.Node, kind string) {
		if n.Type == dom.TextNode {
			if n.Parent != nil && n.Parent.Data == "p" && strings.Contains(n.Data, "\n- ") {
				for i, part := range strings.Split(n.Data, "\n") {
					if i > 0 {
						flush(kind)
					}
					line.WriteString(part)
				}
			} else {
				line.WriteString(n.Data)
			}
			return
		}
		if n.Type != dom.ElementNode {
			return
		}
		next := kind
		switch n.Data {
		case "h1", "h2", "h3", "h4", "h5", "h6", "dt":
			next = "heading"
		case "li":
			next = "bullet"
		case "br", "div", "p", "section", "article", "ul", "ol", "tr", "td", "dd", "blockquote":
		default:
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				walk(child, kind)
			}
			return
		}
		flush(kind)
		if n.Data == "p" && kind == "paragraph" && standaloneBold(n) {
			next = "heading"
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, next)
		}
		flush(next)
	}
	nodes.Each(func(_ int, s *goquery.Selection) {
		for _, parent := range s.Parents().Nodes {
			if nodes.IndexOfNode(parent) >= 0 {
				return
			}
		}
		walk(s.Nodes[0], "paragraph")
		flush("paragraph")
	})
	return d
}

// Many ATS editors produce a bold paragraph in place of a section heading.
func standaloneBold(n *dom.Node) bool {
	s := goquery.NewDocumentFromNode(n).Selection
	text := strings.TrimSpace(s.Text())
	return len(text) > 0 && len(text) < 95 && text == strings.TrimSpace(s.Find("strong,b").First().Text())
}
