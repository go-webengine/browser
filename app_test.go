// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"testing"

	"github.com/go-widgets/toolkit"
)

// fakeBackend is a window.Backend double: enough to build an App's widget
// tree against without a real window, and without starting NewApp's ticker
// goroutine (newApp below never starts it; only NewApp does).
type fakeBackend struct{}

func (fakeBackend) Run(toolkit.Widget) error { return nil }
func (fakeBackend) Close() error             { return nil }
func (fakeBackend) Size() (int, int)         { return 800, 600 }
func (fakeBackend) String() string           { return "fake" }

func TestApp_AddTab_SelectsTheNewTabAndMountsIt(t *testing.T) {
	a := newApp(fakeBackend{})

	a.addTab("")

	if got := a.folder.Selected().Get(); got != 1 {
		t.Fatalf("selected = %d, want 1 (the new tab)", got)
	}
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(a.tabs))
	}
	if a.deck.activeWidget() != a.tabs[1].body {
		t.Fatal("deck is not showing the newly added tab")
	}
}

func TestApp_CloseTab_SelectsANeighbourAndNeverLeavesZeroTabs(t *testing.T) {
	a := newApp(fakeBackend{})
	a.addTab("")
	a.addTab("")
	// 3 tabs now (index 0 from newApp, 1 and 2 just added); index 2 selected.

	a.closeTab(2)
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2 after closing one of 3", len(a.tabs))
	}
	if sel := a.folder.Selected().Get(); sel != 1 {
		t.Fatalf("selected = %d, want 1 after closing the last tab", sel)
	}

	a.closeTab(1)
	a.closeTab(0)
	if len(a.tabs) != 1 {
		t.Fatal("closing the last tab should open a fresh one, never leave zero")
	}
	if len(a.folder.Labels) != len(a.tabs) {
		t.Fatalf("folder.Labels = %d entries, tabs = %d", len(a.folder.Labels), len(a.tabs))
	}
}

func TestApp_ActiveTab_NilWhenSelectionOutOfRange(t *testing.T) {
	a, _, _, _ := newTestApp()
	a.folder.Selected().Set(5) // only one tab: index 0

	var got *browserTab
	callNoPanic(t, func() { got = a.activeTab() })

	if got != nil {
		t.Fatalf("activeTab() = %v, want nil for an out-of-range selection", got)
	}
}

func TestApp_CloseTab_IgnoresOutOfRangeIndex(t *testing.T) {
	a := newApp(fakeBackend{})
	a.addTab("")
	before := len(a.tabs)

	for _, i := range []int{-1, len(a.tabs)} {
		i := i
		callNoPanic(t, func() { a.closeTab(i) })
	}

	if len(a.tabs) != before {
		t.Fatalf("tabs = %d, want unchanged %d after an out-of-range closeTab", len(a.tabs), before)
	}
}

func TestApp_OnResize_NoopWhenNoActiveTab(t *testing.T) {
	a, _, fs, _ := newTestApp()
	a.folder.Selected().Set(5) // out of range: activeTab() returns nil

	callNoPanic(t, func() { a.onResize(1024, 768) })

	if fs.w != 800 || fs.h != 600 {
		t.Fatalf("session size = %dx%d, want unchanged 800x600 when there is no active tab", fs.w, fs.h)
	}
	if a.resizing.Load() {
		t.Fatal("resizing flag set despite the nil-active-tab guard returning early")
	}
}

func TestApp_OnResize_NoopWhileAlreadyResizing(t *testing.T) {
	a, _, fs, _ := newTestApp()
	a.resizing.Store(true)

	callNoPanic(t, func() { a.onResize(1024, 768) })

	if fs.w != 800 || fs.h != 600 {
		t.Fatalf("session size = %dx%d, want unchanged 800x600 while a resize was already in flight", fs.w, fs.h)
	}
}

func TestTabDeck_Children_NilWhenNoActiveTab(t *testing.T) {
	a, _, _, _ := newTestApp()
	a.deck = &tabDeck{app: a}

	a.folder.Selected().Set(9) // out of range: activeTab() returns nil
	var got []toolkit.Widget
	callNoPanic(t, func() { got = a.deck.Children() })
	if got != nil {
		t.Fatalf("Children() = %v, want nil when there is no active tab", got)
	}

	a.folder.Selected().Set(0)
	got = a.deck.Children()
	if len(got) != 1 || got[0] != a.tabs[0].body {
		t.Fatalf("Children() = %v, want a single child: the active tab's body", got)
	}
}

func TestApp_SetTabTitle_FallsBackToNewTabOnEmptyTitle(t *testing.T) {
	a := newApp(fakeBackend{})
	a.setTabTitle(a.tabs[0], "")
	if a.folder.Labels[0] != "New Tab" {
		t.Fatalf("label = %q, want fallback \"New Tab\"", a.folder.Labels[0])
	}
	a.setTabTitle(a.tabs[0], "Example Domain")
	if a.folder.Labels[0] != "Example Domain" {
		t.Fatalf("label = %q, want \"Example Domain\"", a.folder.Labels[0])
	}
}
