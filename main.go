// Copyright (c) the go-webengine/browser authors.
//
// SPDX-License-Identifier: BSD-3-Clause

// Command browser is a native desktop web browser rendered entirely by
// go-webengine/engine (through go-webengine/browserproxy) — no Chromium, no
// system WebView. The window, tab strip, address bar and toolbar come from
// go-widgets/window and go-widgets/toolkit.
package main

import (
	"fmt"
	"os"

	"github.com/go-widgets/window"
)

// osExit is a variable so a test can observe a failure path without ending
// the test binary.
var osExit = os.Exit

func main() {
	backend, err := window.Open(window.Config{
		Title:  "Browser",
		Width:  1200,
		Height: 800,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "browser: open window:", err)
		osExit(1)
		return
	}
	defer backend.Close()

	app := NewApp(backend)
	defer app.Close()

	if err := backend.Run(app.Root()); err != nil {
		fmt.Fprintln(os.Stderr, "browser: run:", err)
		osExit(1)
	}
}
