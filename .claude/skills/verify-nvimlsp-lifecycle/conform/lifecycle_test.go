// The assumptions of model/Lifecycle.tla about goda-cmp, checked on the engine
// that this checkout resolves, with the real source and a fake editor.
// scripts/check lays this file over ext/source/nvimlsp, whose own tests are
// left out of that build.
package nvimlsp

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Shougo/goda-cmp.vim/cmp"
	"github.com/Shougo/goda-cmp.vim/cmp/cmptest"
	"github.com/Shougo/goda.vim/sdk"
)

// patience is how long a check waits for an event before it says that the
// event does not happen. No check passes because time went by.
const patience = 10 * time.Second

// With NVIMLSP_PLUGIN set the test binary is the plugin that blocked.lua starts.
func TestMain(m *testing.M) {
	if os.Getenv("NVIMLSP_PLUGIN") != "" {
		b := builder(Params{EnableResolveItem: true, EnableAdditionalTextEdit: true}, 2000)
		b.Main()
		return
	}
	os.Exit(m.Run())
}

func builder(p Params, timeout int) *cmp.Builder {
	b := cmp.New()
	b.AddUI(cmptest.NewUI("test"))
	b.AddSource(New(p))
	b.PatchGlobal(cmp.Config{
		UI:            "test",
		Sources:       []string{"nvimlsp"},
		SourceTimeout: &timeout,
		// The engine must not hide an answer that came twice.
		SourceOptions: map[string]cmp.SourceOption{"nvimlsp": {Dup: "keep"}},
	})
	return b
}

type list struct {
	seq, tick int64
	words     []string
}

// editor stands in for Neovim: request n gets the id n.
type editor struct {
	*cmptest.Host
	onStart func()
	onPoll  func(id, nth int) string

	mu      sync.Mutex
	starts  int
	polls   map[int]int
	cancels []int
	lists   []list
	hides   int
}

func newEditor() *editor {
	e := &editor{polls: map[int]int{}, onStart: func() {}}
	e.Host = &cmptest.Host{Funcs: map[string]func(...any) (any, error){
		"luaeval": e.luaeval,
		"goda_cmp_testui#test#show": func(a ...any) (any, error) {
			m := a[0].(map[string]any)
			l := list{seq: m["seq"].(int64), tick: m["tick"].(int64)}
			for _, it := range m["items"].([]cmp.Item) {
				l.words = append(l.words, it.Word)
			}
			slices.Sort(l.words)
			e.mu.Lock()
			defer e.mu.Unlock()
			e.lists = append(e.lists, l)
			return nil, nil
		},
		"goda_cmp_testui#test#hide": func(...any) (any, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.hides++
			return nil, nil
		},
		"goda_cmp#_items": func(...any) (any, error) { return nil, nil },
	}}
	return e
}

