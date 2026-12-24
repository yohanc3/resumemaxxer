package jobpostingdescriptionfetcher

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

type Scraper struct {
	browser  *rod.Browser
	launcher *launcher.Launcher
}

func NewScraper() (*Scraper, error) {
	l := launcher.New().
		Bin(os.Getenv("CHROME_BIN")).
		Headless(true).
		NoSandbox(true)
	controlURL, err := l.Launch()
	if err != nil {
		return nil, fmt.Errorf("error when launching browser: %w", err)
	}

	browser := rod.New().ControlURL(controlURL)
	if err := browser.Connect(); err != nil {
		l.Kill()
		l.Cleanup()
		return nil, fmt.Errorf("error when attempting to control browser: %w", err)
	}

	return &Scraper{browser: browser, launcher: l}, nil
}

func (s *Scraper) Close() error {
	err := s.browser.Timeout(5 * time.Second).Close()
	if err != nil {
		s.launcher.Kill()
	}
	s.launcher.Cleanup()
	return err
}

func (s *Scraper) GetPageText(ctx context.Context, url string) (string, error) {

	url, err := s.NormalizeURL(ctx, url)
	if err != nil {
		return "", err
	}

	// Create browser page at given url
	pageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	page, err := s.browser.Context(pageCtx).Page(proto.TargetCreateTarget{URL: url})
	if err != nil {
		return "", fmt.Errorf("error when opening browser page: %w", err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = page.Context(closeCtx).Close()
	}()

	// Create a shallow copy of page to control page stablization timeout
	stablePage := page.Context(ctx).Timeout(time.Second * 30)
	defer stablePage.CancelTimeout()

	err = stablePage.WaitLoad()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("stable page timed out on wait load: %w", err)
		}
		return "", fmt.Errorf("error when waiting on page load: %w", err)
	}

	err = stablePage.WaitDOMStable(time.Millisecond*500, 0.05)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("stable page timed out on wait dom stable: %w", err)
		}
		return "", fmt.Errorf("error when waiting for dom to stabilize: %w", err)
	}

	// Create a shallow copy of stable page to control page scraping timeout
	scrapePage := page.Context(ctx).Timeout(time.Second * 10)

	pageText := ""
	paragraphs, err := scrapePage.Elements("h1, h2, h3, h4, p, li")

	if err == nil {
		for _, p := range paragraphs {

			var text string

			text, err = p.Text()
			if err != nil {
				break
			}

			pageText += "\n" + text
		}

	}

	scrapePage.CancelTimeout()
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("scrape page timed out: %w", err)
	} else if err != nil {
		return "", fmt.Errorf("scrape page failed: %w", err)
	}

	return pageText, nil
}

func (s *Scraper) NormalizeURL(ctx context.Context, originalURL string) (string, error) {
	normalizedURL, err := url.Parse(originalURL)
	if err != nil {
		return "", err
	}

	if strings.Contains(originalURL, "ashbyhq") {
		normalizedURL.Path = strings.TrimSuffix(normalizedURL.Path, "/application")
	}

	return normalizedURL.String(), nil
}

func NormalizeText(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "\n\n", "\n")
}
