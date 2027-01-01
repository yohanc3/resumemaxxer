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

func postingURL(rawURL string) (string, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	host := target.Hostname()
	switch {
	case host == "jobs.ashbyhq.com" || strings.HasSuffix(host, ".csod.com"):
		target.Path = strings.TrimSuffix(strings.TrimRight(target.Path, "/"), "/application")
	case host == "apply.workable.com" || host == "jobs.lever.co" || host == "jobs.eu.lever.co" || strings.HasSuffix(host, ".clearcompany.com"):
		target.Path = strings.TrimSuffix(strings.TrimRight(target.Path, "/"), "/apply")
	}
	return target.String(), nil
}

func (s *Scraper) Description(ctx context.Context, rawURL string) (Description, error) {
	target, err := postingURL(rawURL)
	if err != nil {
		return Description{}, err
	}
	pageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	page, err := s.browser.Context(pageCtx).Page(proto.TargetCreateTarget{URL: target})
	if err != nil {
		return Description{}, fmt.Errorf("open job page: %w", err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = page.Context(closeCtx).Close()
	}()
	// The description can be ready while a third-party widget is still loading.
	if err = page.WaitDOMStable(500*time.Millisecond, 0.05); err != nil {
		return Description{}, err
	}

	// Client-rendered boards can briefly show a stable but empty shell.
	const lastAttempt = 8
	for attempt := 0; attempt <= lastAttempt; attempt++ {
		markup, err := page.HTML()
		if err != nil {
			return Description{}, err
		}
		d, err := extract(markup)
		// Workday often embeds one long JSON-LD paragraph before rendering the lists.
		if err == nil && (len(d.Blocks) > 1 || attempt == lastAttempt) {
			return d, nil
		}
		if err != nil && !errors.Is(err, errNoDescription) {
			return Description{}, err
		}
		if strings.Contains(markup, "grnhse_iframe") {
			if embedded, err := greenhouseFrame(page); err == nil {
				return embedded, nil
			}
		}
		if attempt < lastAttempt {
			select {
			case <-pageCtx.Done():
				return Description{}, pageCtx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return Description{}, errNoDescription
}

func greenhouseFrame(page *rod.Page) (Description, error) {
	frames, err := page.Elements("iframe#grnhse_iframe")
	if err != nil || len(frames) != 1 {
		return Description{}, errNoDescription
	}
	frame, err := frames[0].Frame()
	if err != nil {
		return Description{}, err
	}
	body, err := frame.HTML()
	if err != nil {
		return Description{}, err
	}
	return extract(body)
}