// Call returns when ctx is done, as the transport does.
func (e *editor) Call(ctx context.Context, fn string, args ...any) (any, error) {
	type reply struct {
		v   any
		err error
	}
	ch := make(chan reply, 1)
	go func() {
		v, err := e.Host.Call(ctx, fn, args...)
		ch <- reply{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *editor) luaeval(a ...any) (any, error) {
	switch a[0].(string) {
	case loadExpr:
		return nil, nil
	case startExpr:
		e.mu.Lock()
		e.starts++
		id := e.starts
		e.mu.Unlock()
		e.onStart()
		return int64(id), nil
	case pollExpr:
		id := a[1].(int)
		e.mu.Lock()
		e.polls[id]++
		nth := e.polls[id]
		e.mu.Unlock()
		return e.onPoll(id, nth), nil
	case cancelExpr:
		e.mu.Lock()
		defer e.mu.Unlock()
		e.cancels = append(e.cancels, a[1].(int))
		return nil, nil
	}
	return nil, errors.New("unexpected luaeval")
}

func (e *editor) state() (starts int, cancels []int, lists []list, hides int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.starts, slices.Clone(e.cancels), slices.Clone(e.lists), e.hides
}

func (e *editor) cancelled(id int) func() bool {
	return func() bool {
		_, cancels, _, _ := e.state()
		return slices.Contains(cancels, id)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func within(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(patience):
		t.Fatalf("never happened: %s", what)
	}
}

const (
	staleAnswer = `{"done":true,"stale":true}`
	emptyAnswer = `{"done":true,"stale":false,"results":[{"clientId":1,"offsetEncoding":"utf-16","result":[]}]}`
)

func answerWith(done, word string) string {
	return `{"done":` + done + `,"stale":false,"results":[{"clientId":1,"offsetEncoding":"utf-16","result":[{"label":"` + word + `"}]}]}`
}

func newPlugin(t *testing.T, timeout int) sdk.Plugin {
	t.Helper()
	p, err := builder(Params{}, timeout).Plugin()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// complete sends cmp.complete. What it returns is closed once the engine is
// done with it, also by an engine that gathers inside the notification.
func complete(p sdk.Plugin, e *editor, seq, tick int64, input string) (handled, idle <-chan struct{}) {
	h, i := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = p.Handlers()["complete"](context.Background(), e, []any{map[string]any{
			"seq": seq, "tick": tick, "bufnr": 1, "lnum": 1, "col": len(input) + 1, "input": input,
			"nextinput": "", "filetype": "lua", "mode": "i", "event": "TextChangedI",
		}})
		close(h)
		cmptest.Wait(p)
		close(i)
	}()
	return h, i
}

// A server that never answers: the engine's timeout ends the gather, and await
// cancels the request (EngineBoundsGather, AwaitCancels).
func TestEngineBoundsGather(t *testing.T) {
	e := newEditor()
	e.onPoll = func(int, int) string { return "" }
	complete(newPlugin(t, 50), e, 1, 3, "fo")
	eventually(t, "the engine ends a gather no server answers, and await cancels it", e.cancelled(1))
}

// Request 1 gets its answer after request 2 took its place (EngineDropsOldRequest).
func TestEngineDropsOldRequest(t *testing.T) {
	e := newEditor()
	polled, release := make(chan struct{}), make(chan struct{})
	e.onPoll = func(id, nth int) string {
		if id == 2 {
			return answerWith("true", "foonew")
		}
		if nth == 1 {
			close(polled)
		}
		<-release
		return answerWith("false", "fooold")
	}
	p := newPlugin(t, 5000)
	complete(p, e, 1, 3, "fo")
	within(t, "request 1 polls", polled)
	_, idle := complete(p, e, 2, 3, "foo")
	eventually(t, "request 2 is shown", func() bool {
		_, _, lists, _ := e.state()
		return slices.ContainsFunc(lists, func(l list) bool { return l.seq == 2 })
	})
	close(release)
	within(t, "the engine comes to rest", idle)
	eventually(t, "await cancels request 1", e.cancelled(1))
	_, _, lists, hides := e.state()
	if slices.ContainsFunc(lists, func(l list) bool { return l.seq == 1 }) || hides != 0 {
		t.Errorf("request 1 reached the popup after request 2: %v, hidden %d times", lists, hides)
	}
}

// The placeholder of a stale answer is Incomplete: the next key must ask the
// source again instead of showing it (EngineReasksIncomplete).
func TestEngineReasksIncomplete(t *testing.T) {
	e := newEditor()
	e.onPoll = func(id, _ int) string {
		if id == 1 {
			return staleAnswer
		}
		return answerWith("true", "foobar")
	}
	p := newPlugin(t, 5000)
	_, idle := complete(p, e, 1, 3, "fo")
	within(t, "request 1 ends", idle)
	_, idle = complete(p, e, 2, 4, "fo")
	within(t, "request 2 ends", idle)
	starts, _, lists, _ := e.state()
	if starts != 2 {
		t.Errorf("the source was asked %d times, want 2", starts)
	}
	i := slices.IndexFunc(lists, func(l list) bool { return l.tick == 4 })
	if i < 0 {
		t.Fatalf("nothing was shown for the current text: %v", lists)
	}
	for _, l := range lists[i:] {
		if !slices.Equal(l.words, []string{"foobar"}) {
			t.Errorf("shown for the current text: %v, want foobar", l.words)
		}
	}
}

// A stale answer must reach the UI as a list with the tick of its request, for
// the UI to drop, and must not close the popup (EngineShowsNonEmptyList, and
// the half of UiDropsOldText that is in the engine).
func TestEngineShowsNonEmptyList(t *testing.T) {
	e := newEditor()
	e.onPoll = func(int, int) string { return staleAnswer }
	_, idle := complete(newPlugin(t, 5000), e, 1, 3, "fo")
	within(t, "the request ends", idle)
	_, _, lists, hides := e.state()
	if hides != 0 {
		t.Error("an answer to older text closed the popup")
	}
	if len(lists) == 0 {
		t.Error("the UI got no list")
	}
	for _, l := range lists {
		if l.seq != 1 || l.tick != 3 {
			t.Errorf("the UI got seq %d tick %d, want those of the request", l.seq, l.tick)
		}
	}
}

// A slow client answers after the list of a fast one is shown: both are
// listed, once each (EngineReplacesEmit).
func TestEngineReplacesEmit(t *testing.T) {
	e := newEditor()
	slow := make(chan struct{})
	e.onPoll = func(_, nth int) string {
		if nth == 1 {
			return answerWith("false", "foofast")
		}
		<-slow
		return answerWith("true", "fooslow")
	}
	_, idle := complete(newPlugin(t, 5000), e, 1, 3, "fo")
	eventually(t, "the fast client is shown while the slow one works", func() bool {
		_, _, lists, _ := e.state()
		return len(lists) > 0
	})
	close(slow)
	within(t, "the request ends", idle)
	_, _, lists, _ := e.state()
	if got, want := lists[len(lists)-1].words, []string{"foofast", "fooslow"}; !slices.Equal(got, want) {
		t.Errorf("shown last: %v, want %v", got, want)
	}
}

// The assumption the model tolerates both ways, for the report only.
func TestNoteGatherOutsideNotification(t *testing.T) {
	e := newEditor()
	polled, release := make(chan struct{}), make(chan struct{})
	e.onPoll = func(_, nth int) string {
		if nth == 1 {
			close(polled)
		}
		<-release
		return emptyAnswer
	}
	handled, idle := complete(newPlugin(t, 5000), e, 1, 3, "fo")
	within(t, "the source polls", polled)
	select {
	case <-handled:
		t.Log("NOTE: GatherOutsideNotification is TRUE: complete returns while its gather runs")
	case <-time.After(time.Second):
		t.Log("NOTE: GatherOutsideNotification is FALSE: complete returns after its gather")
	}
	close(release)
	within(t, "the request ends", idle)
}

// The Go half of finding F1: the context ends while M.start runs.
func TestFindingF1(t *testing.T) {
	e := newEditor()
	started, release := make(chan struct{}), make(chan struct{})
	e.onStart = func() { close(started); <-release }
	e.onPoll = func(int, int) string { return staleAnswer }
	ctx, cancel := context.WithCancel(context.Background())
	returned := make(chan struct{})
	go func() {
		_ = New(Params{}).GatherStream(ctx, e, &cmp.Context{Seq: 1, Tick: 3, Bufnr: 1, Lnum: 1, Input: "fo", Mode: "i"},
			func(cmp.Gathered) error { return nil })
		close(returned)
	}()
	within(t, "M.start runs", started)
	cancel()
	select {
	case <-returned:
	case <-time.After(time.Second): // it waits for the id
	}
	close(release)
	within(t, "GatherStream returns", returned)
	for range 500 {
		if e.cancelled(1)() {
			t.Log("FINDING F1 go: absent")
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Log("FINDING F1 go: present")
}

// Finding F2: the text changes after the last poll and before the engine acts.
func TestFindingF2(t *testing.T) {
	e := newEditor()
	e.onPoll = func(int, int) string { return emptyAnswer } // the edit comes right after
	_, idle := complete(newPlugin(t, 5000), e, 1, 3, "fo")
	within(t, "the request ends", idle)
	if _, _, _, hides := e.state(); hides > 0 {
		t.Log("FINDING F2 go: present")
	} else {
		t.Log("FINDING F2 go: absent")
	}
}
