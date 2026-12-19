package contract

import (
	"fmt"
	"runtime/debug"
)

// Panic is a panic carried from the goroutine it happened on to one
// waiting on that goroutine's work, and panicked again there, so the
// waiter's recover sees it: a fit's stock lookups, which run on goroutines
// of their own (a fault in a stock.Source, or in nitrovin), panic Fit's
// caller with one. Value is the original panic's value and Stack the stack
// of the goroutine it happened on, for a log (PanicStack). Its String and
// Error are Value's, so an #internal problem reads as the original panic
// would, and it unwraps to Value when that is an error (a damaged compiled
// catalog's, say), so errors.Is and errors.As see through it.
//
// A goroutine whose work is waited on defers Recover, and its waiters,
// one or several, call Repanic once the work is done:
//
//	go func() {
//		defer close(b.done)
//		defer contract.Recover(&b.panic)
//		b.out = build()
//	}()
//	…
//	<-b.done
//	b.panic.Repanic()
type Panic struct {
	Value any
	Stack []byte
}

func (p *Panic) String() string { return fmt.Sprint(p.Value) }

func (p *Panic) Error() string { return p.String() }

// Unwrap is Value when it is an error, else nil.
func (p *Panic) Unwrap() error {
	if err, ok := p.Value.(error); ok {
		return err
	}
	return nil
}

// Recover, deferred, recovers a panic of the goroutine deferring it into
// *into, with the stack still unwound to the frame that panicked. A
// *Panic, one carried here already, is kept as it is, with its own
// stack. Without a panic it leaves *into alone.
func Recover(into **Panic) {
	v := recover()
	if v == nil {
		return
	}
	if p, ok := v.(*Panic); ok {
		*into = p
		return
	}
	*into = &Panic{Value: v, Stack: debug.Stack()}
}

// Repanic panics with p on the calling goroutine, its waiter's: once for
// each waiter that calls it. A nil p, work that did not panic, returns.
func (p *Panic) Repanic() {
	if p != nil {
		panic(p)
	}
}

// PanicStack is the stack to log with v, a recovered panic: the one it
// happened on for a *Panic, else the calling goroutine's.
func PanicStack(v any) []byte {
	if p, ok := v.(*Panic); ok {
		return p.Stack
	}
	return debug.Stack()
}
