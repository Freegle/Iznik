package utils

import (
	"fmt"
	"log"
	"runtime/debug"

	"github.com/getsentry/sentry-go"
)

// SafeGo runs fn in a new goroutine. A panic there has no request handler above
// it to recover it, so without this it would stop the whole server. SafeGo logs
// the panic with its stack, reports it to Sentry and lets the goroutine end.
func SafeGo(name string, fn func()) {
	go RunRecovered(name, fn)
}

// RunRecovered runs fn and recovers a panic from it in the same way as SafeGo.
// It reports whether fn panicked.
func RunRecovered(name string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			log.Printf("goroutine %s panicked: %v\n%s", name, r, debug.Stack())
			hub := sentry.CurrentHub().Clone()
			hub.ConfigureScope(func(scope *sentry.Scope) {
				scope.SetTag("goroutine", name)
			})
			if err, ok := r.(error); ok {
				hub.CaptureException(err)
			} else {
				hub.CaptureException(fmt.Errorf("panic in %s: %v", name, r))
			}
		}
	}()
	fn()
	return false
}
