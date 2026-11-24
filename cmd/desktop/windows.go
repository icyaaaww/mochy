//go:build darwin || linux

package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/signal"
	"github.com/mochyai/mochy/internal/hostui"
	hostuiwails "github.com/mochyai/mochy/internal/hostui/wails"
	"github.com/mochyai/mochy/internal/identity/local"
)

// trayTemplate is the menu bar icon: a black glyph whose shape the system
// draws in the menu bar's own colour.
//
//go:embed tray-template.png
var trayTemplate []byte

const (
	// runsEvery is how often the windows read how many runs are going, to
	// keep the system awake while there are any.
	runsEvery = 5 * time.Second
	// runsWait bounds one read of it.
	runsWait = 2 * time.Second
)

// windows is the window layer of a windowed launch: the page in webview
// windows on the server's own loopback origin, the menus, and quitting
// through a drain. Closing the last window hides it; the process and its
// runs go on until the user quits, and while runs go on the system is kept
// from napping and sleeping.
type windows struct {
	app *application.App
	// ctx ends when the server drains; stop starts that drain, and quit
	// ends the windows once it is done.
	ctx     context.Context
	stop    context.CancelFunc
	drained atomic.Bool
	// asking is set while the person is asked whether to quit.
	asking atomic.Bool
	// ui is what the server does on this screen for the page: links,
	// downloads, notifications and files the web view cannot handle
	// itself.
	ui hostui.UI
	// logFile is where a failed launch points the person.
	logFile string
	awake   awake
	// started closes once the application runs, when dialogs can show;
	// ended closes once it stopped; stopped closes once the server did.
	started, ended, stopped chan struct{}
	// postMain runs work on the main thread; when nil it defaults to
	// application.InvokeAsync.
	postMain func(func())
	hideOnce sync.Once

	mu     sync.Mutex
	base   string        // the page's origin, empty until the server listens
	ticket func() string // a fresh single-use page ticket
	// runs counts the person's runs that have not ended.
	runs func(context.Context) (int, error)
	// framed is set once a window carries the remembered frame.
	framed bool
}

func newWindows(ctx context.Context, stop context.CancelFunc, logFile string) *windows {
	w := &windows{ctx: ctx, stop: stop, logFile: logFile,
		started: make(chan struct{}), ended: make(chan struct{}), stopped: make(chan struct{})}
	w.app = application.New(application.Options{
		Name: "Mochy",
		// The server drains on its own signal handler first.
		DisableDefaultSignalHandler: true,
		Mac:                         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		ShouldQuit:                  w.shouldQuit,
	})
	w.ui = hostuiwails.New(w.app, downloadsDir(), w.front, slog.Default())
	w.app.Menu.Set(w.menu())
	w.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { w.front() })
	markStarted := sync.OnceFunc(func() { close(w.started) })
	w.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { markStarted() })
	return w
}

// shell is what serve reports to these windows.
func (w *windows) shell() shell {
	return shell{open: w.open, serving: w.serving, draining: w.drain, ui: w.ui}
}

func (w *windows) post(fn func()) {
	if w.postMain != nil {
		w.postMain(fn)
		return
	}
	application.InvokeAsync(fn)
}

func (w *windows) quitting() bool {
	return w.ctx.Err() != nil
}

// downloadsDir is the user's Downloads folder; without a home directory
// it is empty, and saving a download fails.
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(stderr, "desktop: downloads folder: %v\n", err)
		return ""
	}
	return filepath.Join(home, "Downloads")
}

// run runs the windows on the calling goroutine, which must be the main
// one, until quit.
func (w *windows) run() error {
	defer close(w.ended)
	return w.app.Run()
}

// over is whether the windows stopped.
func (w *windows) over() bool {
	select {
	case <-w.ended:
		return true
	default:
		return false
	}
}

// quit ends the windows after the server stopped; on macOS it ends the
// process.
func (w *windows) quit() {
	w.drained.Store(true)
	w.app.Quit()
}

