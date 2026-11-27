// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"github.com/go-webengine/browserproxy/browserpb"
	"github.com/go-widgets/mvvm"
	"github.com/go-widgets/toolkit"
)

// fakeSession is the sessionAPI test double. browserproxy's own fake
// RenderFunc constructor (newSession) is unexported and reserved for that
// package's own tests, which is why this package defines its own seam
// (sessionAPI) instead of reusing that pattern directly.
type fakeSession struct {
	mu sync.Mutex

	url, title          string
	w, h, scrollY       int
	canBack, canForward bool
	navErr, resizeErr   error
	clickOK             bool
	clickErr            error
}

func (f *fakeSession) Navigate(_ context.Context, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.navErr != nil {
		return f.navErr
	}
	f.url, f.title = url, "Title of "+url
	f.canBack = true
	return nil
}

func (f *fakeSession) Back(ctx context.Context) error {
	if err := f.Navigate(ctx, f.url+"#back"); err != nil {
		return err
	}
	f.mu.Lock()
	f.canForward = true
	f.mu.Unlock()
	return nil
}

func (f *fakeSession) Forward(ctx context.Context) error {
	return f.Navigate(ctx, f.url+"#forward")
}

func (f *fakeSession) Click(ctx context.Context, x, y int) (bool, error) {
	if f.clickErr != nil {
		return false, f.clickErr
	}
	if !f.clickOK {
		return false, nil
	}
	return true, f.Navigate(ctx, "https://clicked.example/")
}

func (f *fakeSession) Scroll(dy int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scrollY += dy
	return f.scrollY
}

func (f *fakeSession) Resize(_ context.Context, w, h int) error {
	if f.resizeErr != nil {
		return f.resizeErr
	}
	f.mu.Lock()
	f.w, f.h = w, h
	f.mu.Unlock()
	return nil
}

func (f *fakeSession) FrameSlice() ([]byte, int, int, int, error) {
	f.mu.Lock()
	w, h, sy := f.w, f.h, f.scrollY
	f.mu.Unlock()
	if w <= 0 {
		w = 4
	}
	if h <= 0 {
		h = 4
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 1, G: 2, B: 3, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0, 0, err
	}
	return buf.Bytes(), w, h, sy, nil
}

func (f *fakeSession) Viewport() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.w, f.h
}

func (f *fakeSession) StateMsg() *browserpb.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &browserpb.State{
		Url: f.url, Title: f.title,
		CanBack: f.canBack, CanForward: f.canForward,
	}
}

var _ sessionAPI = (*fakeSession)(nil)

// newTestApp builds an App whose queue signals woke on every Post, with no
// real window.Backend and no ticker goroutine, plus one tab wired to a
// fresh fakeSession.
func newTestApp() (a *App, tab *browserTab, fs *fakeSession, woke chan struct{}) {
	woke = make(chan struct{}, 1)
	a = &App{}
	a.queue = mvvm.NewQueue(func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	a.folder = toolkit.NewFolderTabs([]string{"New Tab"}, 0)
	fs = &fakeSession{w: 800, h: 600}
	tab = newBrowserTab(a, fs)
	a.tabs = []*browserTab{tab}
	return a, tab, fs, woke
}

// waitDrain waits for the tab's background goroutine to Post its follow-up,
// then drains it on this (the test's "UI") goroutine — deterministic, no
// sleep, so it cannot be flaky under -race.
func waitDrain(t *testing.T, a *App, woke chan struct{}) {
	t.Helper()
	select {
	case <-woke:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the tab's goroutine to post back")
	}
	a.queue.Drain()
}

func TestBrowserTab_Navigate_UpdatesFrameAndChrome(t *testing.T) {
	a, tab, fs, woke := newTestApp()

	tab.navigate("https://example.com/")
	waitDrain(t, a, woke)

	if fs.url != "https://example.com/" {
		t.Fatalf("session url = %q, want https://example.com/", fs.url)
	}
	if got := tab.address.URL().Get(); got != "https://example.com/" {
		t.Fatalf("address bar URL = %q, want https://example.com/", got)
	}
	if tab.frame == nil {
		t.Fatal("frame not populated after navigate")
	}
	if tab.spinner.Active().Get() {
		t.Fatal("spinner still active after navigate completed")
	}
	if got := a.folder.Labels[0]; got != "Title of https://example.com/" {
		t.Fatalf("tab label = %q", got)
	}
	if tab.toolbar.Items[0].Disabled {
		t.Fatal("back button should be enabled after a navigate")
	}
}

func TestBrowserTab_NavigateError_ClearsSpinnerWithoutUpdatingChrome(t *testing.T) {
	a, tab, fs, woke := newTestApp()
	fs.navErr = errors.New("boom")

	tab.navigate("https://example.com/")
	waitDrain(t, a, woke)

	if tab.spinner.Active().Get() {
		t.Fatal("spinner still active after a failed navigate")
	}
	if tab.frame != nil {
		t.Fatal("frame should stay empty after a failed navigate")
	}
}

func TestBrowserTab_Click_FollowsLink(t *testing.T) {
	a, tab, fs, woke := newTestApp()
	fs.clickOK = true

	tab.click(10, 10)
	waitDrain(t, a, woke)

	if fs.url != "https://clicked.example/" {
		t.Fatalf("session url = %q after click", fs.url)
	}
}

func TestBrowserTab_Scroll_IsSynchronous(t *testing.T) {
	_, tab, fs, _ := newTestApp()

	tab.surface.OnEvent(toolkit.Event{Kind: toolkit.EventScroll, Delta: 2})

	if want := 2 * scrollRowPixels; fs.scrollY != want {
		t.Fatalf("session scrollY = %d, want %d", fs.scrollY, want)
	}
	if tab.frame == nil {
		t.Fatal("frame not refreshed after scroll")
	}
}

func TestBrowserTab_Resize(t *testing.T) {
	a, tab, fs, woke := newTestApp()
	done := make(chan error, 1)

	tab.resize(1024, 768, func(err error) { done <- err })
	waitDrain(t, a, woke)

	if err := <-done; err != nil {
		t.Fatalf("resize done callback error: %v", err)
	}
	if fs.w != 1024 || fs.h != 768 {
		t.Fatalf("session size = %dx%d, want 1024x768", fs.w, fs.h)
	}
}

func TestBrowserTab_Reload_RenavigatesCurrentURL(t *testing.T) {
	a, tab, fs, woke := newTestApp()
	tab.navigate("https://example.com/")
	waitDrain(t, a, woke)

	tab.reload()
	waitDrain(t, a, woke)

	if fs.url != "https://example.com/" {
		t.Fatalf("session url after reload = %q", fs.url)
	}
}

func TestBrowserTab_ReloadWithNoURL_IsNoop(t *testing.T) {
	_, tab, fs, _ := newTestApp()
	tab.reload()
	if fs.url != "" {
		t.Fatalf("reload with no prior navigation should not call Navigate, got url %q", fs.url)
	}
}
