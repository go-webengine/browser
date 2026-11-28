// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"errors"
	"testing"

	"github.com/go-widgets/window"
)

func TestMain_OpenWindowError_Exits1(t *testing.T) {
	origOpen, origExit := windowOpen, osExit
	defer func() { windowOpen, osExit = origOpen, origExit }()

	windowOpen = func(window.Config) (window.Backend, error) {
		return nil, errors.New("no display")
	}
	var code int
	exited := false
	osExit = func(c int) { code, exited = c, true }

	callNoPanic(t, main)

	if !exited || code != 1 {
		t.Fatalf("osExit called = %v with code %d, want called with 1 when window.Open fails", exited, code)
	}
}

func TestMain_OpenWindowSucceeds_DoesNotExit(t *testing.T) {
	origOpen, origExit := windowOpen, osExit
	defer func() { windowOpen, osExit = origOpen, origExit }()

	windowOpen = func(window.Config) (window.Backend, error) {
		return fakeBackend{}, nil
	}
	exited := false
	osExit = func(int) { exited = true }

	main()

	if exited {
		t.Fatal("osExit called despite window.Open succeeding")
	}
}