// shouldQuit answers a quit from the menu, the Dock or the system. The
// first one the person starts is cancelled: it starts the drain, once they
// agreed, and the windows end when it is done. One the system starts to
// end the session is not, since cancelling it cancels the logout, restart
// or shutdown: the server drains here, within its own deadline, while the
// main thread waits, and the windows end with it.
func (w *windows) shouldQuit() bool {
	if w.drained.Load() {
		return true
	}
	if sessionEnding() {
		w.stop()
		<-w.stopped
		return true
	}
	w.requestQuit()
	return false
}

// requestQuit drains at once when no run is going, and otherwise asks the
// person first, since a drain interrupts the runs.
func (w *windows) requestQuit() {
	if w.quitting() {
		return // already draining
	}
	n, err := w.running()
	if err != nil {
		fmt.Fprintf(stderr, "desktop: count running tasks: %v\n", err)
	}
	if err == nil && n == 0 {
		w.drain()
		return
	}
	if !w.asking.CompareAndSwap(false, true) {
		return
	}
	what := "Tasks may still be running. Quitting interrupts them."
	switch {
	case err != nil:
	case n == 1:
		what = "1 task is running. Quitting interrupts it."
	default:
		what = fmt.Sprintf("%d tasks are running. Quitting interrupts them.", n)
	}
	d := w.app.Dialog.Question().SetTitle("Quit Mochy?").SetMessage(what)
	d.AddButton("Quit").OnClick(func() {
		w.asking.Store(false)
		w.drain()
	})
	stay := d.AddButton("Cancel").OnClick(func() { w.asking.Store(false) })
	d.SetDefaultButton(stay)
	d.SetCancelButton(stay)
	d.Show()
}

// drain marks the process draining and schedules hiding all open windows on
// the main thread once. Safe from any goroutine (menu click, signal handler,
// or main thread): stopping first turns ready and pageURL false before the
// hide runs, so nothing queued afterward can show or open a window.
func (w *windows) drain() {
	w.stop()
	w.hideOnce.Do(func() { w.post(w.hideAll) })
}

func (w *windows) hideAll() {
	if w.app == nil {
		return
	}
	for _, win := range w.app.Window.GetAll() {
		win.Hide()
	}
}

// serving has the main thread add the tray and open the first window once
// the page is served, and starts keeping the system awake while runs go
// on. It does not wait for the main thread: a quit for the end of the
// session holds it until the server stopped, which is after serving
// returned.
func (w *windows) serving(base string, ticket func() string, runs func(context.Context) (int, error)) {
	w.mu.Lock()
	w.base, w.ticket, w.runs = base, ticket, runs
	w.mu.Unlock()
	w.post(w.firstWindow)
	go w.keepAwake()
}

// firstWindow adds the tray and opens the first window, unless a quit
// started while it waited for the main thread.
func (w *windows) firstWindow() {
	if !w.ready() {
		return
	}
	w.tray()
	w.newWindow()
}

// keepAwake holds the system awake while runs go on, until the drain.
func (w *windows) keepAwake() {
	t := time.NewTicker(runsEvery)
	defer t.Stop()
	defer w.awake.hold(false)
	failing := false
	for {
		n, err := w.running()
		if err != nil {
			if !failing && !w.quitting() {
				fmt.Fprintf(stderr, "desktop: count running tasks: %v\n", err)
			}
			failing = true
		} else {
			failing = false
			w.awake.hold(n > 0)
		}
		select {
		case <-w.ctx.Done():
			return
		case <-t.C:
		}
	}
}

// running is how many of the person's runs have not ended; zero before the
// server listens.
func (w *windows) running() (int, error) {
	w.mu.Lock()
	runs := w.runs
	w.mu.Unlock()
	if runs == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(w.ctx, runsWait)
	defer cancel()
	return runs(ctx)
}

// open serves a second launch: it asks the main thread to show a hidden
// window or open another, serialized with drain so a hide-vs-open race
// cannot bring a window back after quitting started. Before the server
// listens, or once a quit has started, it acknowledges without opening.
func (w *windows) open(app.OpenWindow) error {
	if !w.ready() {
		return nil
	}
	w.post(w.openOnMain)
	return nil
}

