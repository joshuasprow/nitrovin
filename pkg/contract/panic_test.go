package contract_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

//go:noinline
func faultHere() { panic("a fault") }

// carried is what Repanic panics fn's waiter with: fn runs on a goroutine
// of its own, which defers Recover.
func carried(fn func()) (v any) {
	var p *contract.Panic
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer contract.Recover(&p)
		fn()
	}()
	<-done
	defer func() { v = recover() }()
	p.Repanic()
	return nil
}

// TestPanicCarried: a panic recovered on its goroutine and panicked again
// on its waiter's carries the original value and the stack it happened
// on, which PanicStack logs; one carried twice is not wrapped again.
func TestPanicCarried(t *testing.T) {
	v := carried(faultHere)
	p, ok := v.(*contract.Panic)
	if !ok || p.Value != "a fault" || p.Error() != "a fault" {
		t.Fatalf("the waiter recovered %#v; want a *contract.Panic of %q", v, "a fault")
	}
	if !strings.Contains(string(p.Stack), "contract_test.faultHere(") {
		t.Errorf("the carried stack names no faultHere, the frame that panicked:\n%s", p.Stack)
	}
	if got := contract.PanicStack(v); &got[0] != &p.Stack[0] {
		t.Errorf("PanicStack of a carried panic is not its own stack:\n%s", got)
	}

	again := carried(p.Repanic)
	if again != p {
		t.Errorf("a panic carried twice is %#v; want the first *contract.Panic, not wrapped again", again)
	}

	if v := carried(func() {}); v != nil {
		t.Errorf("work that did not panic panicked its waiter with %#v", v)
	}
	if s := string(contract.PanicStack("not carried")); !strings.Contains(s, "contract_test.TestPanicCarried(") {
		t.Errorf("PanicStack of a value not carried is not the caller's stack:\n%s", s)
	}
}

// TestPanicWaiters: one build, kept, with several waiters: each one that
// waits panics again with the build's panic, and one that stopped waiting
// before it ended does not hold it up.
func TestPanicWaiters(t *testing.T) {
	type build struct {
		done  chan struct{}
		panic *contract.Panic
	}
	b := &build{done: make(chan struct{})}
	start := make(chan struct{})
	go func() {
		defer close(b.done)
		defer contract.Recover(&b.panic)
		<-start
		faultHere()
	}()

	gone := make(chan struct{})
	close(gone)
	select {
	case <-b.done:
		t.Fatal("the build ended before it started")
	case <-gone: // a waiter that left
	}
	close(start)

	const waiters = 4
	got := make([]any, waiters)
	var wg sync.WaitGroup
	for i := range waiters {
		wg.Go(func() {
			defer func() { got[i] = recover() }()
			<-b.done
			b.panic.Repanic()
		})
	}
	wg.Wait()
	for i, v := range got {
		if p, ok := v.(*contract.Panic); !ok || p != b.panic || !strings.Contains(string(p.Stack), "contract_test.faultHere(") {
			t.Errorf("waiter %d recovered %#v; want the build's *contract.Panic, with its stack", i, v)
		}
	}
}
