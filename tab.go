// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"time"

	"github.com/go-webengine/browserproxy"
	"github.com/go-webengine/browserproxy/browserpb"
	"github.com/go-widgets/mvvm"
	"github.com/go-widgets/toolkit"
)

// sessionAPI is the seam between a browserTab and the browser-engine session
// behind it: exactly the *browserproxy.Session methods this app calls. It
// exists so tests can inject a fake instead of a real, network-backed
// Session — browserproxy's own fake-RenderFunc constructor (newSession) is
// unexported and reserved for that package's own tests.
type sessionAPI interface {
	Navigate(ctx context.Context, url string) error
	Back(ctx context.Context) error
	Forward(ctx context.Context) error
	Click(ctx context.Context, x, y int) (bool, error)
	Scroll(dy int) int
	Resize(ctx context.Context, w, h int) error
	FrameSlice() (data []byte, w, h, offsetY int, err error)
	Viewport() (w, h int)
	StateMsg() *browserpb.State
}

var _ sessionAPI = (*browserproxy.Session)(nil)

// opTimeout bounds every sessionAPI call that can reach the network
// (Navigate, Back, Forward, Click following a link, Resize re-rendering).
const opTimeout = 30 * time.Second

// scrollRowPixels converts one EventScroll "row" (toolkit.Event.Delta) into
// the pixel distance browserproxy.Session.Scroll expects.
const scrollRowPixels = 40

// browserTab is one tab: its own session (history, scroll position,
// rendered page) and the widgets that show it. A tab's session and widgets
// stay alive for as long as the tab exists, whether or not it is the one
// currently mounted in the window.
type browserTab struct {
	app  *App
	sess sessionAPI

	toolbar *toolkit.Toolbar
	address *toolkit.AddressBar
	spinner *toolkit.Spinner
	surface *toolkit.Surface
	body    *toolkit.VBox

	frame *image.RGBA
}

func newBrowserTab(app *App, sess sessionAPI) *browserTab {
	t := &browserTab{app: app, sess: sess}

	t.spinner = toolkit.NewSpinner()

	t.address = &toolkit.AddressBar{}
	t.address.Commit = mvvm.NewCommand(func() {
		url := strings.TrimSpace(t.address.Editing().Get())
		if url != "" {
			t.navigate(url)
		}
	}, nil)

	t.toolbar = toolkit.NewToolbar([]toolkit.ToolbarItem{
		{Label: "<", OnClick: t.back},
		{Label: ">", OnClick: t.forward},
		{Label: "Reload", OnClick: t.reload},
	})

	t.surface = toolkit.NewSurface(func() ([]byte, int, int) {
		if t.frame == nil {
			return nil, 0, 0
		}
		return t.frame.Pix, t.frame.Rect.Dx(), t.frame.Rect.Dy()
	})
	t.surface.OnInput = func(ev toolkit.Event) {
		switch ev.Kind {
		case toolkit.EventClick:
			t.click(ev.X, ev.Y)
		case toolkit.EventScroll:
			t.scroll(ev.Delta * scrollRowPixels)
		}
	}

	chrome := toolkit.NewHBox()
	chrome.AddNatural(t.toolbar)
	chrome.AddFlex(t.address, 1)
	chrome.AddNatural(t.spinner)

	t.body = toolkit.NewVBox()
	t.body.AddNatural(chrome)
	t.body.AddFlex(t.surface, 1)

	return t
}

// markBusy toggles the spinner. Turning it on also tells the app the widget
// tree has an Animator that wants frames, so the ticker starts driving
// TickTree/TreeAnimating again.
func (t *browserTab) markBusy(busy bool) {
	t.spinner.Active().Set(busy)
	if busy {
		t.app.markAnimating()
	}
}

// run executes work on its own goroutine — every sessionAPI method that can
// reach the network belongs here, never on the UI goroutine — and, once it
// finishes, posts the UI-side follow-up through the app's queue: clear the
// spinner, and on success pull the new frame and chrome state. done, if
// non-nil, runs last, still on the UI goroutine, with work's error.
func (t *browserTab) run(work func(ctx context.Context) error, done func(error)) {
	t.markBusy(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		err := work(ctx)
		t.app.queue.Post(func() {
			t.markBusy(false)
			if err == nil {
				t.refreshFrame()
				t.syncChrome()
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

func (t *browserTab) navigate(url string) {
	t.run(func(ctx context.Context) error { return t.sess.Navigate(ctx, url) }, nil)
}

func (t *browserTab) back() {
	t.run(func(ctx context.Context) error { return t.sess.Back(ctx) }, nil)
}

func (t *browserTab) forward() {
	t.run(func(ctx context.Context) error { return t.sess.Forward(ctx) }, nil)
}

func (t *browserTab) reload() {
	if st := t.sess.StateMsg(); st.GetUrl() != "" {
		t.navigate(st.GetUrl())
	}
}

func (t *browserTab) click(x, y int) {
	t.run(func(ctx context.Context) error {
		_, err := t.sess.Click(ctx, x, y)
		return err
	}, nil)
}

// resize re-renders the page at a new viewport size. done, if non-nil, is
// told when it is safe to start another resize (see App.onResize).
func (t *browserTab) resize(w, h int, done func(error)) {
	t.run(func(ctx context.Context) error { return t.sess.Resize(ctx, w, h) }, done)
}

// scroll never reaches the network (browserproxy.Session.Scroll just moves
// the stored offset over the already-rendered page), so it runs on the UI
// goroutine directly instead of through run.
func (t *browserTab) scroll(dy int) {
	t.sess.Scroll(dy)
	t.refreshFrame()
	t.app.repaint()
}

// refreshFrame pulls the session's current page as a PNG and decodes it
// into the RGBA buffer the Surface shows. FrameSlice is not cached — it
// PNG-encodes fresh on every call — so this is only called after something
// that can have changed the page (navigate, back/forward, click, resize,
// scroll), never on every Draw.
func (t *browserTab) refreshFrame() {
	data, w, h, _, err := t.sess.FrameSlice()
	if err != nil || len(data) == 0 || w <= 0 || h <= 0 {
		return
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	t.frame = rgba
}

// syncChrome pulls the session's address/title/back-forward state into the
// tab's widgets. indices 0/1 are the back/forward toolbar.Items, in the
// order newBrowserTab built them.
func (t *browserTab) syncChrome() {
	st := t.sess.StateMsg()
	t.address.URL().Set(st.GetUrl())
	t.toolbar.Items[0].Disabled = !st.GetCanBack()
	t.toolbar.Items[1].Disabled = !st.GetCanForward()
	t.app.setTabTitle(t, st.GetTitle())
}