func (w *windows) openOnMain() {
	if !w.ready() {
		return
	}
	for _, win := range w.app.Window.GetAll() {
		if !win.IsVisible() {
			win.Show()
			win.Focus()
			return
		}
	}
	w.newWindow()
}

// front shows the windows and focuses the first, opening one when there
// is none, and returns it; nil before the server listens or once a quit
// has started.
func (w *windows) front() application.Window {
	if !w.ready() {
		return nil
	}
	var win application.Window
	application.InvokeSync(func() { win = w.frontOnMain() })
	return win
}

func (w *windows) frontOnMain() application.Window {
	if !w.ready() {
		return nil
	}
	all := w.app.Window.GetAll()
	if len(all) == 0 {
		return w.newWindow()
	}
	for _, win := range all {
		win.Show()
	}
	all[0].Focus()
	return all[0]
}

// reload brings a window back to the page with a fresh ticket: the way
// back when a navigation the page did not catch took it elsewhere.
func (w *windows) reload() {
	if !w.ready() {
		return
	}
	w.post(w.reloadOnMain)
}

func (w *windows) reloadOnMain() {
	if !w.ready() {
		return
	}
	had := len(w.app.Window.GetAll()) > 0
	if win := w.frontOnMain(); win != nil && had {
		if u := w.pageURL(); u != "" {
			win.SetURL(u)
		}
	}
}

// ready reports, without minting a ticket, whether a window may show the
// page: the server listens and no quit has started, so a draining process
// does not bring its windows back.
func (w *windows) ready() bool {
	if w.quitting() {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.base != ""
}

// pageURL is the launch route with a fresh ticket, empty before the server
// listens or once a quit has started. Routing through /api/launch bypasses
// any installed service worker's SPA fallback so Grant always refreshes the
// launch cookie across restarts.
func (w *windows) pageURL() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.base == "" || w.quitting() {
		return ""
	}
	return w.base + "/api/launch?" + url.Values{local.TicketParam: {w.ticket()}}.Encode()
}

// newWindow opens a window on the page. Closing it hides it while it is the
// last one, so the page keeps its state for the next show. The first one
// comes back where it was last left.
func (w *windows) newWindow() application.Window {
	u := w.pageURL()
	if u == "" {
		return nil
	}
	win := w.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Mochy", Width: 1200, Height: 800, URL: u,
	})
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if len(w.app.Window.GetAll()) == 1 {
			e.Cancel()
			win.Hide()
		}
	})
	w.mu.Lock()
	first := !w.framed
	w.framed = true
	w.mu.Unlock()
	if first {
		rememberFrame(win)
	}
	return win
}

// menu is the application menu: the standard ones, with File opening a
// new window (Cmd+N) and closing this one (Cmd+W), which hides the last,
// and Help showing the log.
func (w *windows) menu() *application.Menu {
	m := application.NewMenu()
	m.AddRole(application.AppMenu)
	file := m.AddSubmenu("File")
	file.Add("New Window").SetAccelerator("CmdOrCtrl+N").OnClick(func(*application.Context) {
		if w.ready() {
			w.newWindow()
		}
	})
	file.AddRole(application.CloseWindow)
	m.AddRole(application.EditMenu)
	m.AddRole(application.ViewMenu)
	m.AddRole(application.WindowMenu)
	m.AddSubmenu("Help").Add("Show Log").OnClick(func(*application.Context) { showLog(w.app, w.logFile) })
	return m
}

// tray adds the menu bar (macOS) or tray (Linux) menu: the only way back to
// a hidden window on Linux, to the page in the user's own browser, and to
// the log, where the server and this computer's executor write what they
// did.
func (w *windows) tray() {
	t := w.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		t.SetTemplateIcon(trayTemplate)
	} else if icon, err := fs.ReadFile(frontendFiles, "frontend/icon-192.png"); err == nil {
		t.SetIcon(icon)
	} else {
		t.SetLabel("Mochy")
	}
	m := application.NewMenu()
	m.Add("Open Mochy").OnClick(func(*application.Context) { w.front() })
	m.Add("Reload Mochy").OnClick(func(*application.Context) { w.reload() })
	m.Add("Open in Browser").OnClick(func(*application.Context) {
		u := w.pageURL()
		if u == "" {
			return
		}
		if err := w.app.Browser.OpenURL(u); err != nil {
			fmt.Fprintf(stderr, "desktop: open in browser: %v\n", err)
		}
	})
	m.Add("Show Log").OnClick(func(*application.Context) { showLog(w.app, w.logFile) })
	m.AddSeparator()
	m.Add("Quit Mochy").OnClick(func(*application.Context) { w.requestQuit() })
	t.SetMenu(m)
}

