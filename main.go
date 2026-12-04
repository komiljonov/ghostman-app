package main

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"ghostman/internal/engine"
	"ghostman/internal/updater"
)

//go:embed all:frontend/dist
var assets embed.FS

// defaultServerURL is the server used until the user sets one in Settings.
// localhost here is for `wails dev` and tests; `task build` links in the
// production server (https://api.ghostman.uz, see Taskfile.yml) at link time:
//
//	wails build -ldflags "-X main.defaultServerURL=https://api.ghostman.uz"
//
// (`task build SERVER_URL=...` picks another). It is a var, not a const, so -X can set it.
var defaultServerURL = "http://localhost:8080"

// appVersion is the release version (semver), linked in by `task build` /
// cmd/release (-X main.appVersion=1.4.0). Unversioned builds are "dev" and
// never update.
var appVersion = updater.DevVersion

// updateURL is where releases come from — ALWAYS this compiled-in server, never
// the user's configured one (-X main.updateURL=...).
var updateURL = "https://api.ghostman.uz"

// releaseKeyOverride replaces the compiled-in release public key
// (updater.ReleasePublicKey) — for TEST builds only (verifying the release flow
// with a throwaway keypair); release builds never set it.
var releaseKeyOverride = ""

func main() {
	// --version: print and exit (CI smoke check). Checked before anything else.
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(appVersion)
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	app := NewApp(engine.New(engine.DefaultTimeout), defaultServerURL)
	app.appVersion, app.updateURL, app.releaseKey = appVersion, updateURL, updater.ReleasePublicKey
	if releaseKeyOverride != "" {
		app.releaseKey = releaseKeyOverride
	}

	err := wails.Run(&options.App{
		Title:     "Ghostman",
		Width:     1100,
		Height:    780,
		MinWidth:  640,
		MinHeight: 480,
		AssetServer: &assetserver.Options{
			Assets: assets,
			// /history-media/{id} and /response-media/{tab}: image / audio / video bodies (history_media.go).
			Middleware: app.mediaMiddleware,
		},
		BackgroundColour: &options.RGBA{R: 22, G: 24, B: 29, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		OnBeforeClose:    app.beforeClose,
		Bind: []any{
			app,
		},
	})
	if err != nil {
		slog.Error("ghostman exited with error", "err", err)
		os.Exit(1)
	}
	// "Restart now" after an update: the window has closed through the usual
	// save-on-quit handshake; start the (replaced) executable.
	if app.wantsRelaunch() {
		if exe, err := executablePath(); err == nil {
			// Never cancelled: the new process outlives this one.
			cmd := exec.CommandContext(context.Background(), exe, os.Args[1:]...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Start(); err != nil {
				slog.Error("relaunch after update failed", "err", err)
			}
		}
	}
}
