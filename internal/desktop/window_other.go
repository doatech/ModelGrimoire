//go:build !windows

package desktop

import "context"

// Window is the app's window. There is none on this system: the app
// opens the default browser instead.
type Window struct{}

// OpenWindow fails with ErrNoWindow.
func OpenWindow(WindowOptions) (*Window, error) { return nil, ErrNoWindow }

// The rest is never reached: there is no Window.
func (*Window) Done() <-chan struct{}                                { return nil }
func (*Window) Err() error                                           { return ErrNoWindow }
func (*Window) Place() Place                                         { return Place{} }
func (*Window) Show()                                                {}
func (*Window) Close()                                               {}
func (*Window) Notify(string, string)                                {}
func (*Window) ChooseFolder(context.Context, string) (string, error) { return "", ErrNoWindow }
func (*Window) ChooseSaveFile(context.Context, string, string, string) (string, error) {
	return "", ErrNoWindow
}