// stopOutcome decides how a windowed launch ends after serve returns
// stopReason and err. A stop nobody asked for shows the failure dialog and
// exits non-zero. Once shutdown was requested (user quit, session end,
// signal, or windows ending), no modal dialog blocks exit; an overrun drain
// (StopDeadline) or a cleanly interrupted boot ends with status 0 while the
// log keeps the reason, whereas real teardown/storage errors preserve a
// non-zero exit status.
func (w *windows) stopOutcome(stopReason domain.StopReason, err error) (showDialog bool, exitErr error) {
	if err == nil {
		return false, nil
	}
	if !w.over() && !w.quitting() {
		return true, err
	}
	if (stopReason == domain.StopDeadline && onlyErrors(err, isDeadlineError)) || cleanBootInterrupt(err) {
		return false, nil
	}
	return false, err
}

func isDeadlineError(err error) bool {
	return errors.Is(err, signal.ErrPastDeadline) || errors.Is(err, context.DeadlineExceeded)
}

func cleanBootInterrupt(err error) bool {
	return errors.Is(err, app.ErrBootInterrupted) && onlyErrors(err, func(e error) bool {
		return errors.Is(e, app.ErrBootInterrupted) || errors.Is(e, context.Canceled)
	})
}

// onlyErrors reports whether err is non-nil and every leaf error inside it
// satisfies match, recursing through wrapped and joined error trees.
func onlyErrors(err error, match func(error) bool) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs := joined.Unwrap()
		if len(errs) == 0 {
			return false
		}
		for _, e := range errs {
			if !onlyErrors(e, match) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		if inner := wrapped.Unwrap(); inner != nil {
			return onlyErrors(inner, match)
		}
	}
	return match(err)
}

// fail tells the person why Mochy stopped, or could not start when the
// page was never served, offering its log, and returns once they dismissed
// it; a failure before the application started waits for it, and once the
// windows ended there is nothing to show it on. It runs off the main
// thread.
func (w *windows) fail(reason string) {
	title := "Mochy stopped"
	if !w.ready() {
		title = "Mochy could not start"
	}
	select {
	case <-w.started:
		showFailure(w.app, title, reason, w.logFile)
	case <-w.ended:
	}
}

// failAlone tells the person why Mochy could not start when no windows
// ran, then exits with code: on macOS the application ends the process
// when it quits.
func failAlone(reason, logFile string, code int) {
	a := application.New(application.Options{Name: "Mochy", DisableDefaultSignalHandler: true})
	a.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			showFailure(a, "Mochy could not start", reason, logFile)
			os.Exit(code)
		}()
	})
	if err := a.Run(); err != nil {
		fmt.Fprintf(stderr, "desktop: failure dialog: %v\n", err)
	}
	os.Exit(code)
}

// showFailure shows title and reason in an error dialog on a, with a
// button that shows logFile in the file manager, and waits until it is
// dismissed.
func showFailure(a *application.App, title, reason, logFile string) {
	done := make(chan struct{})
	var once sync.Once
	dismiss := func() { once.Do(func() { close(done) }) }
	d := a.Dialog.Error().SetTitle(title).SetMessage(reason)
	d.AddButton("Show Log").OnClick(func() {
		showLog(a, logFile)
		dismiss()
	})
	quit := d.AddButton("Quit").OnClick(dismiss)
	d.SetDefaultButton(quit)
	d.SetCancelButton(quit)
	d.Show()
	<-done
}

// showLog selects logFile in the file manager.
func showLog(a *application.App, logFile string) {
	if err := a.Env.OpenFileManager(logFile, true); err != nil {
		fmt.Fprintf(stderr, "desktop: show log: %v\n", err)
	}
}
