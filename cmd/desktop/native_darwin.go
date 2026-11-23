//go:build darwin

package main

import (
	"sync"

	"github.com/ebitengine/purego/objc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// activityUserInitiated is NSActivityUserInitiated: the process is doing
// work the person asked for, so App Nap leaves it alone and the system
// does not sleep while idle. The display may still sleep.
const activityUserInitiated = 0x00FFFFFF | 1<<20

// awake holds the system's activity assertion while it is on.
type awake struct {
	mu    sync.Mutex
	token objc.ID // the retained activity, zero when off
}

// hold takes the assertion when on and releases it when not; repeating
// the current state does nothing.
func (a *awake) hold(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	info := objc.ID(objc.GetClass("NSProcessInfo")).Send(objc.RegisterName("processInfo"))
	switch {
	case on && a.token == 0:
		reason := nsString("Mochy is running tasks")
		// The activity lasts while the object lives; it is autoreleased,
		// so it is retained until it ends.
		a.token = info.Send(objc.RegisterName("beginActivityWithOptions:reason:"), uint64(activityUserInitiated), reason).
			Send(objc.RegisterName("retain"))
	case !on && a.token != 0:
		info.Send(objc.RegisterName("endActivity:"), a.token)
		a.token.Send(objc.RegisterName("release"))
		a.token = 0
	}
}

// rememberFrame has the system keep win's size and position and restore
// them the next time; it brings a frame saved on a screen that is gone
// back onto one that is there. Only one window carries the name.
func rememberFrame(win application.Window) {
	application.InvokeSync(func() {
		ns := win.NativeWindow()
		if ns == nil {
			return
		}
		name := nsString("Mochy")
		objc.ID(ns).Send(objc.RegisterName("setFrameUsingName:"), name)
		objc.ID(ns).Send(objc.RegisterName("setFrameAutosaveName:"), name)
	})
}

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
}
