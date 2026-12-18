//go:build !cgo

package apimaker

// Without cgo (CGO_ENABLED=0) the library of the engine can not be loaded : the engine of the folder does not run in
// this process, and what asks for it says so. An engine reached by its URL (g's GOptions.URL, Options.Engine "remote")
// needs no cgo.

import (
	"context"
	"errors"
	"time"
)

// errNoCgo says why the engine of the folder can not run in this process.
var errNoCgo = errors.New("the API Maker engine runs in the app's process through its library, which Go loads with cgo : build with CGO_ENABLED=1 and a C compiler")

// libraryLoaded says whether this process loaded the library of the engine : never without cgo.
func libraryLoaded() bool { return false }

// OpenEngine gives the engine of a project folder in this process : it needs cgo.
func OpenEngine(folder string, options EngineOptions) (*Engine, error) { return nil, errNoCgo }

// Wait needs cgo.
func (e *Engine) Wait(patience time.Duration) error { return errNoCgo }

// Describe needs cgo.
func (e *Engine) Describe() (map[string]any, error) { return nil, errNoCgo }

// Fetch needs cgo.
func (e *Engine) Fetch(ctx context.Context, method, target string, headers [][2]string, body []byte) (*Answer, error) {
	return nil, errNoCgo
}

// Sys needs cgo.
func (e *Engine) Sys(ctx context.Context, call string, args []byte) (*Answer, error) {
	return nil, errNoCgo
}

// Socket needs cgo.
func (e *Engine) Socket(ctx context.Context, target string, headers [][2]string) (*Answer, error) {
	return nil, errNoCgo
}

// Send needs cgo.
func (e *Engine) Send(socket uint64, data []byte, binary bool) bool { return false }

// Next needs cgo.
func (e *Engine) Next(ctx context.Context, stream uint64) (byte, []byte, error) {
	return PieceFailed, nil, errNoCgo
}

// Drop needs cgo.
func (e *Engine) Drop(stream uint64) {}

// CloseAll closes every engine of this process : there is none without cgo.
func CloseAll(patience time.Duration) {}

// Close needs cgo.
func (e *Engine) Close(patience time.Duration) {}
