package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ghostman/internal/api"
	"ghostman/internal/engine"
	"ghostman/internal/envs"
	"ghostman/internal/mcp"
	"ghostman/internal/session"
	"ghostman/internal/store"
	"ghostman/internal/updater"
	"ghostman/internal/workspace"
)

// App is bound to the frontend. Its exported methods are the whole Go<->TS API;
// keep them thin and put logic in internal/.
type App struct {
	ctx        context.Context
	engine     *engine.Engine
	serverURL  string // compiled-in default server
	store      *store.Store
	session    *session.Manager
	authReady  chan struct{} // closed once the startup auth check has finished
	startupErr error

	workspace *workspace.Manager
	envs      *envs.Manager

	sendsMu sync.Mutex
	sends   map[string]*inflight // request id -> running send

	responses  *responseStore // full bodies of the tabs' active responses (Go-side only)
	saveDialog saveDialog     // native save dialog (tests replace it)
	openDialog openDialog     // native open dialog (tests replace it)
	emit       eventEmitter   // Wails events to the UI (tests replace it)
	importMu   sync.Mutex     // one Postman import at a time
	clipboard  clipboardFunc  // system clipboard (tests replace it)
	historyDoc historyDocCache
	captures   captureCache   // the capture the webhook detail view shows
	examples   exampleCache   // the examples opened in Examples sub-tabs (examples.go)
	tunnels    *tunnelRuntime // live tunnels (tunnels.go)
	updates    *updateRuntime // in-app updates (updates.go)
	agent      *mcp.Runtime   // agent access: the local MCP server (agent_access.go)

	appVersion string // main.appVersion ("dev" for unversioned builds)
	updateURL  string // main.updateURL: where releases come from
	releaseKey string // base64 ed25519 public key updates are verified with

	quitMu   sync.Mutex
	quitting bool

	clientMu sync.Mutex
	client   *api.APIClient // the session's current server client (token included)
}

// Settings is what the settings modal edits.
type Settings struct {
	ServerURL string `json:"serverUrl"`
}

// NewApp creates the bound App. The database is opened in startup, not here,
// because Wails also runs main() at build time to generate bindings.
func NewApp(eng *engine.Engine, defaultServerURL string) *App {
	return &App{
		ctx:       context.Background(),
		engine:    eng,
		serverURL: defaultServerURL,
		authReady: make(chan struct{}),
		// main.go sets the build's values; tests keep a dev build.
		appVersion: updater.DevVersion,
		updateURL:  "https://api.ghostman.uz",
		sends:      map[string]*inflight{},

		responses:  newResponseStore(),
		saveDialog: runtime.SaveFileDialog,
		openDialog: openFileDialog(),
		emit:       runtime.EventsEmit,
		clipboard:  runtime.ClipboardSetText,
	}
}

// devOpenDialog replaces the native open dialog in builds with the devdialog
// tag only (dialog_dev.go: UI verification without driving an OS dialog).
var devOpenDialog openDialog

func openFileDialog() openDialog {
	if devOpenDialog != nil {
		return devOpenDialog
	}
	return runtime.OpenFileDialog
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	slog.Info("ghostman starting", "version", a.appVersion)
	if err := a.init(ctx); err != nil {
		a.startupErr = err
		close(a.authReady)
		slog.Error("startup failed", "err", err)
		_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type:    runtime.ErrorDialog,
			Title:   "Ghostman cannot start",
			Message: err.Error(),
		})
		runtime.Quit(ctx)
		return
	}

	a.startAgentAccess(ctx) // listens at once when enabled; tools answer "not signed in" until then

	// Check the session in the background so the window appears immediately;
	// GetAuthState waits for it.
	go func() {
		defer close(a.authReady)
		st := a.session.Check(ctx)
		slog.Info("auth state", "state", st.State, "server", st.ServerURL)
		a.startTunnels(ctx) // every configured live tunnel connects, no UI needed
		a.startUpdateChecks(ctx)
	}()
}

func (a *App) init(ctx context.Context) error {
	path, err := databasePath()
	if err != nil {
		return err
	}
	a.store, err = store.Open(ctx, path)
	if err != nil {
		return fmt.Errorf("could not open the local database:\n%s\n\n%w", path, err)
	}
	slog.Info("database ready", "path", path)
	a.workspace = workspace.New(a.store)
	a.envs = envs.New(a.store)
	a.initTunnels()
	a.initUpdates()
	a.initAgentAccess()

	a.session, err = session.NewManager(a.store, func(baseURL string) session.Client {
		c := api.New(baseURL)
		a.clientMu.Lock()
		a.client = c
		a.clientMu.Unlock()
		return c
	}, a.serverURL)
	return err
}

func (a *App) shutdown(context.Context) {
	a.stopAgentAccess()
	a.stopTunnels()
	a.stopUpdateChecks()
	if a.store == nil {
		return
	}
	if err := a.store.Close(); err != nil {
		slog.Error("close database", "err", err)
	}
}

// GetAuthState returns the auth state, waiting for the startup check if it is still running.
func (a *App) GetAuthState() session.AuthState {
	select {
	case <-a.authReady:
	case <-a.ctx.Done():
	}
	if a.session == nil {
		return session.AuthState{State: session.StateLoading, ServerURL: a.serverURL}
	}
	return a.session.State()
}

// Login authenticates against the server. Failures come back in Result.Error.
func (a *App) Login(email, password string) session.Result {
	res := a.session.Login(a.ctx, strings.TrimSpace(email), password)
	if res.Error == nil {
		a.resyncSoon() // this machine's live tunnels connect
	}
	return res
}

// Register creates an account and logs in. Failures come back in Result.Error.
func (a *App) Register(email, password, name string) session.Result {
	return a.session.Register(a.ctx, strings.TrimSpace(email), password, strings.TrimSpace(name))
}

// Logout clears the local session (always) and tells the server (best-effort).
func (a *App) Logout() session.AuthState {
	a.responses.clear() // held response bodies belong to the session's data
	a.examples.clear()
	st := a.session.Logout(a.ctx)
	a.resyncSoon() // logged out: every tunnel closes
	return st
}

// GetSettings returns the user-editable settings.
func (a *App) GetSettings() Settings {
	return Settings{ServerURL: a.session.ServerURL(a.ctx)}
}

// SetServerURL validates and saves the server URL, then re-checks the connection.
// Saving the current URL again acts as "retry".
func (a *App) SetServerURL(url string) session.Result {
	return a.session.SetServerURL(a.ctx, url)
}

// databasePath returns the per-user DB location: %AppData%\Ghostman on Windows,
// $XDG_CONFIG_HOME/Ghostman (usually ~/.config/Ghostman) on Linux.
// GHOSTMAN_DB overrides it (useful for development and tests).
func databasePath() (string, error) {
	if p := os.Getenv("GHOSTMAN_DB"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return filepath.Join(dir, "Ghostman", "ghostman.db"), nil
}
