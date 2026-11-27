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
