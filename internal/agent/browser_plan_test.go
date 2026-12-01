package agent

import (
	"context"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

type planFakeBrowser struct{}

func (planFakeBrowser) Navigate(context.Context, string) (browser.Page, error) {
	return browser.Page{OK: true}, nil
}
func (planFakeBrowser) Screenshot(context.Context, bool) (browser.Screenshot, error) {
	return browser.Screenshot{OK: true}, nil
}
func (planFakeBrowser) SubscribeFrames(context.Context) (<-chan browser.Frame, error) {
	ch := make(chan browser.Frame)
	close(ch)
	return ch, nil
}
func (planFakeBrowser) DispatchInput(context.Context, []browser.InputEvent) error { return nil }
func (planFakeBrowser) Status(context.Context) (browser.Status, error)            { return browser.Status{}, nil }
func (planFakeBrowser) Close(context.Context) error                               { return nil }

func TestPlanModeDoesNotOfferBrowserNetworkTools(t *testing.T) {
	broker := tools.NewBroker(nil, nil)
	sessions := browser.NewManagerWithFactory(browser.Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) {
		return planFakeBrowser{}, nil
	})
	defer sessions.Close()
	tools.RegisterBrowser(broker, sessions)
	registry := (&Manager{Broker: broker}).registerPlanTools()
	for _, name := range []string{tools.BrowserNavigateName, tools.BrowserScreenshotName} {
		if registry.unknown(name) == nil {
			t.Fatalf("plan mode exposes %s", name)
		}
	}
}
