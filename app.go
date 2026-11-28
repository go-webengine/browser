// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"sync/atomic"
	"time"

	"github.com/go-webengine/browserproxy"
	"github.com/go-widgets/mvvm"
	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/window"
)

const (
	// resizePollInterval also doubles as the Animator tick period: there is
	// no public resize event on any go-widgets/window backend (X11 or
	// Cocoa), only a Size() a caller can read, so a ticker polls it. The
	// same ticker drives toolkit.TickTree/TreeAnimating for the loading
	// spinner, instead of a second goroutine/timer.
	resizePollInterval = 100 * time.Millisecond

	defaultViewportW = 1200
	defaultViewportH = 760
)

// App owns the window's whole widget tree: the tab strip, the active tab's
// toolbar/address bar/page surface, and the ticker that polls for a resize
// and drives the loading spinner's animation.
type App struct {
	backend window.Backend
	queue   *mvvm.Queue
	done    chan struct{}

	root    *rootShim
	tabsRow *toolkit.HBox
	folder  *toolkit.FolderTabs
	deck    *tabDeck
	newTab  *toolkit.Button

	tabs []*browserTab

	lastW, lastH int
	animating    atomic.Bool
	resizing     atomic.Bool
}

// NewApp builds the widget tree, opens one tab on example.com, and starts
// the ticker.
func NewApp(backend window.Backend) *App {
	a := newApp(backend)
	go a.tick()
	return a
}

// newApp is NewApp without starting the ticker, so a test can build the
// same tree against a fake backend without a goroutine that would otherwise
// run for the life of the test binary.
func newApp(backend window.Backend) *App {
	a := &App{backend: backend, done: make(chan struct{})}
	a.queue = mvvm.NewQueue(a.repaint)

	a.folder = toolkit.NewFolderTabs(nil, 0)
	a.folder.Closable = true
	a.folder.OnClose = a.closeTab
	a.folder.Selected().Subscribe(func(int) { a.repaint() })

	a.newTab = toolkit.NewButton("+", func() { a.addTab("") })

	a.tabsRow = toolkit.NewHBox()
	a.tabsRow.AddFlex(a.folder, 1)
	a.tabsRow.AddFixed(a.newTab, 32)

	a.deck = &tabDeck{app: a}

	// addTab must run before the deck is wired into the tree: AddFlex below
	// lays the new child out immediately, which calls tabDeck.SetBounds ->
	// activeWidget -> activeTab while a.tabs is still being built. Opening
	// the first tab first means there is always at least one by then.
	a.addTab("https://example.com")

	vbox := toolkit.NewVBox()
	vbox.AddFixed(a.tabsRow, 36)
	vbox.AddFlex(a.deck, 1)
	a.root = &rootShim{VBox: vbox, app: a}

	return a
}

// Root is the widget window.Backend.Run binds.
func (a *App) Root() toolkit.Widget { return a.root }

// Close stops the ticker. Safe to call once; main defers it right after
// opening the window.
func (a *App) Close() { close(a.done) }

func (a *App) repaint() {
	if r, ok := a.backend.(window.Repainter); ok {
		r.Repaint()
	}
}

func (a *App) activeTab() *browserTab {
	i := a.folder.Selected().Get()
	if i < 0 || i >= len(a.tabs) {
		return nil
	}
	return a.tabs[i]
}

// addTab opens a new tab, selects it, and — if url is non-empty — starts
// navigating it there.
func (a *App) addTab(url string) {
	sess := browserproxy.NewSession(defaultViewportW, defaultViewportH, browserproxy.Options{})
	t := newBrowserTab(a, sess)
	a.tabs = append(a.tabs, t)
	a.folder.Labels = append(a.folder.Labels, "New Tab")
	a.folder.Selected().Set(len(a.tabs) - 1)
	if url != "" {
		t.navigate(url)
	}
	a.repaint()
}

// closeTab removes tab i and picks a neighbour to select — FolderTabs owns
// only the strip, not the tab list, per its own doc. Closing the last tab
// opens a fresh one instead of leaving the window with none.
func (a *App) closeTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	a.folder.Labels = append(a.folder.Labels[:i], a.folder.Labels[i+1:]...)
	if len(a.tabs) == 0 {
		a.addTab("")
		return
	}
	sel := a.folder.Selected().Get()
	if sel >= len(a.tabs) {
		sel = len(a.tabs) - 1
	}
	a.folder.Selected().Set(sel)
	a.repaint()
}

func (a *App) setTabTitle(t *browserTab, title string) {
	for i, ot := range a.tabs {
		if ot == t && i < len(a.folder.Labels) {
			if title == "" {
				title = "New Tab"
			}
			a.folder.Labels[i] = title
			return
		}
	}
}

// markAnimating tells the ticker the widget tree has something (a spinner)
// that needs TickTree/TreeAnimating again; it self-quenches once nothing
// animates.
func (a *App) markAnimating() { a.animating.Store(true) }

func (a *App) tick() {
	last := time.Now()
	ticker := time.NewTicker(resizePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-a.done:
			return
		case now := <-ticker.C:
			dt := now.Sub(last).Seconds()
			last = now

			if w, h := a.backend.Size(); w > 0 && h > 0 && (w != a.lastW || h != a.lastH) {
				a.lastW, a.lastH = w, h
				a.onResize(w, h)
			}

			if a.animating.Load() {
				a.queue.Post(func() {
					toolkit.TickTree(a.root, dt)
					a.animating.Store(toolkit.TreeAnimating(a.root))
				})
			}
		}
	}
}

// onResize re-renders the active tab's page at the window's new size.
// resizing guards against overlapping resizes: a second one started while
// the first is still in flight would just be redone a moment later by the
// next tick's up-to-date Size() anyway.
func (a *App) onResize(w, h int) {
	t := a.activeTab()
	if t == nil || !a.resizing.CompareAndSwap(false, true) {
		return
	}
	t.resize(w, h, func(error) { a.resizing.Store(false) })
}

// rootShim drains the cross-goroutine queue once per frame, exactly where
// window.Repainter's own doc says to: "in its root container's SetBounds,
// which every back-end calls before drawing."
type rootShim struct {
	*toolkit.VBox
	app *App
}

func (r *rootShim) SetBounds(b toolkit.Rect) {
	r.app.queue.Drain()
	r.VBox.SetBounds(b)
}

// tabDeck mounts exactly the active tab's widget tree — the rest keep their
// session and widgets alive, off-tree, while another tab is in front.
type tabDeck struct {
	toolkit.Base
	app *App
}

func (d *tabDeck) activeWidget() toolkit.Widget {
	if t := d.app.activeTab(); t != nil {
		return t.body
	}
	return nil
}

func (d *tabDeck) SetBounds(r toolkit.Rect) {
	d.Base.SetBounds(r)
	if w := d.activeWidget(); w != nil {
		w.SetBounds(r)
	}
}

func (d *tabDeck) Draw(p painter.Painter, theme *toolkit.Theme) {
	if w := d.activeWidget(); w != nil {
		w.Draw(p, theme)
	}
}

func (d *tabDeck) OnEvent(ev toolkit.Event) {
	if w := d.activeWidget(); w != nil {
		w.OnEvent(ev)
	}
}

func (d *tabDeck) Children() []toolkit.Widget {
	if w := d.activeWidget(); w != nil {
		return []toolkit.Widget{w}
	}
	return nil
}
